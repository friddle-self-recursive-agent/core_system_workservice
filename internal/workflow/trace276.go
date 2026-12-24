// trace276.go —— #276 workflow run 全留痕数据模型与写穿透原语：
//
//	① 每个节点产出物（NodeArtifact：含 defer 决策文档、身份命名 DocumentDiff、WorkflowPlan、SessionLog）；
//	② 人工介入点一等节点（HumanIntervention：审批通过/驳回/代批/授权记忆放行/自动审批/转人工/超时/escalation 答复）；
//	③ 原始会话对话写入引用（RawSessionRef：SessionLog 原文存 docs DB，不摘要不加工）；
//	④ run 关联图（RunRelations：commits + issues，随 run upsert 持久化到 SpecJSON 侧车）。
package workflow

import (
	"fmt"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// 人工介入点类型词汇（#276——与前端 run-trace.js 共享同一词表）。
const (
	InterventionApprovalGranted   = "approval-granted"
	InterventionApprovalRejected  = "approval-rejected"
	InterventionApprovalDelegated = "approval-delegated"
	InterventionGrantRemembered   = "grant-remembered"
	InterventionApprovalSelf      = "approval-self"
	InterventionApprovalEscalated = "approval-escalated"
	InterventionApprovalTimeout   = "approval-timeout"
	InterventionEscalateAnswer    = "escalation-answer"

	// #417 auth-terminal 干预投递形态（connectops-codex Intervention/input-auth-terminal
	// 同源形态——console 收到即弹 gotty 终端 iframe 子页）。
	InterventionAuthTerminal = "auth-terminal"

	// SignalEscalateAnswered 人工回答 escalation 的事件类型名（scheme.eventTypes 注册）。
	SignalEscalateAnswered = schemelib.EventTypeEscalateAnswered
	// EdgeEscalateAnswered 人工答复在 run.history 中的边词。
	EdgeEscalateAnswered = "escalation-answer"
)

// HumanIntervention 一条一等人工介入点记录（审批/驳回/代批/授权记忆/人工答复）。
type HumanIntervention struct {
	ID          string `json:"id,omitempty"`
	Kind        string `json:"kind"`                  // Intervention* 词表
	Phase       string `json:"phase,omitempty"`       // 发生相位（如 AwaitingApproval / Verifying）
	Node        string `json:"node,omitempty"`        // 关联节点名（可选）
	Actor       string `json:"actor"`                 // 主体（谁：console-operator / grant-memory / agent:...）
	DelegatedBy string `json:"delegatedBy,omitempty"` // 代批时的委托方/被代批人
	At          string `json:"at"`                    // RFC3339Nano（何时）
	Decision    string `json:"decision,omitempty"`    // 动作/裁决词（批准/驳回/代批通过/授权记忆放行/人工答复）
	Content     string `json:"content,omitempty"`     // 批了什么/答了什么（原文保留）
	EventID     string `json:"eventId,omitempty"`     // 关联事件 ID（可深链 #/event/<id>）
	DocRef      string `json:"docRef,omitempty"`      // 关联判决/答复文档锚（如 DocumentDiff/global/...）
	// #417 auth-terminal 投递形态（仅 kind=auth-terminal 携带）：gotty URL 只走会话/页面
	// 投递——公开读面（run trace/issue/日志）必须经 SanitizeInterventions 脱敏
	// （R-PUB 运行时分离：URL 不进公开 issue/日志面，留痕只留「已投递终端」事实）。
	URL  string `json:"url,omitempty"`  // gotty 终端 URL（带凭据/token——脱敏面见 SanitizeInterventions）
	Hint string `json:"hint,omitempty"` // 引导提示（如「codex login SSO 授权——完成后自动续跑」）
}

// NodeArtifact 节点显式产出物锚（解决身份命名文档/defer 决策文档/raw session 关联盲区）。
type NodeArtifact struct {
	Attempt string `json:"attempt,omitempty"`
	Node    string `json:"node,omitempty"`
	Phase   string `json:"phase,omitempty"`
	Kind    string `json:"kind"`            // WorkflowPlan | DocumentDiff | SessionLog | AcceptanceDoc | VerifyReport | DriftReport
	Scope   string `json:"scope,omitempty"` // 缺省 global
	Name    string `json:"name"`
	Role    string `json:"role,omitempty"` // decision | defer | plan | verdict | raw-session | acceptance | summary
	Summary string `json:"summary,omitempty"`
	At      string `json:"at,omitempty"`
}

// RawSessionRef service/agent 原始会话对话写入锚（正文存 docs DB 的 SessionLog 对象）。
type RawSessionRef struct {
	Attempt    string          `json:"attempt,omitempty"`
	Resume     *AgentResumeRef `json:"resume,omitempty"`
	Node       string          `json:"node,omitempty"`
	Phase      string          `json:"phase,omitempty"`
	SessionID  string          `json:"sessionId,omitempty"`
	DocKind    string          `json:"docKind"`  // SessionLog
	DocScope   string          `json:"docScope"` // global
	DocName    string          `json:"docName"`  // session-raw-run<N>-<node>
	SourcePath string          `json:"sourcePath,omitempty"`
	Bytes      int             `json:"bytes,omitempty"`
	CapturedAt string          `json:"capturedAt,omitempty"`
}

// RunCommitRef run 关联的 git commit 节点（sha + 分支 + 改动文件 + 链接）。
type RunCommitRef struct {
	SHA     string   `json:"sha"`
	Short   string   `json:"short,omitempty"`
	Repo    string   `json:"repo,omitempty"`
	Branch  string   `json:"branch,omitempty"`
	Message string   `json:"message,omitempty"`
	URL     string   `json:"url,omitempty"`
	Files   []string `json:"files,omitempty"`
}

// RunIssueRef run 关联的 issue 节点（编号 + 仓库 + 动作 + 链接）。
type RunIssueRef struct {
	Repo   string `json:"repo,omitempty"`
	Number int64  `json:"number,omitempty"`
	Key    string `json:"key,omitempty"`
	Title  string `json:"title,omitempty"`
	Action string `json:"action,omitempty"` // fix | defer
	// #285 bind 判决可见：plan 项判断理由（含 judge: bind / needs-friddle 形态）随行，
	// 前端 runBindVerdictsHtml 据此出「bind 需人工裁决」行 + approvals 裁决入口（联动 #284）。
	Reason   string `json:"reason,omitempty"`
	Bind     bool   `json:"bind,omitempty"` // true=judge:bind→needs-friddle 人工裁决项
	Involved string `json:"involved,omitempty"`
	URL      string `json:"url,omitempty"`
}

// RunRelations run 结构化关联图（commits + issues；docs/rawSessions/subRuns 同源关联）。
type RunRelations struct {
	Commits []RunCommitRef `json:"commits,omitempty"`
	Issues  []RunIssueRef  `json:"issues,omitempty"`
}

// HumanAnswerSink 可选能力接口（TriggerHub 在收到 EscalateAnswered 时转发给 RunLog）。
type HumanAnswerSink interface {
	HumanAnswerSignal(rec TriggerRecord)
}

func isHumanAnswerSignalType(typ string) bool {
	return typ == SignalEscalateAnswered
}

// appendInterventionLocked 向 run 记入一条人工介入点（按 kind+eventId/at 去重，调用方持锁）。
func appendInterventionLocked(run *RunRecord, iv HumanIntervention) {
	if run == nil || iv.Kind == "" {
		return
	}
	if iv.At == "" {
		iv.At = stampNano(time.Now())
	}
	if iv.Actor == "" {
		iv.Actor = "human"
	}
	if iv.Phase == "" {
		iv.Phase = run.Phase
	}
	if iv.ID == "" {
		iv.ID = fmt.Sprintf("iv-%d-%d", run.Run, len(run.Interventions)+1)
	}
	if iv.EventID != "" {
		for _, old := range run.Interventions {
			if old.EventID == iv.EventID && old.Kind == iv.Kind {
				return
			}
		}
	}
	run.Interventions = append(run.Interventions, iv)
}

// RecordIntervention 记录一条人工介入点（含主体/时间/内容）并同步写穿透。
func (r *RunLog) RecordIntervention(runID int64, iv HumanIntervention) bool {
	if r == nil || runID <= 0 || iv.Kind == "" {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		return false
	}
	run := &r.ring[idx]
	appendInterventionLocked(run, iv)
	if iv.Kind == InterventionEscalateAnswer {
		note := iv.Content
		if note == "" {
			note = iv.Decision
		}
		run.History = append(run.History, HistoryRow{
			From:  run.Phase,
			To:    run.Phase,
			On:    EdgeEscalateAnswered,
			At:    iv.At,
			Actor: iv.Actor,
			Note:  truncateRunNote(note),
		})
	}
	if r.opts.Store != nil {
		persistAppend("run 人工介入留痕", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return true
}

// HumanAnswerSignal 处理 EscalateAnswered 事件（人工答复 escalation，留独立介入节点与轨迹行）。
func (r *RunLog) HumanAnswerSignal(rec TriggerRecord) {
	if !isHumanAnswerSignalType(rec.Type) {
		return
	}
	target := rec.TargetRun
	name, _ := workflowRefOf(rec.Involved)
	if target <= 0 && name == "" {
		return
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	for i := len(r.ring) - 1; i >= 0; i-- {
		run := &r.ring[i]
		if target > 0 && run.Run != target {
			continue
		}
		if name != "" && run.Workflow != name {
			continue
		}
		at := stampNano(rec.At)
		if at == "" {
			at = stampNano(time.Now())
		}
		actor := strings.TrimSpace(rec.Actor)
		if actor == "" {
			actor = strings.TrimSpace(rec.Source)
		}
		if actor == "" {
			actor = "human"
		}
		content := strings.TrimSpace(rec.Note)
		if content == "" {
			content = strings.TrimSpace(rec.Decision)
		}
		appendInterventionLocked(run, HumanIntervention{
			Kind:     InterventionEscalateAnswer,
			Phase:    run.Phase,
			Actor:    actor,
			At:       at,
			Decision: "人工答复",
			Content:  content,
			EventID:  rec.EventID,
		})
		run.History = append(run.History, HistoryRow{
			From:  run.Phase,
			To:    run.Phase,
			On:    EdgeEscalateAnswered,
			At:    at,
			Actor: actor,
			Note:  truncateRunNote(content),
		})
		if r.opts.Store != nil {
			persistAppend("run escalation 人工答复", r.opts.Store.AppendRun(runToRow(*run)))
		}
		return
	}
}

// RecordArtifact 向指定 run 登记一个节点产出物（按 kind+scope+name 幂等去重）并写穿透。
func (r *RunLog) RecordArtifact(runID int64, art NodeArtifact) bool {
	return r.RecordArtifacts(runID, []NodeArtifact{art})
}

// RecordArtifacts validates the entire output set before publishing any role.
func (r *RunLog) RecordArtifacts(runID int64, arts []NodeArtifact) bool {
	if r == nil || runID <= 0 || len(arts) == 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		return false
	}
	run := &r.ring[idx]
	for _, art := range arts {
		if strings.TrimSpace(art.Kind) == "" || strings.TrimSpace(art.Name) == "" {
			return false
		}
		if (art.Kind == schemelib.ArtifactKindAgentSessionReceipt || art.Kind == schemelib.ArtifactKindAgentReport) && art.Attempt != "" && (run.Status != RunSuspended || run.SuspendWhy != SuspendAgentCLI || run.Phase != art.Phase || AttemptID(*run) != art.Attempt) {
			return false
		}
		if art.Kind == schemelib.ArtifactKindNodeResult && art.Attempt != "" && (run.Status != RunSuspended || art.Phase != run.Phase || DispatchID(*run) != art.Attempt) {
			return false
		}
	}
	for _, art := range arts {
		recordArtifactOnRun(run, art)
	}
	if r.opts.Store != nil {
		persistAppend("run 节点产物登记", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return true
}

func recordArtifactOnRun(run *RunRecord, art NodeArtifact) {
	if strings.TrimSpace(art.Scope) == "" {
		art.Scope = "global"
	}
	if art.At == "" {
		art.At = stampNano(time.Now())
	}
	if art.Phase == "" {
		art.Phase = run.Phase
	}
	for i := range run.NodeArtifacts {
		cur := &run.NodeArtifacts[i]
		if cur.Kind == art.Kind && cur.Scope == art.Scope && cur.Name == art.Name {
			if (art.Kind == schemelib.ArtifactKindAgentSessionReceipt || art.Kind == schemelib.ArtifactKindAgentReport) && art.Attempt != cur.Attempt {
				continue
			}
			if art.Kind == schemelib.ArtifactKindNodeResult {
				// The last producer is the last successful write, even on retry.
				copy(run.NodeArtifacts[i:], run.NodeArtifacts[i+1:])
				run.NodeArtifacts[len(run.NodeArtifacts)-1] = art
				return
			}
			if art.Node != "" {
				cur.Node = art.Node
			}
			if art.Phase != "" {
				cur.Phase = art.Phase
			}
			if art.Role != "" {
				cur.Role = art.Role
			}
			if art.Summary != "" {
				cur.Summary = art.Summary
			}
			return
		}
	}
	run.NodeArtifacts = append(run.NodeArtifacts, art)
}

// RecordRawSession 向指定 run 登记一条原始会话对话写入（按 docName 幂等去重）并写穿透。
func (r *RunLog) RecordRawSession(runID int64, ref RawSessionRef) bool {
	if r == nil || runID <= 0 || strings.TrimSpace(ref.DocName) == "" {
		return false
	}
	if ref.DocKind == "" {
		ref.DocKind = schemelib.KindSessionLog
	}
	if ref.DocScope == "" {
		ref.DocScope = "global"
	}
	if ref.CapturedAt == "" {
		ref.CapturedAt = stampNano(time.Now())
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		return false
	}
	run := &r.ring[idx]
	if ref.Attempt != "" && (run.Status != RunSuspended || run.SuspendWhy != SuspendAgentCLI || ref.Phase != run.Phase || AttemptID(*run) != ref.Attempt) {
		return false
	}
	updated := false
	for i := range run.RawSessions {
		if run.RawSessions[i].DocName == ref.DocName {
			run.RawSessions[i] = ref
			updated = true
			break
		}
	}
	if !updated {
		run.RawSessions = append(run.RawSessions, ref)
	}
	// 同步挂进 NodeArtifacts，使该节点行直接可见原始对话产物 chip。
	art := NodeArtifact{
		Node: ref.Node, Phase: ref.Phase, Kind: ref.DocKind, Scope: ref.DocScope,
		Name: ref.DocName, Role: "raw-session", At: ref.CapturedAt,
	}
	foundArt := false
	for i := range run.NodeArtifacts {
		if run.NodeArtifacts[i].Kind == art.Kind && run.NodeArtifacts[i].Name == art.Name {
			run.NodeArtifacts[i] = art
			foundArt = true
			break
		}
	}
	if !foundArt {
		run.NodeArtifacts = append(run.NodeArtifacts, art)
	}
	if r.opts.Store != nil {
		persistAppend("run 原始会话写入登记", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return true
}

// HasCommits 指定 run 是否已登记关联 commit（issue #281 发版判据读面：merge-results
// 发版前验证子流程有真实 commit；run 不在册=false=证据缺席）。
func (r *RunLog) HasCommits(runID int64) bool {
	if r == nil || runID <= 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		return false
	}
	return len(r.ring[idx].Relations.Commits) > 0
}

// RecordCommits 向指定 run 登记关联 commit（按 sha 幂等去重）并写穿透。
func (r *RunLog) RecordCommits(runID int64, commits []RunCommitRef) bool {
	if r == nil || runID <= 0 || len(commits) == 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		return false
	}
	run := &r.ring[idx]
	changed := false
	for _, c := range commits {
		c.SHA = strings.TrimSpace(c.SHA)
		if c.SHA == "" {
			continue
		}
		if c.Short == "" {
			if len(c.SHA) > 7 {
				c.Short = c.SHA[:7]
			} else {
				c.Short = c.SHA
			}
		}
		dup := false
		for i := range run.Relations.Commits {
			if run.Relations.Commits[i].SHA == c.SHA {
				if c.URL != "" && run.Relations.Commits[i].URL == "" {
					run.Relations.Commits[i].URL = c.URL
					changed = true
				}
				if c.Message != "" && run.Relations.Commits[i].Message == "" {
					run.Relations.Commits[i].Message = c.Message
					changed = true
				}
				if len(c.Files) > 0 && len(run.Relations.Commits[i].Files) == 0 {
					run.Relations.Commits[i].Files = c.Files
					changed = true
				}
				dup = true
				break
			}
		}
		if !dup {
			run.Relations.Commits = append(run.Relations.Commits, c)
			changed = true
		}
	}
	if changed && r.opts.Store != nil {
		persistAppend("run commit 关联登记", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return changed
}

// RecordCommitsRollup 向指定 run 登记关联 commit 并沿子流程归属链上卷（issue #341）：
// service 桥会话完成提取的分支 commit 只落在真正执行 developer-system 的嵌套子 run
// （如 fanout 子 run 的 dev-flow 引用子 run），而发版判据/滤重判据读的链锚是 fanout
// 子 run 本身（chainsWithCommits→HasCommits、judge briefing）——commit 不上卷则链锚
// Relations.Commits 恒空，converged 链被误标 zero-commit-gap，release 词永不发出，
// repo-push 节点永不可达：本地 commit 搁浅、judge 误滤重（run 28720/28721 实际实证）。
// 上卷沿 SubRuns 归属链逐级 RecordCommits（按 sha 幂等去重，零重复登记）；无祖先=与
// RecordCommits 同形态。
func (r *RunLog) RecordCommitsRollup(runID int64, commits []RunCommitRef) bool {
	changed := r.RecordCommits(runID, commits)
	for _, anc := range r.ancestorRunIDs(runID, rollupMaxDepth) {
		if r.RecordCommits(anc, commits) {
			changed = true
		}
	}
	return changed
}

// rollupMaxDepth 上卷深度上限（batch 父→fanout 子→dev-flow 引用子——现实链深 ≤3；
// 上限防环/防异常深链放大写穿透）。
const rollupMaxDepth = 4

// ancestorRunIDs 按 SubRuns 归属链回查 runID 的祖先 run 序号（子→父逐级；缺席/自环=截断）。
// 调用方勿持 r.mu（内部自加锁，返回纯 int64 切片无指针别名）。
func (r *RunLog) ancestorRunIDs(runID int64, maxDepth int) []int64 {
	if r == nil || runID <= 0 || maxDepth <= 0 {
		return nil
	}
	r.mu.Lock()
	var out []int64
	cur := runID
	for d := 0; d < maxDepth; d++ {
		parent := int64(0)
		for i := range r.ring {
			if r.ring[i].Run == cur {
				continue // 自己的 SubRuns 不构成自环祖先
			}
			for _, sr := range r.ring[i].SubRuns {
				if sr.Run == cur {
					parent = r.ring[i].Run
					break
				}
			}
			if parent > 0 {
				break
			}
		}
		if parent <= 0 || parent == cur {
			break
		}
		out = append(out, parent)
		cur = parent
	}
	r.mu.Unlock()
	return out
}

// RecordIssues 向指定 run 登记关联 issue（按 repo+number/key 幂等去重）并写穿透。
func (r *RunLog) RecordIssues(runID int64, issues []RunIssueRef) bool {
	if r == nil || runID <= 0 || len(issues) == 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		return false
	}
	run := &r.ring[idx]
	changed := false
	for _, it := range issues {
		if it.Number <= 0 && it.Key != "" {
			if n, err := strconv.ParseInt(strings.TrimPrefix(strings.TrimSpace(it.Key), "#"), 10, 64); err == nil && n > 0 {
				it.Number = n
			}
		}
		if it.Key == "" && it.Number > 0 {
			it.Key = strconv.FormatInt(it.Number, 10)
		}
		if it.Key == "" && it.Involved == "" {
			continue
		}
		dup := false
		for i := range run.Relations.Issues {
			cur := &run.Relations.Issues[i]
			if (it.Number > 0 && cur.Number == it.Number && (it.Repo == "" || cur.Repo == "" || cur.Repo == it.Repo)) ||
				(it.Key != "" && cur.Key == it.Key && cur.Repo == it.Repo) {
				if it.Title != "" && cur.Title == "" {
					cur.Title = it.Title
					changed = true
				}
				if it.Action != "" && cur.Action == "" {
					cur.Action = it.Action
					changed = true
				}
				if it.URL != "" && cur.URL == "" {
					cur.URL = it.URL
					changed = true
				}
				dup = true
				break
			}
		}
		if !dup {
			run.Relations.Issues = append(run.Relations.Issues, it)
			changed = true
		}
	}
	if changed && r.opts.Store != nil {
		persistAppend("run issue 关联登记", r.opts.Store.AppendRun(runToRow(*run)))
	}
	return changed
}

// ParseInvolvedIssue 从 Repository/<scope>/<repo>#<n> 提取 (repo, number, ok)。
func ParseInvolvedIssue(involved string) (string, int64, bool) {
	s := strings.TrimSpace(involved)
	if !strings.HasPrefix(s, "Repository/") {
		return "", 0, false
	}
	rest := strings.TrimPrefix(s, "Repository/")
	hi := strings.IndexByte(rest, '#')
	if hi <= 0 || hi >= len(rest)-1 {
		return "", 0, false
	}
	n, err := strconv.ParseInt(strings.TrimSpace(rest[hi+1:]), 10, 64)
	if err != nil || n <= 0 {
		return "", 0, false
	}
	repoPart := rest[:hi]
	if j := strings.LastIndex(repoPart, "/"); j >= 0 {
		repoPart = repoPart[j+1:]
	}
	repoPart = strings.TrimSpace(repoPart)
	if repoPart == "" {
		return "", 0, false
	}
	return repoPart, n, true
}

// seedRunRelationsFromInvolved 从 run.Involved 自动种子化初始 issue 关联。
func seedRunRelationsFromInvolved(involved string) RunRelations {
	repo, num, ok := ParseInvolvedIssue(involved)
	if !ok {
		return RunRelations{}
	}
	return RunRelations{
		Issues: []RunIssueRef{{
			Repo:     repo,
			Number:   num,
			Key:      strconv.FormatInt(num, 10),
			Involved: strings.TrimSpace(involved),
		}},
	}
}
