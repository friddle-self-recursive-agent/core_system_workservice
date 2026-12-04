// outbound_test.go —— 出站接收方解析：信封 assignee 优先走 User 绑定；未绑定=显式失败，
// 不回落部署默认收件人（req-approval-bind-user-feishu）。
package main

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/feishu"
)

func TestOutboundTargetUnboundUserFails(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/objects/User/friddle" {
			http.NotFound(w, r)
			return
		}
		_, _ = w.Write([]byte(`{"content":"apiVersion: core/v1\nkind: User\nspec:\n  display: friddle\n"}`))
	}))
	defer ts.Close()

	client := feishu.NewClient("app-id", "app-secret")
	_, err := outboundTarget(context.Background(), client, outboundOpts{cored: ts.URL}, "friddle")
	if err == nil || !strings.Contains(err.Error(), "未绑定飞书账号") {
		t.Fatalf("未绑定应显式失败，got err=%v", err)
	}
	// 显式 assignee 未绑定时不回落 FEISHU_NOTIFY_TO（部署默认收件人）。
	t.Setenv("FEISHU_NOTIFY_TO", "ou_deploy_default")
	if _, err := outboundTarget(context.Background(), client, outboundOpts{cored: ts.URL}, "friddle"); err == nil {
		t.Fatal("assignee 未绑定不得回落部署默认收件人")
	}
}

func TestOutboundTargetPrefersAssignee(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		_, _ = w.Write([]byte(`{"content":"apiVersion: core/v1\nkind: User\nspec:\n  feishuAccountId: ou_friddle\n  feishuAccountType: open_id\n"}`))
	}))
	defer ts.Close()
	client := feishu.NewClient("app-id", "app-secret")
	target, err := outboundTarget(context.Background(), client, outboundOpts{cored: ts.URL}, "friddle")
	if err != nil {
		t.Fatal(err)
	}
	if target.Type != "open_id" || target.ID != "ou_friddle" {
		t.Fatalf("target=%+v（期望 open_id/ou_friddle）", target)
	}
}
