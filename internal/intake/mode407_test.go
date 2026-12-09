package intake

import (
	"context"
	"testing"
)

// TestRouteMode #407 对话三模式（R-UX-16）：入口默认裸对话；显式声明恒优先；纠正词形
// 一句话改判；kind 显式=edit-doc；kind 空=chat-direct（禁止默认挂改文档 session）。
func TestRouteMode(t *testing.T) {
	cases := []struct {
		declared, msg, kind, want string
	}{
		{"", "", "", IntakeModeChatDirect},                        // 缺省=裸对话（零前置假设）
		{"", "今天天气怎么样", "", IntakeModeChatDirect},                 // 自由问答=直接对话
		{"", "帮我提个任务：修登录超时", "", IntakeModeSubmitTask},            // 纠正→任务通路
		{"", "这就是聊天", "", IntakeModeChatDirect},                   // 纠正→直接对话
		{"", "帮我改文档里的相位序列", "", IntakeModeEditDoc},                // 纠正→文档通路
		{"", "", "Proposal", IntakeModeEditDoc},                   // kind 显式=用户已选文档路径
		{"chat-direct", "随便什么", "Proposal", IntakeModeChatDirect}, // 显式声明恒优先
		{"submit-task", "", "", IntakeModeSubmitTask},
		{"edit-doc", "", "", IntakeModeEditDoc},
	}
	for _, c := range cases {
		mode, routed := RouteMode(c.declared, c.msg, c.kind)
		if mode != c.want {
			t.Fatalf("RouteMode(%q,%q,%q)=%q want %q", c.declared, c.msg, c.kind, mode, c.want)
		}
		if routed == "" {
			t.Fatal("路由去向词缺席")
		}
	}
}

// TestTurnChatDirectNoDocSession #407 硬规则：裸对话不建/不改文档会话（禁止默认挂
// Proposal）；既有会话纠正到 chat 后字段零丢失（不丢单不丢稿）。
func TestTurnChatDirectNoDocSession(t *testing.T) {
	eng := NewEngine(loadRealScheme(t), nil, nil, nil)
	if eng == nil {
		t.Fatal("engine nil")
	}
	// 裸对话：kind 空 → chat-direct，零会话挂载
	r1, err := eng.Turn(context.Background(), TurnRequest{Message: "你好，status 是什么意思"})
	if err != nil {
		t.Fatalf("裸对话失败: %v", err)
	}
	if r1.Mode != IntakeModeChatDirect || r1.SessionID != "" {
		t.Fatalf("裸对话应零会话挂载: mode=%s sid=%q", r1.Mode, r1.SessionID)
	}
	// 显式 edit-doc 但 kind 缺 → 问 kind（不默认 Proposal）
	r2, err := eng.Turn(context.Background(), TurnRequest{Message: "改文档", Mode: IntakeModeEditDoc})
	if err != nil {
		t.Fatalf("edit-doc 问询失败: %v", err)
	}
	if r2.Mode != IntakeModeEditDoc || r2.Kind != "" || r2.SessionID != "" {
		t.Fatalf("edit-doc 缺 kind 应问询不建会话: %+v", r2)
	}
	// 既有文档会话纠正到 chat → 会话保留（不丢单不丢稿）
	r3, err := eng.Turn(context.Background(), TurnRequest{Kind: "Proposal", Message: "第一轮"})
	if err != nil {
		t.Fatalf("文档会话建立失败: %v", err)
	}
	r4, err := eng.Turn(context.Background(), TurnRequest{SessionID: r3.SessionID, Kind: "Proposal", Message: "这就是聊天"})
	if err != nil {
		t.Fatalf("纠正轮失败: %v", err)
	}
	if r4.Mode != IntakeModeChatDirect {
		t.Fatalf("纠正应切 chat-direct: %s", r4.Mode)
	}
	if r4.SessionID != r3.SessionID {
		t.Fatalf("既有会话应保留（不丢单不丢稿）: %q vs %q", r4.SessionID, r3.SessionID)
	}
}
