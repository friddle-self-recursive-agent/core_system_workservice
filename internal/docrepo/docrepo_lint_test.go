package docrepo

import "testing"

// #267：path 规则须词边界起始——顿号/连字符列举里的 /root/ 不是部署路径。
func TestLintPathWordBoundary(t *testing.T) {
	ok := []string{
		"升级三路（owner-workflow/root/通知）——静默吞差异=缺陷", // 列举分隔，非路径
		"workflow/root/notify 链路",                     // 同上
	}
	bad := []string{
		"看日志: /root/cicd-agent/kube/configs",
		"部署在(/home/friddle/bin)",
	}
	for _, line := range ok {
		if v := Lint([]byte(line)); len(v) != 0 {
			t.Errorf("应放行 %q，得 %v", line, v)
		}
	}
	for _, line := range bad {
		if v := Lint([]byte(line)); len(v) == 0 {
			t.Errorf("应命中 %q", line)
		}
	}
}
