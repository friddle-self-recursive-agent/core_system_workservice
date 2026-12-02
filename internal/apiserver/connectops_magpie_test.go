// connectops_magpie_test.go —— issue #255 读面/写面词形：
// GET metric-query 聚合透传 / GET health / POST install 写面关=403 / GET metric-system 声明读面。
package apiserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/magpie"
)

func TestMagpieMetricQueryGetSurface(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		_, _ = w.Write([]byte(`{"samples":[{"provider":"p1","model":"m1","status":"200","promptTokens":10,"completionTokens":5,"elapsedMs":100}]}`))
	}))
	defer gw.Close()
	t.Setenv("MAGPIE_GATEWAY_KEY", "k")
	connectors.RegisterOpsConnector(magpie.New(magpie.Config{BaseURL: gw.URL}))
	t.Cleanup(func() { connectors.RegisterOpsConnector(magpie.New(magpie.Config{})) })

	srv := newConnectopsServer(t)
	resp, err := http.Get(srv.URL + "/v1/connectops/magpie/metric-query?window=1h&groupBy=model")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("metric-query 状态=%d", resp.StatusCode)
	}
	var row struct {
		Window string `json:"window"`
		Totals struct {
			TotalTokens int64 `json:"totalTokens"`
		} `json:"totals"`
		Units map[string]string `json:"units"`
	}
	if err := json.NewDecoder(resp.Body).Decode(&row); err != nil {
		t.Fatal(err)
	}
	if row.Window != "1h" || row.Totals.TotalTokens != 15 || row.Units["totalTokens"] != "tokens" {
		t.Fatalf("metric-query 回执不符: %+v", row)
	}
}

func TestMagpieHealthGetSurface(t *testing.T) {
	gw := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		w.Header().Set("X-Magpie-Version", "2.0.0")
		_, _ = w.Write([]byte(`{"ok":true}`))
	}))
	defer gw.Close()
	t.Setenv("MAGPIE_GATEWAY_KEY", "k")
	connectors.RegisterOpsConnector(magpie.New(magpie.Config{BaseURL: gw.URL}))
	t.Cleanup(func() { connectors.RegisterOpsConnector(magpie.New(magpie.Config{})) })

	srv := newConnectopsServer(t)
	resp, err := http.Get(srv.URL + "/v1/connectops/magpie/health")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("health 状态=%d", resp.StatusCode)
	}
	var row map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&row)
	if row["version"] != "2.0.0" || row["state"] != "ok" {
		t.Fatalf("health 回执不符: %+v", row)
	}
}

func TestMagpieInstallWriteDisabledIs403(t *testing.T) {
	connectors.RegisterOpsConnector(magpie.New(magpie.Config{WriteEnabled: false}))
	t.Cleanup(func() { connectors.RegisterOpsConnector(magpie.New(magpie.Config{})) })

	srv := newConnectopsServer(t)
	body, _ := json.Marshal(connectopsAdminSubject())
	resp, err := http.Post(srv.URL+"/v1/connectops/magpie/install", "application/json", strings.NewReader(string(body)))
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusForbidden {
		t.Fatalf("写面关须 403，得 %d", resp.StatusCode)
	}
	var row map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&row)
	if row["code"] != "write-disabled" || !strings.Contains(row["error"].(string), "写面未开启") {
		t.Fatalf("403 词形不符: %+v", row)
	}
}

func TestMetricSystemDeclarationSurface(t *testing.T) {
	srv := newConnectopsServer(t)
	resp, err := http.Get(srv.URL + "/v1/metric-system")
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	if resp.StatusCode != http.StatusOK {
		t.Fatalf("metric-system 状态=%d", resp.StatusCode)
	}
	var row map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&row)
	if row["system"] != "llm-metric-system" || row["instanceName"] != "magpie-metric-system-instance" {
		t.Fatalf("声明读面不符: %+v", row)
	}
	if _, ok := row["installPlan"].([]any); !ok || len(row["installPlan"].([]any)) != 4 {
		t.Fatalf("安装步骤不符: %+v", row["installPlan"])
	}
}
