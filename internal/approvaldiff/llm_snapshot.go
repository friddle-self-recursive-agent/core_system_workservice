// llm_snapshot.go —— issue #201 写侧埋点（LLM 调用前快照落 run 投影）。
//
// 每一个 runner（batch-judge / inner-agent 的 generic/apply-doc/merge）在 complete() 前
// 把 system prompt + user 段 + refs（节点 globalRuleRefs/ruleRefs）+ model/provider 落快照。
// 零翻转：Runs 未注入/未实现 LLMSnapshotSink/typed-nil=不动作，既有判决链零变化。
package approvaldiff

import (
	"reflect"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// landLLMSnapshot 写侧单点（Runner）：调用方只传原文，脱敏/截断/落账全在下游。
// #294-4 item4：ContextPack 装配面挂接时随快照落 contextPack（含 cacheWhy）——此前本路径
// 恒传 nil=llmSnapshots.contextPack 全 null 无读面（生产实证）。
func (r *Runner) landLLMSnapshot(run workflow.RunRecord, node workflow.NodeView, kind, prompt, user, model string) {
	var cp map[string]any
	if r != nil && r.ContextPack != nil {
		cp = r.ContextPack(run.Involved, prompt+" "+user)
	}
	landLLMSnapshot(r.Runs, run, node, kind, prompt, user, model, r.providerName(), cp)
}

// providerName Provider 账号锚（缺省词形与 provider() 同源——审计面显示用了哪个账号）。
func (r *Runner) providerName() string {
	if r == nil || r.G == nil {
		return ""
	}
	return providerNameOf(r.G.Provider)
}

func providerNameOf(name string) string {
	if strings.TrimSpace(name) == "" {
		return "openai-default"
	}
	return name
}

// landLLMSnapshot 写侧单点（Generator——非 runner 的 LLM 调用若需快照可复用）。
func (g *Generator) landLLMSnapshot(run workflow.RunRecord, node workflow.NodeView, kind, prompt, user, model string) {
	landLLMSnapshot(g.Runs, run, node, kind, prompt, user, model, providerNameOf(g.Provider), nil)
}

// landLLMSnapshot 接口断言 + typed-nil 兜底（同 runsReadable 词形——缺席不冒充已落账）。
func landLLMSnapshot(runs ChildRunReader, run workflow.RunRecord, node workflow.NodeView, kind, prompt, user, model, provider string, contextPack map[string]any) {
	if !runsReadable(runs) {
		return
	}
	sink, ok := runs.(workflow.LLMSnapshotSink)
	if !ok {
		return
	}
	// typed-nil 指针即使满足接口也不能解引用（实现侧均指针接收）。
	if v := reflect.ValueOf(sink); v.Kind() == reflect.Ptr && v.IsNil() {
		return
	}
	refs := append(append([]string{}, node.GlobalRuleRefs...), node.RuleRefs...)
	sink.AttachLLMSnapshot(run.Run, workflow.NewLLMSnapshot(
		node.Name, node.Phase, node.Op, kind, prompt, user, model, provider, contextPack, refs))
}
