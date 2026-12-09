// provider_machine_test.go —— #430 machine 子类型声明面单测：
// 解析（ParseProviderMachineDecl）/ 准入（ValidateProviderSubtypeSpec——未知 type
// fail-closed、明文 secretRef 拒绝）/ ssh 端点词形 / remote 引用校验 / offline 词形。
package scheme

import (
	"net"
	"strings"
	"testing"
	"time"
)

const machineProviderYAML = `apiVersion: core/v1
kind: Provider
metadata: {name: n77, scope: global}
spec:
  type: machine
  endpoint: ssh://friddle@10.10.32.77
  labels: {role: worker}
  auth: {secretRef: "secret:machine/b-token"}
  daemon: {mode: pull, spool: 100MB}
`

func TestParseProviderMachineDecl(t *testing.T) {
	decl, ok := ParseProviderMachineDecl([]byte(machineProviderYAML))
	if !ok {
		t.Fatal("machine Provider 解析失败——声明面缺席")
	}
	if decl.Subtype != ProviderSubtypeMachine || decl.Endpoint != "ssh://friddle@10.10.32.77" {
		t.Fatalf("投影错: %+v", decl)
	}
	if decl.Auth.SecretRef != "secret:machine/b-token" || decl.Labels["role"] != "worker" {
		t.Fatalf("auth/labels 投影错: %+v", decl)
	}
	if decl.Daemon == nil || decl.Daemon.Mode != "pull" {
		t.Fatalf("daemon 投影错: %+v", decl.Daemon)
	}
	// 非 machine 声明（LLM 账号包）=ok=false（零投影不冒充）。
	if _, ok := ParseProviderMachineDecl([]byte("apiVersion: core/v1\nkind: Provider\nmetadata: {name: x}\nspec: {kind: openai}\n")); ok {
		t.Fatal("openai 子类型不应投影为 machine 声明")
	}
}

func TestValidateProviderSubtypeSpec_FailClosedUnknownType(t *testing.T) {
	err := ValidateProviderSubtypeSpec(map[string]any{"type": "gpu-machine"})
	if err == nil || !strings.Contains(err.Error(), "不在注册表") {
		t.Fatalf("未知 type 应 fail-closed，got %v", err)
	}
	// 注册后可解析（P3 扩展点——词形可见而非静默）。
	RegisterProviderSubtype("gpu-machine")
	if err := ValidateProviderSubtypeSpec(map[string]any{"type": "gpu-machine"}); err != nil {
		t.Fatalf("注册后的自定义子类型应可解析，got %v", err)
	}
	// 既有子类型词（存量 Provider kind: openai）零翻转。
	if err := ValidateProviderSubtypeSpec(map[string]any{"kind": "openai"}); err != nil {
		t.Fatalf("存量 kind 词形不应被拦，got %v", err)
	}
	// 双声明不一致=显式错误。
	if err := ValidateProviderSubtypeSpec(map[string]any{"type": "machine", "kind": "openai"}); err == nil {
		t.Fatal("type/kind 双声明不一致应拒绝")
	}
}

func TestValidateProviderSubtypeSpec_MachineShape(t *testing.T) {
	if err := ValidateProviderSubtypeSpec(map[string]any{"type": "machine", "endpoint": "ssh://friddle@10.10.32.77"}); err != nil {
		t.Fatalf("合法 machine 声明应过闸，got %v", err)
	}
	if err := ValidateProviderSubtypeSpec(map[string]any{"type": "machine", "endpoint": "10.10.32.77"}); err == nil || !strings.Contains(err.Error(), "ssh://") {
		t.Fatalf("非 ssh:// 端点应拒绝，got %v", err)
	}
	err := ValidateProviderSubtypeSpec(map[string]any{"type": "machine", "endpoint": "ssh://h", "auth": map[string]any{"secretRef": "b-token-plaintext"}})
	if err == nil || !strings.Contains(err.Error(), "引用式取值") {
		t.Fatalf("明文 secretRef 应被前缀闸拒绝，got %v", err)
	}
	if err := ValidateProviderSubtypeSpec(map[string]any{"type": "machine", "endpoint": "ssh://h", "daemon": map[string]any{"mode": "yolo"}}); err == nil || !strings.Contains(err.Error(), "pull|push") {
		t.Fatalf("daemon.mode 非法词应拒绝，got %v", err)
	}
}

func TestParseSSHEndpoint(t *testing.T) {
	cases := []struct {
		in         string
		user, host string
		port       int
		wantErr    bool
	}{
		{"ssh://friddle@10.10.32.77", "friddle", "10.10.32.77", 22, false},
		{"ssh://10.10.32.77", "", "10.10.32.77", 22, false},
		{"ssh://root@h.local:2222", "root", "h.local", 2222, false},
		{"10.10.32.77", "", "", 0, true},
		{"ssh://", "", "", 0, true},
		{"ssh://h:99999", "", "", 0, true},
	}
	for _, c := range cases {
		ep, err := ParseSSHEndpoint(c.in)
		if c.wantErr {
			if err == nil {
				t.Fatalf("%q 应解析失败", c.in)
			}
			continue
		}
		if err != nil || ep.User != c.user || ep.Host != c.host || ep.Port != c.port {
			t.Fatalf("%q → (%+v,%v)，want (%s,%s,%d)", c.in, ep, err, c.user, c.host, c.port)
		}
	}
}

func TestProbeSSH_TCPListener(t *testing.T) {
	ln, err := net.Listen("tcp", "127.0.0.1:0")
	if err != nil {
		t.Skipf("本机无法起 TCP listener: %v", err)
	}
	defer ln.Close()
	addr := ln.Addr().(*net.TCPAddr)
	ep := "ssh://tester@127.0.0.1:" + itoa(addr.Port)
	if err := ProbeSSH(ep, time.Second, nil); err != nil {
		t.Fatalf("可达端口应 healthy，got %v", err)
	}
	// 不可达端口=探活失败（machine-offline 判据）。
	if err := ProbeSSH("ssh://127.0.0.1:1", 300*time.Millisecond, nil); err == nil {
		t.Fatal("不可达端口应探活失败")
	}
	// 注入 dial（不真连）。
	if err := ProbeSSH("ssh://h", time.Second, func(network, addr string, d time.Duration) (net.Conn, error) {
		return nil, errDialStub
	}); err == nil || !strings.Contains(err.Error(), "ssh 探活") {
		t.Fatalf("注入 dial 失败应透出探活词形，got %v", err)
	}
}

var errDialStub = &net.OpError{Op: "dial", Err: errStub{}}

type errStub struct{}

func (errStub) Error() string { return "stub dial failure" }

func itoa(n int) string {
	if n == 0 {
		return "0"
	}
	var b []byte
	for n > 0 {
		b = append([]byte{byte('0' + n%10)}, b...)
		n /= 10
	}
	return string(b)
}

func TestValidateRemoteRefs(t *testing.T) {
	refs := []RemoteRef{{Provider: "n77"}}
	// 解析器缺席=词形过（不误杀）。
	if err := ValidateRemoteRefs(refs, nil); err != nil {
		t.Fatalf("lookup 缺席应放行，got %v", err)
	}
	// 指向不存在 Provider=拒绝。
	err := ValidateRemoteRefs(refs, func(string) (string, bool) { return "", false })
	if err == nil || !strings.Contains(err.Error(), "不在册") {
		t.Fatalf("指向缺席 Provider 应拒绝，got %v", err)
	}
	// 指向非 machine Provider=拒绝。
	err = ValidateRemoteRefs(refs, func(string) (string, bool) { return "openai", true })
	if err == nil || !strings.Contains(err.Error(), "不是 machine") {
		t.Fatalf("指向非 machine Provider 应拒绝，got %v", err)
	}
	// 指向 machine Provider=过。
	if err := ValidateRemoteRefs(refs, func(string) (string, bool) { return ProviderSubtypeMachine, true }); err != nil {
		t.Fatalf("指向 machine Provider 应过，got %v", err)
	}
	// 空 provider=词形拒绝。
	if err := ValidateRemoteRefs([]RemoteRef{{}}, nil); err == nil || !strings.Contains(err.Error(), "缺 provider") {
		t.Fatalf("空 provider 应拒绝，got %v", err)
	}
}

func TestRemoteRefsOfSpec(t *testing.T) {
	spec := map[string]any{"remote": map[string]any{"provider": "n77"}}
	refs := RemoteRefsOfSpec(spec)
	if len(refs) != 1 || refs[0].Provider != "n77" {
		t.Fatalf("map 词形解析错: %+v", refs)
	}
	spec = map[string]any{"remote": []any{map[string]any{"provider": "a"}, map[string]any{"provider": "b"}}}
	if refs = RemoteRefsOfSpec(spec); len(refs) != 2 || refs[1].Provider != "b" {
		t.Fatalf("[] 词形解析错: %+v", refs)
	}
	if refs = RemoteRefsOfSpec(nil); refs != nil {
		t.Fatal("空 spec 应零投影")
	}
}

func TestMachineOfflineWordForm(t *testing.T) {
	mk, err := NewMachineOfflineMark("n77", "ssh://friddle@10.10.32.77", "2026-12-09T13:00:00Z", "ssh 探活不通")
	if err != nil {
		t.Fatalf("合法标注构造失败: %v", err)
	}
	if mk.WordForm != FailureMachineOffline {
		t.Fatalf("词形错: %+v", mk)
	}
	if _, err := NewMachineOfflineMark("", "", "", ""); err == nil {
		t.Fatal("缺 machine 名应拒绝——offline 必带 machine 标")
	}
}
