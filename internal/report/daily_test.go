package report

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type publicationStore map[string]*repository.Object

func (p publicationStore) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	if o := p[kind+"/"+scope+"/"+name]; o != nil {
		return o, nil
	}
	return nil, repository.ErrNotFound
}
func (p publicationStore) Write(_ context.Context, o *repository.Object, _, _ string) (int64, string, error) {
	p[o.Kind+"/"+o.Scope+"/"+o.Name] = o
	return 1, "create", nil
}

func dailyExample() Spec {
	text := DailyBody{Window: "One day", Workflow: "Run 4 failed", Development: "No PR", Added: "2", Resolved: "0", Reopened: "0", Open: "2", Acceptance: "Awaiting tests", Evidence: "Run 4"}
	return Spec{Type: TypeDaily, Alias: "Daily review", Revision: "2025-09-01", Source: "Workflow/global/review", Target: DailyRule, Stage: "snapshot", Outcome: "partial", Evidence: []string{DailyRule + "@3", "run/4"}, Summary: text.Summary()}
}

func TestDailyContract(t *testing.T) {
	s := dailyExample()
	if err := ValidateSpec(s); err != nil {
		t.Fatal(err)
	}
	for i, alter := range []func(*Spec){
		func(s *Spec) { s.Revision = "2025-02-30" },
		func(s *Spec) { s.Stage = "final" },
		func(s *Spec) { s.Summary = strings.Replace(s.Summary, "## 新增", "## 已解决", 1) },
		func(s *Spec) { s.Summary = strings.Replace(s.Summary, "Awaiting tests", "", 1) },
		func(s *Spec) { s.Summary += "\n## extra" },
		func(s *Spec) { s.Plan = "ChangePlan/demo/latest" },
		func(s *Spec) { s.Evidence = []string{DailyRule + "@3"} },
		func(s *Spec) { s.Source = "" },
	} {
		bad := s
		alter(&bad)
		if ValidateSpec(bad) == nil {
			t.Fatalf("accepted invalid daily report %d", i)
		}
	}
	if err := ValidateSpec(Spec{Type: TypeStatus, Summary: "short"}); err != nil {
		t.Fatal(err)
	}
}

func TestDailyPublishedCopy(t *testing.T) {
	ctx := t.Context()
	store := publicationStore{}
	s := dailyExample()
	if _, _, err := PublishDaily(ctx, store, s); err == nil {
		t.Fatal("missing rules")
	}
	policy := &repository.Object{ResourceVersion: 3, Content: []byte(fmt.Sprintf("spec: {enabled: true, type: rule, requiredInputs: [%s], requiredOutputs: [%s]}", strings.Join(dailyInputs, ", "), strings.Join(dailySections, ", ")))}
	store[DailyRule] = policy
	ref, row, err := PublishDaily(ctx, store, s)
	if err != nil || row.Summary != s.Summary || row.CreatedAt == "" {
		t.Fatal(ref, row, err)
	}
	again, second, err := PublishDaily(ctx, store, s)
	if err != nil || again != ref || second.CreatedAt != row.CreatedAt || len(store) != 2 {
		t.Fatal(again, err)
	}
	policy.ResourceVersion++
	if _, _, err := PublishDaily(ctx, store, s); err == nil {
		t.Fatal("stale rule version")
	}
	policy.ResourceVersion--
	other := s
	other.Summary += " changed"
	store[ref] = Body("global", NameOf(s), other)
	if _, _, err := PublishDaily(ctx, store, s); err == nil {
		t.Fatal("readback mismatch")
	}
	policy.Content = []byte("spec: {enabled: false}")
	if _, err := Record(ctx, store, s); err == nil {
		t.Fatal("disabled scheme")
	}
}
