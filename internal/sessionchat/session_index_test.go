package sessionchat

import (
	"context"
	"slices"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func testChatSession() *Session {
	return &Session{
		ID:        "sc-20261226-010101-0001",
		Creator:   "friddle",
		Title:     "查询 Provider 配置",
		Scope:     "drama-web",
		Agent:     "cored-chat",
		UpdatedAt: 1798260000,
		Events: []Event{
			{Seq: 1, Type: schemelib.ChatEventTypeUserMessage, Data: map[string]any{"content": []map[string]any{{"type": "text", "text": "查一下 Provider/global/gh 的 GitHub 配置"}}}},
			{Seq: 2, Type: schemelib.ChatEventTypeAssistantMessage, Data: map[string]any{"content": []map[string]any{{"type": "text", "text": "已检索到 GitHub 账号 Provider，使用 api.github.com。"}}}},
		},
	}
}

func TestChatSessionDocIndexed(t *testing.T) {
	sess := testChatSession()
	d := ChatSessionDoc(sess)
	if d == nil {
		t.Fatal("chat session doc is nil")
	}
	if d.Kind != ChatSessionKind || d.Scope != ChatSessionScope || d.Name != sess.ID {
		t.Fatalf("key = %s/%s/%s", d.Kind, d.Scope, d.Name)
	}
	if d.Owner != "friddle" {
		t.Fatalf("owner = %q", d.Owner)
	}
	if !strings.Contains(d.Digest, "Provider/global/gh") {
		t.Fatalf("digest = %q", d.Digest)
	}
	for _, want := range []string{"kind:ChatSession", "system:drama-web", "agent:cored-chat"} {
		if !slices.Contains(tagKeysOf(d.Tags), want) {
			t.Fatalf("tags = %v, missing %s", d.Tags, want)
		}
	}
	if !slices.Contains(d.Related, "Provider/global/gh") {
		t.Fatalf("related = %v", d.Related)
	}
	for _, word := range []string{"provider", "github", "drama"} {
		if !slices.Contains(d.Keywords, word) {
			t.Fatalf("keywords missing %q: %v", word, d.Keywords)
		}
	}
	ix := contextidx.New(nil, nil)
	svc := &Service{Index: ix}
	svc.IndexChatSession(sess)
	hits := ix.Find(contextidx.FindQuery{Q: "GitHub", RequireContentMatch: true, K: 5})
	if len(hits) != 1 || hits[0].Doc.Kind != ChatSessionKind || hits[0].Doc.Name != sess.ID {
		t.Fatalf("chat session search = %+v", hits)
	}
}

func tagKeysOf(tags []contextidx.Tag) []string {
	out := make([]string, 0, len(tags))
	for _, tag := range tags {
		out = append(out, tag.Key())
	}
	return out
}

func TestVisibleSessionRefsRespectsOwnerAndScope(t *testing.T) {
	sess := testChatSession()
	sess.DocumentScope = "systems/drama-web"
	svc := &Service{Index: contextidx.New(nil, nil)}
	svc.sessions()["sc-1"] = sess

	owner := repository.WithDocumentAccess(context.Background(), "friddle", func(scope, action string) bool { return action == "read" })
	if refs := svc.VisibleSessionRefs(owner); !slices.Contains(refs, ChatSessionKind+"/"+ChatSessionScope+"/"+sess.ID) {
		t.Fatalf("owner refs = %v", refs)
	}
	other := repository.WithDocumentAccess(context.Background(), "bob", func(scope, action string) bool { return action == "read" })
	if refs := svc.VisibleSessionRefs(other); len(refs) != 0 {
		t.Fatalf("other user saw sessions: %v", refs)
	}
	denied := repository.WithDocumentAccess(context.Background(), "friddle", func(scope, action string) bool { return false })
	if refs := svc.VisibleSessionRefs(denied); len(refs) != 0 {
		t.Fatalf("denied scope still visible: %v", refs)
	}
}
