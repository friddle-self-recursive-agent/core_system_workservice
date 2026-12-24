// approve.go —— lark-cli approve/reject 子命令（issue #287：飞书回复裁决的 CLI 入口）。
//
// 形态：lark-cli approve <审批id> [理由...] [--from-open-id <openid>]
//
//	lark-cli reject  <审批id> [理由...] [--from-open-id <openid>]
//
// 编排走 internal/larkapproval Orchestrator（形态解析/在册/权限/幂等/入库/回执全链），
// 入库经 cored POST /v1/apply fromDraft=true——与 console 审批屏同管线
// （fieldManager=console:approve|console:reject，reasonRef=lark:approve|lark:reject，
// subject=飞书回复人 open_id 反查 User）。飞书事件接收侧（机器人收回复）以此命令为
// 执行面——部署侧事件接收器接线（lark-cli event consume → 本命令）为部署环境轮。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/url"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/larkapproval"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// httpDoCtx GET 请求（复用既有 httpDo 有界读面；非 2xx=显式错误）。
func httpDoCtx(ctx context.Context, method, url string) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, nil)
	if err != nil {
		return nil, err
	}
	return httpDo(req)
}

// httpDoBody 携体请求（POST /v1/apply；非 2xx=显式错误——apply 拒绝形态随回执）。
func httpDoBody(ctx context.Context, method, url string, body []byte) ([]byte, error) {
	req, err := http.NewRequestWithContext(ctx, method, url, bytes.NewReader(body))
	if err != nil {
		return nil, err
	}
	req.Header.Set("Content-Type", "application/json")
	return httpDo(req)
}

// approveOpts approve/reject 子命令旗标（cored 地址沿用全局 --cored）。
type approveOpts struct {
	fromOpenID string // 飞书回复人 open_id（判定主体反查锚）
	owner      string // owner 兜底主体 User 名（对象未绑定人时的裁决人）
	subjectRol string // 主体角色断言（缺省 role/global/admin——与 user-bind 同约定）
}

// runApprove 裁决子命令入口（op=approve|reject；args=[id, 理由...]）。
// exit 口径与 ops 信封同款恒 0：业务失败以 stdout ok=false 表达（契约口径）。
func runApprove(ctx context.Context, op string, args []string, o approveOpts, cored string) {
	action := larkapproval.ActionApprove
	if op == "reject" {
		action = larkapproval.ActionReject
	}
	if len(args) == 0 || strings.TrimSpace(args[0]) == "" {
		emitErr(fmt.Errorf("缺审批 id（形态: lark-cli %s <审批id> [理由...]）", op))
		return
	}
	text := "/" + action + " " + strings.TrimSpace(strings.Join(args, " "))
	text = strings.ReplaceAll(text, "\n", " ") // 理由可含空白；换行折断为单行形态
	orch := &larkapproval.Orchestrator{
		Lookup:      coredLookup(ctx, cored),
		ResolveUser: coredResolveUser(ctx, cored),
		History:     coredHistory(ctx, cored),
		Apply:       coredApply(ctx, cored, o.subjectRol),
		Owner:       o.owner,
	}
	rep := orch.Handle(o.fromOpenID, text)
	emitOK(map[string]any{"ok": rep.OK, "message": rep.Message, "action": action})
}

// coredLookup id 在册查册（cored 查询面装配）：
//   - 对象键形态（含 /，剥 draft: 前缀）→ GET /v1/objects/{kind}/{name} 在册验证；
//   - run 锚形态（approval-needed:<run> / 裸 run 号）→ GET /v1/inbox：事件侧 run 深链
//     在册 ∧ pending 批准投影唯一 → 映射为该投影对象键；多 pending=歧义拒绝不猜。
//
// assignee 取批准投影绑定主体（权限判据——仅绑定人有效；空=未绑定，owner 兜底）。
func coredLookup(ctx context.Context, cored string) func(string) (larkapproval.Target, bool) {
	return func(id string) (larkapproval.Target, bool) {
		if strings.Contains(id, "/") {
			parts := strings.SplitN(id, "/", 3)
			if len(parts) != 3 {
				return larkapproval.Target{}, false
			}
			t := larkapproval.Target{Kind: parts[0], Scope: parts[1], Name: parts[2]}
			if _, err := httpDoCtx(ctx, http.MethodGet, fmt.Sprintf("%s/v1/objects/%s/%s", cored, t.Kind, t.Name)); err != nil {
				return larkapproval.Target{}, false // 不在册/读面缺席=拒绝不猜
			}
			return t, true
		}
		// run 锚形态：inbox 批准投影行集映射。
		raw, err := httpDoCtx(ctx, http.MethodGet, cored+"/v1/inbox")
		if err != nil {
			return larkapproval.Target{}, false
		}
		var inbox struct {
			Approvals struct {
				Records []struct {
					Kind      string `json:"kind"`
					Workflow  string `json:"workflow"`
					Scope     string `json:"scope"`
					Connector string `json:"connector"`
					Proposal  string `json:"proposal"`
					State     string `json:"state"`
					Assignee  string `json:"assignee"`
				} `json:"records"`
			} `json:"approvals"`
		}
		if json.Unmarshal(raw, &inbox) != nil {
			return larkapproval.Target{}, false
		}
		var pending []larkapproval.Target
		for _, r := range inbox.Approvals.Records {
			if r.State != "pending" {
				continue
			}
			kind, name := r.Kind, r.Proposal
			if r.Proposal == "" {
				kind, name = schemelib.KindConnectorOps, r.Connector // matchingKeyOf 同词汇（骨架对象键）
			}
			if kind == "" || name == "" {
				continue
			}
			pending = append(pending, larkapproval.Target{Kind: kind, Scope: r.Scope,
				Name: name, Assignee: r.Assignee})
		}
		if len(pending) != 1 {
			return larkapproval.Target{}, false // 0=无待批；>1=run→投影映射歧义，拒绝不猜
		}
		return pending[0], true
	}
}

// coredResolveUser 飞书回复人 open_id → User 名（GET /v1/objects/User 反查
// spec.feishuAccountId——判定主体=真人形态，审计）。
func coredResolveUser(ctx context.Context, cored string) func(string) (string, bool) {
	return func(openID string) (string, bool) {
		if strings.TrimSpace(openID) == "" {
			return "", false
		}
		raw, err := httpDoCtx(ctx, http.MethodGet, cored+"/v1/objects/User")
		if err != nil {
			return "", false
		}
		var list struct {
			Objects []struct {
				Name    string `json:"name"`
				Content string `json:"content"`
			} `json:"objects"`
		}
		if json.Unmarshal(raw, &list) != nil {
			return "", false
		}
		for _, ob := range list.Objects {
			var d struct {
				Spec struct {
					FeishuAccountID string `yaml:"feishuAccountId"`
				} `yaml:"spec"`
			}
			if yaml.Unmarshal([]byte(ob.Content), &d) != nil {
				continue
			}
			if d.Spec.FeishuAccountID == openID {
				return ob.Name, true
			}
		}
		return "", false
	}
}

// coredHistory 对象最近既有判定（GET /v1/approvals?obj=<key>&limit=1——重复裁决幂等判据）。
func coredHistory(ctx context.Context, cored string) func(string) (string, string, bool) {
	return func(objKey string) (string, string, bool) {
		raw, err := httpDoCtx(ctx, http.MethodGet,
			fmt.Sprintf("%s/v1/approvals?obj=%s&limit=1", cored, url.QueryEscape(objKey)))
		if err != nil {
			return "", "", false
		}
		var res struct {
			Items []struct {
				Decision string `json:"decision"`
				JudgedBy string `json:"judgedBy"`
			} `json:"items"`
		}
		if json.Unmarshal(raw, &res) != nil || len(res.Items) == 0 {
			return "", "", false
		}
		return res.Items[0].Decision, res.Items[0].JudgedBy, true
	}
}

// coredApply 入库（POST /v1/apply fromDraft=true——console 审批屏同管线；零 content/rv，
// 差异以草稿缓存为准）。subject=飞书回复人 User + 角色断言（与 user-bind 同约定缺省
// role/global/admin——权限只由文档面 Role 对象授予）。
func coredApply(ctx context.Context, cored, subjectRol string) func(larkapproval.ApplyRequest) error {
	return func(req larkapproval.ApplyRequest) error {
		roles := strings.TrimSpace(subjectRol)
		if roles == "" {
			roles = "role/global/admin"
		}
		body := map[string]any{
			"kind": req.Kind, "scope": req.Scope, "name": req.Name,
			"fromDraft":    true, // issue #287：经 cored POST /v1/apply fromDraft=true（审批屏同管线）
			"fieldManager": req.FieldManager, "reasonRef": req.ReasonRef,
			"subject": map[string]any{"user": req.Subject, "roles": []string{roles}},
		}
		buf, err := json.Marshal(body)
		if err != nil {
			return err
		}
		out, err := httpDoBody(ctx, http.MethodPost, cored+"/v1/apply", buf)
		if err != nil {
			return err
		}
		var res struct {
			Error string `json:"error"`
			RV    int64  `json:"rv"`
		}
		if json.Unmarshal(out, &res) != nil {
			return fmt.Errorf("apply 回执不可解析")
		}
		if res.Error != "" {
			return fmt.Errorf("apply 拒绝: %s", res.Error)
		}
		return nil
	}
}
