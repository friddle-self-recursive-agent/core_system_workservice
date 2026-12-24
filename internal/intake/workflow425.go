// workflow425.go —— workflow-creation 确认终点=直接物化 Workflow 对象（issue #425）。
//
// 缺口收口（对照 issue 正文）：#422/#423 之后确认形态只落 Proposal（模板示例值污染：
// summary「深色主题」/proposer console-operator/WCAG AA），Workflow 对象 404、
// /v1/workflows 无新行。本文件收口：
//
//  1. workflow-creation 草稿会话 kind=Workflow（目标即产物——不是通用 Proposal 模板）；
//     草稿字段（goal/title/summary/acceptance）全部来自用户原话（workflow422.go 落字段），
//     CompleteDefaults 对该子型会话短路（示例值污染源头关死）；
//  2. GenerateWorkflow：从 goal 生成合法 Workflow spec 形态（参照第一轮 API 直建
//     fio-market-issues 形态：GhIssueEvent 事件触发 + timer 双入口 + keywordMatch=goal
//     关键词 + judge 判断相位 + handle 处理相位 + reply 回帖相位 + transitions 分叉边 +
//     llm/ingest/services 运行必需段）——三重 dry-run 与通用 Generate 同闸门
//     （R-PUB-1 lint + scheme spec 准入 + Apply 权限预检），过=Ok 产物可 Apply；
//  3. GenerateWorkflowTraceProposal：同批 Proposal 留痕（字段=用户原话投影：title/
//     summary/goal/acceptance，流程缺省 proposer/status/priority 由 Generate 既有
//     autofill 补——流程值不是模板示例值），留痕失败不阻断 Workflow 物化。
package intake

import (
	"context"
	"errors"
	"fmt"
	"strings"
	"time"
	"unicode"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// WorkflowCreationOrigin workflow-creation 子型草稿会话标记（Sources["origin"]）。
const WorkflowCreationOrigin = "workflow-creation"

// deriveWorkflowSlug workflow 对象名 slug（goal 派生——wf- 前缀；与 deriveSlug 同形态规则）。
func deriveWorkflowSlug(goal, sessionID string) string {
	var b strings.Builder
	for _, r := range strings.ToLower(goal) {
		if (r >= 'a' && r <= 'z') || (r >= '0' && r <= '9') {
			b.WriteRune(r)
		} else if b.Len() > 0 && !strings.HasSuffix(b.String(), "-") {
			b.WriteByte('-')
		}
	}
	s := strings.Trim(b.String(), "-")
	if len(s) > 36 {
		s = strings.Trim(s[:36], "-")
	}
	if len(s) >= 3 {
		return "wf-" + s
	}
	suffix := sessionID
	if idx := strings.LastIndex(sessionID, "-"); idx >= 0 {
		suffix = sessionID[idx+1:]
	}
	return fmt.Sprintf("wf-%d-%s", time.Now().UTC().Unix()%100000, suffix)
}

// workflowKeywords goal 关键词抽取（keywordMatch 形态）：拉丁词元 + CJK 连续段，
// 最多 4 段按原序逗号拼接（如「fio-market 的 issues。判断并处理」→ "fio-market, issues, 判断, 处理"）。
func workflowKeywords(goal string) string {
	var segs []string
	var cur strings.Builder
	flush := func() {
		s := strings.TrimSpace(cur.String())
		cur.Reset()
		if s != "" && len(segs) < 4 {
			segs = append(segs, strings.ToLower(s))
		}
	}
	for _, r := range goal {
		switch {
		case unicode.IsLetter(r) || unicode.IsDigit(r):
			if r >= 0x80 && !unicode.In(r, unicode.Han) {
				continue // 非拉丁非汉字符号段断开
			}
			cur.WriteRune(r)
		default:
			flush()
		}
	}
	flush()
	return strings.Join(segs, ", ")
}

// buildWorkflowYAML 从 goal 组装合法 Workflow spec YAML（形态参照 fio-market-issues：
// GhIssueEvent 触发 + timer 双入口 + keywordMatch + judge/handle/reply 相位 + 分叉边）。
func buildWorkflowYAML(scope, name, goal, proposer string) string {
	kw := workflowKeywords(goal)
	if kw == "" {
		kw = goal
	}
	if scope == "" {
		scope = "global"
	}
	phaseTitle := "处理目标诉求：" + goal
	var sb strings.Builder
	sb.WriteString("apiVersion: core/v1\nkind: Workflow\n")
	sb.WriteString(fmt.Sprintf("metadata: {name: %s, scope: %s, labels: {origin: chat}}\n",
		yamlScalar(name), yamlScalar(scope)))
	sb.WriteString("spec:\n")
	sb.WriteString("  enabled: true\n")
	sb.WriteString(fmt.Sprintf("  goal: %s\n", yamlScalar(goal)))
	sb.WriteString("  services: {involved: [], mode: act}\n")
	sb.WriteString("  llm: {provider: openai-default, model: deepseek-chat, tier: standard}\n")
	sb.WriteString("  triggers:\n")
	sb.WriteString("    events:\n")
	sb.WriteString("      types: [GhIssueEvent]\n")
	sb.WriteString(fmt.Sprintf("      keywordMatch: %q\n", kw))
	sb.WriteString("    timer: {enabled: true, interval: 30m, resync: 24h}\n")
	sb.WriteString("  ingest: {dedup: {window: 10m}, group: {by: issue, max: 20}, filterLevels: [info]}\n")
	sb.WriteString("  phases:\n")
	sb.WriteString(fmt.Sprintf("    - {name: listen, title: %s, unit: agent, params: {agentQuestions: true}, entryEvents: [GhIssueEvent]}\n", yamlScalar("监听——"+phaseTitle)))
	sb.WriteString("    - {name: judge, title: 判断是否需要处理（worth_fixing|ignore）, unit: agent, params: {agentQuestions: true}}\n")
	sb.WriteString(fmt.Sprintf("    - {name: handle, title: %s, unit: agent, params: {agentQuestions: true}}\n", yamlScalar(phaseTitle)))
	sb.WriteString("    - {name: reply, title: 回帖处理结论, unit: agent, params: {agentQuestions: true}}\n")
	sb.WriteString("  transitions:\n")
	sb.WriteString("    - {from: judge, on: worth_fixing, to: handle}\n")
	sb.WriteString("    - {from: judge, on: ignore, to: reply}\n")
	return sb.String()
}

// IsWorkflowCreation 判定草稿会话是否 workflow-creation 子型（确认通路分流的单点判）。
func (e *Engine) IsWorkflowCreation(sessionID string) bool {
	e.mu.RLock()
	defer e.mu.RUnlock()
	s, ok := e.sessions[sessionID]
	return ok && s != nil && s.Sources["origin"] == WorkflowCreationOrigin
}

// GenerateWorkflow workflow-creation 子型专用产物生成（#425）：goal → Workflow spec
// YAML + 三重 dry-run（lint/spec 准入/权限预检——与通用 Generate 同闸门同口径）。
// 不走 scheme 示例补缺（模板示例值红线——缺 goal 直接 FieldError 留问）。
func (e *Engine) GenerateWorkflow(ctx context.Context, sessionID string, subject *permission.Subject) (*GenerateResponse, error) {
	e.mu.Lock()
	sess, ok := e.sessions[sessionID]
	if !ok || sess == nil {
		e.mu.Unlock()
		return nil, ErrSessionNotFound
	}
	if sess.Sources["origin"] != WorkflowCreationOrigin {
		e.mu.Unlock()
		return nil, fmt.Errorf("%w: 会话 %s 非 workflow-creation 子型", ErrInvalid, sessionID)
	}
	goal, _ := sess.Fields["goal"].(string)
	if strings.TrimSpace(goal) == "" {
		e.mu.Unlock()
		return &GenerateResponse{
			Ok: false, SessionID: sessionID, Kind: schemelib.KindWorkflow, Scope: sess.Scope, Name: sess.Name,
			FieldErrors: []FieldError{{Field: "goal", Rule: "required",
				Message: "goal（处理诉求）缺失——请补一句「专门处理 X」"}},
		}, nil
	}
	if k, err := e.Sch.Lookup(schemelib.KindWorkflow); err != nil {
		e.mu.Unlock()
		return nil, fmt.Errorf("%w: %v", ErrNotRegistered, err)
	} else if k.Name != schemelib.KindWorkflow {
		e.mu.Unlock()
		return nil, ErrNotRegistered
	}
	sess.GenVersion++
	sess.UpdatedAt = time.Now().UTC()
	genVer := sess.GenVersion
	scope := sess.Scope
	if scope == "" {
		scope = DraftScope
		sess.Scope = scope
	}
	name := sess.Name
	if name == "" {
		name = deriveWorkflowSlug(goal, sess.SessionID)
		sess.Name = name
	}
	proposer := sess.Proposer
	sid := sess.SessionID
	e.persistSessionLocked(sess)
	e.mu.Unlock()

	yamlStr := buildWorkflowYAML(scope, name, goal, proposer)

	// ① R-PUB-1 lint（对产物全文——goal 原话在册检查）
	var fieldErrors []FieldError
	for _, v := range docrepo.Lint([]byte(yamlStr)) {
		fieldErrors = append(fieldErrors, FieldError{Field: "goal", Rule: "R-PUB-1:" + v.Rule,
			Message: fmt.Sprintf("目标诉求命中 R-PUB-1（%s）：%q——公开仓禁止真实 IP/部署路径/个人标识", v.Rule, v.Text)})
	}

	// ② scheme spec 准入
	if err := scheme.ValidateDoc(mustWorkflowKind(e), []byte(yamlStr)); err != nil {
		var se *scheme.SpecError
		if errors.As(err, &se) {
			for _, v := range se.Violations {
				fieldErrors = append(fieldErrors, FieldError{Field: schemelib.EnvelopeFieldSpec, Rule: "scheme:spec", Message: v})
			}
		} else {
			fieldErrors = append(fieldErrors, FieldError{Field: schemelib.EnvelopeFieldSpec, Rule: "scheme:spec", Message: err.Error()})
		}
	}

	// ③ Apply dry-run（权限准入预检——与通用 Generate 同形态）
	permOk := true
	permMsg := "通过"
	var baseRV int64
	if e.Applier != nil {
		res, aerr := e.Applier.Apply(ctx, &repository.Object{
			Kind: schemelib.KindWorkflow, Scope: scope, Name: name, ResourceVersion: 0,
			Content: []byte(yamlStr),
		}, apply.Options{DryRun: true, FieldManager: "console:propose:chat", Subject: subject})
		if aerr != nil {
			// dry-run 任何失败（含 ErrDenied）一律记为未过——。
			permOk = false
			permMsg = aerr.Error()
			fieldErrors = append(fieldErrors, FieldError{Field: "permission", Rule: "apply:dry-run", Message: aerr.Error()})
		} else if res != nil {
			baseRV = res.RV
		}
	}

	allOk := len(fieldErrors) == 0 && permOk
	reasonRef := fmt.Sprintf("intake:%s:wf:v%d", sid, genVer)

	e.mu.Lock()
	if s, ok := e.sessions[sid]; ok {
		s.LastDryRunOk = allOk
		s.FieldErrorCnt = len(fieldErrors)
		s.ReasonRef = reasonRef
		e.persistSessionLocked(s)
	}
	e.mu.Unlock()

	if fieldErrors == nil {
		fieldErrors = []FieldError{}
	}
	return &GenerateResponse{
		Ok: allOk, SessionID: sid, GenVersion: genVer,
		Kind: schemelib.KindWorkflow, Scope: scope, Name: name,
		YAML:                yamlStr,
		BaseResourceVersion: baseRV,
		Checks: map[string]any{
			"rpubLint":      map[string]any{"ok": !hasRule(fieldErrors, "R-PUB-1")},
			"specAdmission": map[string]any{"ok": !hasRule(fieldErrors, "scheme:spec")},
			"permission":    map[string]any{"ok": permOk, "subject": proposer, "message": permMsg, "triage": "Workflow 对象 Apply（workflow-creation 子型）"},
		},
		FieldErrors: fieldErrors,
		ReasonRef:   reasonRef,
		Generator:   "workflow-creation-engine",
	}, nil
}

// GenerateWorkflowTraceProposal 同批 Proposal 留痕（#425 要求 3 可选留痕面）：
// 字段=用户原话投影（title/summary/goal/acceptance——workflow422 落字段，零示例值），
// 流程缺省（proposer/status/priority/landing）由通用 Generate 既有 autofill 补。
// 返回 nil=留痕产物未过预检。
func (e *Engine) GenerateWorkflowTraceProposal(ctx context.Context, sessionID string, subject *permission.Subject) *GenerateResponse {
	gen, err := e.Generate(ctx, GenerateRequest{SessionID: sessionID, Kind: schemelib.KindProposal, Subject: subject})
	if err != nil || gen == nil || !gen.Ok {
		return nil
	}
	return gen
}

// ───────────────────────── 内部小件 ─────────────────────────

func mustWorkflowKind(e *Engine) scheme.Kind {
	k, _ := e.Sch.Lookup(schemelib.KindWorkflow)
	return k
}

func hasRule(fes []FieldError, rulePrefix string) bool {
	for _, fe := range fes {
		if strings.HasPrefix(fe.Rule, rulePrefix) {
			return true
		}
	}
	return false
}
