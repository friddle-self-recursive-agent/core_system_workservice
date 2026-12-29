// draft_test.go —— 草稿缓存语义验收（concepts/apply.md §1/§6 rule 6）：
// 键全/无主/空稿拒绝、upsert 覆盖（CreatedAt 定格 UpdatedAt 更新）、读面返回副本、
// 可查/可弃、弃不存在的稿=ErrNoDraft、List 键序确定性。
package draft

import (
	"bytes"
	"errors"
	"testing"
	"time"
)

func draftOf(name string, rv int64) *Draft {
	return &Draft{
		Kind: "Agent", Scope: "global", Name: name,
		Content:      []byte("apiVersion: core/v1\nkind: Agent\nmetadata: {name: " + name + ", scope: global}\n"),
		FieldManager: "agent/dev-agent",
		ReasonRef:    "drift-report/42",
		BaseRV:       rv,
	}
}

func TestPutRejectsInvalid(t *testing.T) {
	s := NewStore(nil)
	cases := map[string]*Draft{
		"nil 稿":        nil,
		"缺 kind":       {Scope: "global", Name: "a", FieldManager: "m", Content: []byte("x")},
		"缺 scope":      {Kind: "Agent", Name: "a", FieldManager: "m", Content: []byte("x")},
		"缺 name":       {Kind: "Agent", Scope: "global", FieldManager: "m", Content: []byte("x")},
		"无主（rule2 同源）": {Kind: "Agent", Scope: "global", Name: "a", Content: []byte("x")},
		"空稿":           {Kind: "Agent", Scope: "global", Name: "a", FieldManager: "m"},
	}
	for label, d := range cases {
		if err := s.Put(d); !errors.Is(err, ErrInvalid) {
			t.Fatalf("%s: 期望 ErrInvalid，得 %v", label, err)
		}
	}
	if s.Len() != 0 {
		t.Fatalf("非法稿不应入缓存：Len=%d", s.Len())
	}
}

func TestPutGetRoundTripAndCopyIsolation(t *testing.T) {
	s := NewStore(nil)
	d := draftOf("core-headless", 2)
	if err := s.Put(d); err != nil {
		t.Fatalf("写入: %v", err)
	}
	got, err := s.Get("Agent", "global", "core-headless")
	if err != nil {
		t.Fatalf("读稿: %v", err)
	}
	if got.BaseRV != 2 || !bytes.Equal(got.Content, d.Content) || got.FieldManager != "agent/dev-agent" {
		t.Fatalf("字段回读不符: %+v", got)
	}
	// 读面副本隔离：改动回读稿不影响缓存内正文。
	got.Content[0] = '#'
	again, _ := s.Get("Agent", "global", "core-headless")
	if bytes.Equal(again.Content, got.Content) {
		t.Fatal("Get 应返回副本（缓存正文被读面污染）")
	}
	// 写入侧同源隔离：传入对象后续改动不回写缓存。
	d.Content[0] = '#'
	third, _ := s.Get("Agent", "global", "core-headless")
	if third.Content[0] == '#' {
		t.Fatal("Put 应克隆入缓存（调用方对象回写污染）")
	}
}

func TestUpsertOverwriteKeepsCreatedAt(t *testing.T) {
	s := NewStore(nil)
	first := draftOf("ci", 1)
	if err := s.Put(first); err != nil {
		t.Fatalf("首稿: %v", err)
	}
	created := first.CreatedAt
	time.Sleep(2 * time.Millisecond)
	second := draftOf("ci", 3) // 迭代后的新稿：覆盖=最新代改稿
	second.FieldManager = "agent/reviewer"
	if err := s.Put(second); err != nil {
		t.Fatalf("覆稿: %v", err)
	}
	got, _ := s.Get("Agent", "global", "ci")
	if !got.CreatedAt.Equal(created) {
		t.Fatal("覆盖不应动 CreatedAt（首稿落点保留）")
	}
	if !got.UpdatedAt.After(created) {
		t.Fatal("覆盖应更新 UpdatedAt")
	}
	if got.BaseRV != 3 || got.FieldManager != "agent/reviewer" {
		t.Fatalf("覆盖后应为最新稿: %+v", got)
	}
	if s.Len() != 1 {
		t.Fatalf("同键覆盖不应增行: Len=%d", s.Len())
	}
}

func TestListSortedAndDiscard(t *testing.T) {
	s := NewStore(nil)
	for _, n := range []string{"zed", "alpha", "mid"} {
		if err := s.Put(draftOf(n, 1)); err != nil {
			t.Fatalf("写入 %s: %v", n, err)
		}
	}
	list := s.List()
	if len(list) != 3 {
		t.Fatalf("List 数量: %d", len(list))
	}
	for i := 1; i < len(list); i++ {
		if list[i-1].Name > list[i].Name {
			t.Fatalf("List 非键序: %s > %s", list[i-1].Name, list[i].Name)
		}
	}
	// 可弃：弃后可查面归零；再弃=ErrNoDraft。
	if err := s.Delete("Agent", "global", "mid"); err != nil {
		t.Fatalf("弃稿: %v", err)
	}
	if s.Len() != 2 {
		t.Fatalf("弃后 Len=%d", s.Len())
	}
	if err := s.Delete("Agent", "global", "mid"); !errors.Is(err, ErrNoDraft) {
		t.Fatalf("再弃期望 ErrNoDraft，得 %v", err)
	}
	if _, err := s.Get("Agent", "global", "mid"); !errors.Is(err, ErrNoDraft) {
		t.Fatalf("弃后读期望 ErrNoDraft，得 %v", err)
	}
}

func TestScopeEntersKey(t *testing.T) {
	s := NewStore(nil)
	g := draftOf("deploy", 1)
	if err := s.Put(g); err != nil {
		t.Fatalf("global 稿: %v", err)
	}
	sys := draftOf("deploy", 5)
	sys.Scope = "developer-system"
	if err := s.Put(sys); err != nil {
		t.Fatalf("系统 scope 稿: %v", err)
	}
	if s.Len() != 2 {
		t.Fatalf("同名不同 scope 应两稿并存: Len=%d", s.Len())
	}
	sysGot, err := s.Get("Agent", "developer-system", "deploy")
	if err != nil || sysGot.BaseRV != 5 {
		t.Fatalf("系统 scope 稿回读: %v %+v", err, sysGot)
	}
}

// --- 持久化面（ops-log.md §2 draft 表；--ops-db 持久化部署：写穿 + 启动恢复） ---

// fakePersistence 测试替身：记录写穿调用序列与失败注入点。
type fakePersistence struct {
	puts    []string // 每次 PutDraft 的对象键（调用序）
	dels    []string // 每次 DeleteDraft 的对象键（调用序）
	rows    []*Draft // ListDrafts 返回的现态
	failPut bool     // 注入 PutDraft 失败
}

func (f *fakePersistence) PutDraft(d *Draft) error {
	if f.failPut {
		return errors.New("注入：存储不可写")
	}
	f.puts = append(f.puts, objKey(d.Kind, d.Scope, d.Name))
	f.rows = append(f.rows, d.clone())
	return nil
}

func (f *fakePersistence) DeleteDraft(kind, scope, name string) error {
	f.dels = append(f.dels, objKey(kind, scope, name))
	return nil
}

func (f *fakePersistence) ListDrafts() ([]*Draft, error) { return f.rows, nil }

func TestPutDeleteWriteThrough(t *testing.T) {
	f := &fakePersistence{}
	s := NewStore(&Options{Persistence: f})
	if err := s.Put(draftOf("core-headless", 2)); err != nil {
		t.Fatalf("写入: %v", err)
	}
	if len(f.puts) != 1 || f.puts[0] != "Agent/global/core-headless" {
		t.Fatalf("写入应写穿一次: %+v", f.puts)
	}
	time.Sleep(2 * time.Millisecond)
	if err := s.Put(draftOf("core-headless", 5)); err != nil { // 覆稿=写穿 upsert
		t.Fatalf("覆稿: %v", err)
	}
	if len(f.puts) != 2 {
		t.Fatalf("覆稿应再次写穿: %+v", f.puts)
	}
	if err := s.Delete("Agent", "global", "core-headless"); err != nil {
		t.Fatalf("弃稿: %v", err)
	}
	if len(f.dels) != 1 || f.dels[0] != "Agent/global/core-headless" {
		t.Fatalf("弃稿应写穿删除: %+v", f.dels)
	}
	// 写穿失败=写入失败（可见即已持久：内存不动，重启恢复不丢稿也不多稿）。
	f.failPut = true
	if err := s.Put(draftOf("blocked", 1)); err == nil {
		t.Fatal("写穿失败应上报")
	}
	if s.Len() != 0 {
		t.Fatalf("写穿失败内存不应入稿: Len=%d", s.Len())
	}
	if _, err := s.Get("Agent", "global", "blocked"); !errors.Is(err, ErrNoDraft) {
		t.Fatalf("写穿失败稿不应可见: %v", err)
	}
}

func TestRestoreFromPersistence(t *testing.T) {
	created := time.Date(2026, 11, 22, 8, 0, 0, 0, time.UTC)
	updated := created.Add(time.Hour)
	good1 := draftOf("alpha", 3)
	good1.CreatedAt, good1.UpdatedAt = created, updated
	good2 := draftOf("beta", 7)
	good2.Scope = "developer-system"
	good2.CreatedAt, good2.UpdatedAt = created, updated
	bad := &Draft{Kind: "Agent", Scope: "global", Name: "no-owner", Content: []byte("x")} // 无主稿
	f := &fakePersistence{rows: []*Draft{good1, bad, good2}}
	s := NewStore(&Options{Persistence: f})
	restored, skipped, err := s.Restore()
	if err != nil {
		t.Fatalf("恢复: %v", err)
	}
	if restored != 2 || skipped != 1 {
		t.Fatalf("恢复 restored=%d skipped=%d，要 2/1", restored, skipped)
	}
	got, err := s.Get("Agent", "developer-system", "beta")
	if err != nil || got.BaseRV != 7 {
		t.Fatalf("恢复稿回读: %v %+v", err, got)
	}
	if !got.CreatedAt.Equal(created) || !got.UpdatedAt.Equal(updated) {
		t.Fatalf("恢复应保留写入时间戳: %+v", got)
	}
	// 整表替换语义：恢复前在内存的稿不留（恢复后内存态=持久化面现态，确定性）。
	if err := s.Put(draftOf("pre-restore", 1)); err != nil {
		t.Fatal(err)
	}
	f2 := &fakePersistence{rows: []*Draft{good1}}
	s2 := NewStore(&Options{Persistence: f2})
	if _, _, err := s2.Restore(); err != nil {
		t.Fatal(err)
	}
	if _, err := s2.Get("Agent", "global", "pre-restore"); !errors.Is(err, ErrNoDraft) {
		t.Fatal("Restore 应整表替换内存（确定性恢复）")
	}
	// 无持久化面 → 无恢复语义。
	if _, _, err := NewStore(nil).Restore(); !errors.Is(err, ErrNoStore) {
		t.Fatalf("纯内存恢复期望 ErrNoStore，得 %v", err)
	}
}

// --- 同源锚收敛（v0.67 req-proposal-discuss-and-reapply） ---

// TestSupersedeConvergesAnchor 同 anchor 三稿：supersede 后仅 keep 可 apply，其余显式 stale；
// 再次 supersede 幂等；换 keep 能把旧 keep 作废、把原 stale 稿重新激活。
func TestSupersedeConvergesAnchor(t *testing.T) {
	anchor := "Proposal/global/p"
	s := NewStore(nil)
	for _, n := range []string{"p-1", "p-2", "p-3"} {
		d := draftOf(n, 1)
		d.Anchor = anchor
		if err := s.Put(d); err != nil {
			t.Fatalf("写入 %s: %v", n, err)
		}
	}
	other := draftOf("other", 1)
	if err := s.Put(other); err != nil {
		t.Fatalf("落异 anchor 稿: %v", err)
	}

	count, superseded, err := s.Supersede(anchor, "Agent", "global", "p-2", "console-operator", "draft-supersede")
	if err != nil {
		t.Fatalf("supersede: %v", err)
	}
	if count != 2 || len(superseded) != 2 {
		t.Fatalf("作废 count=%d len=%d，要 2/2", count, len(superseded))
	}
	keep, _ := s.Get("Agent", "global", "p-2")
	if keep.Stale() {
		t.Fatalf("keep 不应 stale: %+v", keep)
	}
	for _, n := range []string{"p-1", "p-3"} {
		d, _ := s.Get("Agent", "global", n)
		if !d.Stale() || d.SupersededBy != "Agent/global/p-2" || d.SupersededAt.IsZero() ||
			d.SupersedeBy != "console-operator" || d.SupersedeReason != "draft-supersede" {
			t.Fatalf("同 anchor 稿 %s 作废留痕不符: %+v", n, d)
		}
	}
	if o, _ := s.Get("Agent", "global", "other"); o.Stale() {
		t.Fatalf("异 anchor 稿不得被作废: %+v", o)
	}
	// 幂等：已 stale 稿跳过，不重复计数。
	if c2, _, err := s.Supersede(anchor, "Agent", "global", "p-2", "console-operator", "again"); err != nil || c2 != 0 {
		t.Fatalf("重复 supersede 应幂等 count=0，得 count=%d err=%v", c2, err)
	}
	// 换 keep：p-1 重新激活，p-2 被作废——显式收敛后唯一可 apply 的是新 keep。
	if c3, _, err := s.Supersede(anchor, "Agent", "global", "p-1", "console-operator", "switch"); err != nil || c3 != 1 {
		t.Fatalf("换 keep 应作废原 keep 一稿，得 count=%d err=%v", c3, err)
	}
	p1, _ := s.Get("Agent", "global", "p-1")
	if p1.Stale() {
		t.Fatalf("新 keep 应重新激活: %+v", p1)
	}
	p2, _ := s.Get("Agent", "global", "p-2")
	if !p2.Stale() || p2.SupersededBy != "Agent/global/p-1" {
		t.Fatalf("原 keep 应被作废: %+v", p2)
	}
}

// TestSupersedeRejectsBadAnchor anchor 空/keep 缺席/keep 不属于同 anchor 都拒绝，且不误伤他稿。
func TestSupersedeRejectsBadAnchor(t *testing.T) {
	s := NewStore(nil)
	if err := s.Put(draftOf("a", 1)); err != nil {
		t.Fatal(err)
	}
	if _, _, err := s.Supersede("", "Agent", "global", "a", "op", "r"); !errors.Is(err, ErrAnchor) {
		t.Fatalf("空 anchor 应 ErrAnchor，得 %v", err)
	}
	if _, _, err := s.Supersede("Proposal/global/p", "Agent", "global", "ghost", "op", "r"); !errors.Is(err, ErrNoDraft) {
		t.Fatalf("keep 缺席应 ErrNoDraft，得 %v", err)
	}
	if _, _, err := s.Supersede("Proposal/global/p", "Agent", "global", "a", "op", "r"); !errors.Is(err, ErrAnchor) {
		t.Fatalf("keep 不属于 anchor 应 ErrAnchor，得 %v", err)
	}
}

// TestSupersedeWriteThrough 持久化面：作废先写穿后落内存；写穿失败内存不动且错误可见。
func TestSupersedeWriteThrough(t *testing.T) {
	anchor := "Proposal/global/p"
	f := &fakePersistence{}
	s := NewStore(&Options{Persistence: f})
	for _, n := range []string{"p-1", "p-2"} {
		d := draftOf(n, 1)
		d.Anchor = anchor
		if err := s.Put(d); err != nil {
			t.Fatal(err)
		}
	}
	before := len(f.puts)
	if _, _, err := s.Supersede(anchor, "Agent", "global", "p-1", "op", "r"); err != nil {
		t.Fatalf("supersede: %v", err)
	}
	if len(f.puts) != before+1 {
		t.Fatalf("作废应写穿一次，puts=%+v", f.puts[before:])
	}
	d3 := draftOf("p-3", 1)
	d3.Anchor = anchor
	d4 := draftOf("p-4", 1)
	d4.Anchor = anchor
	if err := s.Put(d3); err != nil {
		t.Fatal(err)
	}
	if err := s.Put(d4); err != nil {
		t.Fatal(err)
	}
	f.failPut = true
	if _, _, err := s.Supersede(anchor, "Agent", "global", "p-4", "op", "r"); err == nil {
		t.Fatal("写穿失败应上报")
	}
	p3, _ := s.Get("Agent", "global", "p-3")
	if p3.Stale() {
		t.Fatal("写穿失败的内存稿不应显示已作废")
	}
}

// TestPutPreservesAnchorWhenOmitted 省略 anchor 的再次写入不拆掉既有同源锚（旧客户端兼容）。
func TestPutPreservesAnchorWhenOmitted(t *testing.T) {
	s := NewStore(nil)
	first := draftOf("a", 1)
	first.Anchor = "Proposal/global/p"
	if err := s.Put(first); err != nil {
		t.Fatal(err)
	}
	second := draftOf("a", 2) // 不携 anchor
	if err := s.Put(second); err != nil {
		t.Fatal(err)
	}
	got, _ := s.Get("Agent", "global", "a")
	if got.Anchor != "Proposal/global/p" || got.BaseRV != 2 {
		t.Fatalf("省略 anchor 的覆稿应保留旧锚并更新正文: %+v", got)
	}
}

// TestSupersedeReactivationWriteFailureKeepsStale keep 重新激活写穿失败=内存仍 stale，
func TestSupersedeReactivationWriteFailureKeepsStale(t *testing.T) {
	anchor := "Proposal/global/p"
	f := &fakePersistence{}
	s := NewStore(&Options{Persistence: f})
	for _, n := range []string{"p-1", "p-2"} {
		d := draftOf(n, 1)
		d.Anchor = anchor
		if err := s.Put(d); err != nil {
			t.Fatal(err)
		}
	}
	if _, _, err := s.Supersede(anchor, "Agent", "global", "p-1", "op", "r"); err != nil {
		t.Fatal(err)
	}
	p2, _ := s.Get("Agent", "global", "p-2")
	if !p2.Stale() {
		t.Fatal("前置：p-2 应已 stale")
	}
	f.failPut = true
	if _, _, err := s.Supersede(anchor, "Agent", "global", "p-2", "op", "r"); err == nil {
		t.Fatal("激活写穿失败应上报")
	}
	p2, _ = s.Get("Agent", "global", "p-2")
	if !p2.Stale() {
		t.Fatalf("写穿失败后内存应保持 stale: %+v", p2)
	}
}

func TestChatDraftDoesNotReplaceReviewOrAnotherChat(t *testing.T) {
	s := NewStore(nil)
	d := draftOf("example", 0)
	if err := s.Put(d); err != nil {
		t.Fatal(err)
	}
	d.FieldManager, d.ReasonRef = ChatFieldManager, "chat:one"
	if err := s.Put(d); !errors.Is(err, ErrAlreadyStaged) {
		t.Fatalf("overwriting review: %v", err)
	}
	d.Name = "conversation"
	if err := s.Put(d); err != nil {
		t.Fatal(err)
	}
	d.Content = []byte("updated")
	if err := s.Put(d); err != nil {
		t.Fatal(err)
	}
	d.ReasonRef = "chat:two"
	if err := s.Put(d); !errors.Is(err, ErrAlreadyStaged) {
		t.Fatalf("overwriting another session: %v", err)
	}
	saved, err := s.Get(d.Kind, d.Scope, d.Name)
	if err != nil || saved.ReasonRef != "chat:one" || string(saved.Content) != "updated" {
		t.Fatalf("session draft: %+v %v", saved, err)
	}
}
