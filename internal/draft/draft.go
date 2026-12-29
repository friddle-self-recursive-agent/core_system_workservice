// Package draft 草稿缓存——编辑的家（core_design/concepts/apply.md §1/§6 rule 6）：
// 代改代审的改动先落草稿，不触碰文档面（无 Revision/无事件）；apply 入库那一刻才算数。
// 落点：进程内存为底（单进程单写者）；持久化面可选装配（Persistence）——--ops-db 持久化
// 部署时写入/弃稿写穿 ops DB draft 表 + 启动恢复（ops-log.md §2），缺省纯内存语义不变。
// 语义锚：草稿可查/可弃，apply 后清空；同对象键覆盖=最新代改稿；baseResourceVersion=
// 写入时读到的文档面版本（apply-draft 的乐观锁期望值，冲突保留草稿待重整）。
package draft

import (
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

var (
	ErrAlreadyStaged = errors.New("draft: 已有草稿，请先审阅已有草稿")
	// ErrNoDraft 草稿不存在（读/弃/apply 一个没有落过稿的对象键）。
	ErrNoDraft = errors.New("draft: 草稿不存在")
	ErrChanged = errors.New("draft: 草稿已更新，请刷新后重试")
	// ErrInvalid 草稿不合法：对象键不全 / 无主（fieldManager 空）/ 空内容。
	ErrInvalid = errors.New("draft: 草稿不合法（需 kind、scope、name、fieldManager、非空 content）")
	// ErrNoStore 草稿缓存未配置（引擎/读面未接线）。
	ErrNoStore = errors.New("draft: 草稿缓存未配置")
	// ErrSuperseded 草稿已被同源锚的保留稿作废（stale——不可再 apply；物理保留可审计）。
	ErrSuperseded = errors.New("draft: 草稿已作废（superseded——同源锚已有保留稿）")
	// ErrAnchor 同源锚/保留稿不合法（anchor 或 keep 空、keep 不属于该 anchor）。
	ErrAnchor = errors.New("draft: anchor/keep 不合法（anchor 必填，keep 须属于同 anchor）")
)

// Persistence 草稿持久化面（消费方接口）：draft 包不依赖具体存储——由装配方注入实现
// （v1 落点=ops DB draft 表，ops-log.md §2；本包与存储实现保持叶子解耦，映射在装配层）。
// 语义=写穿缓存：Put/Delete 先持久化后落内存（持久化成功才算写入成功——重启恢复不丢稿）。
type Persistence interface {
	// PutDraft 写穿一条草稿（upsert，同键覆盖；CreatedAt 定格由调用方保证）。
	PutDraft(d *Draft) error
	// DeleteDraft 删一条草稿（键不存在=幂等成功——缓存/存储短暂不一致时写穿不放大错误）。
	DeleteDraft(kind, scope, name string) error
	// ListDrafts 全量草稿（启动恢复唯一入口；含正文与时间戳）。
	ListDrafts() ([]*Draft, error)
}

// Options 草稿缓存装配项。
type Options struct {
	// Persistence 持久化面（nil=纯内存，缺省语义不变：重启即清，草稿可重放）。
	Persistence Persistence
}

// Draft 一条待确认的代改稿（草稿不是文档面：入库前无 Revision 语义，BaseRV 只是依据版本）。
type Draft struct {
	BaseSHA      string // Git blob revision used to edit a design document.
	Kind         string
	Scope        string
	Name         string
	Content      []byte // 文档原文（yaml 或 md+frontmatter），apply 时按存储层语义解析
	FieldManager string // 代改者（写入溯源；apply 入库时另按写路径 rule 2 校验其自身 fieldManager）
	ReasonRef    string // 指向 DriftReport/Event/工单（审计回链）
	Summary      string // LLM 中文小结（session.md §4：改了什么/为什么/影响——人话，不是裸 diff）
	BaseRV       int64  // 写入所基于的文档面 resourceVersion（0=预期创建）
	// Anchor 同源锚（req-proposal-discuss-and-reapply）：这份稿属于哪条来源意图（如
	// Proposal/<scope>/<name>）；空=按对象键 kind/scope/name 退化。同 anchor 多稿 apply 前
	// 必须收敛为一份——supersede 显式作废或 kept 稿入库时写路径自动作废。
	Anchor string
	// SupersededBy 非空=已作废（stale）：保留稿的对象键（物理保留可审计，apply 面 409 拒绝）。
	SupersededBy    string
	SupersededAt    time.Time
	SupersedeReason string
	SupersedeBy     string
	CreatedAt       time.Time
	UpdatedAt       time.Time
}

// objKey 草稿键（同文档面：kind/scope/name；scope 入键——同名对象可并存多 scope）。
func objKey(kind, scope, name string) string {
	return kind + "/" + scope + "/" + name
}

// ChatFieldManager marks a saved conversation artifact. Only a separate
// submission can create a review. Never infer this from the draft text.
const ChatFieldManager = "console:chat"

func (d *Draft) SessionOnly() bool {
	return d != nil && d.FieldManager == ChatFieldManager
}

func (d *Draft) key() string { return objKey(d.Kind, d.Scope, d.Name) }

// AnchorKey 有效同源锚：显式 Anchor 优先；空=按对象键退化（旧稿/未标来源的稿仍有确定归属）。
func (d *Draft) AnchorKey() string {
	if d == nil {
		return ""
	}
	if a := strings.TrimSpace(d.Anchor); a != "" {
		return a
	}
	return d.key()
}

// Stale 已作废稿（supersededBy 非空）——apply 面据此 409，读面据此显示「已作废」。
func (d *Draft) Stale() bool { return d != nil && d.SupersededBy != "" }

// valid 键全 + 无主拒绝 + 空稿拒绝（空草稿无入库意义——apply.md rule 1「空草稿=无操作」
// 的反向闸门：写入面直接拒绝无内容的稿，apply 面的 noop 只来自「稿与面一致」）。
func (d *Draft) valid() bool {
	return d.Kind != "" && d.Scope != "" && d.Name != "" &&
		d.FieldManager != "" && len(d.Content) > 0
}

// clone 深拷贝（返回给读面，防止调用方改动 map 内正文）。
func (d *Draft) clone() *Draft {
	c := *d
	c.Content = append([]byte(nil), d.Content...)
	c.CreatedAt = d.CreatedAt.UTC()
	c.UpdatedAt = d.UpdatedAt.UTC()
	return &c
}

// Store 草稿缓存（单进程单写者语义由互斥锁保证；cored 生命周期即草稿生命周期——
// 持久化部署除外：写穿面让草稿跨重启存活，恢复走 Restore）。
type Store struct {
	mu sync.Mutex
	m  map[string]*Draft
	p  Persistence // nil=纯内存
}

// NewStore 建草稿缓存。opts 为 nil 或 Options.Persistence 为 nil → 纯内存（缺省语义不变）。
func NewStore(opts *Options) *Store {
	s := &Store{m: make(map[string]*Draft)}
	if opts != nil {
		s.p = opts.Persistence
	}
	return s
}

// Put 写入（upsert）：同对象键覆盖=最新代改稿。首次写入定格 CreatedAt，覆盖只动 UpdatedAt。
// 持久化面在位时先写穿后落内存（持久化失败=写入失败、内存不动——可见即已持久）。
func (s *Store) Put(d *Draft) error {
	return s.put(d, false, time.Time{})
}

// PutIfAbsent stages an independent change without replacing an editor's draft.
func (s *Store) PutIfAbsent(d *Draft) error {
	return s.put(d, true, time.Time{})
}

// PutAt compares the revision and persists the draft under the same lock.
// A zero timestamp means that the editor opened a document with no draft.
func (s *Store) PutAt(d *Draft, expected time.Time) error {
	return s.put(d, expected.IsZero(), expected)
}
func (s *Store) put(d *Draft, ifAbsent bool, expected time.Time) error {
	if s == nil || d == nil || !d.valid() {
		return ErrInvalid
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	old, exists := s.m[d.key()]
	if !expected.IsZero() && (!exists || !old.UpdatedAt.Equal(expected) || old.Stale()) {
		return ErrChanged
	}
	// Saving a chat must not displace an outstanding review or another
	// conversation's work at the same object key.
	if exists && (ifAbsent || (d.SessionOnly() && !old.Stale() &&
		(!old.SessionOnly() || old.ReasonRef != d.ReasonRef))) {
		return ErrAlreadyStaged
	}
	now := time.Now().UTC()
	// 新写入=重新激活：同一对象键再次写入是新一轮编辑意图，旧的 superseded 留痕不阻止
	// 用户改完再 apply；需要长期作废的稿由 anchor supersede 在 apply 前后重新标回。
	d.SupersededBy = ""
	d.SupersededAt = time.Time{}
	d.SupersedeReason = ""
	d.SupersedeBy = ""
	if exists {
		d.CreatedAt = old.CreatedAt
		// 旧客户端/编辑器不携 anchor：保留既认同源锚（省略≠清空），避免一次普通改稿把
		// 同源收敛关系悄悄拆掉；显式换锚=请求体带新 anchor。
		if strings.TrimSpace(d.Anchor) == "" {
			d.Anchor = old.Anchor
		}
	} else {
		d.CreatedAt = now
	}
	d.UpdatedAt = now
	if s.p != nil {
		if err := s.p.PutDraft(d.clone()); err != nil {
			return fmt.Errorf("draft: 写穿写入: %w", err)
		}
	}
	s.m[d.key()] = d.clone()
	return nil
}

// Get 读单条草稿（含正文）；无草稿 → ErrNoDraft。
func (s *Store) Get(kind, scope, name string) (*Draft, error) {
	if s == nil {
		return nil, ErrNoStore
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	d, ok := s.m[objKey(kind, scope, name)]
	if !ok {
		return nil, ErrNoDraft
	}
	return d.clone(), nil
}

// List 全量草稿（按对象键排序——确定性读面，机械对账可复现）；无正文瘦身由读面层裁剪。
func (s *Store) List() []*Draft {
	if s == nil {
		return nil
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	out := make([]*Draft, 0, len(s.m))
	for _, d := range s.m {
		out = append(out, d.clone())
	}
	sort.Slice(out, func(i, j int) bool { return out[i].key() < out[j].key() })
	return out
}

// Delete 弃稿（人裁不通过=弃；apply 成功后也走本方法清空——apply.md rule 6）。无草稿 → ErrNoDraft。
func (s *Store) Delete(kind, scope, name string) error {
	return s.DeleteAt(kind, scope, name, time.Time{})
}

// DeleteAt removes the selected revision of a draft. A zero timestamp preserves unconditional deletion.
func (s *Store) DeleteAt(kind, scope, name string, expectedUpdatedAt time.Time) error {
	_, err := s.discard(kind, scope, name, expectedUpdatedAt)
	return err
}

// Discard returns the removed revision so the caller can distinguish a
// conversation discard from a review decision without a read/delete race.
func (s *Store) Discard(kind, scope, name string) (*Draft, error) {
	return s.discard(kind, scope, name, time.Time{})
}

func (s *Store) discard(kind, scope, name string, expectedUpdatedAt time.Time) (*Draft, error) {
	if s == nil {
		return nil, ErrNoStore
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	k := objKey(kind, scope, name)
	d, ok := s.m[k]
	if !ok {
		return nil, ErrNoDraft
	}
	if !expectedUpdatedAt.IsZero() && !d.UpdatedAt.Equal(expectedUpdatedAt) {
		return nil, ErrChanged
	}
	if s.p != nil {
		if err := s.p.DeleteDraft(kind, scope, name); err != nil {
			return nil, fmt.Errorf("draft: 写穿弃稿: %w", err)
		}
	}
	delete(s.m, k)
	return d, nil
}

// Supersede 同 anchor 批量作废（req-proposal-discuss-and-reapply，cored-bridge.md §2.2）：
// 保留 keep（kind/scope/name 必须在缓存且属于同 anchor），把同 anchor 其余未终态稿标
// supersededBy=keep（物理保留、读面显式已作废、apply 面 409 拒绝）；keep 若曾被作废则清
// stale 重新激活（显式收敛后保留稿是唯一可 apply 的稿）。已 stale 稿幂等跳过。
// 返回本次实际作废条数与被作废稿副本（按对象键排序，机械可对账）；持久化面在位时先写穿
// 后落内存（持久化失败=作废失败，可见即已持久）。
func (s *Store) Supersede(anchor, keepKind, keepScope, keepName, by, reason string) (int, []*Draft, error) {
	if s == nil {
		return 0, nil, ErrNoStore
	}
	anchor = strings.TrimSpace(anchor)
	keepKey := objKey(keepKind, keepScope, keepName)
	if anchor == "" || keepKind == "" || keepScope == "" || keepName == "" {
		return 0, nil, ErrAnchor
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	keep, ok := s.m[keepKey]
	if !ok {
		return 0, nil, ErrNoDraft
	}
	if keep.AnchorKey() != anchor {
		return 0, nil, ErrAnchor // keep 不属于该 anchor：拒绝，避免把别的来源稿误作废
	}
	now := time.Now().UTC()
	// keep 重新激活（此前被作废、现被显式选为保留稿）：清 stale 并写穿，读面不再显示「已作废」。
	// 先改副本、写穿成功后再提交内存——持久化失败时内存保持 stale。
	if keep.SupersededBy != "" {
		nk := keep.clone()
		nk.SupersededBy = ""
		nk.SupersededAt = time.Time{}
		nk.SupersedeReason = ""
		nk.SupersedeBy = ""
		nk.UpdatedAt = now
		if s.p != nil {
			if err := s.p.PutDraft(nk.clone()); err != nil {
				return 0, nil, fmt.Errorf("draft: 写穿激活保留稿 %s: %w", keepKey, err)
			}
		}
		s.m[keepKey] = nk
	}
	keys := make([]string, 0, len(s.m))
	for k := range s.m {
		keys = append(keys, k)
	}
	sort.Strings(keys)
	var out []*Draft
	for _, k := range keys {
		d := s.m[k]
		if k == keepKey || d.AnchorKey() != anchor || d.SupersededBy != "" {
			continue
		}
		nd := d.clone()
		nd.SupersededBy = keepKey
		nd.SupersededAt = now
		nd.SupersedeBy = by
		nd.SupersedeReason = reason
		nd.UpdatedAt = now
		if s.p != nil {
			if err := s.p.PutDraft(nd.clone()); err != nil {
				// 已写穿的稿保持持久；本次返回已完成部分，失败如实上报（缓存可重建，不静默）。
				return len(out), out, fmt.Errorf("draft: 写穿作废 %s: %w", k, err)
			}
		}
		s.m[k] = nd.clone()
		out = append(out, nd.clone())
	}
	return len(out), out, nil
}

// Restore 从持久化面恢复草稿（cored 重启时调用——--ops-db 给定即恢复；整表替换内存，
// 确定性语义：恢复后的内存态=持久化面现态）。返回恢复条数与跳过条数：
// 存储级读错 → err（fail-fast：持久化部署读不开自己的稿=部署坏了）；单行非法（键不全/
// 无主/空稿）→ 跳过并计数（草稿非权威可重放，坏行不拖垮进程；跳过数供探针取证）。
// 无持久化面 → ErrNoStore（纯内存部署没有恢复语义可言）。
func (s *Store) Restore() (restored, skipped int, err error) {
	if s == nil {
		return 0, 0, ErrNoStore
	}
	if s.p == nil {
		return 0, 0, ErrNoStore
	}
	rows, err := s.p.ListDrafts()
	if err != nil {
		return 0, 0, fmt.Errorf("draft: 恢复读取: %w", err)
	}
	m := make(map[string]*Draft, len(rows))
	for _, d := range rows {
		if !d.valid() {
			skipped++
			continue
		}
		d.CreatedAt = d.CreatedAt.UTC()
		d.UpdatedAt = d.UpdatedAt.UTC()
		m[d.key()] = d.clone()
		restored++
	}
	s.mu.Lock()
	s.m = m
	s.mu.Unlock()
	return restored, skipped, nil
}

// Len 草稿数（诊断与对账探针用）。
func (s *Store) Len() int {
	if s == nil {
		return 0
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	return len(s.m)
}
