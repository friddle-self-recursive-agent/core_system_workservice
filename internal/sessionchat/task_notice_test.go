package sessionchat

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"testing"
)

func TestNoticePersistsAndDoesNotCloseChat(t *testing.T) {
	for _, status := range []string{"failed", "converged", "canceled"} {
		t.Run(status, func(t *testing.T) {
			dir := t.TempDir()
			s := New(dir, nil, nil)
			session := &Session{ID: "sc-receipt", Creator: "user/global/example"}
			s.sessions()[session.ID] = session
			s.trackTaskLocked(session, "ev1")
			s.appendEvent(session, schemelib.ChatEventTypeAssistantTask, map[string]any{"eventId": "ev1"})
			s.save(session)
			s = New(dir, nil, nil)
			session = s.sessions()["sc-receipt"]
			if session == nil {
				t.Fatal("missing conversation")
			}
			n := TaskNotice{Run: 1, Session: session.ID, EventID: "ev1", Workflow: "check", Status: status}
			lookup := func(p map[string]string) []TaskNotice {
				if p["ev1"] != session.ID {
					t.Fatal("wrong owner")
				}
				return []TaskNotice{n, n}
			}
			n.Session = "other"
			s.ReconcileTasks(lookup)
			n.Session = session.ID
			n.Status = "suspended"
			s.ReconcileTasks(lookup)
			if session.Seq != 1 {
				t.Fatal("premature notice")
			}
			n.Status = status
			s.ReconcileTasks(lookup)
			s = New(dir, nil, nil)
			session = s.sessions()["sc-receipt"]
			if session.Seq != 2 || session.Events[1].Data["runStatus"] != status || session.Events[1].Data["workflow"] != "check" {
				t.Fatal(session.Events)
			}
			s.trackTaskLocked(session, "ev1")
			s.ReconcileTasks(func(map[string]string) []TaskNotice { t.Fatal("repeat notification"); return nil })
			s.appendEvent(session, schemelib.ChatEventTypeUserMessage, map[string]any{"content": "follow up"})
			if session.Seq != 3 || session.Creator != "user/global/example" {
				t.Fatal("chat lost")
			}
		})
	}
}

func TestTaskIntentRequiresCommand(t *testing.T) {
	for _, text := range []string{"请发布这个任务", "发布任务 核对仓库", "发布任务：检查配置", "请创建这个任务然后处理", "提交任务 扫描默认分支", "请执行这个任务"} {
		if !explicitTaskSubmission(text) {
			t.Errorf("missed %s", text)
		}
	}
	for _, text := range []string{"发布任务都自动执行", "发布任务，为什么没有回执", "发布这个任务吗？", "发布任务", "发布任务的流程", "创建这个任务吗？", "创建这个任务吗", "创建任务的原理", "创建这个任务的条件", "先别提交任务", "不要创建任务", "“提交任务 查一下”", "创建这个任务，不要执行", "只讨论，执行任务"} {
		if explicitTaskSubmission(text) {
			t.Errorf("not a command: %s", text)
		}
	}
	if !continuesDiscussion("创建这个任务然后分析") {
		t.Fatal("lost preceding discussion")
	}
}
