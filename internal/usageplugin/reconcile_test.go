package usageplugin

import (
	"errors"
	"strings"
	"testing"
)

// fakeSecretStore 对账/解析测试用（真值面；告警词形只含键名/引用名，断言不查值）。
type fakeSecretStore struct {
	val string
	err error
}

func (f fakeSecretStore) Secret(string) (string, error) { return f.val, f.err }

func envOf(m map[string]string) func(string) string {
	return func(k string) string { return m[k] }
}

// issue #402 律五残留收口：启动对账两口径——secret: 引用必须命中，env 残留=告警。
func Test402ReconcileSecret(t *testing.T) {
	// 绿：secretstore 命中 + 无 env 残留 → 零告警。
	if warns := ReconcileSecret(fakeSecretStore{val: "sk-live"}, envOf(nil)); len(warns) != 0 {
		t.Fatalf("命中+无残留须零告警: %v", warns)
	}
	// secret: 引用未命中（miss）→ 显式告警且含引用名，不含取到的值。
	warns := ReconcileSecret(fakeSecretStore{err: errors.New("no row")}, envOf(nil))
	if len(warns) != 1 || !strings.Contains(warns[0], TokenRef) || !strings.Contains(warns[0], "未命中") {
		t.Fatalf("miss 须显式告警: %v", warns)
	}
	// env 残留裸键 → 双轨告警（词形只含键名，零明文）。
	warns = ReconcileSecret(fakeSecretStore{val: "sk-live"}, envOf(map[string]string{LegacyTokenEnv: "sk-legacy"}))
	if len(warns) != 1 || !strings.Contains(warns[0], LegacyTokenEnv) || !strings.Contains(warns[0], "双轨") {
		t.Fatalf("env 残留须双轨告警: %v", warns)
	}
	if strings.Contains(strings.Join(warns, "\n"), "sk-legacy") {
		t.Fatal("告警词形泄露明文值")
	}
	// 秘密库缺席（nil store）本身即一条告警——缺口可见不静默。
	if warns := ReconcileSecret(nil, envOf(nil)); len(warns) != 1 || !strings.Contains(warns[0], "秘密库") {
		t.Fatalf("nil 库须告警: %v", warns)
	}
}

// ResolveToken 走 connectors.ResolveSecret 同一前缀集合：secret: 命中即真值；明文形态被闸拒绝。
func Test402ResolveToken(t *testing.T) {
	v, err := ResolveToken(fakeSecretStore{val: "sk-live"}, nil)
	if err != nil || v != "sk-live" {
		t.Fatalf("secret: 引用解析失败: %q/%v", v, err)
	}
	if _, err := ResolveToken(nil, nil); err == nil || !strings.Contains(err.Error(), "secret:") {
		t.Fatalf("无秘密库须显式报错: %v", err)
	}
}

// 声明面收口断言：tokenRef 单源 secret:，tokenEnv 旧键不复返。
func Test402DeclarationSecretRefOnly(t *testing.T) {
	d, err := ValidateDeclaration()
	if err != nil {
		t.Fatalf("声明终稿应过准入: %v", err)
	}
	if d.Spec.Config.TokenRef != TokenRef || !strings.HasPrefix(TokenRef, "secret:") {
		t.Fatalf("tokenRef 须单源 secret: 引用: %q/%q", d.Spec.Config.TokenRef, TokenRef)
	}
	if strings.Contains(Decl, "tokenEnv") || strings.Contains(Decl, LegacyTokenEnv) {
		t.Fatal("声明面残留旧 tokenEnv/MAGPIE_GATEWAY_KEY 词形")
	}
}
