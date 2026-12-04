package main

import "testing"

// TestOpenStoreEmptyReturnsNilInterface 空秘密库路径必须回传真正的 nil 接口：
// `(*secretstore.Store)(nil)` 装进 connectors.SecretStore 是非 nil 接口，会让
// ResolveSecret 的 nil 闸门失效并在 Secret 方法上 panic（typed-nil 陷阱）。
func TestOpenStoreEmptyReturnsNilInterface(t *testing.T) {
	store, closeStore, err := openStore("")
	if err != nil {
		t.Fatalf("空路径不应报错: %v", err)
	}
	defer closeStore()
	if store != nil {
		t.Fatalf("空路径应返回 nil 接口，实得 %T（typed-nil 会 panic）", store)
	}
	if _, err := resolveCred("secret:feishu/app-id", "", store); err == nil {
		t.Fatal("无秘密库时 secret: 引用应显式失败")
	}
}

// TestOpenStoreEnvRefEmpty 环境变量引用为空=不挂库（同一 nil 接口口径）。
func TestOpenStoreEnvRefEmpty(t *testing.T) {
	t.Setenv("LARK_TEST_SECRETS_DB", "")
	store, closeStore, err := openStore("env:LARK_TEST_SECRETS_DB")
	if err != nil {
		t.Fatalf("空 env 引用不应报错: %v", err)
	}
	defer closeStore()
	if store != nil {
		t.Fatalf("空 env 引用应返回 nil 接口，实得 %T", store)
	}
}
