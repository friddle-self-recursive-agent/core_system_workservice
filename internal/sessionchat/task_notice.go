package sessionchat

import (
	"context"
	"fmt"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Task notices are keyed by the event issued by the trusted task publisher.
// A session ID, event ID and root run must agree. Never infer a run from text.
type TaskNotice struct {
	EventID, Session, Workflow, Status string
	Run                                int64
}
type TaskLookup func(map[string]string) []TaskNotice

func (s *Service) trackTaskLocked(session *Session, event string) {
	if event == "" {
		return
	}
	for _, e := range session.Events {
		if e.Type == schemelib.ChatEventTypeAssistantTask && e.Data["completedEvent"] == event {
			return
		}
	}
	if session.PendingTaskEvents == nil {
		session.PendingTaskEvents = map[string]bool{}
	}
	session.PendingTaskEvents[event] = true
}

// Reconcile only open receipts. The persisted watch also covers a completion
// which arrived before the publishing request returned or across a restart.
func (s *Service) ReconcileTasks(lookup TaskLookup) {
	pending := map[string]string{}
	s.mu.Lock()
	for _, session := range s.sessions() {
		for event := range session.PendingTaskEvents {
			pending[event] = session.ID
		}
	}
	s.mu.Unlock()
	if len(pending) == 0 {
		return
	}
	for _, notice := range lookup(pending) {
		if notice.Session != "" && pending[notice.EventID] == notice.Session && notice.Run > 0 && notice.Workflow != "" {
			s.deliverTaskNotice(notice)
		}
	}
}

func (s *Service) deliverTaskNotice(n TaskNotice) {
	var label string
	switch n.Status {
	case schemelib.RunStatusConverged, schemelib.RunStatusDone, schemelib.RunStatusOk, schemelib.RunStatusSuccess:
		label = "已完成"
	case schemelib.RunStatusFailed, schemelib.RunStatusError:
		label = "失败"
	case schemelib.RunStatusCanceled, schemelib.RunStatusCancelled:
		label = "已取消"
	default:
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	session := s.sessions()[n.Session]
	if session == nil || !session.PendingTaskEvents[n.EventID] {
		return
	}
	delete(session.PendingTaskEvents, n.EventID)
	// Keep the conversation and any in-flight user turn intact.
	before, seq, updated := session.Events, session.Seq, session.UpdatedAt
	s.appendEvent(session, schemelib.ChatEventTypeAssistantTask, map[string]any{
		"completedEvent": n.EventID, "run": n.Run, "workflow": n.Workflow, "runStatus": n.Status,
		"content": []map[string]any{{"type": "text", "text": fmt.Sprintf("运行 #%d %s。可查看运行详情或在这里继续讨论。", n.Run, label)}},
	})
	if err := s.persist(session); err != nil {
		session.Events, session.Seq, session.UpdatedAt = before, seq, updated
		session.PendingTaskEvents[n.EventID] = true
	}
}

func (s *Service) WatchTasks(ctx context.Context, lookup TaskLookup) {
	ticker := time.NewTicker(5 * time.Second)
	defer ticker.Stop()
	for {
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
			s.ReconcileTasks(lookup)
		}
	}
}
