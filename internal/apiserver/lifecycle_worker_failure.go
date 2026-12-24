package apiserver

import (
	"encoding/json"
	"io"
	"net/http"

	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// Submit evidence only. The normal SystemLoop poll owns closure, the recovery
// question, and any later dispatch.
func (l *systemLifecycle) workerFailure(w http.ResponseWriter, r *http.Request) {
	if !l.admin(r) || l.applier == nil {
		writeJSON(w, 403, lc.Map{"error": "需要系统管理写权限"})
		return
	}
	observer, ok := l.runs.(interface {
		ObserveLaunchFailure(workflow.WorkerReport, string, []workflow.AgentCLISpawnRecord) error
		ObserveSessionFailure(workflow.WorkerReport, string, []workflow.AgentCLISpawnRecord) error
	})
	if !ok || l.o.agentQuestions == nil {
		writeJSON(w, 503, lc.Map{"error": "执行记录或恢复询问服务不可用"})
		return
	}
	var report workflow.WorkerReport
	dec := json.NewDecoder(http.MaxBytesReader(w, r.Body, 8<<10))
	dec.DisallowUnknownFields()
	if dec.Decode(&report) != nil || dec.Decode(new(any)) != io.EOF || report.Run <= 0 || report.Plan == "" || (report.LaunchFailure == nil) == (report.SessionFailure == nil) {
		writeJSON(w, 400, lc.Map{"error": "缺少有效的执行机失败证据"})
		return
	}
	l.mu.Lock()
	defer l.mu.Unlock()
	states, err := lc.Statuses(l.context(r), l.objects)
	if err != nil {
		writeJSON(w, 503, lc.Map{"error": "无法读取当前计划"})
		return
	}
	for _, s := range states {
		if s.Receipt != report.Plan || s.State != "syncing" || s.PlanPhase != lc.AwaitingEvidence || s.StageState != lc.AwaitingEvidence || s.StageRun != report.Run {
			continue
		}
		var records []workflow.AgentCLISpawnRecord
		if archive, ok := l.o.cliSpawns.(interface {
			ReviewRecords(int64) ([]workflow.AgentCLISpawnRecord, error)
		}); ok {
			records, err = archive.ReviewRecords(report.Run)
			if err != nil {
				writeJSON(w, 503, lc.Map{"error": "无法读取本次运行的原始派发记录"})
				return
			}
		} else if l.o.cliSpawns != nil {
			records = l.o.cliSpawns.State().Records
		}
		review := observer.ObserveLaunchFailure
		if report.SessionFailure != nil {
			review = observer.ObserveSessionFailure
		}
		if err := review(report, subjectFrom(r, nil).ID(), records); err != nil {
			writeJSON(w, 409, lc.Map{"error": err.Error()})
			return
		}
		writeJSON(w, 200, lc.Map{"ok": true, "run": report.Run})
		return
	}
	writeJSON(w, 409, lc.Map{"error": "该运行已不在当前计划的等待证据阶段"})
}
