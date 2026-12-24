package main

import (
	"context"
	"encoding/json"
	"errors"

	"strings"
	"sync/atomic"
	"testing"
	"unicode/utf8"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type versionedDesignFixture struct {
	apiserver.DesignDocs
	reads        int
	historyReads int
}

func (s *versionedDesignFixture) Read(repo, path string) (*docrepo.Doc, error) {
	s.reads++
	return &docrepo.Doc{Repo: repo, Path: path, Sha: "2222", ContentStr: "plan\nnew step\ntoken=now_hidden\n"}, nil
}
func (s *versionedDesignFixture) Previous(_ context.Context, d *docrepo.Doc) (*docrepo.Doc, error) {
	s.historyReads++
	return &docrepo.Doc{Repo: d.Repo, Path: d.Path, Sha: "1111", ContentStr: "plan\nold step\ntoken=was_hidden\n"}, nil
}

func TestAgentWorkDocumentDiffs(t *testing.T) {
	ctx := t.Context()
	const plan = "DesignDoc/sample/planning.md"
	const regular = "DesignDoc/sample/task.md"
	const rule = "DesignDoc/sample/rules.md"
	f := workFixture{"RuleScheme/global/plan": "{documentDiffRefs: [" + plan + ", " + regular + "]}", "RuleScheme/global/no": "{includeDocumentDiffs: false}", "RuleScheme/global/yes": "{includeDocumentDiffs: true}"}
	fixture := &versionedDesignFixture{}
	var docs atomic.Pointer[apiserver.DesignDocs]
	store := apiserver.WithBundledDesignDocs(fixture)
	docs.Store(&store)
	r := connectorAgentRuntime{workDocs: &docs}
	node := workflow.NodeView{AgentRef: "Agent/global/example", RefDocs: []string{regular}, RefRules: []string{rule}}
	for _, tc := range []struct {
		name           string
		imports        []string
		changes, reads int
	}{
		{"default", nil, 1, 2},
		{"explicit", []string{"RuleScheme/global/plan"}, 2, 3},
		{"off last", []string{"RuleScheme/global/plan", "RuleScheme/global/yes", "RuleScheme/global/no"}, 0, 2},
		{"off first", []string{"RuleScheme/global/no", "RuleScheme/global/plan", "RuleScheme/global/yes"}, 0, 2},
	} {
		t.Run(tc.name, func(t *testing.T) {
			e, err := sessionpolicy.Imports(ctx, f, "sample", tc.imports)
			if err != nil {
				t.Fatal(err)
			}
			fixture.reads, fixture.historyReads = 0, 0
			in := map[string]any{}
			_, _, err = r.workerContext(ctx, workflow.RunRecord{WorkflowScope: "sample"}, node, e, in)
			if err != nil {
				t.Fatal(err)
			}
			work := in["work"].(map[string]any)
			changes, _ := work["documentDiffs"].(map[string]workDocumentDiff)
			refs := work["references"].(map[string]string)
			if len(changes) != tc.changes || fixture.historyReads != tc.changes || fixture.reads != tc.reads || len(refs) != 2 || refs[plan] != "" || refs[rule] == "" {
				t.Fatalf("refs %v, changes %v, reads %d, previous %d", refs, changes, fixture.reads, fixture.historyReads)
			}
			if tc.changes > 0 {
				d := changes[regular]
				if d.Before != "1111" || d.After != "2222" || !strings.Contains(d.Patch, "-old step\n+new step\n") || d.Status != "modified" {
					t.Fatal(d)
				}
			} else if _, exists := work["documentDiffs"]; exists {
				t.Error("disabled field present")
			}
			payload, err := json.Marshal(in)
			if err != nil || strings.Contains(string(payload), "_hidden") {
				t.Fatal("unredacted connector input", err)
			}
		})
	}
	for _, body := range []string{"includeDocumentDiffs: false", "documentDiffRefs: [" + plan + "]"} {
		raw := []byte("kind: RuleScheme\nmetadata: {scope: global, name: switch}\nspec: {" + body + "}\n")
		if err := sessionpolicy.Validator(nil, "RuleScheme")(raw); err != nil {
			t.Fatal(err)
		}
	}
	e := sessionpolicy.Effective{Rules: sessionpolicy.Rule{DocumentDiffRefs: []string{"Doc/other/private"}}}
	node.RefDocs = nil
	node.RefRules = nil
	if _, _, err := r.workerContext(ctx, workflow.RunRecord{WorkflowScope: "sample"}, node, e, map[string]any{}); err == nil {
		t.Fatal("cross-scope reference accepted")
	}
}

func TestDocumentDiffBudgetAndFinalLine(t *testing.T) {
	budget := 600
	d := documentDiff("Doc/sample/text", "1", "2", "a", "a\n", &budget)
	if !strings.Contains(d.Patch, "-a\n\\ No newline at end of file\n+a\n") || budget >= 600 {
		t.Fatal(d)
	}
	d = documentDiff("Doc/sample/text", "", "1", "", strings.Repeat("数据", 800), &budget)
	if !d.Truncated || !utf8.ValidString(d.Patch) || budget > 3 || d.Status != "added" || !strings.Contains(d.Patch, "--- /dev/null") {
		t.Fatal(d, budget)
	}
}

type historicObjectFixture struct {
	repository.Repository
	fail bool
}

func (h historicObjectFixture) Source() string { return "test" }
func (h historicObjectFixture) RevContent(_ context.Context, k, s, n string, rev int64) (string, error) {
	if h.fail || k != "Doc" || s != "sample" || n != "plan" || rev != 6 {
		return "", errors.New("missing")
	}
	return "before", nil
}
func TestVersionedObjectDiff(t *testing.T) {
	budget := 1024
	o := &repository.Object{Kind: "Doc", Scope: "sample", Name: "plan", ResourceVersion: 7}
	for _, fail := range []bool{false, true} {
		d := objectDocumentDiff(t.Context(), historicObjectFixture{fail: fail}, o, "Doc/sample/plan", "after", &budget)
		if fail && (d.Status != "unavailable" || d.Patch != "") || !fail && (d.Before != "6" || d.After != "7" || !strings.Contains(d.Patch, "-before\n")) {
			t.Fatal(d)
		}
	}
}
