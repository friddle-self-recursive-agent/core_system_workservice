// h46_http_probe_test.go —— H6/A1：http 默认 op 最小探活（GET <baseUrl><healthPath>）。
// 机械锚：健康端点 2xx 常绿、非 2xx/未声明=显式失败；不接受调用方临时改目标。
package http

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	stdhttp "net/http"
	"net/http/httptest"
)

func h46Server(t *testing.T, status int) *httptest.Server {
	t.Helper()
	srv := httptest.NewServer(stdhttp.HandlerFunc(func(w stdhttp.ResponseWriter, r *stdhttp.Request) {
		if r.URL.Path == "/health" {
			w.WriteHeader(status)
			return
		}
		w.WriteHeader(stdhttp.StatusNotFound)
	}))
	t.Cleanup(srv.Close)
	return srv
}

func TestH46HttpProbeLive(t *testing.T) {
	srv := h46Server(t, stdhttp.StatusOK)
	c := New()
	if err := c.ApplyConfig([]byte(`{"baseUrl":"` + srv.URL + `"}`)); err != nil {
		t.Fatal(err)
	}
	if err := c.Probe(context.Background()); err != nil {
		t.Fatalf("健康端点探活应常绿: %v", err)
	}
	out, err := c.Invoke(context.Background(), OpProbe, nil)
	if err != nil {
		t.Fatalf("probe op 应可执行: %v", err)
	}
	var got map[string]any
	if err := json.Unmarshal(out, &got); err != nil || !got["ok"].(bool) ||
		int(got["status"].(float64)) != stdhttp.StatusOK {
		t.Fatalf("probe 结果应带可回查状态，得 %s err=%v", out, err)
	}
	if !strings.Contains(got["url"].(string), srv.URL+"/health") {
		t.Fatalf("探活 URL 应仅指向声明的 healthPath，得 %v", got["url"])
	}
}

func TestH46HttpProbeFailureVisible(t *testing.T) {
	srv := h46Server(t, stdhttp.StatusInternalServerError)
	c := New()
	if err := c.ApplyConfig([]byte(`{"baseUrl":"` + srv.URL + `","healthPath":"health"}`)); err != nil {
		t.Fatal(err)
	}
	if err := c.Probe(context.Background()); err == nil || !strings.Contains(err.Error(), "500") {
		t.Fatalf("非 2xx 探活须显式失败，得 %v", err)
	}
	if err := c.ApplyConfig([]byte(`{}`)); err != nil {
		t.Fatal(err)
	}
	if err := c.Probe(context.Background()); err == nil || !strings.Contains(err.Error(), "baseUrl") {
		t.Fatalf("baseUrl 未声明须显式缺口，得 %v", err)
	}
	if err := c.ApplyConfig([]byte(`{"baseUrl":"file:///etc/passwd"}`)); err == nil {
		t.Fatal("非 http(s) 基址须拒绝（不代理任意协议）")
	}
}

func TestH46HttpRejectsAdHocTargetAndUnknownOp(t *testing.T) {
	srv := h46Server(t, stdhttp.StatusOK)
	c := New()
	if err := c.ApplyConfig([]byte(`{"baseUrl":"` + srv.URL + `"}`)); err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	if _, err := c.Invoke(ctx, OpProbe, []byte(`{"baseUrl":"http://evil.example"}`)); err == nil {
		t.Fatal("探活不接受临时目标参数（防把探活面变请求代理）")
	}
	if _, err := c.Invoke(ctx, "post", nil); err == nil {
		t.Fatal("未知 op 须显式拒绝")
	}
}

func TestH46HttpRegisteredAsBuiltin(t *testing.T) {
	c, ok := connectors.LookupOpsConnector(TypeName)
	if !ok || !connectors.HasOp(c, OpProbe) {
		t.Fatal("http 未注册为 builtin OpsConnector 或缺 probe op（A1 承诺落空）")
	}
}
