package main

import (
	"encoding/json"
	"io"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func runCLI(t *testing.T, args ...string) (int, string, string) {
	t.Helper()
	var out, errOut strings.Builder
	code := run(args, &out, &errOut)
	return code, out.String(), errOut.String()
}

func TestTickPublishesReconcileTick(t *testing.T) {
	var got map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/events" {
			t.Fatalf("unexpected %s %s", r.Method, r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		w.Header().Set("Content-Type", "application/json")
		io.WriteString(w, `{"id":"evt-1","type":"ReconcileTick","level":"info","source":"human"}`)
	}))
	defer ts.Close()

	code, out, errOut := runCLI(t, "--server", ts.URL, "tick", "--dedup", "cli-test")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut)
	}
	if got["type"] != "ReconcileTick" || got["dedupKey"] != "cli-test" {
		t.Fatalf("payload=%+v", got)
	}
	sub, _ := got["subject"].(map[string]any)
	if sub["user"] != "console-operator" {
		t.Fatalf("subject=%+v", sub)
	}
	if !strings.Contains(out, "ReconcileTick") {
		t.Fatalf("output=%s", out)
	}
}

func TestApplyParsesFrontmatter(t *testing.T) {
	dir := t.TempDir()
	f := filepath.Join(dir, "doc.yaml")
	content := "---\nname: demo\nscope: global\ndocType: Agent\n---\nkind: Agent\n"
	if err := os.WriteFile(f, []byte(content), 0o600); err != nil {
		t.Fatal(err)
	}
	var got map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/apply" {
			t.Fatalf("path=%s", r.URL.Path)
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, `{"resource":"Agent/global/demo","rv":1,"action":"created"}`)
	}))
	defer ts.Close()

	code, _, errOut := runCLI(t, "--server", ts.URL, "apply", "-f", f, "--dry-run")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut)
	}
	if got["kind"] != "Agent" || got["scope"] != "global" || got["name"] != "demo" {
		t.Fatalf("header parse=%+v", got)
	}
	if got["dryRun"] != true || got["content"] != content {
		t.Fatalf("body=%+v", got)
	}
}

func TestGetScopeQuery(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Path != "/v1/objects/Agent" || r.URL.Query().Get("scope") != "global" {
			t.Fatalf("path=%s query=%s", r.URL.Path, r.URL.RawQuery)
		}
		io.WriteString(w, `{"count":0,"objects":[]}`)
	}))
	defer ts.Close()

	code, out, errOut := runCLI(t, "--server", ts.URL, "get", "Agent", "--scope", "global")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut)
	}
	if !strings.Contains(out, `"count": 0`) {
		t.Fatalf("output=%s", out)
	}
}

func TestPublishHTTPError(t *testing.T) {
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, _ *http.Request) {
		http.Error(w, `{"error":"发布权限拒绝（动作=publish × 域=events）"}`, http.StatusForbidden)
	}))
	defer ts.Close()

	code, _, errOut := runCLI(t, "--server", ts.URL, "event", "publish", "--type", "ReconcileTick")
	if code != 1 {
		t.Fatalf("exit=%d", code)
	}
	if !strings.Contains(errOut, "403") {
		t.Fatalf("stderr=%s", errOut)
	}
}

func TestLoopPublishesLoopRequested(t *testing.T) {
	var got map[string]any
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		// 2026-12-04：loop 会在点火前 GET /v1/workflows/runs 做在途规模安全阀，
		// 该请求无 body——桩必须按路径分流，否则 json.Decode 空 body 会 Fatal。
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/v1/workflows/runs") {
			io.WriteString(w, `{"inflight":0,"runs":[]}`)
			return
		}
		if err := json.NewDecoder(r.Body).Decode(&got); err != nil {
			t.Fatal(err)
		}
		io.WriteString(w, `{"id":"evt-loop","type":"LoopRequested","level":"info","source":"human"}`)
	}))
	defer ts.Close()

	code, out, errOut := runCLI(t, "--server", ts.URL, "loop", "--dedup", "cli-loop-test")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut)
	}
	if got["type"] != "LoopRequested" || got["dedupKey"] != "cli-loop-test" {
		t.Fatalf("payload=%+v", got)
	}
	if !strings.Contains(out, "LoopRequested") {
		t.Fatalf("output=%s", out)
	}
}

// TestLoopDefaultDedupKeyStable issue #49：缺省 dedupKey 同源稳定（不再 unixnano 每次唯一），
// 两次 loop 同主体→同键，cored 侧 LoopRequested 1min 窗口才能聚合防点火风暴。
func TestLoopDefaultDedupKeyStable(t *testing.T) {
	keys := make(chan string, 4)
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method == http.MethodGet && strings.Contains(r.URL.Path, "/v1/workflows/runs") {
			io.WriteString(w, `{"inflight":0,"runs":[]}`)
			return
		}
		var body struct {
			DedupKey string `json:"dedupKey"`
		}
		if err := json.NewDecoder(r.Body).Decode(&body); err != nil {
			t.Fatal(err)
		}
		keys <- body.DedupKey
		io.WriteString(w, `{"id":"evt-loop","type":"LoopRequested","level":"info","source":"human"}`)
	}))
	defer ts.Close()

	for i := 0; i < 2; i++ {
		code, _, errOut := runCLI(t, "--server", ts.URL, "loop")
		if code != 0 {
			t.Fatalf("exit=%d stderr=%s", code, errOut)
		}
	}
	k1, k2 := <-keys, <-keys
	if k1 == "" || k1 != k2 {
		t.Fatalf("同源缺省 dedupKey 应稳定同键，得 %q / %q", k1, k2)
	}
	if !strings.HasPrefix(k1, "cli-loop:") {
		t.Fatalf("缺省 dedupKey 应以 cli-loop: 开头，得 %q", k1)
	}
}

func TestDefaultServerFromFile(t *testing.T) {
	dir := t.TempDir()
	if err := os.MkdirAll(filepath.Join(dir, ".dsh"), 0o700); err != nil {
		t.Fatal(err)
	}
	if err := os.WriteFile(filepath.Join(dir, ".dsh", "cored.addr"), []byte("http://127.0.0.1:1234\n"), 0o600); err != nil {
		t.Fatal(err)
	}
	t.Setenv("HOME", dir)
	t.Setenv("CORED_ADDR", "")
	if got := defaultServer(); got != "http://127.0.0.1:1234" {
		t.Fatalf("defaultServer=%q", got)
	}
}

func TestParseDocHeader(t *testing.T) {
	kind, scope, name := parseDocHeader("---\nname: x\nscope: s\ndocType: Rule\n---\n")
	if kind != "Rule" || scope != "s" || name != "x" {
		t.Fatalf("got %s/%s/%s", kind, scope, name)
	}
}

// TestRunsStaleBatch --stale 走批量回收 POST（缺省只读报告）；--fail 透传 fail=true 终态化。
func TestRunsStaleBatch(t *testing.T) {
	var gotMethod, gotPath string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.RequestURI()
		io.WriteString(w, `{"applied":false,"scanned":2,"failed":1,"needHuman":1,"kept":0,"decisions":[]}`)
	}))
	defer ts.Close()

	code, out, errOut := runCLI(t, "--server", ts.URL, "runs", "--stale")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut)
	}
	if gotMethod != http.MethodPost || gotPath != "/v1/workflows/runs/reap" {
		t.Fatalf("runs --stale 应 POST 批量面（只读）：%s %s", gotMethod, gotPath)
	}
	if !strings.Contains(out, "needHuman") {
		t.Fatalf("output=%s", out)
	}

	code, _, errOut = runCLI(t, "--server", ts.URL, "runs", "--stale", "--fail")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut)
	}
	if gotPath != "/v1/workflows/runs/reap?fail=true" {
		t.Fatalf("runs --stale --fail 应透传 fail=true：%s", gotPath)
	}

	// 无 --stale 仍走原只读 GET runs（既有面零翻转）。
	code, _, errOut = runCLI(t, "--server", ts.URL, "runs")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut)
	}
	if gotMethod != http.MethodGet || gotPath != "/v1/workflows/runs" {
		t.Fatalf("runs 原面应 GET：%s %s", gotMethod, gotPath)
	}
}

// TestTriggersFace — issue #54：corectl triggers 读 /v1/triggers 留痕+execution 投影
// （apply→DocApplied 触发链的 CLI 观察面）。
func TestTriggersFace(t *testing.T) {
	var gotMethod, gotPath string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotMethod, gotPath = r.Method, r.URL.RequestURI()
		io.WriteString(w, `{"count":1,"received":1,"dropped":0,"types":["DocApplied"],"records":[{"seq":1,"type":"DocApplied","execution":{"route":{"executor":"workflow"}}}]}`)
	}))
	defer ts.Close()

	code, out, errOut := runCLI(t, "--server", ts.URL, "triggers")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut)
	}
	if gotMethod != http.MethodGet || gotPath != "/v1/triggers" {
		t.Fatalf("triggers 应 GET /v1/triggers：%s %s", gotMethod, gotPath)
	}
	if !strings.Contains(out, "DocApplied") || !strings.Contains(out, "execution") {
		t.Fatalf("output=%s", out)
	}
}

// TestTriggersResolve — --resolve 走派发决策面并透传 type/involved；缺 type 时 CLI 侧拒绝。
func TestTriggersResolve(t *testing.T) {
	var gotPath string
	ts := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.RequestURI()
		io.WriteString(w, `{"type":"DocApplied","involved":"Agent/global/a","matched":true,"route":"developer-loop","owner":"agent/global/dev","row":3,"execution":{"route":{"executor":"workflow","target":"developer-loop","wired":true}}}`)
	}))
	defer ts.Close()

	code, out, errOut := runCLI(t, "--server", ts.URL, "triggers", "--resolve", "--type", "DocApplied", "--involved", "Agent/global/a")
	if code != 0 {
		t.Fatalf("exit=%d stderr=%s", code, errOut)
	}
	if gotPath != "/v1/triggers/resolve?involved=Agent%2Fglobal%2Fa&type=DocApplied" {
		t.Fatalf("resolve query=%s", gotPath)
	}
	if !strings.Contains(out, "developer-loop") || !strings.Contains(out, "execution") {
		t.Fatalf("output=%s", out)
	}

	// 缺 --type：CLI 侧拒绝，不发 HTTP。
	code, _, errOut = runCLI(t, "--server", ts.URL, "triggers", "--resolve")
	if code != 2 || !strings.Contains(errOut, "--type") {
		t.Fatalf("缺 --type 应 exit=2 且提示：exit=%d stderr=%s", code, errOut)
	}
}
