// scope_form_test.go —— scope 词形准入（R-SCOPE-1，2026-12-03 作用域梳理）机械判别。
//
// 判据：四层物化词（builtin / global / <system> / <system>/<instance>）放行；
// 两类历史误形（路径形 `systems/<s>`、前缀拼形 `builtin-<s>`）拒绝，且**只**拒这两类
// （存量 `core_system/default` 这类在册词必须继续放行，不得把运行期一把拦死）。
package apply

import (
	"errors"
	"strings"
	"testing"
)

func TestValidateScopeForm_Allowed(t *testing.T) {
	for _, sc := range []string{
		"builtin", "global",
		"developer-system", "deploy-system", "stand-user-system", "common-business-system",
		"self-recursive-core",
		"core_system/default", // 存量实例 scope（下划线在册词，不在收口范围）
	} {
		if err := ValidateScopeForm(sc); err != nil {
			t.Fatalf("%q 应放行，got %v", sc, err)
		}
	}
}

func TestValidateScopeForm_RejectsPathForm(t *testing.T) {
	err := ValidateScopeForm("systems/stand-user-system")
	if err == nil {
		t.Fatal("路径形 scope 必须拒绝")
	}
	if !errors.Is(err, ErrScopeForm) {
		t.Fatalf("错误要可 errors.Is 归因: %v", err)
	}
	if !strings.Contains(err.Error(), "stand-user-system") {
		t.Fatalf("报错要给正确词形提示，got %v", err)
	}
}

func TestValidateScopeForm_RejectsBuiltinPrefixForm(t *testing.T) {
	err := ValidateScopeForm("builtin-self-recursive-core")
	if err == nil {
		t.Fatal("builtin- 拼形 scope 必须拒绝")
	}
	if !errors.Is(err, ErrScopeForm) {
		t.Fatalf("错误要可 errors.Is 归因: %v", err)
	}
	if !strings.Contains(err.Error(), "builtin") {
		t.Fatalf("报错要指向层级词 builtin，got %v", err)
	}
}

func TestValidateScopeForm_RejectsDeepAndEmpty(t *testing.T) {
	if err := ValidateScopeForm("a/b/c"); err == nil {
		t.Fatal("超过两段的 scope 必须拒绝（至多 <system>/<instance>）")
	}
	if err := ValidateScopeForm("   "); err == nil {
		t.Fatal("空 scope 必须拒绝（写入/读取需显式 scope）")
	}
}
