package main

import (
	"context"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/agentquestions"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"testing"
	"time"
)

func TestWorkflowAgentQuestion(t *testing.T) {
	for _, value := range []string{"mapping unavailable", "{\"result\":{\"ask\":\"detail\"}}", "{\"ask\":\"detail\",\"result\":{}}"} {
		if q, _ := explicitQuestion(value, "blocked"); q != "" {
			t.Fatal("ordinary blockage interpreted as question")
		}
	}
	if _, err := explicitQuestion(`{"ask":"detail"}`, "advance"); err == nil {
		t.Fatal("cannot ask and advance")
	}
	q, err := explicitQuestion("{\"ask\":\"核对统计单位？\"}\n[decision:blocked]", "blocked")
	if err != nil || q != "核对统计单位？" {
		t.Fatal(q, err)
	}
	store := agentquestions.New(t.TempDir())
	proposed := make(chan agentquestions.Record, 1)
	store.OnPending = func(rec *agentquestions.Record) { proposed <- *rec }
	ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
	defer cancel()
	run := workflow.RunRecord{Run: 22, Status: workflow.RunSuspended, Phase: "Planning", SuspendWhy: workflow.SuspendAgentCLI, Workflow: "test"}
	node := workflow.NodeView{Name: "decide", Phase: "Planning", Connector: "test"}
	done := make(chan workflowClarification, 1)
	go func() {
		detail, e := waitForWorkflowDetail(ctx, store, run, node, "sess", q)
		if e != nil {
			t.Error(e)
		}
		done <- detail
	}()
	select {
	case rec := <-proposed:
		if !rec.WorkflowWait || rec.Run != 22 || rec.Node != "decide" || rec.ResumeKey != "sess" || rec.Questions[0].Question != q {
			t.Fatal(rec)
		}
		if _, e := store.SettleBy(rec.CallID, []agentquestions.AnswerItem{{ID: "detail", Custom: "毫秒"}}, "user/test"); e != nil {
			t.Fatal(e)
		}
		ans := <-done
		if ans.Answer != "毫秒" || ans.Session != "sess" || ans.CallID != rec.CallID || ans.Question != q {
			t.Fatal(ans)
		}
		if _, e := store.SettleBy(rec.CallID, []agentquestions.AnswerItem{{ID: "detail", Custom: "秒"}}, "user/test"); e == nil {
			t.Fatal("duplicate")
		}
	case <-ctx.Done():
		t.Fatal("question never surfaced")
	}
	cancel()
	if _, e := waitForWorkflowDetail(ctx, store, run, node, "sess", q); e == nil {
		t.Fatal("cancelled question")
	}
}
