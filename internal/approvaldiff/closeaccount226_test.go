// closeaccount226_test.go —— issue #226 验收④：父链 merge 汇总「关闭账」。
// 与 ops 桥同源判据：fix 子链 converged 且非 defer=已 close；defer/failed/无子链留 open 有因。
package approvaldiff

import (
	"strings"
	"testing"
)

func TestCloseAccountFixDeferFailedAndMissing(t *testing.T) {
	items := []planItem{
		{Key: "226", Action: "fix", Involved: "Repository/global/core_system_workservice#226"},
		{Key: "227", Action: "defer", Reason: "需求不明确，待用户确认", Involved: "Repository/global/core_system_workservice#227"},
		{Key: "228", Action: "fix", Involved: "Repository/global/core_system_workservice#228"},
		{Key: "229", Action: "fix", Involved: "Repository/global/core_system_workservice#229"},
	}
	children := strings.Join([]string{
		"run201 status=converged phase=Feedback involved=Repository/global/core_system_workservice#226 note=decision:done 修完验证通过",
		"run202 status=converged phase=Feedback involved=Repository/global/core_system_workservice#227 note=decision:defer 判不做",
		"run203 status=failed phase=Executing involved=Repository/global/core_system_workservice#228 note=build 失败",
		"",
	}, "\n")
	got := closeAccount(items, children)
	want := "关闭账：close 1 条[#226(run201)]；留 open 3 条[#227(defer: 需求不明确，待用户确认) #228(修复链失败) #229(无子链：未下发/未收敛)]"
	if got != want {
		t.Fatalf("关闭账不符\n got=%s\nwant=%s", got, want)
	}
}

func TestCloseAccountClusterMembersAndOrphanChild(t *testing.T) {
	items := []planItem{{
		Key: "240", Action: "fix", Involved: "Repository/global/core_system_workservice#240",
		Cluster: []planMember{
			{Key: "240", Involved: "Repository/global/core_system_workservice#240"},
			{Key: "241", Involved: "Repository/global/core_system_workservice#241", Reason: "同簇计划项为 defer"},
		},
	}}
	children := strings.Join([]string{
		"run301 status=converged phase=Feedback involved=Repository/global/core_system_workservice#240 note=完成",
		"run302 status=converged phase=Feedback involved=Repository/global/core_system_workservice#241 note=decision:defer 判不做",
		"run303 status=converged phase=Feedback involved=Repository/global/core_system_workservice#242 note=完成",
	}, "\n")
	got := closeAccount(items, children)
	// 簇员各自入账；子链在册但计划缺席的 #242 也要入账（不静默吞掉）。
	want := "关闭账：close 2 条[#240(run301) #242(run303)]；留 open 1 条[#241(defer: 同簇计划项为 defer)]"
	if got != want {
		t.Fatalf("簇关闭账不符\n got=%s\nwant=%s", got, want)
	}
}

func TestCloseAccountEmpty(t *testing.T) {
	if got := closeAccount(nil, ""); got != "关闭账：close 0 条；留 open 0 条" {
		t.Fatalf("空账词形不符: %s", got)
	}
}
