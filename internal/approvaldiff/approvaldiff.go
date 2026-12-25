// approvaldiff.go —— 审批判决文档生成器（ops_core_inner_agent——2026-11-28 用户裁定：
// 「审批裁定的时候走一个小内置 agent[调用 llm 即可]整理下 DocumentDiff。生成 Diff 文档。
// 告诉我改了什么」+「继续内置 ops_core_inner_agent 继续 scheme 配置。继续用这个来生成
// DocumentDiff」）。
//
// 职责：run 落人审闸锚（AwaitingApproval 挂起）时——读审批对象现值（基线）与待批稿
// （工作值）→ 调 openai 兼容小模型（Provider low 档）整理人话判决（改了什么/为什么/影响面/
// 风险）→ DocumentDiff 文档入库（workflow-engine writer；同名幂等防重复）。
//
// 声明面：scheme docTypes DocumentDiff + Workflow.spec.approval.diffSummary（core_design）；
// 本包=ops_core_inner_agent 的 builtin 实现（装配层挂接 RunOptions.DiffSummarizer）。
package approvaldiff

import (
	"bytes"
	"context"
	"crypto/sha256"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"os"
	"strconv"
	"strings"
	"sync"
	"time"
	"unicode/utf8"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/brand"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/ghcred"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// Generator ops_core_inner_agent 实现（workflow.DiffSummarizer 契约）。
type Generator struct {
	Repo        repository.Repository
	Drafts      *draft.Store
	Secrets     connectors.SecretStore // nil=secret: 引用解析缺口可见（判决降级为缺席注记）
	GhSecretRef string                 // #329 GH 凭据声明引用（secretRef → secrets-db；空=env 降级兼容期）
	Provider    string                 // 缺省 openai-default（openai 兼容账号包：baseUrl+secret+low 档模型）
	Timeout     time.Duration          // 单次 LLM 调用超时（缺省 30s）
	Logf        func(format string, args ...any)
	// Runs runs 投影读面（装配层注入——#111 波次合并判据：短窗内旧波在审批闸驳回）。
	// nil=不做波次合并（零翻转，纯判决面）；typed-nil 由 runsReadable 兜底。
	Runs ChildRunReader
	// WaveMergeWindow 波次合并短窗（<=0=DefaultWaveMergeWindow 15m——单测可注小窗）。
	WaveMergeWindow time.Duration
	// Sleep 退避注入口（测试可注零延时；缺省 time.Sleep）——瞬态 502 指数退避同一口径。
	Sleep func(time.Duration)
	// Events 事件发布面（issue #231：inner judge 超时 Escalate level=error 可见不静默；
	// eventbus.Bus 同形——nil=只落 trace 不发布）。装配层注入。
	Events EventPublisher
	// InnerJudgeTimeout inner judge 单次调用独立超时（issue #231 防御面；<=0=缺省 60s；
	// scheme runtime.innerJudge.timeout 声明最优先——env 形态 2026-12-17 起作废）。
	InnerJudgeTimeout time.Duration
}

// EventPublisher 事件发布最小面（eventbus.Bus 同形；nil=只落 trace 不发布）。
type EventPublisher interface {
	Publish(e *eventbus.Event) error
}

// ghToken #329 GH 凭据统一解析（secretRef → secrets-db；env 降级兼容期）。返回 token
// 为空=未认证降级（公开仓/httptest 可跑，note 显式可见）；err 非空=声明 ref 解析失败须显式上报。
func (g *Generator) ghToken() (string, string, error) {
	return (ghcred.Resolver{SecretRef: g.GhSecretRef, Secrets: g.Secrets}).Token()
}

// innerJudgeTimeoutDefault #231 独立 per-call 超时缺省（provider/http client 挂死时
// 判决链路仍可收敛——重启后首调用挂死的防御面）。
const innerJudgeTimeoutDefault = 60 * time.Second

// innerJudgeTimeout 解析生效超时：runtime.innerJudge.timeout 声明 > 显式注入 > 缺省 60s
// （2026-12-17 用户令「没有 env 不读 env」：env 形态作废；测试收紧走 SetScheme 声明）。
func (g *Generator) innerJudgeTimeout() time.Duration {
	if d, ok := innerJudgeTimeoutDeclared(); ok && d > 0 {
		return d
	}
	if g.InnerJudgeTimeout > 0 {
		return g.InnerJudgeTimeout
	}
	return innerJudgeTimeoutDefault
}

// providerCfg Provider 对象解析投影（config.baseUrl/auth.secret.source/config.models.low）。
type providerCfg struct {
	BaseURL   string
	SecretSrc string
	Model     string
	Mapping   map[string]string
	Tiers     map[string]string
	// Headers 自定义请求头（issue #251：opencode Go 端点要求 x-opencode-session 之类；
	// 值支持与 secret 相同的 env:/secret: 引用口径——不含 Authorization，后者仍走 SecretSrc）。
	Headers map[string]string
	// ReasoningEffort provider 级 reasoning_effort 声明（#421：Provider config.reasoningEffort；
	// 缺省思考档在 magpie group/core-agent 实证 258s，"low" 76s——batch-judge 恒超时根因）。
	ReasoningEffort string
	// EffortByModel model 级覆盖（Provider config.reasoningEfforts：<model>: <effort>），
	// 优先于 provider 级字段与 env 兜底。
	EffortByModel map[string]string
}

// OnApprovalSuspended 契约入口（引擎 goroutine 调用——本方法阻塞自有协程不阻塞引擎）。
// objKey=kind/scope/name（run.Involved 投影）。全程失败只记 stderr 不回灌引擎。
func (g *Generator) OnApprovalSuspended(run workflow.RunRecord, objKey string) {
	g.trace("enter objKey=" + objKey + " run=" + fmt.Sprint(run.Run))
	defer func() {
		if rec := recover(); rec != nil {
			g.trace("panic obj=" + objKey + ": " + fmt.Sprint(rec))
		}
	}()
	if g.Repo == nil || g.Logf == nil || objKey == "" {
		return
	}
	kind, scope, name, ok := splitObjKey(objKey)
	if !ok {
		g.trace("bad-objKey " + objKey)
		return
	}
	ctx := context.Background()
	docName := diffDocNameForRun(kind, name, run.Run)
	// 幂等：同 run 同对象判决已在册=跳过（防重复——引擎不重试但部署重启可能重挂；幂等域=
	// run——2026-11-28 用户裁定「还是审批为空」纠偏：旧的不带 run 后缀一对象一名让后续
	// 全部 idempotent-skip，新挂起的待批稿永远读到首份陈旧判决——per-run 各自一份）。
	if _, err := g.Repo.Get(ctx, schemelib.KindDocumentDiff, "global", docName); err == nil {
		g.trace("idempotent-skip " + docName)
		return
	}
	base, working, verdict := g.summarize(ctx, kind, scope, name)
	content := buildDoc(run, objKey, docName, verdict, base, working)
	if _, _, err := g.Repo.Write(ctx, &repository.Object{
		Kind: schemelib.KindDocumentDiff, Scope: "global", Name: docName, Content: []byte(content),
	}, "workflow-engine", "approval-diff:"+objKey); err != nil {
		g.trace("write-fail obj=" + objKey + " err=" + err.Error())
		return
	}
	g.Logf("approvaldiff: 判决文档已入库 %s（obj=%s）", docName, objKey)
}

// trace 部署探针：stderr=socketpair 黑洞（authority cored）——判决链路取证走文件尾随。
func (g *Generator) trace(msg string) {
	if f, err := osOpenAppend("/tmp/approvaldiff.log"); err == nil {
		fmt.Fprintf(f, "%s %s\n", time.Now().Format("15:04:05"), msg)
		f.Close()
	}
	if g.Logf != nil {
		g.Logf("approvaldiff: %s", msg)
	}
}

func osOpenAppend(path string) (*os.File, error) {
	return os.OpenFile(path, os.O_CREATE|os.O_WRONLY|os.O_APPEND, 0644)
}

// summarize 读双值+调 LLM（任一步失败=诚实缺席形态，不编造）。
func (g *Generator) summarize(ctx context.Context, kind, scope, name string) (base, working, verdict string) {
	base = readBase(g.Repo, ctx, kind, scope, name)
	g.trace("base-read len=" + fmt.Sprint(len(base)))
	working = readWorking(g.Drafts, kind, scope, name)
	g.trace("draft-read len=" + fmt.Sprint(len(working)))
	if working == "" {
		g.trace("no-draft obj=" + kind + "/" + scope + "/" + name)
		return base, working, "（待批稿缺席——本对象可能走对象直写面，判决文档仅留锚）"
	}
	g.trace("llm-call start model-path")
	verdict = g.callLLM(ctx, base, working, kind, name)
	g.trace("llm-call done len=" + fmt.Sprint(len(verdict)))
	return base, working, verdict
}

// complete 通用 LLM 调用（model 已解析真名）——Runner/判决共用内核。
func (g *Generator) complete(ctx context.Context, cfg providerCfg, model, sys, user string) string {
	return g.chat(ctx, cfg, model, sys, user)
}

// completeDefault complete 的 reasoning_effort 缺省声明形态（#421）：judge chat、
// merge-results 等结构化输出段以 effortDefault（"low"）为兜底档——scheme（provider/
// model 级字段）与 env 仍可覆盖；写码/inneragent 执行段不经过本入口（保持缺省不注入）。
func (g *Generator) completeDefault(ctx context.Context, cfg providerCfg, model, sys, user, effortDefault string) string {
	out, err := g.chatErrEffort(ctx, cfg, model, sys, user, effortDefault)
	if err != nil {
		g.trace("escalate 网关瞬态上限（attempts=" + fmt.Sprint(chatAttempts) + "）：返回失败形态不编造")
		return "（LLM 调用失败——" + err.Error() + "；网关瞬态 502/code=0 空 reply 重试 " +
			fmt.Sprint(chatAttempts) + " 次仍不可用，已升级 Escalate；判决不编造）"
	}
	return out
}

// reasoningEffortEnv reasoning_effort 的 env 兜底形态（scheme 缺席时生效；置 off/none/default=显式关断注入）。
const reasoningEffortEnv = "CORE_SYSTEM_LLM_REASONING_EFFORT"

// reasoningEffortFor #421 优先级解析：Provider config.reasoningEfforts[<model>]（model 级）>
// config.reasoningEffort（provider 级）> env CORE_SYSTEM_LLM_REASONING_EFFORT > 调用面缺省
// （effortDefault——judge/merge 段传 "low"，写码段传 ""）。空词/off/none/default=不注入。
func reasoningEffortFor(cfg providerCfg, model, effortDefault string) string {
	eff := ""
	if v, ok := cfg.EffortByModel[model]; ok && strings.TrimSpace(v) != "" {
		eff = v
	}
	if eff == "" {
		eff = strings.TrimSpace(cfg.ReasoningEffort)
	}
	if eff == "" {
		eff = strings.TrimSpace(os.Getenv(reasoningEffortEnv))
	}
	if eff == "" {
		eff = effortDefault
	}
	switch strings.ToLower(strings.TrimSpace(eff)) {
	case "", "off", "none", "default":
		return ""
	}
	return strings.ToLower(strings.TrimSpace(eff))
}

// ModelOverride taskModelMapping[op] 真网关模型名（tier 形态网关不认——ops_core_inner_agent
// 形态映射在 Provider 对象 taskModelMapping，部署侧 apply 配置）。
func (g *Generator) ModelOverride(op string) (string, bool) {
	if op == "" || g.Repo == nil {
		return "", false
	}
	cfg, err := g.provider()
	if err != nil {
		return "", false
	}
	return cfg.Mapping[op], cfg.Mapping[op] != ""
}

// callLLM 小内置 agent：Provider low 档模型，输入双文档，输出人话判决。
func (g *Generator) callLLM(ctx context.Context, base, working, kind, name string) string {
	cfg, err := g.provider()
	if err != nil {
		return "（Provider 解析失败——" + err.Error() + "）"
	}
	sys := brand.WithSelf("你是审批辅助小 agent（ops_core_inner_agent）。对比文档基线与待批稿，用中文人话总结：1) 改了什么（逐条、具体）；2) 为什么要改（若可判断）；3) 影响面与风险（有无删改关键约束/权限/验收判据）。" +
		criteriaPrompt() +
		"正文末尾另起一段，每行按「判据 | 判定」给出六判据逐项形态（只给形态，不复制判据释义）。不超过 300 字，只依据给出的两份文本，不编造。")
	user := fmt.Sprintf("对象：%s/%s\n\n【基线（现值）】\n%s\n\n【待批稿】\n%s", kind, name, clip(base, 6000), clip(working, 6000))
	return g.chat(ctx, cfg, cfg.Model, sys, user)
}

// chat HTTP 交互内核（code=0 空 reply 的 502=可重试瞬态；指数退避 3s→6s→上限
// Escalate——BugDoc bug-workflow-agent-502-20261127 / bug-gh-issue-3-502-retry-20261127
// 同源瞬态病，绝不静默退进程/编造判决）。
const (
	chatAttempts = 3
	chatBackoff  = 3 * time.Second
)

// transientReply 网关瞬态判据：HTTP 502/503 或 body 明示 code=0 + 空 reply/stream。
func transientReply(status int, body []byte) bool {
	if status == http.StatusBadGateway || status == http.StatusServiceUnavailable {
		return true
	}
	text := string(body)
	return (strings.Contains(text, `"code"`) && strings.Contains(text, `0`) &&
		(strings.Contains(text, `"reply"`) || strings.Contains(text, "empty") || strings.Contains(text, "did not stream"))) ||
		(strings.Contains(text, `code=0`) && (strings.Contains(text, "empty") || strings.Contains(text, "did not stream")))
}

func (g *Generator) chat(ctx context.Context, cfg providerCfg, model, sys, user string) string {
	out, err := g.chatErr(ctx, cfg, model, sys, user)
	if err != nil {
		g.trace("escalate 网关瞬态上限（attempts=" + fmt.Sprint(chatAttempts) + "）：返回失败形态不编造")
		return "（LLM 调用失败——" + err.Error() + "；网关瞬态 502/code=0 空 reply 重试 " +
			fmt.Sprint(chatAttempts) + " 次仍不可用，已升级 Escalate；判决不编造）"
	}
	return out
}

// chatErr chat 的显式错误形态（issue #231：调用方——inner judge 守卫——需要区分
// 「调用失败」与「拿到失败形态正文」，才能识别超时并重试）。
func (g *Generator) chatErr(ctx context.Context, cfg providerCfg, model, sys, user string) (string, error) {
	return g.chatErrEffort(ctx, cfg, model, sys, user, "")
}

// chatErrEffort chatErr 的 reasoning_effort 声明形态（#421）：effort 走
// reasoningEffortFor 解析（scheme > env > 调用面缺省），解析为空词=不注入（吃模型缺省档）。
// 「off/none/default」形态=显式关断，同样不注入。
func (g *Generator) chatErrEffort(ctx context.Context, cfg providerCfg, model, sys, user, effort string) (string, error) {
	payload := map[string]any{
		"model": model, // taskModelMapping[op] 真名优先（cfg.Model=low 档兜底；旧形态忽略 model 参数已修）
		"messages": []map[string]string{
			{"role": "system", "content": sys},
			{"role": "user", "content": user},
		},
		"temperature": 0.2,
	}
	if e := reasoningEffortFor(cfg, model, effort); e != "" {
		payload["reasoning_effort"] = e
	}
	body, status, err := g.chatHTTP(ctx, cfg, payload)
	if err != nil {
		emitLLMFailure(ctx, err.Error()+"（status=0 传输/重试尽）") // #353：失败原因入快照，不留哑面
		return "", err
	}
	emitLLMUsage(ctx, body) // #353：成功回执=响应正文/结束原因/usage 三面同点现采（usage 缺席不阻断）
	reply, perr := parseChatReply(body)
	if perr != nil {
		emitLLMFailure(ctx, fmt.Sprintf("LLM 响应%s（status=%d）", perr.Error(), status))
		return "", fmt.Errorf("LLM 响应%s（status=%d）", perr.Error(), status)
	}
	return reply, nil
}

// judgeChatGuarded issue #231 inner judge 守卫调用：独立 per-call 超时（env
// CORE_SYSTEM_INNER_JUDGE_TIMEOUT / 缺省 60s——与 http client Timeout 互相独立，provider
// 挂死/上下文装配卡死也按时收敛）+ 超时 Escalate error 事件（dedupKey=
// inner-judge-timeout:<run>:<attempt>，可见不静默）+ 新 client/新 context 重试一次。
// chatHTTP 每次调用本就新建 http.Client——「fresh client」由既有形态天然满足，
// fresh context=每 attempt 独立 WithTimeout 派生。
func (g *Generator) judgeChatGuarded(ctx context.Context, run int64, cfg providerCfg, model, sys, user string) string {
	timeout := g.innerJudgeTimeout()
	for attempt := 1; attempt <= 2; attempt++ {
		cctx, cancel := context.WithTimeout(ctx, timeout)
		// chatErr 内部还有瞬态重试+指数退避（各自语义不动）——独立超时必须罩住整段调用：
		// goroutine + select，到点即判超时返回（请求绑 cctx，底层 Do 随取消中止；残余
		// 退避在后台烧完即收口，不阻塞判决链）。
		type chatResult struct {
			out string
			err error
		}
		ch := make(chan chatResult, 1)
		go func() {
			out, err := g.chatErr(cctx, cfg, model, sys, user)
			ch <- chatResult{out, err}
		}()
		var out string
		var err error
		timedOut := false
		select {
		case r := <-ch:
			out, err = r.out, r.err
		case <-cctx.Done():
			timedOut = true
		}
		if !timedOut {
			timedOut = err != nil && (errors.Is(err, context.DeadlineExceeded) || errors.Is(cctx.Err(), context.DeadlineExceeded))
		}
		cancel()
		if !timedOut && err == nil {
			return out
		}
		if !timedOut {
			g.trace("chat-fail run=" + fmt.Sprint(run) + " attempt=" + fmt.Sprint(attempt) + " err=" + err.Error() + "（非超时——失败形态交调用方收敛）")
			return "（LLM 调用失败——" + err.Error() + "；网关瞬态 502/code=0 空 reply 重试 " +
				fmt.Sprint(chatAttempts) + " 次仍不可用，已升级 Escalate；判决不编造）"
		}
		g.escalateInnerJudgeTimeout(run, attempt, timeout)
	}
	return "（inner judge 两次尝试均在独立超时 " + g.innerJudgeTimeout().String() + " 内无回执——Escalate 已发布，判决不编造；#231）"
}

// escalateInnerJudgeTimeout 超时留痕：trace + Escalate error 事件（dedupKey 含 run 与
// attempt——同 run 同 attempt 只炸一次，重试与终炸各自可账）。Events 缺席=只落 trace。
func (g *Generator) escalateInnerJudgeTimeout(run int64, attempt int, timeout time.Duration) {
	dedup := fmt.Sprintf("inner-judge-timeout:%d:%d", run, attempt)
	g.trace("inner-judge-timeout run=" + fmt.Sprint(run) + " attempt=" + fmt.Sprint(attempt) +
		" timeout=" + timeout.String() + " dedup=" + dedup + (map[bool]string{true: "（attempt=1——换新 context 重试一次）", false: "（终炸——失败形态返回）"})[attempt == 1])
	if g.Events == nil {
		return
	}
	ev := &eventbus.Event{
		Type: schemelib.EventTypeEscalate, Source: "approvaldiff",
		Involved: "Run/" + strconv.FormatInt(run, 10),
		At:       time.Now(), DedupKey: dedup, Level: "error",
	}
	if err := g.Events.Publish(ev); err != nil {
		g.trace("inner-judge-timeout 事件发布失败 dedup=" + dedup + " err=" + err.Error())
	}
}

// ChatVision 多模态 chat（imagesB64=PNG base64 列表，按 OpenAI image_url 分片拼 user content）。
// page-audit 的 VLM 判定面：op 走 taskModelMapping（如 page-audit），缺映射=退回 low 档模型。
// 与 chat 的区别=错误显式返回（判定面需要区分「模型不可用」与「判定 ok」，绝不把失败写成 ok）。
func (g *Generator) ChatVision(ctx context.Context, op, sys, user string, imagesB64 []string) (string, error) {
	cfg, err := g.provider()
	if err != nil {
		return "", err
	}
	model := cfg.Model
	if m, ok := cfg.Mapping[op]; ok && strings.TrimSpace(m) != "" {
		model = m
	}
	parts := make([]map[string]any, 0, len(imagesB64)+1)
	parts = append(parts, map[string]any{"type": "text", "text": user})
	for _, b := range imagesB64 {
		parts = append(parts, map[string]any{
			"type":      "image_url",
			"image_url": map[string]string{"url": "data:image/png;base64," + b},
		})
	}
	payload := map[string]any{
		"model": model,
		"messages": []map[string]any{
			{"role": "system", "content": sys},
			{"role": "user", "content": parts},
		},
		"temperature": 0.1,
	}
	body, status, err := g.chatHTTP(ctx, cfg, payload)
	if err != nil {
		emitLLMFailure(ctx, err.Error()+"（status=0 传输/重试尽）") // #353：VLM 失败原因入快照
		return "", err
	}
	emitLLMUsage(ctx, body) // #353：VLM 成功回执同点现采（正文/结束原因/usage）
	reply, perr := parseChatReply(body)
	if perr != nil {
		emitLLMFailure(ctx, fmt.Sprintf("VLM 回执%s（status=%d，model=%s）", perr.Error(), status, model))
		return "", fmt.Errorf("VLM 回执%s（status=%d，model=%s）", perr.Error(), status, model)
	}
	return reply, nil
}

// parseChatReply 从 chat 响应体取正文（content 空时兜底 reasoning_content——reasoning 模型
// 把结论写在 reasoning_content，magpie group/* 实际验证；不兜底=空回复死循环 inner-retry）。
func parseChatReply(body []byte) (string, error) {
	var out struct {
		Code    int `json:"code"`
		Choices []struct {
			Message struct {
				Content          string `json:"content"`
				ReasoningContent string `json:"reasoning_content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if jerr := json.Unmarshal(body, &out); jerr != nil || len(out.Choices) == 0 {
		return "", fmt.Errorf("不可解析/空 reply")
	}
	reply := strings.TrimSpace(out.Choices[0].Message.Content)
	if reply == "" {
		reply = strings.TrimSpace(out.Choices[0].Message.ReasoningContent)
	}
	if reply == "" {
		return "", fmt.Errorf("空 reply（content 与 reasoning_content 皆空）")
	}
	return reply, nil
}

// chatHTTP 传输内核（chat/ChatVision 共用）：建请求（Headers/Authorization）+ 瞬态重试，
// 返回原始 body 与终态码。瞬态=502/503/code=0 空 reply，指数退避 chatAttempts 次。
func (g *Generator) chatHTTP(ctx context.Context, cfg providerCfg, payload map[string]any) ([]byte, int, error) {
	buf, _ := json.Marshal(payload)
	url := strings.TrimRight(cfg.BaseURL, "/") + "/chat/completions"
	newReq := func() (*http.Request, error) {
		req, err := http.NewRequestWithContext(ctx, http.MethodPost, url, bytes.NewReader(buf))
		if err != nil {
			return nil, err
		}
		req.Header.Set("Content-Type", "application/json")
		for k, v := range cfg.Headers {
			if strings.EqualFold(k, "Authorization") {
				continue // 鉴权头只走 SecretSrc，声明面不允许覆盖
			}
			val := v
			if strings.Contains(val, ":") && (strings.HasPrefix(val, "env:") || strings.HasPrefix(val, "secret:")) {
				if resolved, rerr := connectors.ResolveSecret(val, g.Secrets, nil); rerr == nil {
					val = resolved
				}
			}
			req.Header.Set(k, val)
		}
		if cfg.SecretSrc != "" {
			key, kerr := connectors.ResolveSecret(cfg.SecretSrc, g.Secrets, nil)
			if kerr != nil {
				return nil, fmt.Errorf("密钥解析失败——%w（引用=%s）", kerr, cfg.SecretSrc)
			}
			req.Header.Set("Authorization", "Bearer "+key)
		}
		return req, nil
	}
	timeout := g.Timeout
	if timeout <= 0 {
		timeout = 30 * time.Second
	}
	cli := &http.Client{Timeout: timeout}
	sleep := g.Sleep
	if sleep == nil {
		sleep = time.Sleep
	}
	g.trace("http-do url=" + url + " model=" + fmt.Sprint(payload["model"]))
	var resp *http.Response
	var body []byte
	for attempt := 1; attempt <= chatAttempts; attempt++ {
		req, err := newReq()
		if err != nil {
			return nil, 0, err
		}
		if attempt > 1 {
			delay := chatBackoff << (attempt - 2) // 3s, 6s——指数退避（封顶由 attempt 上界承担）
			g.trace("http-retry attempt=" + fmt.Sprint(attempt) + " backoff=" + delay.String())
			sleep(delay)
		}
		resp, err = cli.Do(req)
		if err != nil {
			g.trace("http-done attempt=" + fmt.Sprint(attempt) + " err=" + err.Error())
			resp = nil
			continue
		}
		body, _ = io.ReadAll(io.LimitReader(resp.Body, 1<<20))
		resp.Body.Close()
		g.trace("http-done attempt=" + fmt.Sprint(attempt) + " status=" + fmt.Sprint(resp.StatusCode))
		if !transientReply(resp.StatusCode, body) {
			return body, resp.StatusCode, nil // 非瞬态=退出重试（成功或永久失败都交调用方判）
		}
		resp = nil // 瞬态=本轮作废，下轮重建请求
	}
	return body, 0, fmt.Errorf("网关瞬态 502/code=0 空 reply 重试 %d 次仍不可用", chatAttempts)
}

// provCache provider 解析缓存（2026-11-30 用户令「获取的时候做缓存——注入一次直接用」）：
// 键=provider 名@rv，rv 变（SystemChannel 更新）即自然失效。并发安全。零容量上限（provider 个数
// 量级极小——几种账号包）。
var provCache sync.Map

// provider 读 Provider 对象（yaml）解析 baseUrl/secret 引用/low 档模型（带 rv 缓存）。
func (g *Generator) provider() (providerCfg, error) {
	pn := g.Provider
	if pn == "" {
		pn = "openai-default"
	}
	obj, err := g.Repo.Get(context.Background(), schemelib.KindProvider, "global", pn)
	if err != nil {
		return providerCfg{}, fmt.Errorf("Provider/%s 读取失败: %w", pn, err)
	}
	cacheKey := fmt.Sprintf("%s@%d@%x", pn, obj.ResourceVersion, sha256.Sum256(obj.Content))
	if cached, ok := provCache.Load(cacheKey); ok {
		if cfg, ok := cached.(providerCfg); ok {
			return cfg, nil // 缓存命中——零重读零重解析（secret 解析一次直接复用）
		}
	}
	var d struct {
		Spec struct {
			Auth struct {
				Secret struct {
					Source string `yaml:"source"`
				} `yaml:"secret"`
			} `yaml:"auth"`
			Config struct {
				BaseURL          string            `yaml:"baseUrl"`
				Headers          map[string]string `yaml:"headers"`
				ModelTiers       map[string]string `yaml:"modelTiers"`
				TaskModelMapping map[string]string `yaml:"taskModelMapping"`
				Models           []string          `yaml:"models"`
				ReasoningEffort  string            `yaml:"reasoningEffort"`  // #421：provider 级 reasoning_effort 声明
				ReasoningEfforts map[string]string `yaml:"reasoningEfforts"` // #421：model 级覆盖（<model>: <effort>）
			} `yaml:"config"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(obj.Content, &d); err != nil {
		return providerCfg{}, fmt.Errorf("Provider/%s 解析失败: %w", pn, err)
	}
	if d.Spec.Config.BaseURL == "" {
		return providerCfg{}, fmt.Errorf("Provider/%s 缺 config.baseUrl", pn)
	}
	g.trace("provider-read base=" + d.Spec.Config.BaseURL + " secret=" + d.Spec.Auth.Secret.Source)
	// 模型名解析顺序：taskModelMapping["ops_core_inner_agent"]（真实网关模型名——tier 形态
	// 是全系统语义，网关不认）> modelTiers.low > models[0] > flash-tier 兜底。
	model := ""
	if m, ok := d.Spec.Config.TaskModelMapping["ops_core_inner_agent"]; ok {
		model = m
	}
	if model == "" {
		model = d.Spec.Config.ModelTiers["low"]
	}
	if model == "" && len(d.Spec.Config.Models) > 0 {
		model = d.Spec.Config.Models[0] // 退档：models 列表首项=低档
	}
	if model == "" {
		model = "flash-tier"
	}
	cfg := providerCfg{BaseURL: d.Spec.Config.BaseURL, SecretSrc: d.Spec.Auth.Secret.Source, Model: model,
		Mapping: d.Spec.Config.TaskModelMapping, Tiers: d.Spec.Config.ModelTiers, Headers: d.Spec.Config.Headers,
		ReasoningEffort: strings.TrimSpace(d.Spec.Config.ReasoningEffort), EffortByModel: d.Spec.Config.ReasoningEfforts}
	provCache.Store(cacheKey, cfg) // 注入一次直接复用（rv/内容变=新键自然失效）
	return cfg, nil
}

// buildDoc 组装 DocumentDiff 对象（yaml 对象+verdict 正文；锚=target@rv+run+agent 形态）。
func buildDoc(run workflow.RunRecord, objKey, docName, verdict, base, working string) string {
	changed := "—"
	if base != "" && working != "" && base != working {
		changed = fmt.Sprintf("%d 行 → %d 行（内容有变更）", countLines(base), countLines(working))
	} else if base == "" && working != "" {
		changed = "新对象（基线缺席）"
	}
	// Render the permission statement from recorded facts. Model-written
	// analysis remains a separate section and cannot expand the request.
	var request string
	if strings.HasPrefix(objKey, "AgentAuthReq/") && working != "" {
		request = schRef.RenderPermissionReview(scheme.PermissionRequestOf(scheme.SpecOfYAMLDoc([]byte(working))))
	} else if review := workflow.ReviewForRun(run); review != nil {
		review.Format(schRef)
		request = review.Text
	}
	if request != "" {
		request += "\n\n"
	}
	crit := parseCritRows(verdict) // 人审判决文本里的六判据逐项形态；缺席=人审待判占位
	if len(crit) == 0 {
		crit = pendingCriteria()
	}
	return strings.Join([]string{
		"apiVersion: core/v1",
		"kind: DocumentDiff",
		"metadata:",
		"  name: " + docName,
		"  scope: global",
		"  labels: {core/origin: workflow-engine}",
		"spec:",
		"  target: " + quoteYAML(objKey),
		"  run: " + fmt.Sprint(run.Run),
		"  agent: ops_core_inner_agent",
		"  provider: " + quoteYAML(gProvName),
		"  changed: " + quoteYAML(changed),
		"  criteriaRule: " + quoteYAML(criteriaRuleRef), // 权威源引用——不复制六判据全文（与自批判决同表）
		"  verdict: |",
	}, "\n") + "\n" + indentBlock(request+criteriaTable(crit)+"\n——判决理由——\n"+stripCritRows(verdict), "    ")
}

// —— 小工具 ——

var gProvName = "openai-default"

func splitObjKey(k string) (kind, scope, name string, ok bool) {
	parts := strings.Split(k, "/")
	if len(parts) != 3 || parts[0] == "" || parts[2] == "" {
		return "", "", "", false
	}
	return parts[0], parts[1], parts[2], true
}

func diffDocName(kind, name string, rv int64) string {
	base := strings.ToLower(strings.NewReplacer("_", "-", "/", "-", ".", "-").Replace(kind + "-" + name))
	if rv > 0 {
		return fmt.Sprintf("docdiff-%s-rv%d", base, rv)
	}
	return "docdiff-" + base
}

// diffDocNameForRun 判决文档名（per-run：docdiff-<kind>-<name>-run<N>——每次人审挂起各自
// 一份判决，幂等域=run；2026-11-28 用户裁定纠偏——旧一对象一名让后续挂起全部 skip，
// 新待批稿永远读到首份陈旧判决）。同 run 内二次挂起（多闸锚对象）复用同份=幂等窗口。
func diffDocNameForRun(kind, name string, run int64) string {
	base := strings.ToLower(strings.NewReplacer("_", "-", "/", "-", ".", "-").Replace(kind + "-" + name))
	return fmt.Sprintf("docdiff-%s-run%d", base, run)
}

// approvalJudgeDocName 自动审批实际判决决 DocumentDiff 名（2026-11-28 #4：inneragent-approval-run<N>
// ——同名幂等；per-run 隔离，与 inneragent-<node>-run<N> 润滑剂产物分域）。
func approvalJudgeDocName(run int64) string {
	return fmt.Sprintf("inneragent-approval-run%d", run)
}

func readBase(repo repository.Repository, ctx context.Context, kind, scope, name string) string {
	o, err := repo.Get(ctx, kind, scope, name)
	if err != nil || o == nil {
		return ""
	}
	return string(o.Content)
}

func readWorking(store *draft.Store, kind, scope, name string) string {
	if store == nil {
		return ""
	}
	d, err := store.Get(kind, scope, name)
	if err != nil || d == nil {
		return ""
	}
	return string(d.Content)
}

func clip(s string, n int) string {
	if len(s) <= n {
		return s
	}
	// #544 字节截断即断 UTF-8：s[:n] 可能切在多字节字符中间，产出 invalid trailing
	// UTF-8 octet——下游 repository yaml 解析必拒（run 2117 merge 写入失败、父 run 永卡
	// Reporting 的实证形态）。改按 rune 截断（截断点落在字符边界）。
	r := []rune(s)
	// 找不超过 n 字节的最长 rune 前缀。
	end := 0
	size := 0
	for i, c := range r {
		w := utf8.RuneLen(c)
		if w < 0 {
			w = 3 // RuneError 展开宽度
		}
		if size+w > n {
			break
		}
		size += w
		end = i + 1
	}
	return string(r[:end]) + "\n…（截断）"
}

// subjectBrief 被审物「锚+首段」形态（#294-6 item6）：首段（首个空行前）+ 总长上限裁断——
// doc-apply 写入输入只需要点，同对象全文逐 run 重复内联改经 context.find 按查。空文本=空串。
func subjectBrief(s string, n int) string {
	s = strings.TrimSpace(s)
	if s == "" {
		return ""
	}
	if i := strings.Index(s, "\n\n"); i > 0 && i <= n {
		s = s[:i] + "\n…（首段——全文经 context.find 按查）"
	}
	return clip(s, n)
}

func countLines(s string) int { return strings.Count(s, "\n") + 1 }

func quoteYAML(s string) string {
	return "\"" + strings.NewReplacer("\\", "\\\\", "\"", "\\\"", "\n", "\\n").Replace(s) + "\""
}

func indentBlock(s, pad string) string {
	var b strings.Builder
	for _, line := range strings.Split(strings.TrimRight(s, "\n"), "\n") {
		if strings.TrimSpace(line) == "" {
			b.WriteString("\n")
			continue
		}
		b.WriteString(pad + line + "\n")
	}
	return b.String()
}
