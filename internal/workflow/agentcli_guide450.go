// agentcli_guide450.go —— openai CLI 登录引导态与 API-key 代录通路（#450 G1：codex OAuth
// 授权的 chat 引导与 API-key 代录）。
//
// 现象（#450 G1）：agent 节点 openai CLI（codex 类）未登录 → 宿主 loginRequired/loginUrl
// 透出，但 OAuth 需浏览器回调，chat 内无法完成；#406 的 input-secret 只覆盖 token 型凭据
// 探活（requires auth），不覆盖「登录态」型。缺两条路：①用户点 loginUrl 自行 OAuth（chat
// 轮询命中即续行）②用户在 chat 内粘贴 API key → secretstore → 服务端固定 argv 执行
// `codex login` 代录 → 自动重探 → run 续行。
//
// 本面只做三件事（其余全部复用既有机制，零新概念）：
//  1. EnterAgentCLILoginGuide：宿主 loginRequired 回执后把 run 挂引导态（GuidedState
//     复用——#417 词域，kind=agentcli-login；gap 带 secretRef 探活锚）+ auth-terminal
//     干预投递（loginUrl 只走会话/页面投递，公开读面 SanitizeInterventions 脱敏——
//     #417 安全口径不变）。
//  2. AgentCLIKeyRecord：API-key 代录——key 先落 secretstore（受理即吞值，回执零值，
//     POST /v1/secrets 同红线），再固定 argv 执行 `codex login --api-key <key>`（stdin
//     传递不进 argv 进程表，零 shell 拼接——nodeexecute runCommand 同红线）；成功=清
//     引导态（run 复位 running，下拍 advance 自动重新拉起同一节点）+ guided-resumed
//     留痕；失败=引导态保持、因由显式（#299 不空等口径——不静默冒充已登录）。
//  3. AgentCLIResumeIfLoggedIn：重探面——探活锚（secret:<name>）解析转绿即解除（#417
//     GuidedResumeTick 同构的定向版：只作用 agentcli-login 引导态，不扫全环）。
//
// 登录超时词形不变（#324）：loginWaits 簿记与 LoginWaitOverdue 照常作用——代录/重探只是
// 在超时窗内给用户两条完成路径，不是宽限或旁路。
//
// 探活判据（转绿=已登录）：探针由装配层注入（宿主侧 auth.json 检测同源——引擎不猜路径；
// 缺席=探活恒失败，只走显式代录通路，不冒充可重探）。
package workflow

import (
	"fmt"
	"strings"
	"time"
)

// AgentCLILoginGuideKind 引导态 kind 词形（GuidedState.Kind 值域扩展——#417 词域
// input-secret|install-cli|bind-connectOps|auth-terminal 之后的登录态族）。
const AgentCLILoginGuideKind = "agentcli-login"

// AgentCLIKeySecretName 代录 key 的 secretstore 固定落值名（部署侧秘密存储——引用式词形
// secret:<name> 随 gap.SecretRef 在案；值本身永不出本包）。引导态/端点/代录/探活四面共用
// 本名，避免动态名与探活锚错配（首版动态名 bug 的收敛点）。
const AgentCLIKeySecretName = "cored-openai-apikey"

// SuspendForAgentCLI 挂 agent-cli 挂起态（测试与投影面白盒辅助——真实落点走 Advance
// 挂起-派发路径；非进行中 run=零作用）。
func (r *RunLog) SuspendForAgentCLI(runID int64) bool {
	if r == nil || runID <= 0 {
		return false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		return false
	}
	run := &r.ring[idx]
	run.Status = RunSuspended
	run.SuspendWhy = SuspendAgentCLI
	return true
}

// EnterAgentCLILoginGuide 把 run 挂登录引导态（宿主 loginRequired 回执后调用——桥侧
// noteLoginWait 同刻）：GuidedState 复用（kind=agentcli-login；Gap.SecretRef=探活锚）+
// auth-terminal 干预投递（loginUrl 只走投递面）。已挂=覆写最新词形（EnterGuidedState
// 同口径——最新快照是权威）。run 非 agent-cli 挂起态=零作用（false）。
func (r *RunLog) EnterAgentCLILoginGuide(runID int64, loginURL, secretRef, hint string) bool {
	if r == nil || runID <= 0 {
		return false
	}
	r.mu.Lock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		r.mu.Unlock()
		return false
	}
	run := &r.ring[idx]
	if run.Status != RunSuspended || run.SuspendWhy != SuspendAgentCLI {
		r.mu.Unlock()
		return false // 非 agent-cli 挂起（审批/其余挂起）不作用——诚实口径
	}
	g := GuidedState{
		Kind: AgentCLILoginGuideKind,
		Hint: strings.TrimSpace(hint),
		Gaps: []GuidedGap{{Type: "auth", Name: "openai-cli-login", SecretRef: strings.TrimSpace(secretRef), Action: "input-secret"}},
	}
	g.Since = stampNano(time.Now())
	u := strings.TrimSpace(loginURL)
	if u != "" {
		g.AuthTerminal = &AuthTerminalPayload{URL: u, Hint: hint}
	}
	run.Guided = &g
	note := "登录引导态挂起（" + AgentCLILoginGuideKind + "）：OAuth 需浏览器回调——点登录 URL 自行完成，或在 chat 内粘贴 API key 代录；完成后自动续行"
	appendInterventionLocked(run, HumanIntervention{
		Kind: InterventionAuthTerminal, Phase: run.Phase, Actor: "agent:auth-orchestrator",
		At: g.Since, Decision: "等待 openai CLI 登录（auth-terminal）", URL: u,
		Hint: hint, Content: note,
	})
	if r.opts.Store != nil {
		persistAppend("run agent-cli 登录引导态", r.opts.Store.AppendRun(runToRow(*run)))
	}
	r.mu.Unlock()
	return true
}

// AgentCLIKeyRecord API-key 代录（#450 G1 路径②）：key 落 secretstore（受理即吞值）→
// 固定 argv 执行 `codex login --api-key <key>`（loginFunc 注入面——引擎零命令零 shell；
// 装配层实现见 cmd/cored main 装配）→ 成功清引导态 + run 复位 running（下拍 advance
// 重新拉起同节点）。步骤失败显式返回（false, err）——引导态保持，不静默冒充已登录。
//
// 参数：runID 定位引导态；secretRef=已落值的 secret:<name> 锚（调用方先落 secretstore，
// 本方法不接明文——值只经探活/代录两个消费面，任何投影面不携带）；probe=探针（nil=跳过
// 探活直接代录）；loginFunc=代录执行面（接 secretRef，装配层引用式取值——引擎不见明文）。
func (r *RunLog) AgentCLIKeyRecord(runID int64, secretRef string, probe func(string) error, loginFunc func(string) error) (bool, error) {
	secretRef = strings.TrimSpace(secretRef)
	if r == nil || runID <= 0 || secretRef == "" {
		return false, fmt.Errorf("agentcli: 参数缺席（run/secretRef）")
	}
	if loginFunc == nil {
		return false, fmt.Errorf("agentcli: 代录执行面未装配（loginFunc 缺席——缺口显式不静默）")
	}
	// 先探活：已登录=无需代录（幂等——用户在另一终端已完成 OAuth 的窗口）。
	if probe != nil {
		if err := probe(secretRef); err == nil {
			return r.clearAgentCLILoginGuide(runID, "探活转绿（已登录——OAuth 已在别处完成）"), nil
		}
	}
	// 代录：值经 secretRef 引用式取值在装配层 loginFunc 内解析（本方法不见明文）。
	if err := loginFunc(secretRef); err != nil {
		return false, fmt.Errorf("agentcli: codex login 代录失败（引导态保持）: %w", err)
	}
	// 落值复核探活：代录成功但探针仍红=显式失败（不冒充续行）。
	if probe != nil {
		if err := probe(secretRef); err != nil {
			return false, fmt.Errorf("agentcli: 代录后探活仍未转绿（%v）——引导态保持，因由显式", err)
		}
	}
	return r.clearAgentCLILoginGuide(runID, "API-key 代录完成（探活转绿）——run 复位，重新拉起同节点续行"), nil
}

// AgentCLIResumeIfLoggedIn 重探面（路径①轮询消费——chat 屏定时调；定向版 GuidedResumeTick）：
// 定位 run 的 agentcli-login 引导态，全部 gap 探活转绿=解除（guided-resumed 留痕+复位
// running）。探针 nil=零作用（诚实缺席——不冒充可重探）。返回是否解除。
func (r *RunLog) AgentCLIResumeIfLoggedIn(runID int64, probe func(string) error) bool {
	if r == nil || probe == nil || runID <= 0 {
		return false
	}
	r.mu.Lock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		r.mu.Unlock()
		return false
	}
	run := &r.ring[idx]
	if run.Guided == nil || run.Guided.Kind != AgentCLILoginGuideKind || len(run.Guided.Gaps) == 0 {
		r.mu.Unlock()
		return false
	}
	if !guidedResolved(run.Guided.Gaps, probe) {
		r.mu.Unlock()
		return false
	}
	r.mu.Unlock()
	return r.clearAgentCLILoginGuide(runID, "探活转绿（登录态命中——auth.json 就绪）——run 复位，重新拉起同节点续行")
}

// AgentCLILoginGuideFace 登录引导态读面（chat 屏轮询消费——GET /v1/workflows/runs/{run}/
// agent-cli-login；RunLog 满足）。
type AgentCLILoginGuideFace interface {
	AgentCLILoginGuide(runID int64) (GuidedState, bool)
}

// AgentCLIKeyRecorder API-key 代录写面（RunLog 满足；装配层探针/代录执行面经
// AgentCLILoginRecorder 注入——引擎零命令零 shell，命令由装配层配置）。
type AgentCLIKeyRecorder interface {
	AgentCLIKeyRecord(runID int64, secretRef string, probe func(string) error, loginFunc func(secretRef string) error) (bool, error)
}

// AgentCLILoginRecorder 装配层代录执行面（cmd/cored 装配注入 apiserver）：SetSecret=key
// 落部署侧秘密存储（受理即吞值）；Probe=探活（secretRef 解析→登录态判据）；Login=固定
// argv 执行 `codex login`（stdin 传递——零 shell 拼接）。nil 面装配=代录面缺席（路径①
// 点登录 URL 仍可用——诚实词形不冒充）。
type AgentCLILoginRecorder struct {
	SetSecret func(name, value string) error
	Probe     func(secretRef string) error
	Login     func(key string) error
}

// AgentCLILoginGuide 引导态读面（AgentCLILoginGuideFace 实现——只读投影副本）。
func (r *RunLog) AgentCLILoginGuide(runID int64) (GuidedState, bool) {
	if r == nil || runID <= 0 {
		return GuidedState{}, false
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		return GuidedState{}, false
	}
	run := &r.ring[idx]
	if run.Guided == nil || run.Guided.Kind != AgentCLILoginGuideKind {
		return GuidedState{}, false
	}
	return *run.Guided, true
}

// clearAgentCLILoginGuide 清登录引导态（guided-resumed 留痕 + run 复位 running——下拍
// advance 自动重新拉起同节点；#417 GuidedResumeTick 同落面）。返回是否清成功。
func (r *RunLog) clearAgentCLILoginGuide(runID int64, note string) bool {
	r.mu.Lock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		r.mu.Unlock()
		return false
	}
	run := &r.ring[idx]
	if run.Guided == nil || run.Guided.Kind != AgentCLILoginGuideKind {
		r.mu.Unlock()
		return false
	}
	run.Guided = nil
	histAppend(run, run.Phase, run.Phase, EdgeAdvance)
	if last := len(run.History) - 1; last >= 0 {
		run.History[last].Note = truncateRunNote(note)
	}
	appendInterventionLocked(run, HumanIntervention{
		Kind: InterventionGuidedCleared, Phase: run.Phase, Actor: "agent:guided-resume",
		Decision: "登录引导态解除——自动续跑", Content: note,
	})
	if run.Status == RunSuspended {
		run.Status = RunRunning
		run.SuspendWhy = ""
	}
	if r.opts.Store != nil {
		persistAppend("run agent-cli 登录引导态解除", r.opts.Store.AppendRun(runToRow(*run)))
	}
	r.mu.Unlock()
	return true
}
