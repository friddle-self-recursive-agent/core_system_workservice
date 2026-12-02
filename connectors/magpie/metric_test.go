package magpie

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestMetricQueryAggregatesSamples(t *testing.T) {
	now := time.Now().UTC()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if got := r.URL.Query().Get("group_by"); got != "model" {
			t.Fatalf("group_by=%q", got)
		}
		if r.URL.Query().Get("window") != "1h" {
			t.Fatalf("window=%q", r.URL.Query().Get("window"))
		}
		body := map[string]any{"samples": []any{
			map[string]any{"provider": "p1", "model": "m1", "status": 200,
				"prompt_tokens": 10, "completion_tokens": 5, "elapsed_ms": 100,
				"timestamp": now.Add(-10 * time.Minute).Format(time.RFC3339)},
			map[string]any{"provider": "p1", "model": "m1", "status": "500",
				"tokens": map[string]any{"in": 20, "out": 7}, "durationMs": 300,
				"at": now.Add(-5 * time.Minute).Format(time.RFC3339)},
			// 窗口外的样本不参与聚合（since 过滤）。
			map[string]any{"provider": "p2", "model": "m2", "promptTokens": 999,
				"timestamp": now.Add(-2 * time.Hour).Format(time.RFC3339)},
		}}
		_ = json.NewEncoder(w).Encode(body)
	}))
	defer srv.Close()
	t.Setenv("MAGPIE_GATEWAY_KEY", "k")

	c := New(Config{BaseURL: srv.URL, MetricsPath: "/metrics"})
	raw, err := c.Invoke(context.Background(), "metric-query", []byte(`{"window":"1h","groupBy":"model"}`))
	if err != nil {
		t.Fatal(err)
	}
	var res MetricResult
	if err := json.Unmarshal(raw, &res); err != nil {
		t.Fatal(err)
	}
	if res.Samples != 2 || res.Totals.Requests != 2 || res.Totals.PromptTokens != 30 ||
		res.Totals.CompletionTokens != 12 || res.Totals.TotalTokens != 42 || res.Totals.ElapsedMs != 400 {
		t.Fatalf("聚合不符: %+v", res)
	}
	if res.Totals.AvgElapsedMs != 200 {
		t.Fatalf("avg=%d", res.Totals.AvgElapsedMs)
	}
	if len(res.Groups) != 1 || res.Groups[0].Key != "m1" || res.Groups[0].Requests != 2 {
		t.Fatalf("groups=%+v", res.Groups)
	}
	if len(res.ByStatus) != 2 {
		t.Fatalf("byStatus=%+v", res.ByStatus)
	}
	if res.Units["totalTokens"] != "tokens" || res.Units["elapsedMs"] != "milliseconds" {
		t.Fatalf("units=%+v", res.Units)
	}
	if res.State != "ok" || !res.OK || res.Source != TypeName {
		t.Fatalf("state=%+v", res)
	}
}

func TestMetricQueryPassthroughAggregate(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"totals":{"requests":3,"promptTokens":30,"completionTokens":20,"totalTokens":50,"elapsedMs":900},
			"groups":[{"key":"m1","requests":3,"promptTokens":30,"completionTokens":20,"totalTokens":50,"elapsedMs":900}]}`))
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL})
	res, err := c.metricQuery(context.Background(), map[string]string{"window": "24h"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Window != "24h" || res.GroupBy != "model" || res.Totals.TotalTokens != 50 || res.Samples != 3 {
		t.Fatalf("透传规范化不符: %+v", res)
	}
	if res.Units["requests"] != "count" || res.State != "ok" {
		t.Fatalf("单位/状态不符: %+v", res)
	}
}

func TestMetricQueryEmptyIsHonest(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"data":[]}`))
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL})
	res, err := c.metricQuery(context.Background(), nil)
	if err != nil {
		t.Fatal(err)
	}
	if !res.Empty || res.State != "empty" || res.Totals.Requests != 0 || res.Groups == nil {
		t.Fatalf("空指标须诚实空态: %+v", res)
	}
}

func TestMetricQueryUnrecognizedShapeFails(t *testing.T) {
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"unexpected":true}`))
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL})
	if _, err := c.metricQuery(context.Background(), nil); err == nil {
		t.Fatal("不可识别回执须显式失败")
	}
}

func TestMetricQueryDefaultWindowAndProviderGroup(t *testing.T) {
	now := time.Now().UTC()
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`[{"provider":"p1","model":"m1","promptTokens":1,"timestamp":"` +
			now.Add(-time.Minute).Format(time.RFC3339) + `"}]`))
	}))
	defer srv.Close()
	c := New(Config{BaseURL: srv.URL})
	res, err := c.metricQuery(context.Background(), map[string]string{"groupBy": "provider"})
	if err != nil {
		t.Fatal(err)
	}
	if res.Window != "1h" || res.GroupBy != "provider" || len(res.Groups) != 1 || res.Groups[0].Key != "p1" {
		t.Fatalf("缺省窗口/维度不符: %+v", res)
	}
}

func TestMetricExampleHasUnits(t *testing.T) {
	ex := MetricExample()
	units, ok := ex["units"].(map[string]string)
	if !ok || units["promptTokens"] != "tokens" || units["elapsedMs"] != "milliseconds" {
		t.Fatalf("示例单位表不符: %+v", ex)
	}
}
