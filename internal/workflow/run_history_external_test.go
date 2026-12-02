package workflow

import (
	"testing"
	"time"
)

// TestAppendHistoryExternalRollbackRow issue #242 验收锚：安装向导的回滚/重试必须落进
// 既有 run history（on=rollback，note=回了什么），不另造第二套状态；run 缺席诚实返回 false。
func TestAppendHistoryExternalRollbackRow(t *testing.T) {
	runs := NewRunLog(nil)
	runs.StartRun(TriggerRecord{
		EventID: "setup-install-1", Type: "TaskStateChanged", DedupKey: "setup/install-1",
		Source: "setup", Involved: "Task/global/install-1", Route: "workflows/default-task",
		At: time.Now(), ReceivedAt: time.Now(),
	}, ExecutorBinding{})
	st := runs.State()
	if len(st.Runs) == 0 {
		t.Fatal("安装 run 未受理")
	}
	runID := st.Runs[0].Run
	if !runs.AppendHistory(runID, "rollback", "已回滚 2 项（容器 1 / 镜像 1）") {
		t.Fatal("已受理 run 追加 history 应成功")
	}
	if runs.AppendHistory(runID+100, "rollback", "x") {
		t.Fatal("缺席 run 应诚实返回 false")
	}
	got := runs.State().Runs[0]
	last := got.History[len(got.History)-1]
	if last.On != "rollback" || last.Note != "已回滚 2 项（容器 1 / 镜像 1）" {
		t.Fatalf("history 行词形不符：%+v", last)
	}
	if last.From != last.To || last.From != got.Phase {
		t.Fatalf("回滚留痕不应伪造相位迁移：%+v phase=%s", last, got.Phase)
	}
}
