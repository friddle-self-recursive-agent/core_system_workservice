package sessionchat

import (
	"context"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type receiptPublisher struct{ suggestionTaskRecorder }

func (p *receiptPublisher) SubmitChatTask(ctx context.Context, session, text string) (TaskReceipt, error) {
	p.published = true
	return TaskReceipt{Run: 42, Workflow: "development", EventID: "evt-1"}, nil
}

func TestExplicitTaskBeatsDraft(t *testing.T) {
	svc, _ := objTestSvc(t, &fakeApplier{})
	svc.WorkflowAuthoring = &WorkflowAuthoring{}
	pub := &receiptPublisher{}
	svc.AttachChatTaskPublisher(pub)
	mux := http.NewServeMux()
	svc.Register(mux)
	id := createSession(t, svc, "{}")["sessionId"].(string)
	req := httptest.NewRequest(http.MethodPost, "/v1/chat/sessions/"+id+"/messages", strings.NewReader(`{"text":"提交任务 项目修复，参考现有工作流，不要创建新工作流"}`))
	req.SetPathValue("id", id)
	s := svc.sessionForRequest(req)
	s.Workflow = &workflowAuthoringState{}
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, req)
	if rec.Code != 200 || !pub.published || !strings.Contains(rec.Body.String(), `"run":42`) || !strings.Contains(rec.Body.String(), "evt-1") {
		t.Fatalf("%d %s", rec.Code, rec.Body.String())
	}
	if explicitTaskSubmission("只是聊天，提交任务") || explicitTaskSubmission("提交任务，纯聊天") {
		t.Fatal("explicit chat correction ignored")
	}
}

func TestExplicitTalkLeavesAuthoringAndTasksAlone(t *testing.T) {
	svc, _ := objTestSvc(t, &fakeApplier{})
	svc.WorkflowAuthoring = &WorkflowAuthoring{}
	svc.Objects = fakeObjects{content: strings.Replace(providerYAML, "%s", "https://model.example.invalid/v1", 1)}
	svc.postChatHook = func(context.Context, resolvedCfg, map[string]any) (string, error) { return "已收到", nil }
	pub := &receiptPublisher{}
	svc.AttachChatTaskPublisher(pub)
	mux := http.NewServeMux()
	svc.Register(mux)
	id := createSession(t, svc, "{}")["sessionId"].(string)
	for _, msg := range []string{"纯聊天，引用创建工作流的记录，不要新建", "/chat 提交任务 更新文档和工作流"} {
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/sessions/"+id+"/messages", strings.NewReader(`{"text":"`+msg+`"}`))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		s := getSession(t, svc, id)
		if rec.Code != 200 || !strings.Contains(rec.Body.String(), `"channel":"talk"`) || s["target"] != nil || s["workflowAuthoring"] != nil || pub.published {
			t.Fatal(rec.Code, rec.Body.String())
		}
	}
}
