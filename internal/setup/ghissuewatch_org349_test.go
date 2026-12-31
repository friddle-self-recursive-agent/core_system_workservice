// ghissuewatch_org349_test.go —— ghIssueWatch 默认收口（2026-12-31 用户裁决「不应该
// 默认打进去」）：监听组织仓 issue 是核心运营配置，不是中性默认——其他产品实例
// （如 hwstore）不应继承。默认 scheme 不得声明 spec.runtime.ghIssueWatch（缺席=off，
// 启动锚 stderr 可见）；需要接单的实例显式声明，GhIssueEvent 事件行与 dispatch 表
// 仍保留——声明后即刻生效，接单路径不回退 hourly timer（见 trigger330_test.go）。
//
// 历史口径（已废）：#349 曾要求默认 scheme 必须声明组织 15 仓清单（「事件源关断=
// 接单黑洞」）。核心运营实例（devk8s/kube-inner）的部署 scheme 各自带该声明，不受
// 本收口影响。
package setup

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// orgRepos349 组织仓清单（12 个本机在册远端 + 3 个 stand 仓——issue #349 用户裁决
// 「组织 15 仓全维护」；core_system 是 core_design 本地目录对应的远端仓名）。
// 需要启用 ghIssueWatch 的实例按此清单声明 repos。
var orgRepos349 = []string{
	"build-deploy-system", "build-developer-system", "builtin-deploy-service",
	"common_bussiness_system", "common_connector", "connectops-gh", "connectops-magpie",
	"core_system", "core_system_dsh_plugin", "core_system_instance", "core_system_workservice",
	"ldap-user-system", "stand-deploy-service", "stand-developer-system", "stand-user-system",
}

func TestGhIssueWatchOptInByDefault(t *testing.T) {
	sch, err := scheme.Load(DefaultScheme())
	if err != nil {
		t.Fatalf("内置默认 scheme 载入失败: %v", err)
	}
	if _, ok := sch.Spec.Runtime["ghIssueWatch"]; ok {
		t.Fatal("默认 scheme 不应声明 ghIssueWatch（2026-12-31 用户裁决：不应该默认打进去——其他产品实例不应继承核心运营配置）")
	}
}
