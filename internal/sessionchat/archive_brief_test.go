package sessionchat

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docimport"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

func TestArchiveMessageContext(t *testing.T) {
	var payload bytes.Buffer
	z := zip.NewWriter(&payload)
	for name, body := range map[string]string{"docs/brief.md": "brief-sentinel", "./ignored.md": "skip-me", "../outside.md": "skip-me", "nested/.config/s.txt": "skip-me", "run.py": "skip-me", "large.txt": strings.Repeat("x", 180000)} {
		w, err := z.Create(name)
		if err != nil {
			t.Fatal(err)
		}
		if _, err := io.WriteString(w, body); err != nil {
			t.Fatal(err)
		}
	}
	if err := z.Close(); err != nil {
		t.Fatal(err)
	}
	for _, staged := range []bool{false, true} {
		t.Run(fmt.Sprint(staged), func(t *testing.T) {
			s := New(t.TempDir(), fakeObjects{content: fmt.Sprintf(providerYAML, "https://example.test")}, fakeSecrets{val: "fixture"})
			s.DocumentImport = &docimport.Service{}
			s.DocumentStaging = t.TempDir()
			s.ChatTasks = &actionTaskPublisher{}
			s.ChatTools = &fakeChatTools{}
			sess := &Session{ID: "sc-fixture", Title: "fixture", Creator: "member"}
			s.sessions()[sess.ID] = sess
			mux := http.NewServeMux()
			s.Register(mux)
			count := 0
			s.postChatHook = func(ctx context.Context, cfg resolvedCfg, in map[string]any) (string, error) {
				count++
				prompt := in["messages"].([]map[string]any)[1]["content"].(string)
				if !strings.Contains(prompt, "brief-sentinel") || !strings.Contains(prompt, "发布任务") || strings.Contains(prompt, "skip-me") {
					t.Fatalf("wrong prompt %.220s", prompt)
				}
				b, _ := json.Marshal(in["tools"])
				if !strings.Contains(string(b), "task_submit") || !strings.Contains(string(b), "context_find") {
					t.Error("missing task or read tool")
				}
				return "ok", nil
			}
			send := func(typ string, b io.Reader) {
				req := httptest.NewRequest("POST", "/v1/chat/sessions/sc-fixture/messages", b)
				req = req.WithContext(repository.WithDocumentAccess(req.Context(), "member", func(string, string) bool { return true }))
				req.Header.Set("Content-Type", typ)
				w := httptest.NewRecorder()
				mux.ServeHTTP(w, req)
				if w.Code != 200 {
					t.Fatalf("%d %s", w.Code, w.Body.String())
				}
			}
			text := "发布任务：按附件核对导入模块"
			if staged {
				text = ""
			}
			typ, body := multipartFileBody(t, text, "upload", "packet.zip", payload.String())
			for range 2 {
				send(typ, bytes.NewReader(body.Bytes()))
			}
			if staged {
				if count != 0 || sess.DocumentDraft == nil {
					t.Fatal("staging lost")
				}
				send("application/json", strings.NewReader(`{"text":"发布任务：按附件核对导入模块","requestId":"follow"}`))
			}
			if count != 1 {
				t.Fatalf("got %d calls", count)
			}
			b, _ := json.Marshal(sess.Events)
			if strings.Contains(string(b), "brief-sentinel") || !strings.Contains(string(b), "发布任务") {
				t.Error("archive data leaked or user intent lost")
			}
		})
	}
}

func TestAttachmentToolLimits(t *testing.T) {
	tools := []string{ToolSandboxExec, ToolTaskSubmit, ToolWorkflowRun, ToolContextFind}
	i := turnIntent{attachment: true}
	if got := i.filterAttachmentTools(tools); !slices.Equal(got, []string{ToolContextFind}) {
		t.Fatal(got)
	}
	i.attachmentTask = true
	if got := i.filterAttachmentTools(tools); !slices.Equal(got, []string{ToolTaskSubmit, ToolContextFind}) {
		t.Fatal(got)
	}
	for _, text := range []string{"发布任务：实现导入", "不要导入附件", "如何导入？", "只分析归档问题", "评估导入模块", "如何实现批量导入", "导入功能需要调整"} {
		if wantsDocumentImport(text) {
			t.Error(text)
		}
	}
	for _, text := range []string{"把附件导入文档库", "导入到 scope：shop", "导入附件到 scope：shop-orders", "import zip to scope: shop"} {
		if !wantsDocumentImport(text) {
			t.Errorf("lost explicit import %q", text)
		}
	}
	if !wantsArchiveContext("system就是shop-orders 默认就dev") || wantsDocumentImport("system就是shop-orders 默认就dev") {
		t.Fatal("system clarification should use the brief without writing")
	}
}

func TestArchiveTaskReceipt(t *testing.T) {
	call := `{"choices":[{"finish_reason":"tool_calls","message":{"tool_calls":[{"id":"a","type":"function","function":{"name":"task_submit","arguments":"{\"text\":\"orders: dev pilot\"}"}},{"id":"b","type":"function","function":{"name":"task_submit","arguments":"{\"text\":\"duplicate\"}"}}]}}]}`
	stop := `{"choices":[{"finish_reason":"stop","message":{"content":"ok"}}]}`
	for _, tc := range []struct {
		text             string
		readable, submit bool
	}{
		{"发布任务：按附件核对", true, true},
		{"发布任务：按附件核对", false, false},
		{"系统就是orders 默认就dev", true, false},
		{"只分析附件，不要执行", true, false},
	} {
		s := New(t.TempDir(), fakeObjects{}, nil)
		tasks := &actionTaskPublisher{}
		s.ChatTasks = tasks
		s.ChatTools = &fakeChatTools{}
		s.Client = &http.Client{Transport: &stubTransport{bodies: []string{call, stop}}}
		sess := &Session{ID: "sc-orders"}
		s.sessions()[sess.ID] = sess
		mode := Mode{Name: ModeTalk, Enabled: true, Tools: []string{ToolContextFind, ToolTaskSubmit}}
		turn := &messageTurn{sess: sess, text: tc.text, fileContext: "\nbrief", fileReadable: tc.readable, mode: ModeRoute{Modes: []Mode{mode}}, decision: &ModeDecision{Mode: ModeTalk, Source: "fixed"}}
		_, err := s.generateReply(context.Background(), turn, resolvedCfg{BaseURL: "http://stub", Model: "model"}, nil, "", &chatAsk{}, 1)
		if err != nil {
			t.Fatal(err)
		}
		count := 0
		for _, e := range sess.Events {
			if e.Data["eventId"] == "evt-1" && e.Data["run"] == int64(9) {
				count++
			}
		}
		if tc.submit && (count != 1 || tasks.text != "orders: dev pilot") || !tc.submit && (count != 0 || tasks.text != "") {
			t.Errorf("turn %+v: %d receipts, task %q", tc, count, tasks.text)
		}
	}
}
