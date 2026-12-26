package sessionchat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

type intentRuns struct{ calls int }

func (r *intentRuns) RunWorkflow(name, reason string) (int64, string, bool) {
	r.calls++
	return 53, "", name == "release-check"
}

func TestIntentConversation(t *testing.T) {
	index := 0
	model := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			Tools    []struct{ Function struct{ Name string } }
			Messages []struct{ Role, Content string }
		}
		if json.NewDecoder(r.Body).Decode(&req) != nil || len(req.Messages) < 2 {
			t.Errorf("unexpected completion %d", index)
			w.WriteHeader(400)
			return
		}
		offered := map[string]bool{}
		for _, tool := range req.Tools {
			offered[tool.Function.Name] = true
		}
		if !offered["switch_chat_mode"] || !offered["present_document"] || !offered["present_card"] {
			t.Errorf("unified tools missing in round %d: %v", index+1, offered)
		}
		index++
		var msg map[string]any
		switch index {
		case 1:
			msg = map[string]any{"tool_calls": []any{map[string]any{"type": "function", "id": "switch-1",
				"function": map[string]string{"name": "switch_chat_mode", "arguments": `{"mode":"chat-edit","reason":"需要完整编辑文档","ref":"DesignDoc/friddle/systems/drama-framework/docs/viewer-style.md"}`}}}}
		case 2:
			// The switch request became a card; the mode must not have changed yet.
			msg = map[string]any{"content": "建议切换到文档编辑模式，请点击卡片确认。"}
		case 3:
			msg = map[string]any{"tool_calls": []any{map[string]any{"type": "function", "id": "doc-1",
				"function": map[string]string{"name": "present_document", "arguments": `{"title":"发布说明","docType":"ReferenceDoc","content":"# 验收步骤\n检查日志"}`}}}}
		case 4:
			msg = map[string]any{"tool_calls": []any{map[string]any{"type": "function", "id": "wf-1",
				"function": map[string]string{"name": "propose_workflow", "arguments": `{"workflow":"release-check"}`}}}}
		default:
			msg = map[string]any{"content": "完成"}
		}
		json.NewEncoder(w).Encode(map[string]any{"choices": []any{map[string]any{"message": msg}}})
	}))
	defer model.Close()
	s := New(t.TempDir(), fakeObjects{content: fmt.Sprintf(providerYAML, model.URL)}, fakeSecrets{val: "fixture"})
	s.ModeSources = func(_ context.Context, m Mode) ([]WorkflowSource, error) {
		if canonicalMode(m.Name) == ModeChatEdit {
			return []WorkflowSource{{Ref: "edit", Text: "editor-context"}}, nil
		}
		return nil, nil
	}
	runner := &intentRuns{}
	s.AttachChatWorkflowRunner(runner)
	sess := &Session{ID: "conversation", Title: "test", Scope: "global"}
	s.sessions()[sess.ID] = sess
	mux := http.NewServeMux()
	s.Register(mux)
	send := func(text string) {
		t.Helper()
		rec := httptest.NewRecorder()
		mux.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/sessions/conversation/messages", strings.NewReader(fmt.Sprintf(`{"text":%q}`, text))))
		if rec.Code != 200 {
			t.Fatalf("send: %s", rec.Body.String())
		}
	}
	send("帮我写一份发布文档")
	events := sess.Events
	var proposal map[string]any
	for _, ev := range events {
		if ev.Type == "assistant/message" && ev.Data["modeProposal"] != nil {
			proposal, _ = ev.Data["modeProposal"].(map[string]any)
		}
	}
	if proposal == nil || proposal["mode"] != ModeChatEdit {
		t.Fatalf("missing mode switch proposal: %v", events)
	}
	proposedDoc, _ := proposal["doc"].(map[string]any)
	if proposedDoc["repo"] != "friddle" || proposedDoc["path"] != "systems/drama-framework/docs/viewer-style.md" ||
		proposedDoc["ref"] != "DesignDoc/friddle/systems/drama-framework/docs/viewer-style.md" {
		t.Fatalf("mode proposal lost target document: %v", proposal)
	}
	if activity := storedActiveMode(sess); activity != ModeChat {
		t.Fatalf("mode changed before user click: %q", activity)
	}
	// Clicking the card switches the session mode and records the target document.
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest("POST", "/v1/chat/sessions/conversation/mode",
		strings.NewReader(`{"mode":"chat-edit","ref":"DesignDoc/friddle/systems/drama-framework/docs/viewer-style.md"}`)))
	if rec.Code != 200 || sess.Mode != ModeChatEdit {
		t.Fatalf("mode switch failed: %d %s", rec.Code, rec.Body.String())
	}
	if !strings.Contains(rec.Body.String(), `"doc"`) || sess.EditorRef != "DesignDoc/friddle/systems/drama-framework/docs/viewer-style.md" {
		t.Fatalf("mode switch did not preserve target document: %s editor=%q", rec.Body.String(), sess.EditorRef)
	}
	send("把正文改成检查日志")
	doc, _ := sess.Events[len(sess.Events)-2].Data["documentPreview"].(map[string]string)
	if doc["kind"] != "Doc" || doc["scope"] != "global" || doc["docType"] != "ReferenceDoc" ||
		!strings.Contains(fmt.Sprint(doc), "检查日志") || sess.Target != nil {
		t.Fatalf("invalid preview: %v", doc)
	}
	if sess.ModeDecision == nil || canonicalMode(sess.ModeDecision.Mode) != ModeChatEdit {
		t.Fatalf("wrong decision: %+v", sess.ModeDecision)
	}
	eventSeq := sess.Events[len(sess.Events)-2].Seq
	send("这份文档用哪个流程验证？")
	if sess.Events[len(sess.Events)-2].Data["proposedWorkflow"] != "release-check" || runner.calls != 0 {
		t.Fatal("proposal must not run a workflow")
	}
	send("执行工作流 release-check")
	receipt := sess.Events[len(sess.Events)-1]
	if runner.calls != 1 || fmt.Sprint(receipt.Data["run"]) != "53" || receipt.Data["workflow"] != "release-check" {
		t.Fatalf("wrong receipt %v", receipt)
	}
	send("讲讲执行工作流 release-check 的原理")
	if runner.calls != 1 {
		t.Fatal("ordinary discussion ran the workflow")
	}
	// A completed draft can still be opened after later turns.
	r := httptest.NewRequest("POST", "/v1/design-docs/apply", nil)
	if err := s.CheckDocumentPreview(r, sess.ID, eventSeq); err != nil {
		t.Fatal(err)
	}
	sess.Creator = "other"
	if err := s.CheckDocumentPreview(r, sess.ID, eventSeq); err == nil {
		t.Fatal("another user's preview was accepted")
	}
}

func TestChatSkipsAreExplicitAndResumeOnce(t *testing.T) {
	for _, all := range []bool{false, true} {
		t.Run(fmt.Sprint(all), func(t *testing.T) {
			s := New(t.TempDir(), fakeObjects{content: fmt.Sprintf(providerYAML, "http://unused")}, fakeSecrets{val: "fixture"})
			sess := &Session{ID: "s", Title: "ask", Scope: "global"}
			s.sessions()[sess.ID] = sess
			ask := &chatAsk{}
			if err := ask.parse(`{"questions":[{"question":"哪一份文档？"},{"question":"属于哪一类？"}]}`); err != nil {
				t.Fatal(err)
			}
			s.appendUserLocked(&messageTurn{sess: sess, text: "查一下示例"})
			s.appendReply(sess, 1, "", "m", "p", ask, nil, false)
			calls := 0
			s.postChatHook = func(_ context.Context, _ resolvedCfg, payload map[string]any) (string, error) {
				calls++
				raw, _ := json.Marshal(payload)
				prompt := string(raw)
				if strings.Contains(prompt, "属于哪一类？") || all && strings.Contains(prompt, "哪一份文档？") ||
					!strings.Contains(prompt, "用户忽略") || !strings.Contains(prompt, "查一下示例") ||
					strings.Contains(prompt, "ask_user_question") || !all && !strings.Contains(prompt, "示例说明") {
					t.Errorf("incorrect resume context %s", raw)
				}
				return "基于已有资料继续", nil
			}
			answers := []QuestionAnswerItem{{ID: "q1", Skipped: true, Custom: "混合提交"}, {ID: "q2", Skipped: true}}
			submit := func(want int) {
				t.Helper()
				got, status := s.answerSession(context.Background(), sess, "ask-s-1", answers)
				if status != want || want == 200 && got["resumed"] != true {
					t.Fatalf("status %d: %v", status, got)
				}
			}
			submit(400)
			answers[0] = QuestionAnswerItem{ID: "q1", Skipped: all}
			if !all {
				answers[0].Custom = "示例说明"
			}
			before := len(sess.Events)
			submit(200)
			for _, ev := range sess.Events[before:] {
				if ev.Type == "user/message" && (all || strings.Contains(StringOf(ev.Data["answerSummary"]), "未作答")) {
					t.Fatalf("ignored questions must not create user answers: %+v", ev)
				}
			}
			submit(404)
			if waitingForAnswer(sess) || calls != 1 {
				t.Fatal("skip did not settle once")
			}
		})
	}
}

func TestChatIntentBoundaries(t *testing.T) {
	route := ModeRoute{Modes: defaultModes(), Fixed: ModeChat}
	intent := newTurnIntent(route, nil)
	for _, raw := range intent.offer() {
		if strings.Contains(string(raw), "switch_chat_mode") {
			t.Fatal("fixed mode cannot switch")
		}
	}
	if _, err := intent.present(chatToolCallRequest{Name: "present_document", Arguments: `{"title":"x","content":"y"}`}); err != nil {
		t.Fatalf("document draft should be allowed in unified chat: %v", err)
	}
	route.Fixed = ""
	for n := range route.Modes {
		if canonicalMode(route.Modes[n].Name) == ModeChatEdit {
			route.Modes[n].Enabled = false
		}
	}
	intent = newTurnIntent(route, nil)
	if _, err := (&Service{}).changeIntent(context.Background(), nil, 1, 1, intent, chatToolCallRequest{Arguments: `{"mode":"chat-edit"}`}, ""); err == nil {
		t.Fatal("disabled mode")
	}
	var choice completionChoice
	choice.Message.Content = `{"function_call":{"name":"switch_chat_mode","arguments":"{}"}}`
	if _, ok := intentCall(choice, 0); ok {
		t.Fatal("text interpreted as a call")
	}
	var result = map[string]any{}
	intent.observeRun(`{"runs":[{"workflow":"test","run":44}]}`)
	intent.attach(result)
	if result["run"] != int64(44) {
		t.Fatal("missing run")
	}
	intent.observeRun(`{"runs":[{"workflow":"test","run":44},{"workflow":"test","run":43}]}`)
	if intent.run != 0 {
		t.Fatal("stale run")
	}
}

func TestOpenOnlyObservedDocuments(t *testing.T) {
	i := newTurnIntent(ModeRoute{Modes: defaultModes()}, nil)
	call := chatToolCallRequest{Name: "open_document", Arguments: `{"ref":"DesignDoc/example/systems/app/docs/goals.md"}`}
	if _, err := i.present(call); err == nil {
		t.Fatal("accepted unobserved path")
	}
	i.observeDocuments(`{"hits":[{"kind":"Doc","scope":"design/example","name":"systems/app/docs/goals.md","title":"目标"},{"kind":"Doc","scope":"design/example","name":"../hidden.md"}]}`)
	if len(i.documents) != 1 {
		t.Fatalf("invalid candidates: %v", i.documents)
	}
	if _, err := i.present(call); err != nil || i.document["path"] != "systems/app/docs/goals.md" || i.document["content"] != "" {
		t.Fatalf("invalid document ref: %v", i.document)
	}
}

func TestConversationMentionsAreNotCommands(t *testing.T) {
	for _, msg := range []string{"如何提交任务？", "文档里说可以提交任务", "为什么执行工作流 demo 失败", "执行工作流 demo 有什么影响？", "只讨论报个 bug 的流程", "只分析，帮我跑个工作流 demo", "我想知道怎么提个任务"} {
		turn := messageTurn{text: msg, mode: ModeRoute{Modes: defaultModes()}}
		if channel := turn.channel(); channel != channelChat {
			t.Errorf("%q dispatched to %s", msg, channel)
		}
	}
	s := Service{WorkflowAuthoring: &WorkflowAuthoring{}}
	sess := &Session{Workflow: &workflowAuthoringState{}, ModeDecision: &ModeDecision{Mode: ModeTalk, Source: "chat"}}
	for _, msg := range []string{"先解释一下", "改成文档", "确认", "解释如何创建工作流", "创建文档介绍工作流", "先讨论如何新建工作流"} {
		if s.isWorkflowAuthoring(sess, msg) {
			t.Errorf("old workflow captured %q", msg)
		}
	}
}

func TestPresentDocumentSet(t *testing.T) {
	i := newTurnIntent(ModeRoute{Modes: defaultModes()}, &ModeDecision{Mode: ModeDocEdit})
	i.observeDocuments(`{"hits":[{"kind":"Doc","scope":"design/example","name":"docs/a.md"},{"kind":"Doc","scope":"design/example","name":"docs/b.md"},{"kind":"Doc","scope":"design/other","name":"docs/b.md"}]}`)
	call := chatToolCallRequest{Name: "present_document", Arguments: `{"title":"草稿","content":"正文","ref":"DesignDoc/example/docs/a.md","baseSha":"abc1234","related":[{"ref":"DesignDoc/example/docs/b.md","content":"另一份"}]}`}
	for _, pair := range [][2]string{
		{"example/docs/a.md", "example/docs/missing.md"},
		{"example/docs/b.md", "other/docs/b.md"},
		{"docs/b.md", "docs/a.md"},
		{"abc1234", "bad-sha"},
		{"另一份", " "},
		{"DesignDoc/example/docs/a.md", ""},
	} {
		bad := call
		bad.Arguments = strings.Replace(call.Arguments, pair[0], pair[1], 1)
		if _, err := i.present(bad); err == nil || i.document != nil {
			t.Errorf("accepted invalid batch %s", bad.Arguments)
		}
	}
	if _, err := i.present(call); err != nil {
		t.Fatal(err)
	}
	out := map[string]any{}
	i.attach(out)
	d := out["documentPreview"].(map[string]any)
	if d["ref"] != "DesignDoc/example/docs/a.md" || d["baseSha"] != "abc1234" || d["content"] != "正文" || d["related"].([]relatedDraft)[0].Content != "另一份" || d["repo"] != nil || d["path"] != nil {
		t.Fatalf("wrong preview: %v", d)
	}
}
