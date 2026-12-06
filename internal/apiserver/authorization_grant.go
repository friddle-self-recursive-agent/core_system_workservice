// authorization_grant.go —— T-SEC-01 同 workflow 首次授权记忆存储（内存 map + 可选 JSON 文件持久）。
//
// 用户裁决：越权/危险操作授权可按 (workflow, scope/action) 键记住；记住后同一键不再重复
// 弹授权；记录存续到 ① 人工 revoke 或 ② Workflow 对象 resourceVersion 变化（rv 变了自动
// 失效——stale）。Configurable in Workflow spec（approvalPolicy / firstGrantMemory）——
// spec 字段由 workflow 域（他人所有文件）消费，本存储只服务端记账，不判 spec。
//
// 持久化：WithGrantStoreFile(path) 装配时 Load、每次变更后 Save（整表 JSON 原子写——
// 量小：键=(workflow,action) 粒度）。缺席=纯内存（进程重启记忆清零，语义仍成立）。
package apiserver

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"sort"
	"sync"
	"time"
)

// GrantRecord 一次「同 workflow 首次授权」的服务端记账行。
type GrantRecord struct {
	Workflow   string    `json:"workflow"`
	Action     string    `json:"action"` // scope/action 键的 action 半边（如 "workflow:approve"）
	GrantedAt  time.Time `json:"grantedAt"`
	GrantedBy  string    `json:"grantedBy"`
	WorkflowRv int64     `json:"workflowRv"` // 授权时点的 Workflow resourceVersion——rv 变即 stale
}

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
	mu     sync.Mutex
	grants map[grantKey]GrantRecord
	file   string // JSON 持久化路径（空=纯内存）
	// 结局账（issue #293，进程内账——记忆行失效随 grants 持久化，计数不持久：重启后
	// 记忆若仍在则从零重新计败，可丢不可错口径与 load 一致）。
	conFails map[grantKey]int
	seen     map[grantOutcomeRunKey]bool
}

// NewGrantStore 构建授权记忆存储（file 非空则装载既有记录——装载失败只注记不阻断启动）。
func NewGrantStore(file string) *GrantStore {
	s := &GrantStore{
		grants:   map[grantKey]GrantRecord{},
		conFails: map[grantKey]int{},
		seen:     map[grantOutcomeRunKey]bool{},
		file:     file,
	}
	if file != "" {
		s.load()
	}
	return s
}

// load 启动装载（损坏/缺席=空表起步——记忆账可丢不可错）。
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
	for _, r := range rows {
		s.grants[grantKey{r.Workflow, r.Action}] = r
	}
}

// save 整表原子写（tmp+rename）；失败只注记——记忆账非权威，不阻断写路径。
func (s *GrantStore) save() {
	if s.file == "" {
		return
	}
	rows := make([]GrantRecord, 0, len(s.grants))
	for _, r := range s.grants {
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

// Check 同键记忆查询：命中且 workflowRv 一致 = remembered（rv 漂移 = stale 自动失效）。
// 第二返回值回显命中行（含 stale 行——调用方可见「曾授权过但对象已改版」）。
func (s *GrantStore) Check(workflow, action string, workflowRv int64) (bool, *GrantRecord) {
	s.mu.Lock()
	defer s.mu.Unlock()
	r, ok := s.grants[grantKey{workflow, action}]
	if !ok {
		return false, nil
	}
	rc := r
	return r.WorkflowRv == workflowRv, &rc
}

// Grant 记一笔（upsert：同键重授=刷新 rv/by/at——rv 变更后的再授权即本通路）。
func (s *GrantStore) Grant(workflow, action string, workflowRv int64, by string) GrantRecord {
	s.mu.Lock()
	defer s.mu.Unlock()
	r := GrantRecord{Workflow: workflow, Action: action, GrantedAt: time.Now().UTC(), GrantedBy: by, WorkflowRv: workflowRv}
	s.grants[grantKey{workflow, action}] = r
	s.save()
	return r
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
// 删除需落盘）。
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
