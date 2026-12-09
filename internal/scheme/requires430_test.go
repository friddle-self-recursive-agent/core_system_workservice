// requires430_test.go —— #430 requires remote 型：词形准入 / ssh 探活 / offline 词形 /
// 结构化 gap 动作。
package scheme

import (
	"net"
	"strings"
	"testing"
	"time"
)

func TestValidateRequiresRemote(t *testing.T) {
	ok := []RequireDecl{{Type: RequireTypeRemote, Name: "n77", Endpoint: "ssh://friddle@10.10.32.77"}}
	if err := ValidateRequires(ok); err != nil {
		t.Fatalf("合法 remote 依赖应过，got %v", err)
	}
	if err := ValidateRequires([]RequireDecl{{Type: RequireTypeRemote}}); err == nil || !strings.Contains(err.Error(), "缺 name") {
		t.Fatalf("缺 name 应拒绝，got %v", err)
	}
	if err := ValidateRequires([]RequireDecl{{Type: RequireTypeRemote, Name: "n77", Endpoint: "10.10.32.77"}}); err == nil || !strings.Contains(err.Error(), "ssh://") {
		t.Fatalf("endpoint 非 ssh 词形应拒绝，got %v", err)
	}
	// 未知 type 依旧 fail-closed（词表扩展后仍闭合）。
	err := ValidateRequires([]RequireDecl{{Type: "teleport", Name: "x"}})
	if err == nil || !strings.Contains(err.Error(), "remote") {
		t.Fatalf("未知 type 应拒绝且词表可见，got %v", err)
	}
}

func TestProbeRequiresRemote(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("本机无法起 TCP listener: %v", err)
	}
	defer ln.Close()
	port := ln.Addr().(*net.TCPAddr).Port
	ep := "ssh://tester@127.0.0.1:" + itoa(port)

	// ① 声明 endpoint，端口可达=healthy。
	rs := []RequireDecl{{Type: RequireTypeRemote, Name: "n77", Endpoint: ep}}
	blocking, advisory := ProbeRequires(rs, HostProbe{})
	if len(blocking) != 0 || len(advisory) != 0 {
		t.Fatalf("可达=healthy，got blocking=%v advisory=%v", blocking, advisory)
	}
	// ② 端点解析器注入（声明无 endpoint——Provider 读面解析）。
	rs = []RequireDecl{{Type: RequireTypeRemote, Name: "n77"}}
	blocking, _ = ProbeRequires(rs, HostProbe{MachineEndpoint: func(name string) (string, bool) {
		if name != "n77" {
			t.Fatalf("解析器入参错: %q", name)
		}
		return ep, true
	}})
	if len(blocking) != 0 {
		t.Fatalf("解析命中可达端点应 healthy: %v", blocking)
	}
	// ③ Provider 不在册/缺 endpoint=阻塞。
	blocking, _ = ProbeRequires(rs, HostProbe{MachineEndpoint: func(string) (string, bool) { return "", false }})
	if len(blocking) != 1 || !strings.Contains(blocking[0], "不在册或缺 endpoint") {
		t.Fatalf("不在册应阻塞，got %v", blocking)
	}
	// ④ 解析器缺席=提示不阻塞（不误杀）。
	blocking, advisory = ProbeRequires(rs, HostProbe{})
	if len(blocking) != 0 || len(advisory) != 1 {
		t.Fatalf("解析器缺席应只提示: blocking=%v advisory=%v", blocking, advisory)
	}
	// ⑤ 不通=阻塞且带 machine-offline 词形（无自动续跑）。
	blocking, _ = ProbeRequires([]RequireDecl{{Type: RequireTypeRemote, Name: "n77", Endpoint: "ssh://127.0.0.1:1"}}, HostProbe{})
	if len(blocking) != 1 || !strings.Contains(blocking[0], FailureMachineOffline) {
		t.Fatalf("不通应阻塞并带 offline 词形，got %v", blocking)
	}
	// ⑥ level=optional 只记录不阻塞。
	blocking, _ = ProbeRequires([]RequireDecl{{Type: RequireTypeRemote, Name: "n77", Endpoint: "ssh://127.0.0.1:1", Level: RequireLevelOptional}}, HostProbe{})
	if len(blocking) != 0 {
		t.Fatalf("optional 不应阻塞，got %v", blocking)
	}
}

func TestRequireGapsRemote(t *testing.T) {
	rs := []RequireDecl{{Type: RequireTypeRemote, Name: "n77", Endpoint: "ssh://127.0.0.1:1"}}
	gaps := RequireGaps(rs, HostProbe{})
	if len(gaps) != 1 {
		t.Fatalf("应有 1 项 gap，got %+v", gaps)
	}
	if gaps[0].Action != GapActionProbeMachine || gaps[0].Name != "n77" {
		t.Fatalf("gap 动作词错: %+v", gaps[0])
	}
	_ = time.Second
}
