// authorization_grant.go —— T-SEC-01 同 workflow 首次授权记忆存储（内存 map + 可选 JSON 文件持久）。
//
// 用户裁决：越权/危险操作授权可按 (workflow, scope/action) 键记住；记住后同一键不再重复
// 弹授权；记录存续到 ① 人工 revoke 或 ② Workflow 对象 resourceVersion 变化（rv 变了自动
// 失效——stale）。Configurable in Workflow spec（approvalPolicy / firstGrantMemory）——
// spec 字段由 workflow 域（他人所有文件）消费，本存储只服务端记账，不判 spec。
//
// 审批有效期三态（permission.md 规则 6/7，2026-12-10 用户裁定）：
//
//	0 = 一批一效（每次都审批，不落记忆行）；>0 = 时长窗口（秒，如 24h=86400）；
//	-1 = 永久（仅人工 revoke 或 rv 变更失效）。缺省 0。
//
// GrantRecord.ExpiresAt 承载到期时刻（零值=永久）；Check 在 rv 判定之外增加
// now < ExpiresAt 判定——过期=未命中但回显行（供前端展示「还剩多久/已过期」）。#293 连败
// 自动失效与 rv 失效对三态同样生效（二者都是删行/Check 未命中，与 expiry 正交）。
//
// 持久化：WithGrantStoreFile(path) 装配时 Load、每次变更后 Save（整表 JSON 原子写——
// 量小：键=(workflow,action) 粒度）。缺席=纯内存（进程重启记忆清零，语义仍成立）。
// save 整表重写时顺带惰性清理过期行（Check 未命中视同删除）。
package apiserver

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

const (
	// GrantTtlAlways 一批一效：每次都审批，不落记忆行（缺省）。
	GrantTtlAlways int64 = 0
	// GrantTtlPermanent 永久授权：仅人工 revoke 或 Workflow rv 变更失效。
	GrantTtlPermanent int64 = -1
)

// GrantRecord 一次「同 workflow 首次授权」的服务端记账行。
type GrantRecord struct {
	Workflow   string    `json:"workflow"`
	Action     string    `json:"action"` // scope/action 键的 action 半边（如 "workflow:approve"）
	GrantedAt  time.Time `json:"grantedAt"`
	GrantedBy  string    `json:"grantedBy"`
	WorkflowRv int64     `json:"workflowRv"`          // 授权时点的 Workflow resourceVersion——rv 变即 stale
	ExpiresAt  time.Time `json:"expiresAt,omitempty"` // 授权到期时刻（零值=永久；过期=失效——Check 未命中但回显）
	GrantTtl   int64     `json:"grantTtl"`            // 授予时生效 TTL（秒）：-1 永久 / >0 时长窗 / 0 不记忆（本行不落）
	// #458 围栏三态（缺省空=旧代行零翻转按①段既有行为）：阶段①=0（缺省）/③=1（单 workflow
	// 收敛——grant 时刻对象 scope 派生域收窄）/②=2（被 system-auth 覆盖=域窄不放大）。
	Fence int    `json:"fence,omitempty"`
	Scope string `json:"scope,omitempty"` // ③档记录 grant 时刻 workflow 对象 scope（可查注记——域漂移=重新询问）
}

// grantExpired 判定记账行是否已过期（ExpiresAt 零值=永久，永不过期）。
func grantExpired(r GrantRecord, now time.Time) bool {
	return !r.ExpiresAt.IsZero() && !now.Before(r.ExpiresAt)
}

// Expired 判定本行是否已过授权窗口（读面/API 展示用；零值 ExpiresAt=永久——永不过期）。
func (r GrantRecord) Expired() bool { return grantExpired(r, time.Now().UTC()) }

// GrantOutcomeFailureLimit 授权记忆结局账失败阈值（issue #293）：同 (workflow,action) 键
// 连续 N 次 grant 放行 run 落 failed 终态 → 该键记忆自动失效（盲放行降级=回人审）。
const GrantOutcomeFailureLimit = 2

// grantKey (workflow, action) 复合键。
type grantKey struct{ Workflow, Action string }

// grantOutcomeRunKey 结局回写幂等键（同 run 同键只记一次——终态回写可重放不可重复计数）。
type grantOutcomeRunKey struct {
	Run int64
	Key grantKey
}

// GrantStore 首次授权记忆存储（并发安全；零值不可用——走 NewGrantStore）。
type GrantStore struct {
	mu         sync.Mutex
	grants     map[grantKey]GrantRecord
	file       string // JSON 持久化路径（空=纯内存）
	defaultTtl int64  // 授予缺省 TTL（秒）：GrantTtlAlways=一批一效 / GrantTtlPermanent=永久 / >0=时长窗
	// 结局账（issue #293，进程内账——记忆行失效随 grants 持久化，计数不持久：重启后
	// 记忆若仍在则从零重新计败，可丢不可错口径与 load 一致）。
	conFails map[grantKey]int
	seen     map[grantOutcomeRunKey]bool
}

// NewGrantStore 构建授权记忆存储（file 非空则装载既有记录——装载失败只注记不阻断启动）。
// 缺省 TTL=GrantTtlPermanent（保持既有进程内记忆语义；生产装配经 NewGrantStoreWithTtl
// 传入 scheme 解析后的缺省值——permission.md 规则 6/7 的 0 缺省在装配面生效）。
func NewGrantStore(file string) *GrantStore {
	return NewGrantStoreWithTtl(file, GrantTtlPermanent)
}

// NewGrantStoreWithTtl 构建授权记忆存储并指定缺省 TTL（秒，三态见文件头）。
func NewGrantStoreWithTtl(file string, defaultTtl int64) *GrantStore {
	s := &GrantStore{
		grants:     map[grantKey]GrantRecord{},
		conFails:   map[grantKey]int{},
		seen:       map[grantOutcomeRunKey]bool{},
		file:       file,
		defaultTtl: defaultTtl,
	}
	if file != "" {
		s.load()
	}
	return s
}

// load 启动装载（损坏/缺席=空表起步——记忆账可丢不可错；过期行不装入）。
func (s *GrantStore) load() {
	b, err := os.ReadFile(s.file)
	if err != nil {
		return
	}
	var rows []GrantRecord
	if err := json.Unmarshal(b, &rows); err != nil {
		fmt.Fprintf(os.Stderr, "cored: authorization_grant 装载失败（空表起步）: %v\n", err)
		return
	}
	now := time.Now().UTC()
	for _, r := range rows {
		if grantExpired(r, now) {
			continue
		}
		s.grants[grantKey{r.Workflow, r.Action}] = r
	}
}

// save 整表原子写（tmp+rename）；失败只注记——记忆账非权威，不阻断写路径。
// 整表重写顺带惰性清理过期行（与 Check 未命中视同删除同口径）。
func (s *GrantStore) save() {
	if s.file == "" {
		return
	}
	now := time.Now().UTC()
	rows := make([]GrantRecord, 0, len(s.grants))
	for k, r := range s.grants {
		if grantExpired(r, now) {
			delete(s.grants, k) // 惰性清理：过期行随整表重写删除
			continue
		}
		rows = append(rows, r)
	}
	sort.Slice(rows, func(i, j int) bool {
		if rows[i].Workflow != rows[j].Workflow {
			return rows[i].Workflow < rows[j].Workflow
		}
		return rows[i].Action < rows[j].Action
	})
	b, err := json.MarshalIndent(rows, "", " ")
	if err != nil {
		return
	}
	if dir := filepath.Dir(s.file); dir != "" {
		_ = os.MkdirAll(dir, 0o755)
	}
	tmp := s.file + ".tmp"
	if err := os.WriteFile(tmp, b, 0o600); err != nil {
		fmt.Fprintf(os.Stderr, "cored: authorization_grant 持久化失败（非权威）: %v\n", err)
		return
	}
	if err := os.Rename(tmp, s.file); err != nil {
		fmt.Fprintf(os.Stderr, "cored: authorization_grant 持久化失败（非权威）: %v\n", err)
	}
}

// Check 同键记忆查询：命中且 ① workflowRv 一致 ② 未过期 = remembered。
// rv 漂移 / 过期 = 未命中，但回显命中行（stale 行——调用方可见「曾授权但对象已改版」或
// 「曾授权但窗口已过」，供前端展示还剩多久/已过期）。
func (s *GrantStore) Check(workflow, action string, workflowRv int64) (bool, *GrantRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.grants[grantKey{workflow, action}]
	if !ok {
		return false, nil
	}
	rc := r
	return r.WorkflowRv == workflowRv && !grantExpired(r, time.Now().UTC()), &rc
}

// FenceDomainOf workflow scope → 收敛面域（路径形）——#458 ②段③档（单 workflow 收敛）
// 的域派生单点；同词形转译（与 workflow.FenceDomain 同词汇表）。
func FenceDomainOf(scope string) string { return workflow.FenceDomain(scope) }

// Mutate 单键记忆行定点改写（#458 围栏档位补记用——Grant 主字段外零新写路径；
// 未命中=noop 返回 false）。调用方持锁语义由本面承担（短临界写穿透 save）。
func (s *GrantStore) Mutate(workflow, action string, f func(g *GrantRecord)) bool {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := grantKey{workflow, action}
	r, ok := s.grants[k]
	if !ok {
		return false
	}
	f(&r)
	s.grants[k] = r
	s.save()
	return true
}

// Grant 记一笔（upsert：同键重授=刷新 rv/by/at/ttl——rv 变更后的再授权即本通路）。
// TTL 取 store 装配缺省（NewGrantStoreWithTtl 注入）。
func (s *GrantStore) Grant(workflow, action string, workflowRv int64, by string) GrantRecord {
	return s.GrantWithTtl(workflow, action, workflowRv, s.defaultTtl, by)
}

// GrantWithTtl 显式 TTL 记账（Task/Workflow 覆写通路；秒三态见文件头）。
// ttl=0 一批一效：清除同键旧行且不落记忆行（Check 永不命中=每次都审批），回执行记录供展示。
// ttl=-1 永久：ExpiresAt 零值标记位（仅 revoke/rv 失效）。ttl>0：ExpiresAt=now+ttl。
func (s *GrantStore) GrantWithTtl(workflow, action string, workflowRv, ttl int64, by string) GrantRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := grantKey{workflow, action}
	now := time.Now().UTC()
	rec := GrantRecord{
		Workflow: workflow, Action: action, GrantedAt: now, GrantedBy: by,
		WorkflowRv: workflowRv, GrantTtl: ttl,
	}
	if ttl == GrantTtlAlways {
		// 一批一效：不落记忆行（并清除旧记忆，避免旧永久行继续免审）。
		delete(s.grants, k)
		s.save()
		return rec
	}
	if ttl > GrantTtlAlways {
		rec.ExpiresAt = now.Add(time.Duration(ttl) * time.Second) // -1=零值永久，不设
	}
	s.grants[k] = rec
	s.save()
	return rec
}

// Revoke 人工撤销（action 空=撤该 workflow 全部记忆）；返回撤销行数。
func (s *GrantStore) Revoke(workflow, action string) int {
	s.mu.Lock()
	defer s.mu.Unlock()
	n := 0
	if action == "" {
		for k := range s.grants {
			if k.Workflow == workflow {
				delete(s.grants, k)
				n++
			}
		}
	} else if _, ok := s.grants[grantKey{workflow, action}]; ok {
		delete(s.grants, grantKey{workflow, action})
		n = 1
	}
	if n > 0 {
		s.save()
	}
	return n
}

// RecordOutcome 授权记忆结局账回写（issue #293）：grant 放行的 run 落终态时回写——
// ok=true（converged/成功）清零该键连败计数（记忆延续；被人工再批即重建）；ok=false
// （failed）连败计数 +1，累计达 GrantOutcomeFailureLimit（2）→ 删除该键记忆行（自动
// 失效，重启/重批不回魂）并返回 invalidated=true（引擎侧 Escalate 回人审）。
// 幂等：同 (run,键) 重复回写只计一次（终态回写可重放）。计数失败也注记持久化（记忆行
// 删除需落盘）。三态 TTL 下同样生效（删行=Check 未命中，与 expiry/rv 正交）。
func (s *GrantStore) RecordOutcome(workflow, action string, runID int64, ok bool) (invalidated bool) {
	s.mu.Lock()
	defer s.mu.Unlock()
	k := grantKey{workflow, action}
	rk := grantOutcomeRunKey{Run: runID, Key: k}
	if s.seen[rk] {
		return false // 幂等：重复回写零计数
	}
	s.seen[rk] = true
	if ok {
		delete(s.conFails, k) // 成功=连败清零（记忆延续/重建后半途成功不误杀）
		return false
	}
	s.conFails[k]++
	if s.conFails[k] < GrantOutcomeFailureLimit {
		return false
	}
	// 连续 N 败：记忆自动失效（删行=Check 未命中=闸锚拒绝放行回人审）。
	_, had := s.grants[k]
	if had {
		delete(s.grants, k)
		s.save()
	}
	delete(s.conFails, k) // 失效即清账：人工再批后从零起算，不携带旧败
	return had
}
