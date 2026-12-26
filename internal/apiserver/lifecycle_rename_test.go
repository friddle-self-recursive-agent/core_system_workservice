package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/secretstore"
)

type renameSecretFace struct{ infos []secretstore.SecretInfo }

func (s *renameSecretFace) List() ([]secretstore.SecretInfo, error) { return s.infos, nil }
func (s *renameSecretFace) Set(string, string) error                { return nil }
func (s *renameSecretFace) Delete(string) error                     { return nil }

func TestSystemRenameAPIPreviewConfirmAndDesignPathBlocker(t *testing.T) {
	sch, err := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Scheme, builtin: true, storage: core/scheme.yaml}
    - {kind: ServiceDesc, builtin: true, storage: systems/<name>/system.yaml}
    - {kind: Task, storage: "global/tasks/<name>.yaml | systems/<s>/tasks/<name>.yaml"}
`))
	if err != nil {
		t.Fatal(err)
	}
	sch.EnableDocuments()
	sch.EnableLifecycle()
	repo, err := repository.OpenSQLite(t.TempDir()+"/docs.db", sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	old, next := "sample-old", "sample-new"
	if _, _, err := repo.Write(context.Background(), lc.Body("ServiceDesc", old, old,
		lc.Map{"initialState": "design", "goalRef": "design/systems/" + old + "/docs/goal.md"}, nil, 0), "test", ""); err != nil {
		t.Fatal(err)
	}
	docs := &fakeDocs{files: []docrepo.File{{Repo: "design", Path: "systems/" + old + "/docs/goal.md"}}}
	secrets := &renameSecretFace{}
	perm := permission.NewLoadedSystem()
	bus := eventbus.NewBus(nil)
	d := &deps{sch: sch, objects: repo, applier: &apply.Engine{Sch: sch, Repo: repo, Perm: perm},
		publisher: &eventpub.Publisher{Sch: sch, Bus: bus}, o: &options{perm: perm, bus: bus, designDocs: docs, secrets: secrets}}
	mux := http.NewServeMux()
	registerLifecycle(d, mux)
	post := func(q lc.Request, expected int) lc.Plan {
		t.Helper()
		raw, _ := json.Marshal(q)
		req := withSubjectSource(httptest.NewRequest("POST", "/v1/system/lifecycle", strings.NewReader(string(raw))), SubjectSourceSession)
		req.Header.Set(SubjectHeader, `{"user":"operator","roles":["global/admin"]}`)
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, req)
		if w.Code != expected {
			t.Fatalf("HTTP %d expected %d: %s", w.Code, expected, w.Body.String())
		}
		var p lc.Plan
		if expected == 200 {
			if err := json.Unmarshal(w.Body.Bytes(), &p); err != nil {
				t.Fatal(err)
			}
		} else {
			var response struct {
				Plan lc.Plan `json:"plan"`
			}
			if err := json.Unmarshal(w.Body.Bytes(), &response); err != nil {
				t.Fatal(err)
			}
			p = response.Plan
		}
		return p
	}
	q := lc.Request{Operation: "rename", System: old, Replacement: next}
	blocked := post(q, 200)
	if blocked.Phase != "Blocked" || !strings.Contains(strings.Join(blocked.Blockers, " "), "设计仓仍有旧系统路径") {
		t.Fatalf("design path should block: %+v", blocked)
	}
	docs.files = nil
	d.o.lifecycleRepos = map[string]string{old: "/code/old"}
	secrets.infos = []secretstore.SecretInfo{{Name: "api-key", System: old}}
	blocked = post(q, 200)
	joined := strings.Join(blocked.Blockers, " ")
	if !strings.Contains(joined, "代码仓绑定") || !strings.Contains(joined, "api-key") {
		t.Fatalf("external authorities should block: %v", blocked.Blockers)
	}
	d.o.lifecycleRepos = nil
	secrets.infos = nil
	cfg, err := repo.GetSessionConfig(context.Background())
	if err != nil {
		t.Fatal(err)
	}
	cfg.ScopeScheme = map[string][]repository.SessionStageScheme{old: {}}
	if _, err := repo.SetSessionConfig(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	blocked = post(q, 200)
	if !strings.Contains(strings.Join(blocked.Blockers, " "), "会话方案仍按旧作用域登记") {
		t.Fatalf("session configuration should block: %v", blocked.Blockers)
	}
	cfg.ScopeScheme = map[string][]repository.SessionStageScheme{}
	if _, err := repo.SetSessionConfig(context.Background(), cfg); err != nil {
		t.Fatal(err)
	}
	p := post(q, 200)
	if len(p.Blockers) != 0 || len(p.Digest) != 64 || p.Replacement != next {
		t.Fatalf("preview: %+v", p)
	}
	q.Confirm = p.Digest
	committed := post(q, 200)
	if committed.Phase != "Completed" || committed.Receipt == "" {
		t.Fatalf("confirm: %+v", committed)
	}
	if _, err := repo.Get(context.Background(), "ServiceDesc", next, next); err != nil {
		t.Fatal(err)
	}
	if again := post(q, 200); again.Receipt != committed.Receipt {
		t.Fatalf("retry lost receipt: %+v", again)
	}
	q.Confirm = p.Digest[:24] + strings.Repeat("0", 40)
	if q.Confirm == p.Digest {
		q.Confirm = p.Digest[:24] + strings.Repeat("1", 40)
	}
	post(q, 409)
}
