package sessionchat

import (
	"context"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"slices"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
)

type graphObjects struct {
	policyObjects
	docs map[string]*repository.Object
}

func (o *graphObjects) Get(ctx context.Context, k, scope, n string) (*repository.Object, error) {
	var spec map[string]any
	switch k + "/" + scope + "/" + n {
	case "ChatModeScheme/global/temporal":
		spec = sessionpolicy.DefaultSpec(k)
		spec["sessionSchemeRef"] = "SessionScheme/global/temporal"
	case "SessionScheme/global/temporal":
		spec = map[string]any{"type": "session", "memoryModeRef": sessionpolicy.GraphitiMemory}
	default:
		if d := o.docs[k+"/"+scope+"/"+n]; d != nil {
			return d, nil
		}
		return o.policyObjects.Get(ctx, k, scope, n)
	}
	b, _ := json.Marshal(map[string]any{"kind": k, "metadata": map[string]string{"scope": scope, "name": n}, "spec": spec})
	return &repository.Object{Kind: k, Scope: scope, Name: n, ResourceVersion: 1, Content: b}, nil
}
func (o *graphObjects) DocumentHistory(ctx context.Context, k, s, n string) ([]repository.DocHistoryRow, error) {
	return []repository.DocHistoryRow{{Rev: 1, AppliedAt: time.Unix(1, 0)}, {Rev: 2, AppliedAt: time.Unix(100, 0)}}, nil
}
func (o *graphObjects) RevContent(ctx context.Context, k, s, n string, rv int64) (string, error) {
	d, _ := o.Get(ctx, k, s, n)
	return strings.Replace(string(d.Content), "current", "earlier", 1), nil
}

func TestGraphitiChatRoundTrip(t *testing.T) {
	dir := t.TempDir()
	src := &graphObjects{docs: map[string]*repository.Object{}}
	var grants []string
	now := time.Now().Truncate(time.Millisecond)
	var s *Service
	var mux *http.ServeMux
	var modelInput string
	open := func() {
		s = New(dir, src, fakeSecrets{val: "fixture"})
		s.now = func() time.Time { return now }
		s.Index = contextidx.New(nil, nil)
		s.Schemes = true
		s.Composer = func(_ *http.Request, _ Selection, _ []string) (References, error) {
			return References{Allowed: grants}, nil
		}
		s.postChatHook = func(_ context.Context, _ resolvedCfg, input map[string]any) (string, error) {
			modelInput = input["messages"].([]map[string]any)[1]["content"].(string)
			return "模型输出使用 fake-value。", nil
		}
		mux = http.NewServeMux()
		s.Register(mux)
	}
	open()
	post := func(user, path, body string, status int) string {
		t.Helper()
		r := httptest.NewRequest("POST", "/v1/chat/sessions"+path, strings.NewReader(body))
		r = r.WithContext(repository.WithDocumentAccess(r.Context(), user, func(scope, act string) bool { return act == "read" }))
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != status {
			t.Fatalf("want %d got %d %s", status, w.Code, w.Body.String())
		}
		return w.Body.String()
	}
	create := func(user string) string {
		var result struct{ SessionID string }
		raw := post(user, "", `{"chatSchemeRef":"ChatModeScheme/global/temporal"}`, 200)
		if json.Unmarshal([]byte(raw), &result) != nil || result.SessionID == "" {
			t.Fatal(raw)
		}
		s.sessions()[result.SessionID].Title = "test"
		return result.SessionID
	}
	first := create("alice")
	post("alice", "/"+first+"/messages", `{"text":"订单服务使用 PostgreSQL。"}`, 200)
	now = now.Add(time.Second)
	target := create("alice")
	post("alice", "/"+target+"/messages", `{"text":"订单服务用的什么数据库？"}`, 200)
	if !strings.Contains(modelInput, "PostgreSQL") || strings.Contains(modelInput, "fake-value") {
		t.Fatalf("model input %s", modelInput)
	}
	open()
	path := "/" + target + "/memory/search"
	query := `{"query":"订单服务"}`
	check := func(want bool) {
		t.Helper()
		body := post("alice", path, query, 200)
		if strings.Contains(body, "PostgreSQL") != want || strings.Contains(body, "fake-value") {
			t.Fatalf("wanted visible=%v, got %s", want, body)
		}
	}
	check(true)
	post("bob", path, query, 404)
	for _, input := range []string{`{"query":"a","verified":true}`, `{"query":"a","allowed":["secret"]}`, `{"query":"a","limit":13}`, `{"query":"a","maxDepth":3}`, `{"query":"a","knownAt":"2100-01-01T00:00:00Z"}`, `{} {}`} {
		post("alice", path, input, 400)
	}
	grants = []string{}
	check(false)
	grants = []string{"ChatSession/chat/" + first}
	check(true)
	old := s.sessions()[first]
	saved := old.Scope
	old.Scope = "another"
	check(false)
	old.Scope = saved
	old.DocumentScope = "unrelated"
	check(false)
	old.DocumentScope = ""
	oldScheme := old.ChatSchemeRef
	old.ChatSchemeRef = ""
	check(false)
	old.ChatSchemeRef = oldScheme
	var marked *Event
	for i := range old.Events {
		if old.Events[i].Data["graphitiSource"] != nil {
			marked = &old.Events[i]
			break
		}
	}
	if marked == nil {
		t.Fatal("user event was not attributed")
	}
	body := marked.Data["content"]
	marked.Data["content"] = []map[string]any{{"text": "订单服务使用 PostgreSQL。另一个项目使用 X。"}}
	check(false)
	marked.Data["content"] = body
	check(true)
	old.Creator = "bob"
	check(false)
	old.Creator = "alice"
	old.Selection = &Selection{System: "another"}
	check(false)
	old.Selection = nil
	now = now.Add(31 * 24 * time.Hour)
	check(false)
	now = now.Add(-31 * 24 * time.Hour)
	check(true)
	delete(s.sessions(), first)
	check(false)
	s.sessions()[first] = old
	post("alice", "/"+first+"/messages", `{"text":"清空本会话记忆"}`, 200)
	check(false)
	s.sessions()[target].ChatSchemeRef = ""
	post("alice", path, query, 403)
	s.sessions()[target].ChatSchemeRef = "ChatModeScheme/global/temporal"

	for _, name := range []string{"root", "test"} {
		meta := "title: current\n  importance: 100\n  tags: [engine]"
		if name == "test" {
			meta = "trace: {implements: [{doc: Agent/global/root, designRev: '1'}]}"
		}
		raw := fmt.Sprintf("kind: Agent\nmetadata:\n  name: %s\n  scope: global\n  %s\nspec: {autoLevel: auto}\n", name, meta)
		d := &repository.Object{Kind: "Agent", Scope: "global", Name: name, ResourceVersion: 2, Content: []byte(raw)}
		ref := "Agent/global/" + name
		grants = append(grants, ref)
		src.docs[ref] = d
		s.Index.UpdateObject(d)
	}
	// A full document page must not mask an exact statement from another
	// session. A named seed still gets first use of the same one-item limit.
	post("alice", "/"+first+"/messages", `{"text":"订单服务使用 PostgreSQL。"}`, 200)
	search := func(input string) graphItem {
		t.Helper()
		var page graphResult
		body := post("alice", path, input, 200)
		if err := json.Unmarshal([]byte(body), &page); err != nil || len(page.Items) != 1 {
			t.Fatal(body, err)
		}
		return page.Items[0]
	}
	if item := search(`{"query":"current root","limit":1}`); item.Fact != nil {
		t.Fatal("unexpected private match", item)
	}
	if item := search(`{"query":"订单服务 current root","limit":1}`); item.Fact == nil || item.Fact.Value != "PostgreSQL" {
		t.Fatal("document recall hid the matching private statement", item)
	}
	if item := search(`{"query":"订单服务","seeds":["Agent/global/root"],"limit":1}`); item.Ref != "Agent/global/root" {
		t.Fatal("explicit seed lost priority", item)
	}

	input := `{"seeds":["Agent/global/root"],"candidates":["Agent/global/test"],"validAt":"1970-01-01T00:00:20Z","maxDepth":1}`
	if got := post("alice", path, input, 200); !strings.Contains(got, "implements") || !strings.Contains(got, "rev:1") {
		t.Fatal(got)
	}
	if got := post("alice", path, `{"seeds":["Agent/global/root"]}`, 200); strings.Contains(got, "implements") || !strings.Contains(got, "rev:2") {
		t.Fatal(got)
	}
	grants = grants[:2]
	if got := post("alice", path, input, 200); strings.Contains(got, "Agent/global/test") {
		t.Fatal(got)
	}
	if slices.Contains(s.declaredChatTools(Mode{}), ToolGraphSearch) || !slices.Contains(s.declaredChatTools(Mode{Tools: []string{ToolGraphSearch}}), ToolGraphSearch) {
		t.Fatal("tool opt-in")
	}
	r := httptest.NewRequest("POST", "/v1/chat/sessions"+path, nil)
	ctx := repository.WithDocumentAccess(t.Context(), "alice", func(s, action string) bool { return action == "read" })
	state := &graphTurn{request: r, ref: s.sessions()[target].ChatSchemeRef, remaining: 6000, seen: map[string]bool{}}
	ctx = context.WithValue(ctx, graphTurnKey{}, state)
	tool := func(want int) {
		t.Helper()
		got, err := s.graphTool(ctx, s.sessions()[target], `{"seeds":["Agent/global/root"]}`)
		var out graphResult
		if err != nil || json.Unmarshal([]byte(got), &out) != nil || out.Added != want || len(out.Items) != want {
			t.Fatal(got, err)
		}
	}
	tool(1)
	room := state.remaining
	tool(0)
	if state.remaining != room {
		t.Fatal("charged twice")
	}
	grants = []string{}
	state.seen = nil
	state.hashes = nil
	tool(0)
	grants = []string{"Agent/global/root"}
	ctx = References{Allowed: []string{}}.WithSearchGrants(ctx)
	tool(0)
	if _, err := s.graphTool(t.Context(), s.sessions()[target], query); err == nil {
		t.Fatal("unbound tool")
	}
}
