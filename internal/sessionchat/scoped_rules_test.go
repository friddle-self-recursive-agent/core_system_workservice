package sessionchat

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

type ruleObjects map[string][]*repository.Object

func (r ruleObjects) List(_ context.Context, _, scope string) ([]*repository.Object, error) {
	return r[scope], nil
}

func TestScopedRulesTrackLiveDocuments(t *testing.T) {
	ctx := context.Background()
	objects := ruleObjects{
		"global": {{Name: "baseline", Content: []byte("always check")}},
		"here":   {{Name: "extra", Content: []byte("check here too")}},
		"other":  {{Name: "unrelated", Content: []byte("private to another scope")}},
	}
	svc := New("", nil, nil)
	svc.Lister = objects
	rules := svc.sessionRules(ctx, "here")
	if len(rules.Active) != 4 || !strings.Contains(rules.prompt, "always check") ||
		!strings.Contains(rules.prompt, "check here too") || strings.Contains(rules.prompt, "private to another scope") {
		t.Fatalf("wrong projection: %+v", rules)
	}
	delete(objects, "here")
	rules = svc.sessionRules(ctx, "here")
	if len(rules.Active) != 3 || strings.Contains(rules.prompt, "check here too") {
		t.Fatalf("deleted rule still active: %+v", rules)
	}
}
