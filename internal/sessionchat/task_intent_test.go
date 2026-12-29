package sessionchat

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

const exampleChange = "example-worker 这台机器\n上的代码找下。\n定期同步数据，记录假如过期，自动归档，以后列表里不能出现。\n找个过期样本测试下"

func TestTaskIntentRouting(t *testing.T) {
	for _, text := range []string{
		"创建任务：核对清单", "请创建 task 核对清单", "创建task然后完成", "请帮我创建一个任务，整理报告",
		"Please create a task to compare the reports", "submit task: compare reports", "按刚才说的做", "按上面的方案执行",
		"跟进这个任务。让这个任务成功创建task然后完成", "整理这份报告，提交任务", "登录有问题，修一下",
		exampleChange, "定期同步数据，自动 archive 到历史库。找条记录测试一下", "修复导出超时并跑回归测试", "修复前端登录错误", "修复",
	} {
		turn := messageTurn{text: text, mode: ModeRoute{Modes: defaultModes()}}
		if got := turn.channel(); got != channelTask {
			t.Errorf("%q: got %q", text, got)
		}
	}
	for _, text := range []string{
		"创建任务的流程", "创建任务为什么失败", "创建任务，怎么调用接口", "创建 task 失败了", "创建任务按钮灰了",
		"创建 task 吗", "Don't create a task to compare reports", "create task examples", "只是讨论怎么修复导出并测试", "分析下路由判断这块",
		"请先分析原因，修复并测试要多久", "只分析这个需求。" + exampleChange, "假如要定期归档并测试一下，会怎么样",
		"举例：" + exampleChange, "用户说“修复导出并测试一下”", "请解释：创建任务，修复导出并测试", "不要创建 task，修复并测试",
		"先不做，按上面的方案执行", "不要派发。" + exampleChange, "如何修复导出超时并测试？", "请帮我设计自动归档并验证的方案", "修复导出后测试结果如何",
		"只排查代码，不要执行", "请看看测试结果", "系统默认自动归档。已经测试过了", "文档里说，提交任务", "自动归档的测试报告", "修复完成，已验证通过", "修复登录错误的方法",
	} {
		turn := messageTurn{text: text, mode: ModeRoute{Modes: defaultModes()}}
		if got := turn.channel(); got != channelChat {
			t.Errorf("%q: dispatched %q", text, got)
		}
	}
}

func TestTaskCommandWithoutModel(t *testing.T) {
	for _, text := range []string{"创建任务：核对结果", "请创建 task 核对结果", "创建task并检查结果", "按刚才说的做"} {
		svc := New("", nil, nil)
		svc.Schemes = true
		pub := &taskCapture{}
		svc.AttachChatTaskPublisher(pub)
		mux := http.NewServeMux()
		svc.Register(mux)
		id := createSession(t, svc, "{}")["sessionId"].(string)
		body, _ := json.Marshal(map[string]string{"text": text})
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/sessions/"+id+"/messages", strings.NewReader(string(body)))
		req.SetPathValue("id", id)
		svc.appendEvent(svc.sessionForRequest(req), "user/message", map[string]any{"content": []map[string]any{{"type": "text", "text": "汇总订单总数"}}})
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != 200 || !strings.Contains(w.Body.String(), `"run":42`) || !strings.Contains(pub.got, text) || strings.HasPrefix(text, "按") && !strings.Contains(pub.got, "汇总订单总数") {
			t.Errorf("%s: %d %s %q", text, w.Code, w.Body.String(), pub.got)
		}
	}
}

func TestTaskToolGuardAndReceipt(t *testing.T) {
	const call = `{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"a","type":"function","function":{"name":"task_submit","arguments":"{\"text\":\"first\"}"}},{"id":"b","type":"function","function":{"name":"task_submit","arguments":"{\"text\":\"second\"}"}}]}}]}`
	for _, tc := range []struct {
		text     string
		accepted bool
	}{{"只分析任务执行链路", false}, {"“提交任务”是什么意思？", false}, {"核对所有报告，长期跟进并回报进度", true}} {
		s := New(t.TempDir(), fakeObjects{}, nil)
		s.ChatTools = &fakeChatTools{}
		tasks := &actionTaskPublisher{}
		s.ChatTasks = tasks
		s.Client = &http.Client{Transport: &stubTransport{bodies: []string{call, `{"choices":[]}`}}}
		sess := &Session{ID: "sc-fixture"}
		s.sessions()[sess.ID] = sess
		turn := &messageTurn{sess: sess, text: tc.text, mode: ModeRoute{Modes: defaultModes()}, decision: &ModeDecision{Mode: ModeChat}}
		reply, err := s.generateReply(context.Background(), turn, resolvedCfg{BaseURL: "http://stub", Model: "model"}, nil, "", nil, 1)
		if tc.accepted {
			if tasks.text != "first" || err != nil || !strings.Contains(reply, "#9") {
				t.Errorf("lost accepted receipt %q %q %v", tasks.text, reply, err)
			}
		} else if tasks.text != "" {
			t.Errorf("%s dispatched %q", tc.text, tasks.text)
		}
	}
}

func TestPendingChangeResumesOnlyInScope(t *testing.T) {
	s := New("", nil, nil)
	s.Schemes = true
	tasks := &actionTaskPublisher{}
	s.ChatTasks = tasks
	var changes []ChangeRequest
	s.SubmitChange = func(r *http.Request, q ChangeRequest) (TaskReceipt, error) {
		changes = append(changes, q)
		return TaskReceipt{Workflow: "delivery", Run: 24}, nil
	}
	mux := http.NewServeMux()
	s.Register(mux)
	id := createSession(t, s, "{}")["sessionId"].(string)
	send := func(text string) string {
		raw, _ := json.Marshal(map[string]string{"text": text})
		req := httptest.NewRequest(http.MethodPost, "/v1/chat/sessions/"+id+"/messages", strings.NewReader(string(raw)))
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, req)
		return rec.Body.String()
	}
	first := send(exampleChange)
	if !strings.Contains(first, `"accepted":false`) || len(changes) > 0 || tasks.text != "" {
		t.Fatalf("unbound %s", first)
	}
	sess := s.sessions()[id]
	if sess.Events[1].Data["pendingChange"] != true || sess.ModeDecision.Source != "intent" {
		t.Fatal("missing pending state")
	}
	sess.Selection = &Selection{System: "shop"}
	sess.Scope = "shop"
	reply := send("按刚才说的做")
	if !strings.Contains(reply, `"run":24`) || len(changes) != 1 || changes[0].System != "shop" || !strings.Contains(changes[0].Text, "过期样本") || tasks.text != "" {
		t.Fatalf("resume %s %+v", reply, changes)
	}
	if reply := send("按刚才说的做"); strings.Contains(reply, `"run":`) || len(changes) != 1 || tasks.text != "" {
		t.Fatalf("duplicate %s", reply)
	}
	conflict := send("系统是other，修复登录超时并实测")
	if !strings.Contains(conflict, "冲突") || len(changes) != 1 || tasks.text != "" {
		t.Fatalf("conflicting system: %s", conflict)
	}
}

func TestJudgeCompoundAssignment(t *testing.T) {
	const assignment = "旧记录不应该再出现了，收拾一下，找一条验证下"
	for _, tc := range []struct {
		text       string
		confidence float64
		calls      int
		accept     bool
	}{
		{assignment, .96, 1, true}, {assignment, .51, 1, false}, {"只分析。" + assignment, 1, 0, false},
		{"文档链接", 1, 0, false}, {"修复列表并测试一下", 1, 0, false},
	} {
		calls := 0
		s := &Service{JudgeMode: func(ctx context.Context, choices []string, text string) (ModeDecision, error) {
			calls++
			if text != tc.text || len(choices) != 2 || choices[1] != ModeTask {
				t.Fatal(text, choices)
			}
			return ModeDecision{Mode: ModeTask, Confidence: &tc.confidence}, nil
		}}
		turn := &messageTurn{sess: &Session{}, mode: ModeRoute{Modes: defaultModes()}, text: tc.text, decision: &ModeDecision{Mode: ModeChat, Source: "chat"}}
		decision := s.judgeChange(t.Context(), turn, turn.channel())
		if (decision != nil) != tc.accept || calls != tc.calls {
			t.Errorf("%s: %v, %d calls", tc.text, decision, calls)
		}
	}
}

func TestChangeTaskUsesVisibleIdentifierAndPolicy(t *testing.T) {
	s := New("", nil, nil)
	var requests []ChangeRequest
	s.SubmitChange = func(_ *http.Request, q ChangeRequest) (TaskReceipt, error) {
		requests = append(requests, q)
		return TaskReceipt{Run: 3, Workflow: "delivery"}, nil
	}
	turn := &messageTurn{sess: &Session{ID: "sc-check"}, mode: ModeRoute{Modes: defaultModes()}, text: exampleChange}
	req := httptest.NewRequest("POST", "/", nil)
	turn.references.Allowed = []string{"ServiceDesc/demo/example-worker-archive"}
	if _, err := s.submitChange(req, turn, turn.text); err == nil {
		t.Fatal("fuzzy target")
	}
	turn.references.Allowed = []string{"ServiceDesc/demo/example-worker"}
	if _, err := s.submitChange(req, turn, turn.text); err != nil || len(requests) != 1 || requests[0].System != "example-worker" {
		t.Fatalf("exact target: %v %v", requests, err)
	}
	s.Schemes = true
	_, policy, err := s.resolveChat(t.Context(), "", "")
	if err != nil {
		t.Fatal(err)
	}
	turn.policy = policy
	turn.policy.Rules.DeniedTools = []string{ToolTaskSubmit}
	if turn.channel() != channelChat {
		t.Fatal("task policy ignored")
	}
	turn.policy.Rules.DeniedTools = []string{ToolWorkflowRun}
	if _, err := s.submitChange(req, turn, turn.text); err == nil || len(requests) != 1 {
		t.Fatal("workflow policy ignored")
	}
}
