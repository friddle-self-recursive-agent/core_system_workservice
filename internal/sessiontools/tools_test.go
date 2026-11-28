package sessiontools

import (
	"testing"
)

// TestChatProfileZeroExecOps 判据「chat 会话工具面零执行 ops（机械可测）」：
// chat 档可见工具逐条断言 kind=read，且执行类工具名全部被闸拒。
func TestChatProfileZeroExecOps(t *testing.T) {
	vis := VisibleTools(ProfileChat)
	if len(vis) == 0 {
		t.Fatal("chat 档只读工具集不应为空（零执行 ≠ 零工具）")
	}
	for _, tool := range vis {
		if tool.Kind != KindRead {
			t.Fatalf("chat 档混入执行 op: %s(%s)", tool.Name, tool.Kind)
		}
	}
	if ops := ChatExecOps(); len(ops) != 0 {
		t.Fatalf("chat 档执行 ops 应为空，实得 %v", ops)
	}
	for _, et := range ExecTools() {
		if Allowed(ProfileChat, et.Name) {
			t.Fatalf("chat 档不应允许执行 op: %s", et.Name)
		}
	}
}

// TestGlobalReadOnlyCatalog 只读目录覆盖 session.md §3 三路注入的查询面。
func TestGlobalReadOnlyCatalog(t *testing.T) {
	for _, name := range []string{
		"servicedesc.list", "interface.list", "context.find", "context.pack",
		"context.expand", "status.read", "event.read", "run.read",
	} {
		if !Allowed(ProfileChat, name) {
			t.Errorf("chat 档缺只读工具: %s", name)
		}
		if !Allowed(ProfileHeadless, name) {
			t.Errorf("headless 档也应含只读工具: %s", name)
		}
	}
}

// TestHeadlessProfileAllowsExec headless 档=只读+执行（命令都在 workflow agent 节点执行）。
func TestHeadlessProfileAllowsExec(t *testing.T) {
	for _, et := range ExecTools() {
		if !Allowed(ProfileHeadless, et.Name) {
			t.Errorf("headless 档应允许执行 op: %s", et.Name)
		}
	}
	if len(VisibleTools(ProfileHeadless)) <= len(VisibleTools(ProfileChat)) {
		t.Fatal("headless 档工具集应严格大于 chat 档（多出执行类）")
	}
}

// TestGateBatch 批量过闸：chat 档遇执行 op 机械拦下（denied 可见），headless 全放行。
func TestGateBatch(t *testing.T) {
	names := []string{"context.find", "git.clone", "build.run", "status.read"}
	chat := Gate(ProfileChat, names)
	if chat.OK || len(chat.Denied) != 2 || chat.Denied[0] != "git.clone" || chat.Denied[1] != "build.run" {
		t.Fatalf("chat 批量过闸结果不符: %+v", chat)
	}
	headless := Gate(ProfileHeadless, names)
	if !headless.OK || len(headless.Denied) != 0 || len(headless.Allowed) != 4 {
		t.Fatalf("headless 批量过闸结果不符: %+v", headless)
	}
}

// TestUnknownProfileFailClosed 未知档=空集（不冒充 chat 权限、不放大执行权限）。
func TestUnknownProfileFailClosed(t *testing.T) {
	if ValidProfile("bogus") {
		t.Fatal("未知档不应合法")
	}
	if len(VisibleTools("bogus")) != 0 {
		t.Fatal("未知档可见工具集必须为空")
	}
	if Allowed("bogus", "context.find") || Allowed("bogus", "git.clone") {
		t.Fatal("未知档一律拒")
	}
	if g := Gate("bogus", []string{"context.find"}); g.OK || len(g.Allowed) != 0 {
		t.Fatalf("未知档批量过闸应全拒: %+v", g)
	}
}

// TestCatalogImmutable 目录副本不可被外部改动（单一真相源不被污染）。
func TestCatalogImmutable(t *testing.T) {
	vis := VisibleTools(ProfileChat)
	vis[0].Name = "tampered"
	if !Allowed(ProfileChat, "servicedesc.list") || Allowed(ProfileChat, "tampered") {
		t.Fatal("目录被外部改动污染")
	}
}
