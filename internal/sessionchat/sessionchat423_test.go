// sessionchat423_test.go —— 会话确认 → Proposal/WorkflowDesign 落库回归（issue #423）：
//
//	① 确认词形表（确认/可以/提交/就这样/同意/落库/apply——中英混排）；
//	② 全链：创建句式 → workflow-creation 草稿挂会话 → 确认词形 → Generate 三重
//	   dry-run → 非 dry-run Apply 落库 → 会话绑 target + assistant/object 留痕；
//	③ 预检未过=草稿保留不落库（不落半边不谎报）；
//	④ 通道缺席（Intake nil）=纯聊天照旧（既有行为面零翻转）。
package sessionchat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/intake"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// fakeApplier Apply 引擎替身（dry-run 恒过；真 Apply 记账——断言落库面）。
type fakeApplier struct {
	mu      sync.Mutex
	applied []*repository.Object
	failMsg string // 非 dry-run 时返回的错误（预检过/落库失败词形断言用）
	denyDry bool   // dry-run 失败（预检未过词形断言用）
}

func (f *fakeApplier) Apply(_ context.Context, o *repository.Object, opt apply.Options) (*apply.Result, error) {
	f.mu.Lock()
	defer f.mu.Unlock()
	if opt.DryRun && f.denyDry {
		return nil, fmt.Errorf("%w: spec 准入拒绝（替身）", apply.ErrDenied)
	}
	if !opt.DryRun && f.failMsg != "" {
		return nil, fmt.Errorf("%s", f.failMsg)
	}
	if !opt.DryRun {
		f.applied = append(f.applied, o)
	}
	return &apply.Result{RV: 1, Action: "create"}, nil
}

func loadSchemeFor423(t *testing.T) *scheme.Scheme {
	t.Helper()
	p := os.Getenv("CORE_SYSTEM_SCHEME")
	if strings.TrimSpace(p) == "" {
		p = filepath.Join("..", "..", "..", "core_design", "core", "scheme.yaml")
	}
	sch, err := scheme.LoadFile(p)
	if err != nil {
		t.Fatalf("LoadFile(%s): %v", p, err)
	}
	return sch
}

func objTestSvc(t *testing.T, ap *fakeApplier) (*Service, *intake.Engine) {
	t.Helper()
	svc := New("", fakeObjects{content: "<provider>"}, fakeSecrets{val: "sk-test"})
	eng := intake.NewEngine(loadSchemeFor423(t), nil, ap, nil)
	svc.AttachIntake(eng)
	return svc, eng
}

func postMessage(t *testing.T, svc *Service, id, text string) map[string]any {
	t.Helper()
	mux := http.NewServeMux()
	svc.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost,
		"/v1/chat/sessions/"+id+"/messages", strings.NewReader(fmt.Sprintf(`{"text":%q}`, text))))
	if rec.Code != http.StatusOK {
		t.Fatalf("发消息 HTTP %d: %s", rec.Code, rec.Body.String())
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("响应解析失败: %v", err)
	}
	return out
}

func getSession(t *testing.T, svc *Service, id string) map[string]any {
	t.Helper()
	mux := http.NewServeMux()
	svc.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodGet, "/v1/chat/sessions/"+id, nil))
	if rec.Code != http.StatusOK {
		t.Fatalf("读会话 HTTP %d", rec.Code)
	}
	var out map[string]any
	if err := json.Unmarshal(rec.Body.Bytes(), &out); err != nil {
		t.Fatalf("响应解析失败: %v", err)
	}
	return out
}

func evTexts(sess map[string]any, typ string) []string {
	out := []string{}
	evs, _ := sess["events"].([]any)
	for _, e := range evs {
		ev, _ := e.(map[string]any)
		if ev == nil || ev["type"] != typ {
			continue
		}
		if blocks, ok := ev["data"].(map[string]any)["content"].([]any); ok {
			for _, b := range blocks {
				if blk, ok := b.(map[string]any); ok {
					if t, _ := blk["text"].(string); t != "" {
						out = append(out, t)
					}
				}
			}
		}
	}
	return out
}

// TestConfirmWords #423 确认词形表（单点判）。
func TestConfirmWords(t *testing.T) {
	for _, w := range []string{"确认", "可以，就这样提交", "提交吧", "就这样", "同意", "落库", "apply"} {
		if !isConfirmWord(w) {
			t.Fatalf("确认词形 %q 未命中", w)
		}
	}
	for _, w := range []string{"今天天气怎么样", "我想创建一个工作流", ""} {
		if isConfirmWord(w) {
			t.Fatalf("非确认句 %q 误命中", w)
		}
	}
}

// TestSessionDraftToApplyFullChain #423 全链：创建句式 → 草稿挂会话 → 确认 → 落库留痕。
func TestSessionDraftToApplyFullChain(t *testing.T) {
	ap := &fakeApplier{}
	svc, _ := objTestSvc(t, ap)
	created := createSession(t, svc, `{}`)
	id, _ := created["id"].(string)
	if id == "" {
		t.Fatal("会话 id 缺席")
	}

	// 第 1 轮：创建句式 → 对象通路建草稿（不调 LLM——channel=object）。
	r1 := postMessage(t, svc, id, "我想创建一个工作流专门处理 fio-market 的 issues")
	if r1["channel"] != "object" {
		t.Fatalf("未走对象通路: %v", r1)
	}
	draft, _ := r1["draft"].(map[string]any)
	if draft == nil || draft["kind"] != "Workflow" {
		t.Fatalf("草稿指针缺席/kind 非目标 Workflow（#425）: %v", draft)
	}
	sess := getSession(t, svc, id)
	if sess["draft"] == nil {
		t.Fatal("草稿未随会话持久化")
	}
	if len(evTexts(sess, "assistant/message")) != 1 {
		t.Fatalf("草稿轮 assistant 事件缺席")
	}

	// 第 2 轮：确认词形 → GenerateWorkflow 物化 Workflow + 同批 Proposal 留痕。
	r2 := postMessage(t, svc, id, "确认")
	if r2["channel"] != "object" {
		t.Fatalf("确认轮未走对象通路: %v", r2)
	}
	ap.mu.Lock()
	n := len(ap.applied)
	var applied, trace *repository.Object
	for _, o := range ap.applied {
		if o.Kind == "Workflow" && applied == nil {
			applied = o
		} else if o.Kind == "Proposal" && trace == nil {
			trace = o
		}
	}
	ap.mu.Unlock()
	if n != 2 || applied == nil || trace == nil {
		t.Fatalf("Apply 落库次数=%d want 2（Workflow 物化 + Proposal 留痕同批）", n)
	}
	if applied.Kind != draft["kind"] || applied.Name != draft["name"] {
		t.Fatalf("落库对象与草稿指针不同源: %s/%s vs %v", applied.Kind, applied.Name, draft)
	}
	if !strings.Contains(string(applied.Content), "fio-market 的 issues") {
		t.Fatalf("落库 YAML 未带目标诉求: %s", applied.Content)
	}
	// #425 模板示例值红线：两个落库对象都不得含示例词形（proposer/console-operator
	// 缺省主体、summary/acceptance 必须来自用户原话）。
	for _, o := range []*repository.Object{applied, trace} {
		for _, bad := range []string{"深色主题", "WCAG"} {
			if strings.Contains(string(o.Content), bad) {
				t.Fatalf("落库对象 %s/%s 含模板示例值 %q（红线）: %s", o.Kind, o.Name, bad, o.Content)
			}
		}
	}
	if !strings.Contains(string(trace.Content), "fio-market 的 issues") {
		t.Fatalf("留痕 Proposal 未带目标诉求（原话投影）: %s", trace.Content)
	}

	// 留痕：草稿消费掉 + 会话绑目标对象 + assistant/object 事件。
	sess = getSession(t, svc, id)
	if sess["draft"] != nil {
		t.Fatal("落库后草稿应被消费")
	}
	tgt, _ := sess["target"].(map[string]any)
	if tgt == nil || tgt["kind"] != applied.Kind || tgt["name"] != applied.Name {
		t.Fatalf("会话 target 绑定缺席: %v", sess["target"])
	}
	if len(evTexts(sess, "assistant/message")) != 2 {
		t.Fatalf("确认轮 assistant 事件缺席")
	}
	objEvs := 0
	for _, e := range sess["events"].([]any) {
		if ev, _ := e.(map[string]any); ev != nil && ev["type"] == "assistant/object" {
			objEvs++
		}
	}
	if objEvs != 1 {
		t.Fatalf("assistant/object 留痕事件=%d want 1", objEvs)
	}
}

// TestSessionDraftPreflightFailKeepsDraft #423 预检未过=草稿保留不落库（不谎报）。
func TestSessionDraftPreflightFailKeepsDraft(t *testing.T) {
	ap := &fakeApplier{denyDry: true}
	svc, _ := objTestSvc(t, ap)
	created := createSession(t, svc, `{}`)
	id, _ := created["id"].(string)
	postMessage(t, svc, id, "我想创建一个工作流专门处理告警")
	postMessage(t, svc, id, "提交")
	ap.mu.Lock()
	n := len(ap.applied)
	ap.mu.Unlock()
	if n != 0 {
		t.Fatalf("预检未过仍落库 %d 次", n)
	}
	sess := getSession(t, svc, id)
	if sess["draft"] == nil {
		t.Fatal("预检未过草稿应保留")
	}
	reply := strings.Join(evTexts(sess, "assistant/message"), " ")
	if !strings.Contains(reply, "未落库") {
		t.Fatalf("回话须如实注记未落库: %s", reply)
	}
}

// TestObjectChannelAbsentKeepsChat #423 通道缺席（Intake nil）=纯聊天照旧。
func TestObjectChannelAbsentKeepsChat(t *testing.T) {
	svc := New("", fakeObjects{content: providerYAML0()}, fakeSecrets{val: "sk-test"})
	created := createSession(t, svc, `{}`)
	id, _ := created["id"].(string)
	r := postMessageAny(t, svc, id, "我想创建一个工作流专门处理告警")
	if _, acted := r["channel"]; acted {
		t.Fatalf("通道缺席仍走对象通路: %v", r)
	}
	sess := getSession(t, svc, id)
	if sess["draft"] != nil {
		t.Fatal("通道缺席不应建草稿")
	}
}

// providerYAML0 最小 Provider 声明（占位 baseUrl——对象通路缺席测试只验证不拦截）。
func providerYAML0() string {
	return `apiVersion: core/v1
kind: Provider
metadata:
  name: openai-default
  scope: global
spec:
  kind: llm
  auth:
    scheme: bearer
    secret:
      source: secret:provider-default-key
  config:
    baseUrl: http://127.0.0.1:1
    defaultModel: probe-model
`
}

// postMessageAny 发消息不限响应码（通道缺席面断言用——503/200 都读 JSON）。
func postMessageAny(t *testing.T, svc *Service, id, text string) map[string]any {
	t.Helper()
	mux := http.NewServeMux()
	svc.Register(mux)
	rec := httptest.NewRecorder()
	mux.ServeHTTP(rec, httptest.NewRequest(http.MethodPost,
		"/v1/chat/sessions/"+id+"/messages", strings.NewReader(fmt.Sprintf(`{"text":%q}`, text))))
	var out map[string]any
	_ = json.Unmarshal(rec.Body.Bytes(), &out)
	return out
}
