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

func TestResearchAssignmentVersusDiscussion(t *testing.T) {
	const repo = "https://github.com/example/sample"
	for _, s := range []string{repo + "\u00a0帮我研究这个项目。为编辑器做方案分析", repo + "\n请调研一下该仓库并提供报告", `https\://github.com/example/sample 帮我分析这个项目`} {
		if !IsTaskSubmission(s) || !explicitTaskSubmission(s) {
			t.Errorf("assignment missed %q", s)
		}
	}
	for _, s := range []string{repo, repo + " 帮我研究这个项目吗？", repo + " 帮我研究这个项目吗", repo + " 请分析这个项目，不要派发", repo + " 这个项目适合我们吗", repo + " 帮我研究这个项目只是示例", "“" + repo + " 帮我研究这个项目”", "https://github.com.evil.example/example/sample 帮我研究这个项目", "https://github.com/example/sample/issues/1 帮我研究这个项目", "现在开发环境有哪些员工，希望其中一人不能访问某站点"} {
		if IsTaskSubmission(s) || explicitTaskSubmission(s) {
			t.Errorf("unexpected task %q", s)
		}
	}
}
