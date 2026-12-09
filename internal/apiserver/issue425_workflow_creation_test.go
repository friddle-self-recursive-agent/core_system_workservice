// issue425_workflow_creation_test.go —— workflow-creation 确认终点=物化 Workflow 对象
// 全链回归（issue #425，apiserver 面因为 sessionchat↔apiserver 互相依赖放本包）：
//
//	句式（创建 workflow 专门处理 X）→ chat 草稿会话（字段=用户原话）→「确认」→
//	GenerateWorkflow（原话 spec + 三重 dry-run 真闸门）→ apply.Engine+git repo 落库 →
//	GET /v1/objects/Workflow/global/<名> 可读（issue 复现里是 404）+ GET /v1/workflows
//	清单可见 + Proposal 留痕同批 + spec 词形断言（GhIssueEvent+timer+keywordMatch+
//	judge/回评相位）+ 模板示例值红线（无「深色主题」/WCAG 示例词形）。
package apiserver

import (
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/intake"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
)

func loadScheme425(t *testing.T) *scheme.Scheme {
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

func TestIssue425WorkflowCreationMaterializesWorkflowObject(t *testing.T) {
	sch := loadScheme425(t)
	repo, err := repository.NewGit(t.TempDir(), sch, nil)
	if err != nil {
		t.Fatalf("NewGit: %v", err)
	}
	applier := &apply.Engine{
		Sch: sch, Repo: repo, Bus: eventbus.NewBus(nil), Perm: fixturePerm(t),
		Subject: permission.Subject{User: "chat-test", Roles: []string{permission.DefaultAdmin}},
	}
	chat := sessionchat.New("", repo, nil)
	chat.AttachIntake(intake.NewEngine(sch, repo, applier, nil))

	ts := httptest.NewServer(New(sch, repo, applier, draft.NewStore(nil), nil, nil, nil, nil, nil,
		WithSessionChat(chat)))
	defer ts.Close()
	do := func(method, path string, body string) (int, map[string]any) {
		req, _ := http.NewRequest(method, ts.URL+path, strings.NewReader(body))
		resp, err := http.DefaultClient.Do(req)
		if err != nil {
			return 0, map[string]any{"error": err.Error()}
		}
		defer resp.Body.Close()
		var out map[string]any
		_ = json.NewDecoder(resp.Body).Decode(&out)
		return resp.StatusCode, out
	}

	// ① 建会话 + 创建句式（草稿轮——channel=object，草稿 kind=Workflow）。
	code, created := do(http.MethodPost, "/v1/chat/sessions", `{}`)
	if code != http.StatusOK {
		t.Fatalf("建会话 = %d: %v", code, created)
	}
	id, _ := created["id"].(string)
	if id == "" {
		t.Fatalf("会话 id 缺席: %v", created)
	}
	code, r1 := do(http.MethodPost, "/v1/chat/sessions/"+id+"/messages",
		`{"text":"我想创建一个工作流专门处理 fio-market 的 issues。判断并处理"}`)
	if code != http.StatusOK {
		t.Fatalf("草稿轮 = %d: %v", code, r1)
	}
	if r1["channel"] != "object" {
		t.Fatalf("草稿轮未走对象通路: %v", r1)
	}
	d, _ := r1["draft"].(map[string]any)
	if d == nil || d["kind"] != "Workflow" {
		t.Fatalf("草稿指针缺席/kind 非目标 Workflow: %v", d)
	}
	name, _ := d["name"].(string)
	if !strings.Contains(name, "fio-market") {
		t.Fatalf("workflow 名未从 goal 派生: %v", d)
	}

	// ② 确认 → 真 Apply（三重 dry-run 真闸门过）物化 Workflow + Proposal 留痕同批。
	code, r2 := do(http.MethodPost, "/v1/chat/sessions/"+id+"/messages", `{"text":"确认"}`)
	if code != http.StatusOK {
		t.Fatalf("确认轮 = %d: %v", code, r2)
	}
	if r2["channel"] != "object" {
		t.Fatalf("确认轮未走对象通路: %v", r2)
	}
	if reply, _ := r2["reply"].(string); !strings.Contains(reply, "物化 Workflow") {
		t.Fatalf("确认回执未注记 Workflow 物化: %v", r2["reply"])
	}

	// ③ Workflow 对象可读（issue 复现：这里是 404 的缺口本体）。
	code, obj := do(http.MethodGet, "/v1/objects/Workflow/global/"+name, "")
	if code != http.StatusOK {
		t.Fatalf("GET /v1/objects/Workflow/global/%s = %d（#425 缺口未收口）: %v", name, code, obj)
	}
	// ④ /v1/workflows 清单可见（issue 复现：清单无新行）。
	code, list := do(http.MethodGet, "/v1/workflows", "")
	if code != http.StatusOK {
		t.Fatalf("GET /v1/workflows = %d", code)
	}
	raw, _ := json.Marshal(list)
	if !strings.Contains(string(raw), name) {
		t.Fatalf("/v1/workflows 清单无新 workflow %s: %.400s", name, raw)
	}

	// ⑤ 文档库底层词形断言：spec 由 goal 生成合法词形（fio-market-issues 同形）。
	wf, err := repo.Get(nil, "Workflow", "global", name)
	if err != nil {
		t.Fatalf("repo.Get Workflow: %v", err)
	}
	content := string(wf.Content)
	for _, frag := range []string{"GhIssueEvent", "keywordMatch", "timer", "judge", "回评", "fio-market"} {
		if !strings.Contains(content, frag) {
			t.Fatalf("Workflow spec 缺词形 %q: %s", frag, content)
		}
	}
	for _, bad := range []string{"深色主题", "WCAG"} {
		if strings.Contains(content, bad) {
			t.Fatalf("Workflow spec 含模板示例值 %q（红线）: %s", bad, content)
		}
	}

	// ⑥ Proposal 留痕同批落库（字段=用户原话投影，非模板示例）。
	props, err := repo.List(nil, "Proposal", "global")
	if err != nil {
		t.Fatalf("repo.List Proposal: %v", err)
	}
	traceFound := false
	for _, p := range props {
		if strings.Contains(string(p.Content), "fio-market 的 issues") {
			traceFound = true
		}
	}
	if !traceFound {
		t.Fatalf("Proposal 留痕缺席（同批要求）: %d 条", len(props))
	}
}
