package apiserver

import (
	"bytes"
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/usageplugin"
)

type usageCountInvoker struct {
	calls int
	raw   []byte
}

func (u *usageCountInvoker) Invoke(_ context.Context, _ string, _ map[string]string) ([]byte, error) {
	u.calls++
	return u.raw, nil
}

func usageTestServer(t *testing.T, inv usageplugin.OpsInvoker) (*httptest.Server, *usageplugin.Plugin) {
	t.Helper()
	sch, err := scheme.Load([]byte(fixture))
	if err != nil {
		t.Fatalf("load scheme: %v", err)
	}
	p := usageplugin.New(inv)
	return httptest.NewServer(New(sch, nil, nil, nil, nil, nil, nil, nil, nil, WithUsagePlugin(p))), p
}

func postJSON(t *testing.T, ts *httptest.Server, path string, body any) (int, map[string]any) {
	t.Helper()
	raw, _ := json.Marshal(body)
	resp, err := http.Post(ts.URL+path, "application/json", bytes.NewReader(raw))
	if err != nil {
		t.Fatalf("POST %s: %v", path, err)
	}
	defer resp.Body.Close()
	var out map[string]any
	if err := json.NewDecoder(resp.Body).Decode(&out); err != nil {
		t.Fatalf("decode %s: %v", path, err)
	}
	return resp.StatusCode, out
}

func TestUsageStatusDefaultOffAndThreeOps(t *testing.T) {
	ts, _ := usageTestServer(t, nil)
	defer ts.Close()
	code, body := get(t, ts, "/v1/usage/status")
	if code != http.StatusOK {
		t.Fatalf("status=%d want 200", code)
	}
	if body["enabled"] != false || body["defaultOn"] != false || body["page"] != usageplugin.PageID {
		t.Fatalf("缺省关失配: %+v", body)
	}
	if body["schemeAdmission"] != "green" || body["connector"] != usageplugin.ConnectorName {
		t.Fatalf("声明准入/连接器失配: %+v", body)
	}
	ops, ok := body["ops"].([]any)
	if !ok || len(ops) != 4 || ops[0] != "session-list" || ops[1] != "session-get" || ops[2] != "session-usage" || ops[3] != "session-summary" {
		t.Fatalf("运行面四只读 op 不可读(#214 扩 session-summary): %v", body["ops"])
	}
}

func TestUsageSessionOffZeroMagpieOutbound(t *testing.T) {
	inv := &usageCountInvoker{raw: []byte(`{"totalTokens":999}`)}
	ts, _ := usageTestServer(t, inv)
	defer ts.Close()
	code, body := get(t, ts, "/v1/usage/session?ref=s1")
	if code != http.StatusOK || body["state"] != usageplugin.StateOff {
		t.Fatalf("关态须 off，得 %d/%+v", code, body)
	}
	if inv.calls != 0 {
		t.Fatalf("关态零 magpie 出网（V1），实际 %d 次", inv.calls)
	}
}

func TestUsageToggleThenEmptyState(t *testing.T) {
	inv := &usageCountInvoker{raw: []byte(`{"totalTokens":999}`)}
	ts, p := usageTestServer(t, inv)
	defer ts.Close()
	code, body := postJSON(t, ts, "/v1/usage/toggle", map[string]any{"enabled": true})
	if code != http.StatusOK || body["enabled"] != true || !p.Enabled() {
		t.Fatalf("toggle 开启失败: %d/%+v", code, body)
	}
	_, body = get(t, ts, "/v1/usage/session?ref=no-ref")
	if body["state"] != usageplugin.StateEmpty || body["reason"] != usageplugin.EmptyNoRef {
		t.Fatalf("缺锚须诚实空态（V3），得 %+v", body)
	}
	if inv.calls != 0 {
		t.Fatalf("缺锚不得取数，实际 %d 次", inv.calls)
	}
}

func TestUsageReadOKAfterBackfill(t *testing.T) {
	inv := &usageCountInvoker{raw: []byte(`{"promptTokens":12,"completionTokens":8,"model":"gpt-x","elapsedMs":3400}`)}
	ts, p := usageTestServer(t, inv)
	defer ts.Close()
	p.SetEnabled(true)
	p.BackfillUsageRef("s1", map[string]any{"usageRef": "magpie-7"})
	_, body := get(t, ts, "/v1/usage/session?ref=s1")
	if body["state"] != usageplugin.StateOK {
		t.Fatalf("开态+锚须 ok，得 %+v", body)
	}
	u, ok := body["usage"].(map[string]any)
	if !ok || u["totalTokens"] != float64(20) || u["model"] != "gpt-x" || u["elapsedMs"] != float64(3400) {
		t.Fatalf("token/model/耗时投影失配: %v", body["usage"])
	}
	if inv.calls != 1 {
		t.Fatalf("单次只读 op，得 %d 次", inv.calls)
	}
}

// #214 session-summary 窗口汇总路由：关态 off 且零 magpie 出网（disable 零调用零展示）。
func TestUsageSummaryOffZeroMagpieOutbound(t *testing.T) {
	inv := &usageCountInvoker{raw: []byte(`{"sessions":9}`)}
	ts, _ := usageTestServer(t, inv)
	defer ts.Close()
	code, body := get(t, ts, "/v1/usage/summary?window=24h")
	if code != http.StatusOK || body["state"] != usageplugin.StateOff {
		t.Fatalf("关态须 off，得 %d/%+v", code, body)
	}
	if _, ok := body["summary"]; ok {
		t.Fatalf("关态不得返回汇总（零展示）: %+v", body)
	}
	if inv.calls != 0 {
		t.Fatalf("关态零 magpie 出网，实际 %d 次", inv.calls)
	}
}

// 开态 + 协议回执：summary 逐字投影（sessions/tokens/byModel/时长分位/停止原因）。
func TestUsageSummaryOKProtocolShape(t *testing.T) {
	inv := &usageCountInvoker{raw: []byte(`{"sessions":7,"tokens":{"in":120,"out":80},` +
		`"byModel":{"gpt-x":200},"durationP50":1200,"durationP95":4800,` +
		`"stopReasons":{"end_turn":6}}`)}
	ts, p := usageTestServer(t, inv)
	defer ts.Close()
	p.SetEnabled(true)
	code, body := get(t, ts, "/v1/usage/summary?window=7d&scope=devops")
	if code != http.StatusOK || body["state"] != usageplugin.StateOK {
		t.Fatalf("开态须 ok，得 %d/%+v", code, body)
	}
	s, ok := body["summary"].(map[string]any)
	if !ok {
		t.Fatalf("summary 缺席: %+v", body)
	}
	tokens, _ := s["tokens"].(map[string]any)
	models, _ := s["byModel"].(map[string]any)
	stops, _ := s["stopReasons"].(map[string]any)
	if s["sessions"] != float64(7) || tokens["in"] != float64(120) || tokens["out"] != float64(80) ||
		models["gpt-x"] != float64(200) || s["durationP50"] != float64(1200) ||
		s["durationP95"] != float64(4800) || stops["end_turn"] != float64(6) || s["window"] != "7d" {
		t.Fatalf("session-summary 投影失配: %+v", s)
	}
	if inv.calls != 1 {
		t.Fatalf("单次只读 op，得 %d 次", inv.calls)
	}
}
