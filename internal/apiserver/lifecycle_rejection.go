package apiserver

import (
	"fmt"

	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Only update the read model of a current failed plan. Old histories and
// original decision inputs remain intact, including timeout timestamps.
func (l *systemLifecycle) projectQueueRejections(g *lc.Graph) {
	current := map[string]*lc.System{}
	for i := range g.Systems {
		s := &g.Systems[i]
		if s.PlanPhase == schemelib.ChangePhaseFailed && s.Receipt != "" {
			current[s.Receipt] = s
		}
	}
	for i := range g.Plans {
		p := &g.Plans[i]
		sys := current[p.Receipt]
		if sys == nil || p.Loop == nil || p.Loop.System != sys.Name {
			continue
		}
		for _, s := range p.Stages {
			if s.State != schemelib.StageStateFailed || s.Run <= 0 {
				continue
			}
			run, ok := findRunForTrace(l.runs, l.o.runStore, s.Run)
			if ok && run.Status == workflow.RunFailed && run.Involved == p.Receipt && workflow.QueueRejection(run) {
				sys.Reason = fmt.Sprintf("运行 #%d · %s", run.Run, workflow.QueueRejectedReason)
				p.Loop.Reason = sys.Reason
			}
		}
	}
}
