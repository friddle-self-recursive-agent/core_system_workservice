// connectorscheme_test.go —— ConnectorScheme 契约面验收：声明自检 + 响应形状/错误词机械对账。
package connectors

import (
	"strings"
	"testing"
)

func interfaceScheme() *ConnectorScheme {
	s := &ConnectorScheme{
		Name:    "gh-ops",
		Channel: SchemeChannelInterface,
		Returns: map[string]map[string]string{
			"Issue": {"number": "int", "title": "string", "labels": "[]string"},
		},
	}
	s.Interface.Ops = []SchemeOp{{
		Op: "issue-list", In: map[string]string{"repo": "string"},
		Out: map[string]string{"items": "[]Issue", "count": "int"}, Errors: []string{"rate-limit", "not-found"},
	}}
	return s
}

func TestConnectorSchemeValidate(t *testing.T) {
	if err := interfaceScheme().Validate(); err != nil {
		t.Fatalf("合法契约被拒: %v", err)
	}
	bad := interfaceScheme()
	bad.Returns = nil
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "returns") {
		t.Fatalf("具名类型缺 returns 应被拒，得 %v", err)
	}
	bad = interfaceScheme()
	bad.Channel = "grpc"
	if err := bad.Validate(); err == nil || !strings.Contains(err.Error(), "interface|http") {
		t.Fatalf("非法 channel 应被拒，得 %v", err)
	}
}

func TestValidateResponseShapeAndErrorWords(t *testing.T) {
	s := interfaceScheme()
	good := []byte(`{"items":[{"number":1,"title":"x","labels":["a"]}],"count":1}`)
	if err := s.ValidateResponse("issue-list", good, 0); err != nil {
		t.Fatalf("合规响应被拒: %v", err)
	}
	cases := []struct {
		name, op, payload, want string
	}{
		{"缺字段", "issue-list", `{"items":[]}`, "缺返回字段 count"},
		{"基元形状", "issue-list", `{"items":[],"count":"x"}`, "形状不符"},
		{"具名形状", "issue-list", `{"items":[{"number":1,"title":9,"labels":[]}],"count":1}`, "Issue.title 形状不符"},
		{"错误词", "issue-list", `{"items":[],"count":0,"error":"boom"}`, "未声明错误词 boom"},
		{"未声明 op", "unknown-op", `{}`, "未在 ConnectorScheme"},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := s.ValidateResponse(c.op, []byte(c.payload), 0)
			if err == nil || !strings.Contains(err.Error(), c.want) {
				t.Fatalf("对账 err=%v，欲含 %q", err, c.want)
			}
		})
	}
}

func TestValidateResponseHTTPStatusMapping(t *testing.T) {
	s := &ConnectorScheme{Name: "sybran-ops", Channel: SchemeChannelHTTP, Returns: map[string]map[string]string{}}
	s.HTTP.Base = "/ops"
	s.HTTP.Ops = []SchemeHTTPOp{{
		Op: "deploy", Method: "POST", Path: "/deploy", Out: map[string]string{"ok": "bool"},
		StatusOK: 200, ErrorsAs: map[int]string{429: "rate-limit"},
	}}
	if err := s.Validate(); err != nil {
		t.Fatalf("HTTP 契约自检失败: %v", err)
	}
	if err := s.ValidateResponse("deploy", []byte(`{"ok":true}`), 200); err != nil {
		t.Fatalf("200 应过: %v", err)
	}
	if err := s.ValidateResponse("deploy", []byte(`{"error":"x"}`), 429); err == nil || !strings.Contains(err.Error(), "rate-limit") {
		t.Fatalf("429 应映 rate-limit，得 %v", err)
	}
	if err := s.ValidateResponse("deploy", []byte(`{}`), 503); err == nil || !strings.Contains(err.Error(), "http-status-503") {
		t.Fatalf("未知状态应可见 http-status-503，得 %v", err)
	}
}

func TestValidDispatch(t *testing.T) {
	for _, d := range []string{"interface", "cli", "http"} {
		if !ValidDispatch(d) {
			t.Fatalf("%s 应合法", d)
		}
	}
	if ValidDispatch("grpc") {
		t.Fatal("grpc 不合法")
	}
}
