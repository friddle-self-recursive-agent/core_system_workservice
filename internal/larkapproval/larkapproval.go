// Package larkapproval —— 飞书回复直接裁决编排（issue #287：审批飞书化最小闭环）。
//
// 用户令原文（2026-12-06）：「审批是可以让用户回复的。gh 提交功能接受用户回复。比如
// /approve /reject 之类+approve 的 id 快速在飞书实现审批」。
//
// 职责两段（零通道感知——飞书 IM/事件接收由 lark-cli/部署侧装配，依赖方向不反转）：
//  1. 词形解析（Parse）：`/approve <id> [理由]` / `/reject <id> [理由]`；非裁决文本
//     零误伤（不以指令词起头=非裁决，照常忽略——普通聊天不进裁决管线）。
//  2. 裁决编排（Orchestrator.Handle）：id 在册（Lookup）→ 权限（仅绑定人；owner 兜底；
//     皆缺拒绝不猜）→ 重复裁决幂等拒绝（History 最近判定）→ 既有管线（Apply=
//     cored POST /v1/apply fromDraft=true，fieldManager=console:approve|console:reject
//     与 console 审批屏同管线；reasonRef=lark:approve|lark:reject 留源）→ 回执。
//
// 判定主体：飞书回复人 open_id 反查 User（ResolveUser 注入面）——审计落真人词形，
// 不冒充机器人主体。落账词汇与 #286 通知指引同源：id=dedupKey approval-needed 段。
package larkapproval

import (
	"fmt"
	"strings"
)

// 决策动作词汇（飞书回复词形与落账词形同源）。
const (
	ActionApprove = "approve" // /approve → fieldManager=console:approve
	ActionReject  = "reject"  // /reject  → fieldManager=console:reject
)

// 落账溯源约定串（与 apiserver ApproveFieldManager/RejectFieldManager 同值；reasonRef
// 前缀=lark: —— 与 console 审批屏同管线、来源可辨）。
const (
	FieldManagerApprove = "console:approve"
	FieldManagerReject  = "console:reject"
	ReasonRefApprove    = "lark:approve"
	ReasonRefReject     = "lark:reject"
)

// Command 一条解析出的裁决指令（Parse 结果；非裁决文本=nil）。
type Command struct {
	Action string // ActionApprove|ActionReject
	ID     string // 审批 id（词形原样——NormalizeID 归一后再查册）
	Reason string // 理由（可缺省；空=无理由）
}

// Parse 词形解析（非裁决文本零误伤）：行首（允许前导空白）须为 `/approve` 或 `/reject`
// 紧跟空白 + 非空 id 令牌；id 后余文=理由。大小写不敏感（飞书手机端易出大写）；
// 其余一切词形（含 `/approves`、裸 `approve 1`、普通句）=非裁决 → nil。
func Parse(text string) *Command {
	t := strings.TrimSpace(text)
	for _, a := range []string{ActionApprove, ActionReject} {
		head := "/" + a
		if len(t) < len(head) || !strings.EqualFold(t[:len(head)], head) {
			continue
		}
		rest := t[len(head):]
		if rest == "" || !isSpaceByte(rest[0]) {
			continue // `/approves`/`/approveX`=不同词形，零误伤
		}
		rest = strings.TrimSpace(rest)
		// id 令牌：首个空白段（非空裁决必有 id；无 id=词形不全非裁决）。
		id := rest
		reason := ""
		if i := strings.IndexFunc(rest, isSpaceRune); i >= 0 {
			id = strings.TrimSpace(rest[:i])
			reason = strings.TrimSpace(rest[i:])
		}
		if id == "" {
			return nil
		}
		return &Command{Action: a, ID: id, Reason: reason}
	}
	return nil
}

func isSpaceByte(b byte) bool { return b == ' ' || b == '\t' }
func isSpaceRune(r rune) bool { return r == ' ' || r == '\t' }

// NormalizeID 审批 id 归一（词形宽容——同一审批多种可回指词形收敛到对象键）：
//   - `approval-needed:<run>` / 裸 run 号 → 原样交由查册面解析（run 锚词形保留）
//   - `draft:<kind>/<scope>/<name>` → 剥 draft: 前缀（对象键词形）
func NormalizeID(id string) string {
	s := strings.TrimSpace(id)
	s = strings.TrimPrefix(s, "draft:")
	return s
}

// Target 一次裁决的审批锚（查册结果）：对象键 + 绑定主体。
type Target struct {
	Kind     string // 对象种类（Proposal|ConnectorOps——matchingKeyOf 同词汇）
	Scope    string // 对象 scope
	Name     string // 对象名
	Assignee string // 审批绑定用户（空=未绑定——owner 兜底/皆缺拒绝不猜）
}

// ObjKey 对象键（approval_log obj 同词汇）。
func (t Target) ObjKey() string { return t.Kind + "/" + t.Scope + "/" + t.Name }

// Reply 裁决回执（飞书侧回一条确认；OK=false 携拒绝原因）。
type Reply struct {
	OK      bool   // 裁决是否成立（含落账成功）
	Message string // 回执文案（人话；空=非裁决零回执）
}

// Orchestrator 裁决编排（零通道零存储——查册/主体反查/历史/落账全部注入，单测可断）。
type Orchestrator struct {
	// Lookup id 在册查册（miss=拒绝「不在册」不猜）。入参=NormalizeID 后的词形。
	Lookup func(id string) (Target, bool)
	// ResolveUser 飞书回复人 open_id → User 名（判定主体；miss=拒绝「主体不明」不猜）。
	ResolveUser func(openID string) (string, bool)
	// History 该对象最近一次既有判定（重复裁决幂等判据；found=false=无判定记录）。
	History func(objKey string) (decision, judgedBy string, found bool)
	// Apply 既有裁决管线落账（cored POST /v1/apply fromDraft=true——console 审批屏同管线）。
	Apply func(req ApplyRequest) error
	// Owner owner 兜底主体（装配声明；对象未绑定 assignee 时仅此人可裁决；空=无兜底）。
	Owner string
}

// ApplyRequest 一次裁决落账请求（ApplyFunc 注入面——lark-cli 侧映射为 POST /v1/apply）。
type ApplyRequest struct {
	Kind         string // 对象种类
	Scope        string // 对象 scope
	Name         string // 对象名
	FieldManager string // console:approve|console:reject（判定识别键）
	ReasonRef    string // lark:approve|lark:reject（+理由原文回指）
	Subject      string // 判定主体 User 名（飞书回复人反查结果）
}

// Handle 一条飞书回复的裁决编排全链（非裁决词形=零回执零副作用——普通聊天零误伤）。
func (o *Orchestrator) Handle(fromOpenID, text string) Reply {
	cmd := Parse(text)
	if cmd == nil {
		return Reply{OK: false, Message: ""} // 非裁决：不回执、不落账、零误伤
	}
	if o.Lookup == nil || o.ResolveUser == nil || o.Apply == nil {
		return Reply{OK: false, Message: "裁决编排未接线（查册/主体反查/落账注入缺席）"}
	}
	id := NormalizeID(cmd.ID)
	// ① id 在册（miss=拒绝不猜——不发明对象键）。
	target, ok := o.Lookup(id)
	if !ok || target.Kind == "" {
		return Reply{OK: false, Message: fmt.Sprintf("审批 %s 不在册（已收敛/不存在，不猜）", id)}
	}
	// ② 判定主体：飞书回复人 open_id 反查 User（miss=拒绝——主体不明不落账）。
	user, ok := o.ResolveUser(fromOpenID)
	if !ok || user == "" {
		return Reply{OK: false, Message: "回复人无法反查到 User（判定主体不明，不落账）"}
	}
	// ③ 权限：仅审批绑定人；对象未绑定时 owner 兜底；皆缺=拒绝不猜（issue #287 需求 3）。
	switch {
	case target.Assignee != "":
		if user != target.Assignee {
			return Reply{OK: false, Message: fmt.Sprintf("拒绝：审批 %s 绑定给 %s，回复人 %s 无权裁决", id, target.Assignee, user)}
		}
	case o.Owner != "":
		if user != o.Owner {
			return Reply{OK: false, Message: fmt.Sprintf("拒绝：审批 %s 未绑定人，仅 owner %s 可兜底裁决，回复人 %s 无权", id, o.Owner, user)}
		}
	default:
		return Reply{OK: false, Message: fmt.Sprintf("拒绝：审批 %s 未绑定人且无 owner 兜底（皆缺拒绝不猜）", id)}
	}
	// ④ 重复裁决幂等拒绝（issue #287 验收：重复裁决幂等——既有判定在先=不再改判）。
	if o.History != nil {
		if decision, judgedBy, found := o.History(target.ObjKey()); found {
			return Reply{OK: false, Message: fmt.Sprintf("幂等拒绝：审批 %s 已由 %s 判定 %s，不改判", id, judgedBy, decision)}
		}
	}
	// ⑤ 既有管线落账（console:approve|console:reject + lark: 溯源——审批屏同管线）。
	fm, rr := FieldManagerApprove, ReasonRefApprove
	if cmd.Action == ActionReject {
		fm, rr = FieldManagerReject, ReasonRefReject
	}
	if cmd.Reason != "" {
		rr = rr + ":" + cmd.Reason // 理由原文随 reasonRef 留痕（审计可回指）
	}
	req := ApplyRequest{Kind: target.Kind, Scope: target.Scope, Name: target.Name,
		FieldManager: fm, ReasonRef: rr, Subject: user}
	if err := o.Apply(req); err != nil {
		return Reply{OK: false, Message: fmt.Sprintf("裁决落账失败（%v）——可重试，状态未变", err)}
	}
	// ⑥ 回执（已批准/已驳回 + 溯源留痕词形）。
	verb := "已批准"
	if cmd.Action == ActionReject {
		verb = "已驳回"
	}
	return Reply{OK: true, Message: fmt.Sprintf("%s %s（%s，判定人 %s，留痕 reasonRef=%s）", verb, id, target.ObjKey(), user, rr)}
}
