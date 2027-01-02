package apiserver

import (
	"context"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestGraphitiRunContext(t *testing.T) {
	sch, err := scheme.Load([]byte(`apiVersion: core/v1
kind: Scheme
metadata: {name: test, scope: builtin}
spec:
  version: core/v1
  kinds:
    - {kind: Report, storage: global/reports/<name>.yaml}
`))
	if err != nil {
		t.Fatal(err)
	}
	store, err := runtimestore.Open("sqlite", filepath.Join(t.TempDir(), "runs.db"))
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err = store.AppendRun(runtimestore.RunRow{Run: 1, Workflow: "review", Status: "converged", Involved: "Task/shop/work"}); err != nil {
		t.Fatal(err)
	}
	lib, _ := workcontext.New(nil, nil)
	const ref = "Report/global/check"
	a := workcontext.AttemptRecord{Run: 1, Plan: "Task/shop/work", Node: "test", Attempt: "first", At: time.Now(), Partition: "private-partition", Pending: []string{"private-note"}, Manifest: []workcontext.Entry{
		{Ref: ref, Hash: "digest", Revision: "2", Selector: "private-heading", Digest: "sent", View: "summary"},
		{Ref: "Report/global/deleted", Hash: "removed"},
		{Ref: "Secret/global/private", Hash: "omitted"},
	}, Reads: []string{ref}, Citations: []string{ref}}
	if err = lib.SaveAttempt(a); err != nil {
		t.Fatal(err)
	}
	src := &ctxFakeSrc{objs: []*repository.Object{{Kind: "Report", Scope: "global", Name: "check"}}}
	h := New(sch, src, nil, nil, nil, workflow.NewRunLog(nil), nil, nil, nil, WithRunRecordStore(store), WithSessionLibrary(lib), WithLessonReplay(func(_ context.Context, _ *workcontext.AttemptRecord) []LessonEvidence {
		return []LessonEvidence{{Verifier: 2, Criterion: "check", Lesson: "approved-digest"}}
	}))
	read := func(attempt string, grant, system bool) (int, string) {
		r := httptest.NewRequest("GET", "/v1/workflows/runs/1/context?node=test&attempt="+attempt, nil)
		ctx := repository.WithDocumentAccess(r.Context(), "viewer", func(scope, action string) bool { return grant && scope == "global" && action == "read" })
		ctx = context.WithValue(ctx, visibilityKey{}, &consoleVisibility{read: func(path string) bool { return system && path == "systems/shop" }})
		out := httptest.NewRecorder()
		h.ServeHTTP(out, r.WithContext(ctx))
		return out.Code, out.Body.String()
	}
	if code, body := read("first", true, true); code != 200 || !strings.Contains(body, ref) || !strings.Contains(body, `"read":true`) || strings.Contains(body, "private") || strings.Contains(body, "deleted") {
		t.Fatal(code, body)
	}
	if code, body := read("first", false, true); code != 200 || strings.Contains(body, ref) {
		t.Fatal(code, body)
	}
	if code, body := read("first", true, false); code != 404 {
		t.Fatal(code, body)
	}
	if code, body := read("first&replay=true", true, true); code != 200 || strings.Contains(body, "approved-digest") {
		t.Fatal("hidden manifest leaked", body)
	}
	a.Attempt = "public"
	a.Manifest = a.Manifest[:1]
	if err = lib.SaveAttempt(a); err != nil {
		t.Fatal(err)
	}
	if code, body := read("public&replay=true", true, true); code != 200 || !strings.Contains(body, "approved-digest") || strings.Contains(body, "private") {
		t.Fatal(code, body)
	}
	if code, body := read("public", true, true); code != 200 || strings.Contains(body, "approved-digest") {
		t.Fatal("replay was not requested", body)
	}
	if code, body := read("retry", true, true); code != 404 {
		t.Fatal(code, body)
	}
}
