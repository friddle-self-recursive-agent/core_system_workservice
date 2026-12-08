// ghissuewatch_org349_test.go —— #349 维护范围扩展到 friddle-self-recursive-agent
// 全组织：内置默认 scheme 的 ghIssueWatch.repos 必须声明组织仓清单，不能再只盯
// core_system_workservice。声明面（scheme）即订阅面——多仓订阅零代码分支，watch 桥的
// dedup=gh-issue:<repo>:<num> / involved=Repository/global/<repo>#<n> 天然带仓名。
package setup

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// orgRepos349 组织仓清单（12 个本机在册远端 + 3 个 stand 仓——issue #349 用户裁决
// 「组织 15 仓全维护」；core_system 是 core_design 本地目录对应的远端仓名）。
var orgRepos349 = []string{
	"build-deploy-system", "build-developer-system", "builtin-deploy-service",
	"common_bussiness_system", "common_connector", "connectops-gh", "connectops-magpie",
	"core_system", "core_system_dsh_plugin", "core_system_instance", "core_system_workservice",
	"ldap-user-system", "stand-deploy-service", "stand-developer-system", "stand-user-system",
}

func TestGhIssueWatchOrgWideRepos349(t *testing.T) {
	sch, err := scheme.Load(DefaultScheme())
	if err != nil {
		t.Fatalf("内置默认 scheme 载入失败: %v", err)
	}
	raw, ok := sch.Spec.Runtime["ghIssueWatch"].(map[string]any)
	if !ok {
		t.Fatal("默认 scheme 缺 ghIssueWatch 声明（事件源关断=接单黑洞）")
	}
	items, ok := raw["repos"].([]any)
	if !ok || len(items) == 0 {
		t.Fatalf("ghIssueWatch.repos 应声明组织仓清单，得 %v", raw["repos"])
	}
	got := map[string]bool{}
	for _, it := range items {
		s, ok := it.(string)
		if !ok || s == "" {
			t.Errorf("repos 含非字符串项: %v", it)
			continue
		}
		got[s] = true
	}
	for _, want := range orgRepos349 {
		if !got[want] {
			t.Errorf("ghIssueWatch.repos 缺组织仓 %q（该仓 issue 不会进 trigger）", want)
		}
	}
	if len(got) < len(orgRepos349) {
		t.Errorf("组织仓清单应 ≥%d 个，得 %d 个: %v", len(orgRepos349), len(got), got)
	}
}
