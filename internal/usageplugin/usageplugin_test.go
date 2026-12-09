package usageplugin

import (
	"context"
	"errors"
	"strings"
	"testing"
)

type fakeInvoker struct {
	calls []string
	last  map[string]string
	raw   []byte
	err   error
}

func (f *fakeInvoker) Invoke(_ context.Context, op string, params map[string]string) ([]byte, error) {
	f.calls = append(f.calls, op)
	f.last = params
	return f.raw, f.err
}

func TestValidateDeclarationGreen(t *testing.T) {
	d, err := ValidateDeclaration()
	if err != nil {
		t.Fatalf("声明终稿应过 scheme 准入: %v", err)
	}
	if d.Spec.Config.TokenRef != TokenRef || d.Spec.Provider != ProviderName {
		t.Fatalf("引用式凭据/provider 归一失配: %+v", d.Spec)
	}
	for i, op := range Ops {
		if d.Spec.Ops[i] != op {
			t.Fatalf("三只读 op 顺序失配: %v", d.Spec.Ops)
		}
	}
	// V4：op 全集可读且只读（无写/探测 op 混进来；session-summary=只读窗口汇总，#214）。
	for _, op := range d.Spec.Ops {
		if op == "probe" || strings.HasPrefix(op, "write") {
			t.Fatalf("只读契约被破坏: %q", op)
		}
	}
	// V5：声明面零明文 token 值（只有键名）。
	if strings.Contains(strings.ToLower(Decl), "token:") || strings.Contains(Decl, "MAGPIE_GATEWAY_KEY=") {
		t.Fatalf("声明面疑似明文凭据: %s", Decl)
	}
}

func TestDefaultOffZeroMagpieOutbound(t *testing.T) {
	inv := &fakeInvoker{raw: []byte(`{"totalTokens":999}`)}
	p := New(inv)
	if p.Enabled() || p.ShouldFetch() {
		t.Fatal("plugin 缺省须关（V1）")
	}
	state, stats, _ := p.ReadUsage(context.Background(), "s1")
	if state != StateOff || stats != nil {
		t.Fatalf("关态须 off 且零统计，得 %s/%v", state, stats)
	}
	if len(inv.calls) != 0 {
		t.Fatalf("关态零 magpie 出网（V1），实际调用: %v", inv.calls)
	}
}

func TestBackfillAndReadUsage(t *testing.T) {
	inv := &fakeInvoker{raw: []byte(`{"promptTokens":12,"completionTokens":8,"model":"gpt-x","elapsedMs":3400}`)}
	p := New(inv)
	if ref, ok := p.BackfillUsageRef("s1", map[string]any{"usageRef": "magpie-7"}); !ok || ref != "magpie-7" {
		t.Fatalf("回执锚回填失败: %q/%v", ref, ok)
	}
	if p.UsageRefOf("s1") != "magpie-7" {
		t.Fatal("usageRef 未落运行镜像")
	}
	// 关态即使有锚也不出网。
	if state, _, _ := p.ReadUsage(context.Background(), "s1"); state != StateOff || len(inv.calls) != 0 {
		t.Fatalf("关态有锚仍须零出网，得 %s/%v", state, inv.calls)
	}
	p.SetEnabled(true)
	state, stats, reason := p.ReadUsage(context.Background(), "s1")
	if state != StateOK || stats == nil {
		t.Fatalf("开态+锚须 ok，得 %s/%v/%s", state, stats, reason)
	}
	if stats.TotalTokens != 20 || stats.Model != "gpt-x" || stats.ElapsedMs != 3400 || stats.Source != ConnectorName {
		t.Fatalf("token/model/耗时投影失配: %+v", stats)
	}
	if len(inv.calls) != 1 || inv.calls[0] != "session-usage" {
		t.Fatalf("只走 session-usage 只读 op，得 %v", inv.calls)
	}
}

func TestEmptyStateWhenNoRef(t *testing.T) {
	p := New(&fakeInvoker{raw: []byte(`{"totalTokens":500}`)})
	p.SetEnabled(true)
	state, stats, reason := p.ReadUsage(context.Background(), "no-ref")
	if state != StateEmpty || stats != nil || reason != EmptyNoRef {
		t.Fatalf("锚缺席须诚实空态（V3），得 %s/%v/%s", state, stats, reason)
	}
	// 无回执锚不写（不伪造映射）。
	if _, ok := p.BackfillUsageRef("s2", map[string]any{"model": "gpt-x"}); ok {
		t.Fatal("无 session 锚的回执不得写 usageRef")
	}
}

func TestNoConnectorHonestEmpty(t *testing.T) {
	p := New(nil) // 零连接器安全构建
	p.SetEnabled(true)
	p.BackfillUsageRef("s1", map[string]any{"sessionId": "magpie-1"})
	state, stats, reason := p.ReadUsage(context.Background(), "s1")
	if state != StateEmpty || stats != nil || reason != EmptyNoConn {
		t.Fatalf("连接器缺席须诚实空态不伪造，得 %s/%v/%s", state, stats, reason)
	}
}

func TestInvokeErrorExplicit(t *testing.T) {
	p := New(&fakeInvoker{err: errors.New("gateway down")})
	p.SetEnabled(true)
	p.BackfillUsageRef("s1", map[string]any{"usageRef": "magpie-1"})
	state, stats, reason := p.ReadUsage(context.Background(), "s1")
	if state != StateError || stats != nil || !strings.Contains(reason, "gateway down") {
		t.Fatalf("取数失败须显式，得 %s/%v/%s", state, stats, reason)
	}
}

// #214 session-summary 窗口汇总只读面：关=零出网（disable 不开启统计能力）。
func TestReadSummaryOffZeroMagpieOutbound(t *testing.T) {
	inv := &fakeInvoker{raw: []byte(`{"sessions":9}`)}
	p := New(inv)
	state, sum, reason := p.ReadSummary(context.Background(), "", "")
	if state != StateOff || sum != nil || reason != OffReason {
		t.Fatalf("关态须 off 且零汇总，得 %s/%v/%s", state, sum, reason)
	}
	if len(inv.calls) != 0 {
		t.Fatalf("关态零 magpie 出网，实际调用: %v", inv.calls)
	}
}

// optional 缺席不报错：连接器未装配=诚实空态，不冒充 ok/error。
func TestReadSummaryNoConnectorHonestEmpty(t *testing.T) {
	p := New(nil)
	p.SetEnabled(true)
	state, sum, reason := p.ReadSummary(context.Background(), "", "")
	if state != StateEmpty || sum != nil || reason != EmptyNoConn {
		t.Fatalf("连接器缺席须诚实空态，得 %s/%v/%s", state, sum, reason)
	}
}

// 协议词形 {sessions,tokens:{in,out},byModel,durationP50/P95,stopReasons} 逐字投影；
// window 缺省 24h，scope 空串不下发。
func TestReadSummaryOKProtocolShape(t *testing.T) {
	inv := &fakeInvoker{raw: []byte(`{"sessions":7,"tokens":{"in":120,"out":80},` +
		`"byModel":{"gpt-x":200},"durationP50":1200,"durationP95":4800,` +
		`"stopReasons":{"end_turn":6,"error":1}}`)}
	p := New(inv)
	p.SetEnabled(true)
	state, sum, reason := p.ReadSummary(context.Background(), "", "devops")
	if state != StateOK || sum == nil || reason != "" {
		t.Fatalf("开态须 ok，得 %s/%v/%s", state, sum, reason)
	}
	if sum.Sessions != 7 || sum.Tokens.In != 120 || sum.Tokens.Out != 80 ||
		sum.ByModel["gpt-x"] != 200 || sum.DurationP50Ms != 1200 || sum.DurationP95Ms != 4800 ||
		sum.StopReasons["end_turn"] != 6 || sum.Window != DefaultWindow || sum.Source != ConnectorName {
		t.Fatalf("session-summary 协议投影失配: %+v", sum)
	}
	if len(inv.calls) != 1 || inv.calls[0] != "session-summary" {
		t.Fatalf("只走 session-summary 只读 op，得 %v", inv.calls)
	}
	if inv.last["window"] != DefaultWindow || inv.last["scope"] != "devops" {
		t.Fatalf("入参词形失配: %v", inv.last)
	}
}

// 网关错误信封 {error:string} → 显式 error，不冒充空。
func TestReadSummaryErrorEnvelope(t *testing.T) {
	p := New(&fakeInvoker{raw: []byte(`{"error":"429 rate limited"}`)})
	p.SetEnabled(true)
	state, sum, reason := p.ReadSummary(context.Background(), "1h", "")
	if state != StateError || sum != nil || !strings.Contains(reason, "429") {
		t.Fatalf("错误信封须显式失败，得 %s/%v/%s", state, sum, reason)
	}
}
