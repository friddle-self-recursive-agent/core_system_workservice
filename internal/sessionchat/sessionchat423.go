// sessionchat423.go —— 会话内确认 → Proposal/WorkflowDesign 落库（issue #423）。
//
// 缺口收口（对照 issue 正文）：chat 侧没有任何对象写通道/工具挂接——对话判定再对，
// 也到不了「对话→对象」终点（agent 自造 YAML status: pending_review 从未入库，
// GET 会话无 Proposal/WorkflowDesign 留痕）。
//
// 交付（本文件）：
//  1. chat Service 挂 intake.Engine（Intake 字段——nil=提交通道缺席，显式注记不冒充）；
//  2. 「创建 workflow」句式 → intake workflow-creation 子型（#422 通路）建草稿，
//     草稿指针挂会话（Session.Draft——随会话持久化，刷新/重开不丢）；
//  3. 确认词形（确认/可以/提交/就这样/同意/落库/apply）→ Generate（三重 dry-run
//     既有面）→ 非 dry-run Apply 落库（对接既有 apply 面），落库后绑会话 target、
//     assistant/message + assistant/object 事件留痕（对象指针 + RV + action）；
//     dry-run 不过=草稿保留 + 字段错误回话（不落半边不谎报）。
//
// 拦截面只在 POST messages：命中词形即走对象通路（不调 LLM——词形即口径）；
// 未命中照旧纯聊天（既有行为面零翻转）。
package sessionchat

import (
	"context"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/intake"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// confirmWords 确认词形表（中英混排——新增口头禅只扩本表）。
var confirmWords = []string{"确认", "可以", "提交", "就这样", "同意", "落库", "apply"}

// SessionDraft 会话内对象草稿指针（#423——确认词形据此落库；nil=无草稿）。
type SessionDraft struct {
	IntakeSessionID string `json:"intakeSessionId"` // intake 侧草稿会话（字段权威面）
	Kind            string `json:"kind"`            // Workflow（#425 目标 kind）| Proposal
	Scope           string `json:"scope"`
	Name            string `json:"name"`
	Goal            string `json:"goal,omitempty"`
}

// AttachIntake 挂对话录入引擎（#423 提交通道装配面——cored 装配层调用；nil=通道缺席）。
func (s *Service) AttachIntake(eng *intake.Engine) {
	s.mu.Lock()
	defer s.mu.Unlock()
	s.Intake = eng
}

// isConfirmWord 确认词形判定（单点——confirmWords 词表）。
func isConfirmWord(msg string) bool {
	low := strings.ToLower(strings.TrimSpace(msg))
	if low == "" {
		return false
	}
	for _, w := range confirmWords {
		if strings.Contains(low, strings.ToLower(w)) {
			return true
		}
	}
	return false
}

// objectTurn 会话内对象通路拦截（#423，调用方持 s.mu 锁）：
//
//	确认词形 × 有草稿 → Generate + Apply 落库（返回 true=已受理，本轮不调 LLM）；
//	创建句式 × Intake 已挂 → workflow-creation 子型建草稿（返回 true）；
//	其余 → 返回 false（纯聊天照旧——既有行为面零翻转）。
//
// 返回 (acted, reply, objEv)。objEv 非 nil 时调用方追加 assistant/object 事件。
func (s *Service) objectTurn(ctx context.Context, sess *Session, text string) (bool, string, map[string]any) {
	if s.Intake == nil {
		return false, "", nil // 提交通道缺席——照旧纯聊天（显式 503 面不在此处，模型回话如实说明）
	}
	switch {
	case isConfirmWord(text) && sess.Draft != nil:
		return s.commitDraft(ctx, sess)
	case !isConfirmWord(text):
		if _, ok := intake.MatchWorkflowCreation(text); ok {
			return s.createDraft(ctx, sess, text)
		}
	}
	return false, "", nil
}

// createDraft 「创建 workflow」句式 → intake workflow-creation 子型（#422 通路）建草稿。
func (s *Service) createDraft(ctx context.Context, sess *Session, text string) (bool, string, map[string]any) {
	// intake 侧草稿会话 id 与 chat 会话锚定（同会话多轮补全不丢单）。
	sid := sess.ID + "-intake"
	resp, err := s.Intake.Turn(ctx, intake.TurnRequest{
		SessionID: sid,
		Message:   text,
	})
	if err != nil {
		return true, fmt.Sprintf("对象化通路受理失败（%v）——草稿未建，请重试或改走 API 直建", err), nil
	}
	if resp.Plan == nil {
		return true, resp.Reply, nil
	}
	sess.Draft = &SessionDraft{
		IntakeSessionID: sid,
		Kind:            resp.Kind,
		Scope:           resp.Scope,
		Name:            resp.Name,
	}
	if g, ok := resp.Extracted["goal"].(string); ok {
		sess.Draft.Goal = g
	}
	reply := resp.Reply
	if s.Intake.Applier == nil {
		reply += "（注记：Apply 引擎未装配——草稿已建，落库需等 Apply 面就绪，不冒充可提交）"
	}
	return true, reply, nil
}

// commitDraft 确认词形 → Generate（三重 dry-run）→ 非 dry-run Apply 落库。
// dry-run 不过=草稿保留 + 错误回话（不落半边不谎报——issue 证据红线）。
func (s *Service) commitDraft(ctx context.Context, sess *Session) (bool, string, map[string]any) {
	d := sess.Draft
	// #425 分流：workflow-creation 子型确认终点=直接物化 Workflow 对象
	// （GenerateWorkflow 原话通路；不吃 scheme 示例值），Proposal 留痕同批 best-effort。
	if s.Intake.IsWorkflowCreation(d.IntakeSessionID) {
		return s.commitWorkflowDraft(ctx, sess)
	}
	// 「确认/就这样」=接受默认值与示例（R-UX-1 缺省词形）——必填空缺先补 scheme 缺省。
	filled := s.Intake.CompleteDefaults(d.IntakeSessionID)
	gen, err := s.Intake.Generate(ctx, intake.GenerateRequest{SessionID: d.IntakeSessionID})
	if err != nil {
		return true, fmt.Sprintf("提交预检失败（%v）——草稿保留，未落库", err), nil
	}
	if !gen.Ok {
		msgs := make([]string, 0, len(gen.FieldErrors))
		for i, fe := range gen.FieldErrors {
			if i >= 5 {
				msgs = append(msgs, fmt.Sprintf("…等 %d 项", len(gen.FieldErrors)))
				break
			}
			msgs = append(msgs, fe.Field+"："+fe.Message)
		}
		return true, "提交预检未过（草稿保留，未落库）——" + strings.Join(msgs, "；"), nil
	}
	if s.Intake.Applier == nil {
		return true, "预检通过但 Apply 引擎未装配——对象未落库（草稿保留，不冒充已提交）", nil
	}
	res, aerr := s.Intake.Applier.Apply(ctx, &repository.Object{
		Kind:            gen.Kind,
		Scope:           gen.Scope,
		Name:            gen.Name,
		ResourceVersion: gen.BaseResourceVersion,
		Content:         []byte(gen.YAML),
	}, apply.Options{
		DryRun:       false,
		FieldManager: "console:propose:chat:confirm",
		ReasonRef:    gen.ReasonRef,
	})
	if aerr != nil {
		return true, fmt.Sprintf("Apply 落库失败（%v）——草稿保留，未落库", aerr), nil
	}
	// 落库成功：草稿消费掉 + 会话绑目标对象（留痕——GET 会话可见 Proposal/WorkflowDesign）。
	sess.Draft = nil
	sess.Target = &Target{Kind: gen.Kind, Scope: gen.Scope, Name: gen.Name, Label: d.Goal}
	action := ""
	rv := int64(0)
	if res != nil {
		action = res.Action
		rv = res.RV
	}
	objEv := map[string]any{
		"object": map[string]any{"kind": gen.Kind, "scope": gen.Scope, "name": gen.Name},
		"rv":     rv, "action": action, "reasonRef": gen.ReasonRef,
	}
	reply := fmt.Sprintf("已确认并落库：%s %s/%s（action=%s rv=%d，reasonRef=%s）——会话已绑定该对象，后续可在文档库查看。",
		gen.Kind, gen.Scope, gen.Name, action, rv, gen.ReasonRef)
	if len(filled) > 0 {
		reply += fmt.Sprintf("（缺省补全字段：%s——来自 scheme 默认值/示例，可后续修订）", strings.Join(filled, "、"))
	}
	return true, reply, objEv
}

// commitWorkflowDraft #425：workflow-creation 确认 → GenerateWorkflow（原话 spec +
// 三重 dry-run）→ Apply 物化 Workflow 对象 + 同批 Proposal 留痕（best-effort）。
// dry-run 不过=草稿保留 + 字段错误回话（不落半边不谎报）。
func (s *Service) commitWorkflowDraft(ctx context.Context, sess *Session) (bool, string, map[string]any) {
	d := sess.Draft
	gen, err := s.Intake.GenerateWorkflow(ctx, d.IntakeSessionID, nil)
	if err != nil {
		return true, fmt.Sprintf("提交预检失败（%v）——草稿保留，未落库", err), nil
	}
	if !gen.Ok {
		msgs := make([]string, 0, len(gen.FieldErrors))
		for i, fe := range gen.FieldErrors {
			if i >= 5 {
				msgs = append(msgs, fmt.Sprintf("…等 %d 项", len(gen.FieldErrors)))
				break
			}
			msgs = append(msgs, fe.Field+"："+fe.Message)
		}
		return true, "提交预检未过（草稿保留，未落库）——" + strings.Join(msgs, "；"), nil
	}
	if s.Intake.Applier == nil {
		return true, "预检通过但 Apply 引擎未装配——对象未落库（草稿保留，不冒充已提交）", nil
	}
	res, aerr := s.Intake.Applier.Apply(ctx, &repository.Object{
		Kind:            gen.Kind,
		Scope:           gen.Scope,
		Name:            gen.Name,
		ResourceVersion: gen.BaseResourceVersion,
		Content:         []byte(gen.YAML),
	}, apply.Options{
		DryRun:       false,
		FieldManager: "console:propose:chat:confirm",
		ReasonRef:    gen.ReasonRef,
	})
	if aerr != nil {
		return true, fmt.Sprintf("Apply 落库失败（%v）——草稿保留，未落库", aerr), nil
	}
	// 同批 Proposal 留痕（best-effort：失败只注记，不阻断 Workflow 物化——#425 要求 3）。
	traceNote := ""
	if trace := s.Intake.GenerateWorkflowTraceProposal(ctx, d.IntakeSessionID, nil); trace != nil {
		if _, terr := s.Intake.Applier.Apply(ctx, &repository.Object{
			Kind:            trace.Kind,
			Scope:           trace.Scope,
			Name:            trace.Name,
			ResourceVersion: trace.BaseResourceVersion,
			Content:         []byte(trace.YAML),
		}, apply.Options{
			DryRun:       false,
			FieldManager: "console:propose:chat:confirm",
			ReasonRef:    gen.ReasonRef,
		}); terr == nil {
			traceNote = fmt.Sprintf(" Proposal 留痕 %s/%s 同批落库（字段=你的原话投影）。", trace.Scope, trace.Name)
		} else {
			traceNote = "（Proposal 留痕未成——" + terr.Error() + "；Workflow 物化不受影响）"
		}
	}
	// 落库成功：草稿消费掉 + 会话绑 Workflow 目标（留痕——GET 会话可见）。
	sess.Draft = nil
	sess.Target = &Target{Kind: gen.Kind, Scope: gen.Scope, Name: gen.Name, Label: d.Goal}
	action := ""
	rv := int64(0)
	if res != nil {
		action = res.Action
		rv = res.RV
	}
	objEv := map[string]any{
		"object": map[string]any{"kind": gen.Kind, "scope": gen.Scope, "name": gen.Name},
		"rv":     rv, "action": action, "reasonRef": gen.ReasonRef,
	}
	reply := fmt.Sprintf("已确认并物化 Workflow 对象：%s %s/%s（action=%s rv=%d，reasonRef=%s）——/v1/workflows 清单可见，spec 由你的原话生成（GhIssueEvent 触发+timer+keywordMatch+judge/回评相位）。%s",
		gen.Kind, gen.Scope, gen.Name, action, rv, gen.ReasonRef, traceNote)
	return true, reply, objEv
}
