// outbound_connector_test.go —— 连接器出站适配器（req-approval-bind-user-feishu）：
// 按 User 绑定发到本人；未绑定/关闭通知=显式错误（送达 failed 可见），不回落默认人。
package main

import (
	"context"
	"encoding/json"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type fakeOpsConnector struct {
	op     string
	params map[string]any
	err    error
}

func (f *fakeOpsConnector) Type() string                { return "connectops-feishu" }
func (f *fakeOpsConnector) Version() string             { return "test" }
func (f *fakeOpsConnector) Ops() []string               { return []string{"notify-send"} }
func (f *fakeOpsConnector) Probe(context.Context) error { return nil }
func (f *fakeOpsConnector) Invoke(_ context.Context, op string, raw []byte) ([]byte, error) {
	f.op = op
	return []byte(`{"ok":true}`), json.Unmarshal(raw, &f.params)
}

func connectorOutboundRepo() *w7OwnerFakeRepo {
	return &w7OwnerFakeRepo{objs: []*repository.Object{
		{Kind: "User", Scope: "global", Name: "friddle",
			Content: []byte("spec:\n  display: friddle\n  feishuAccountId: ou_friddle\n  feishuAccountType: open_id\n")},
		{Kind: "User", Scope: "global", Name: "by-email",
			Content: []byte("spec:\n  display: mail\n  contact: {email: friddle@qq.com}\n")},
		{Kind: "User", Scope: "global", Name: "quiet",
			Content: []byte("spec:\n  display: quiet\n  feishuNotify: false\n  feishuAccountId: ou_q\n")},
	}}
}

func deliveryRec(assignee string) workflow.DeliveryRecord {
	return workflow.DeliveryRecord{Delivery: 1, Channel: "*", Origin: "route", Type: "ApprovalNeeded",
		Level: "warn", Route: "notification/*", At: time.Now(), Assignee: assignee}
}

func TestConnectorOutboundSendsToUserBinding(t *testing.T) {
	fc := &fakeOpsConnector{}
	o := connectorOutbound{Conn: fc, Repo: connectorOutboundRepo()}
	if err := o.Send(context.Background(), deliveryRec("friddle")); err != nil {
		t.Fatal(err)
	}
	if fc.op != "notify-send" {
		t.Fatalf("op=%q", fc.op)
	}
	to, _ := fc.params["to"].(map[string]any)
	if to["type"] != "open_id" || to["id"] != "ou_friddle" {
		t.Fatalf("to=%v（期望 open_id/ou_friddle）", fc.params["to"])
	}
}

func TestConnectorOutboundEmailFallsBackToContactResolve(t *testing.T) {
	fc := &fakeOpsConnector{}
	o := connectorOutbound{Conn: fc, Repo: connectorOutboundRepo()}
	if err := o.Send(context.Background(), deliveryRec("by-email")); err != nil {
		t.Fatal(err)
	}
	if fc.params["email"] != "friddle@qq.com" {
		t.Fatalf("email=%v（期望交连接器换 open_id）", fc.params["email"])
	}
}

func TestConnectorOutboundExplicitFailures(t *testing.T) {
	o := connectorOutbound{Conn: &fakeOpsConnector{}, Repo: connectorOutboundRepo()}
	cases := []struct {
		assignee string
		want     string
	}{
		{"", "未绑定责任人"},
		{"ghost", "不在册"},
		{"quiet", "关闭飞书通知"},
	}
	for _, c := range cases {
		err := o.Send(context.Background(), deliveryRec(c.assignee))
		if err == nil || !strings.Contains(err.Error(), c.want) {
			t.Fatalf("assignee=%q err=%v（期望含 %q）", c.assignee, err, c.want)
		}
	}
}
