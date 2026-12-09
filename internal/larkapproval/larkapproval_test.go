// larkapproval_test.go —— issue #287 验收单测：词形解析（非裁决零误伤）/编排全链
// （在册→权限→幂等→落账→回执）/权限拒绝（非绑定人/主体不明/皆缺不猜）。
package larkapproval

import (
	"fmt"
	"testing"
)

// TestParse 词形解析：接受词形全收；非裁决词形零误伤（普通聊天/近似词形不进裁决）。
func TestParse(t *testing.T) {
	ok := []struct {
		in, action, id, reason string
	}{
		{"/approve 42", ActionApprove, "42", ""},
		{"/approve 42 理由如下", ActionApprove, "42", "理由如下"},
		{"/reject draft:Proposal/global/p-1", ActionReject, "draft:Proposal/global/p-1", ""},
		{"/reject approval-needed:284 拒，风险过高", ActionReject, "approval-needed:284", "拒，风险过高"},
		{"  /Approve 7 走起", ActionApprove, "7", "走起"}, // 前导空白+大小写宽容
	}
	for _, c := range ok {
		cmd := Parse(c.in)
		if cmd == nil {
			t.Fatalf("%q 应解析为裁决", c.in)
		}
		if cmd.Action != c.action || cmd.ID != c.id || cmd.Reason != c.reason {
			t.Fatalf("%q 解析词形不符: %+v", c.in, cmd)
		}
	}
	miss := []string{
		"", "hello",
		"approve 42",             // 无斜杠=普通句（零误伤）
		"/approve",               // 无 id=词形不全
		"/approves 42",           // 近似词形不误伤
		"请 /approve 42 一下谢谢",    // 非行首（中缀提及不触发——飞书里转发/引用场景）
		"/approve  42 多空格后 id=42", // 双空白仍可（TrimSpace 兜住）——不在此列
	}
	for _, c := range miss[:len(miss)-1] {
		if Parse(c) != nil {
			t.Fatalf("%q 应判非裁决（零误伤）", c)
		}
	}
}

// testOrch 在册+权限+落账全通的编排桩（各用例按需覆盖注入面）。
func testOrch(applied *[]ApplyRequest) *Orchestrator {
	return &Orchestrator{
		Lookup: func(id string) (Target, bool) {
			if id == "42" {
				return Target{Kind: "Proposal", Scope: "global", Name: "p-1", Assignee: "friddle"}, true
			}
			if id == "unbound" {
				return Target{Kind: "ConnectorOps", Scope: "global", Name: "probe"}, true
			}
			return Target{}, false
		},
		ResolveUser: func(openID string) (string, bool) {
			if openID == "ou-owner" {
				return "friddle", true
			}
			if openID == "ou-other" {
				return "alice", true
			}
			return "", false
		},
		History: func(string) (string, string, bool) { return "", "", false },
		Apply: func(req ApplyRequest) error {
			if applied != nil {
				*applied = append(*applied, req)
			}
			return nil
		},
		Owner: "friddle",
	}
}

// TestHandleApprove 全链：在册+绑定人回复 → 落账（console:approve + lark:approve + 主体）+ 批准回执。
func TestHandleApprove(t *testing.T) {
	var applied []ApplyRequest
	o := testOrch(&applied)
	r := o.Handle("ou-owner", "/approve 42 风险可控")
	if !r.OK || r.Message == "" {
		t.Fatalf("应批准并回执: %+v", r)
	}
	if len(applied) != 1 {
		t.Fatalf("应落账一次: %+v", applied)
	}
	req := applied[0]
	if req.Kind != "Proposal" || req.Name != "p-1" || req.FieldManager != FieldManagerApprove ||
		req.ReasonRef != ReasonRefApprove+":风险可控" || req.Subject != "friddle" {
		t.Fatalf("落账词形不符（与 console 审批屏同管线 + lark 溯源）: %+v", req)
	}
}

// TestHandleReject 驳回词形对称（console:reject + lark:reject）。
func TestHandleReject(t *testing.T) {
	var applied []ApplyRequest
	o := testOrch(&applied)
	r := o.Handle("ou-owner", "/reject 42")
	if !r.OK {
		t.Fatalf("应驳回: %+v", r)
	}
	if applied[0].FieldManager != FieldManagerReject || applied[0].ReasonRef != ReasonRefReject {
		t.Fatalf("驳回落账词形不符: %+v", applied[0])
	}
}

// TestHandlePermissionDenied 权限拒绝三面：非绑定人 / 主体不明（open_id 反查缺席）/ 皆缺不猜。
func TestHandlePermissionDenied(t *testing.T) {
	var applied []ApplyRequest
	o := testOrch(&applied)
	// ① 非绑定人：绑定给 friddle，alice 回复 → 拒绝且零落账。
	r := o.Handle("ou-other", "/approve 42")
	if r.OK || applied != nil {
		t.Fatalf("非绑定人应拒绝且零落账: %+v %+v", r, applied)
	}
	// ② 主体不明：open_id 反查不到 User → 拒绝不落账。
	r = o.Handle("ou-unknown", "/approve 42")
	if r.OK || applied != nil {
		t.Fatalf("主体不明应拒绝: %+v", r)
	}
	// ③ 皆缺不猜：对象未绑定人 ∧ 编排无 owner → 拒绝。
	o2 := testOrch(&applied)
	o2.Owner = ""
	r = o2.Handle("ou-owner", "/approve unbound")
	if r.OK || applied != nil {
		t.Fatalf("未绑定且无 owner 兜底应拒绝（不猜）: %+v", r)
	}
	// ④ owner 兜底：未绑定对象 + owner 本人 → 放行。
	o3 := testOrch(&applied)
	r = o3.Handle("ou-owner", "/approve unbound")
	if !r.OK || len(applied) != 1 {
		t.Fatalf("owner 兜底应放行: %+v %+v", r, applied)
	}
}

// TestHandleIdempotent 重复裁决幂等拒绝：既有判定在先 → 不再落账、不改判。
func TestHandleIdempotent(t *testing.T) {
	var applied []ApplyRequest
	o := testOrch(&applied)
	o.History = func(objKey string) (string, string, bool) {
		return "granted", "friddle", true
	}
	r := o.Handle("ou-owner", "/approve 42")
	if r.OK || applied != nil {
		t.Fatalf("重复裁决应幂等拒绝: %+v", r)
	}
	if r.Message == "" {
		t.Fatal("幂等拒绝应有回执文案")
	}
}

// TestHandleLookupMiss id 不在册：拒绝不猜（不发明对象键、零落账）。
func TestHandleLookupMiss(t *testing.T) {
	var applied []ApplyRequest
	o := testOrch(&applied)
	r := o.Handle("ou-owner", "/approve 999")
	if r.OK || applied != nil {
		t.Fatalf("不在册应拒绝: %+v", r)
	}
}

// TestHandleApplyFail 落账失败：回执失败文案（可重试、状态未变）、不冒充成功。
func TestHandleApplyFail(t *testing.T) {
	o := testOrch(nil)
	o.Apply = func(ApplyRequest) error { return fmt.Errorf("cored 不可达") }
	r := o.Handle("ou-owner", "/approve 42")
	if r.OK || r.Message == "" {
		t.Fatalf("落账失败应回执失败: %+v", r)
	}
}

// TestHandleNonDecision 非裁决文本零误伤：零回执零副作用（普通聊天不进管线）。
func TestHandleNonDecision(t *testing.T) {
	var applied []ApplyRequest
	o := testOrch(&applied)
	for _, text := range []string{"早上好", "approve 42", "请看 /approve 42 的说明"} {
		if r := o.Handle("ou-owner", text); r.Message != "" || applied != nil {
			t.Fatalf("非裁决 %q 应零回执零副作用: %+v", text, r)
		}
	}
}
