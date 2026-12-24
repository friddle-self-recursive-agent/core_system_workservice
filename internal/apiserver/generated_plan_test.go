package apiserver

import (
	"context"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"testing"
)

type planReader struct{ *fakeObjects }

func (f planReader) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	for _, o := range f.objs {
		if o.Kind == kind && o.Scope == scope && o.Name == name {
			return o, nil
		}
	}
	return nil, repository.ErrNotFound
}
func TestGeneratedWorkflowPlan(t *testing.T) {
	reader := planReader{&fakeObjects{objs: []*repository.Object{{Kind: schemelib.KindWorkflowPlan, Scope: "global", Name: "plan-run32", Content: []byte("metadata: {summary: ignored}\nspec:\n  summary: |-\n    review changes\n    details\n  items: [{key: task, title: Check, action: defer, reason: 'judge: bind'}]\n")}}}}
	if s := planSummaryOf(reader, 32); s != "review changes" {
		t.Fatal(s)
	}
	rows := attentionRequests(reader, nil, nil)
	if len(rows) != 1 || rows[0].Digest != "Check" {
		t.Fatalf("%+v", rows)
	}
}
