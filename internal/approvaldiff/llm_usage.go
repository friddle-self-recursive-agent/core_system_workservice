// llm_usage.go —— issue #354 族 1 采集接线（LLM 调用点现采现存）。
//
// 传输层 chatHTTP 拿到 OpenAI 兼容回执即解析 usage，经 context 携带的 collector
// 回填到调用前已落的同节点快照（workflow.AttachLLMUsage）——不缓存不重放不回填旧代。
// 调用点没绑 collector（如 ChatVision/ApprovalDiff 无 run 上下文）=零动作，缺口可见。
package approvaldiff

import (
	"context"
	"reflect"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// usageCollectorKey context 私有键（只在本包传递，不对外暴露词形）。
type usageCollectorKey struct{}

// usageCollector 一次调用点的回填目标（run/node/kind/model/tier 在派发前锁定）。
type usageCollector struct {
	runs  ChildRunReader
	run   workflow.RunRecord
	node  workflow.NodeView
	kind  string
	model string
	tier  string
}

// withUsageCollector 给本次 LLM 调用绑回填目标；nil runs/空节点=不绑（零动作）。
func withUsageCollector(ctx context.Context, runs ChildRunReader, run workflow.RunRecord, node workflow.NodeView, kind, model, tier string) context.Context {
	if ctx == nil || !runsReadable(runs) || node.Name == "" {
		return ctx
	}
	return context.WithValue(ctx, usageCollectorKey{}, &usageCollector{
		runs: runs, run: run, node: node, kind: kind, model: model, tier: tier,
	})
}

// RunnerWithUsage Runner 调用点便捷绑定（r.Runs 注入面同源 landLLMSnapshot）。
func (r *Runner) withUsage(ctx context.Context, run workflow.RunRecord, node workflow.NodeView, kind, model string) context.Context {
	if r == nil {
		return ctx
	}
	return withUsageCollector(ctx, r.Runs, run, node, kind, model, "")
}

// GeneratorWithUsage Generator 调用点绑定（approval-judge 等无 Runner 的轻量判决）。
func (g *Generator) withUsage(ctx context.Context, run workflow.RunRecord, node workflow.NodeView, kind, model string) context.Context {
	if g == nil {
		return ctx
	}
	return withUsageCollector(ctx, g.Runs, run, node, kind, model, "")
}

// emitLLMUsage 回执现采：传输层拿到 body 后调本函数；无 collector/无 usage=零动作。
// #353 判据「产物应能还原流程」：同点把响应正文/结束因由回填进同一条快照——judge 为什么
// 这么判，从产物即可复盘（不再只有 prompt 无下文，只能翻宿主日志）。
func emitLLMUsage(ctx context.Context, body []byte) {
	if ctx == nil {
		return
	}
	c, ok := ctx.Value(usageCollectorKey{}).(*usageCollector)
	if !ok || c == nil {
		return
	}
	// 响应/结束因由先行回填（usage 缺席不阻断——judge 产物复盘主要靠正文与 finish_reason）。
	landLLMResponse(c.runs, c.run, c.node, c.kind,
		workflow.ReplyFromResponseBody(body), workflow.FinishReasonFromResponseBody(body))
	u, ok := workflow.UsageFromResponseBody(body)
	if !ok {
		return
	}
	u.Model, u.Tier = c.model, c.tier
	landLLMUsage(c.runs, c.run, c.node, c.kind, u)
}

// landLLMUsage 接口断言 + typed-nil 兜底（同 landLLMSnapshot 词形——缺席不冒充已落账）。
func landLLMUsage(runs ChildRunReader, run workflow.RunRecord, node workflow.NodeView, kind string, u workflow.LLMUsage) {
	if !runsReadable(runs) || u.Source == "" {
		return
	}
	sink, ok := runs.(workflow.LLMUsageSink)
	if !ok {
		return
	}
	if v := reflect.ValueOf(sink); v.Kind() == reflect.Ptr && v.IsNil() {
		return
	}
	sink.AttachLLMUsage(run.Run, node.Name, kind, u)
}

// landLLMResponse 响应回执落账（#353）：接口断言 + typed-nil 兜底（同 landLLMUsage 词形）。
// 正文缺席但因由在案（finish_reason 空+body 不可解析）=显式缺席词形，不留哑面。
func landLLMResponse(runs ChildRunReader, run workflow.RunRecord, node workflow.NodeView, kind, reply, finishReason string) {
	if !runsReadable(runs) {
		return
	}
	if strings.TrimSpace(reply) == "" && strings.TrimSpace(finishReason) == "" {
		return
	}
	sink, ok := runs.(workflow.LLMSnapshotResponseSink)
	if !ok {
		return
	}
	if v := reflect.ValueOf(sink); v.Kind() == reflect.Ptr && v.IsNil() {
		return
	}
	absent := ""
	if strings.TrimSpace(reply) == "" {
		absent = "回执无可用正文（content/reasoning_content 皆空或 body 不可解析）"
	}
	sink.AttachLLMResponse(run.Run, node.Name, kind, reply, finishReason, absent)
}

// emitLLMFailure 调用失败显式因由落账（#353：响应面缺席必须有因由——失败词形只进 trace/
// 返回正文时，快照永远「有 prompt 无下文」无法复盘）。传输层错误路径调用；无 collector=零动作。
func emitLLMFailure(ctx context.Context, why string) {
	if ctx == nil {
		return
	}
	c, ok := ctx.Value(usageCollectorKey{}).(*usageCollector)
	if !ok || c == nil || strings.TrimSpace(why) == "" {
		return
	}
	if !runsReadable(c.runs) {
		return
	}
	sink, ok := c.runs.(workflow.LLMSnapshotResponseSink)
	if !ok {
		return
	}
	if v := reflect.ValueOf(sink); v.Kind() == reflect.Ptr && v.IsNil() {
		return
	}
	sink.AttachLLMResponse(c.run.Run, c.node.Name, c.kind, "", "", "调用失败——"+strings.TrimSpace(why))
}
