// outbound_connector.go —— 进程内连接器出站适配器（req-approval-bind-user-feishu）。
//
// 需求：通知走 Provider(feishu, kind=im) → ConnectorOps(connectops-feishu) → 该用户。
// 与 execOutbound（跨进程 lark-cli）的分野：本适配器直接经注册表取用 feishu 驱动
// （http 模式；Provider/ConnectorOps 声明的 mode=http），进程内解析凭据与接收方——
// 零子进程、零 shell。
//
// 接收方解析口径（与 User 面同源）：
//  1. User.spec.feishuAccountId（按 feishuAccountType 决定 receive_id_type）；
//  2. 无 id 有 contact.email → 交给连接器 contact-resolve 换 open_id；
//  3. 都无 / feishuNotify=false = 显式失败（送达投影 failed 且页面可见，不回落默认人）。
package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	feishuconn "github.com/friddle-self-recursive-agent/core_system_workservice/connectors/feishu"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/outbound"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// connectorOutbound 经 ConnectorOps 注册表出站（feishu http 通道）。
type connectorOutbound struct {
	Conn connectors.OpsConnector
	Repo repository.Repository
}

// Send 一次真实出站（送达投出站协程内同步调用，受 OutboundTimeout 约束）。
func (o connectorOutbound) Send(ctx context.Context, rec workflow.DeliveryRecord) error {
	if strings.TrimSpace(rec.Assignee) == "" {
		return fmt.Errorf("通知未绑定责任人（type=%s route=%s）——显式失败，不猜默认收件人", rec.Type, rec.Route)
	}
	id, typ, email, err := o.userFeishuBinding(ctx, rec.Assignee)
	if err != nil {
		return err
	}
	env := connectors.OutboundEnvelope{
		Delivery: rec.Delivery, Channel: rec.Channel, Origin: rec.Origin,
		TriggerSeq: rec.TriggerSeq, EventID: rec.EventID, Type: rec.Type,
		DedupKey: rec.DedupKey, Level: rec.Level, Route: rec.Route,
		Owner: rec.Owner, Assignee: rec.Assignee, AssigneeBasis: rec.AssigneeBasis,
		At: rec.At.UTC().Format(time.RFC3339Nano),
	}
	outbound.RenderWithApproval(&env, rec.ApprovalSummary)
	params := map[string]any{"subject": env.Subject, "body": env.Body}
	switch {
	case strings.TrimSpace(id) != "":
		params["to"] = map[string]any{"type": typ, "id": id}
	case strings.TrimSpace(email) != "":
		params["email"] = email // 连接器 contact-resolve 换 open_id（邮箱不当 receive_id_type 硬用）
	default:
		return fmt.Errorf("User %q 未绑定飞书账号（feishuAccountId 与 contact.email 皆空）——显式失败", rec.Assignee)
	}
	raw, err := json.Marshal(params)
	if err != nil {
		return fmt.Errorf("出站参数编码失败: %w", err)
	}
	if _, err := o.Conn.Invoke(ctx, feishuconn.OpNotifySend, raw); err != nil {
		return fmt.Errorf("connectops-feishu notify-send 失败: %w", err)
	}
	return nil
}

// userFeishuBinding 读 User 对象绑定（显式 id/type、邮箱；feishuNotify=false=显式拒发）。
func (o connectorOutbound) userFeishuBinding(ctx context.Context, user string) (id, typ, email string, err error) {
	if o.Repo == nil {
		return "", "", "", fmt.Errorf("User %q 绑定解析需文档库（装配缺席）", user)
	}
	obj, gerr := o.Repo.Get(ctx, schemelib.KindUser, "global", user)
	if gerr != nil || obj == nil {
		return "", "", "", fmt.Errorf("User %q 不存在（审批绑定主体不在册——显式失败）", user)
	}
	var d userDecl
	if uerr := yaml.Unmarshal(obj.Content, &d); uerr != nil {
		return "", "", "", fmt.Errorf("User %q 原文不可解析: %w", user, uerr)
	}
	if d.Spec.FeishuNotify != nil && !*d.Spec.FeishuNotify {
		return "", "", "", fmt.Errorf("User %q 已关闭飞书通知（feishuNotify=false）——显式失败，不静默丢弃", user)
	}
	id = strings.TrimSpace(d.Spec.FeishuAccountID)
	typ = strings.TrimSpace(d.Spec.FeishuAccountType)
	if typ == "" {
		typ = "open_id"
	}
	if typ == "email" {
		// feishuAccountType=email：id 本身就是邮箱，走 contact-resolve，不把 email 当 receive_id_type。
		return "", "open_id", id, nil
	}
	return id, typ, strings.TrimSpace(d.Spec.Contact.Email), nil
}
