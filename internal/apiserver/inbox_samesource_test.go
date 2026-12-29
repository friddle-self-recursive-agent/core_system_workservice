package apiserver

import (
	"context"
	"net/http/httptest"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/proposal"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// fakeObjSrc ObjectSource 假仓库（只挂一份待批 Proposal——issue #283 夹具）。
type fakeObjSrc struct{ objs []*repository.Object }

func (f *fakeObjSrc) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	for _, o := range f.objs {
		if o.Kind == kind && (o.Scope == scope || (scope == "" && o.Scope == "global")) && o.Name == name {
			return o, nil
		}
	}
	return nil, repository.ErrNotFound
}
func (f *fakeObjSrc) List(_ context.Context, kind, _ string) ([]*repository.Object, error) {
	out := []*repository.Object{}
	for _, o := range f.objs {
		if o.Kind == kind {
			out = append(out, o)
		}
	}
	return out, nil
}

// TestInboxApprovalsPendingCountsProposal #283：items 有 1 条 class=Proposal 待批时
// approvals.pending 必须=1（与审批屏同源），不再只数派单批准投影得 0。
func TestInboxApprovalsPendingCountsProposal(t *testing.T) {
	content := "---\napiVersion: core/v1\nkind: Proposal\nmetadata: {name: prop-45, scope: global}\nspec:\n  title: 待批提案\n  status: submitted\n---\n正文\n"
	if _, ok := proposal.Parse([]byte(content)); !ok {
		t.Fatalf("夹具 Proposal 解析失败——形态漂移")
	}
	objs := &fakeObjSrc{objs: []*repository.Object{{Kind: "Proposal", Scope: "global", Name: "prop-45", Content: []byte(content)}}}
	sch := &scheme.Scheme{}
	sync := &flowbind.SyncApprovals{Log: flowbind.NewApprovalLog(nil)}
	ts := httptest.NewServer(New(sch, objs, nil, nil, workflow.NewTriggerHub(nil), nil, nil, nil, nil,
		WithInboxFace(sync)))
	defer ts.Close()
	code, box := get(t, ts, "/v1/inbox")
	if code != 200 {
		t.Fatalf("inbox 应 200，得 %d", code)
	}
	ap, _ := box["approvals"].(map[string]any)
	if ap == nil {
		t.Fatalf("approvals 桶缺席: %v", box)
	}
	if p, _ := ap["pending"].(float64); int(p) != 1 {
		t.Fatalf("#283 approvals.pending=%v（期望 1——items 里的待批 Proposal 同源计数）", ap["pending"])
	}
	_ = time.Now
}

func TestInboxProposalNotificationFollowsCurrentStatus(t *testing.T) {
	log, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = log.Close() })
	for _, scope := range []string{"a", "b"} {
		ref := "Proposal/" + scope + "/example"
		if err := log.AppendEvent(opslog.EventLog{
			Ts: time.Now(), EventID: scope, Type: "ApprovalNeeded", Involved: ref, DedupKey: "proposal:" + ref,
		}); err != nil {
			t.Fatal(err)
		}
	}
	face := &flowbind.SyncApprovals{Log: flowbind.NewApprovalLog(nil)}
	obj := &repository.Object{Kind: "Proposal", Scope: "a", Name: "example"}
	objects := &fakeObjSrc{objs: []*repository.Object{obj}}
	for _, status := range []string{"submitted", "approved", "rejected", "landed", "draft"} {
		obj.Content = []byte("spec:\n  title: Example\n  status: " + status + "\n")
		box := inboxPayload(objects, nil, face, log, nil, nil)
		if PendingNotification(objects, nil, face, log, nil, nil, workflow.DeliveryRecord{Type: "ApprovalNeeded", EventID: "a"}) != (status == "submitted") {
			t.Errorf("outbound disagrees with inbox for %s", status)
		}
		// The notification in b has no matching object. It must remain visible.
		want := 1
		if status == "submitted" {
			want++
		}
		items := box["items"].([]flowbind.InboxRow)
		if len(items) != want || box["count"] != want || box["approvals"].(map[string]any)["pending"] != want ||
			box["watchdog"].(map[string]any)["pending"] != want || box["classes"].(map[string]int)["ApprovalNeeded"] != 1 {
			t.Errorf("%s: inconsistent inbox, want %d actionable items, got %+v", status, want, box)
			continue
		}
		if items[0].EventID != "b" || (want == 2 && (items[1].Class != "Proposal" || items[1].Scope != "a")) {
			t.Errorf("%s: wrong items %+v", status, items)
		}
	}
	if events, err := log.QueryEvents(opslog.EventQuery{Type: "ApprovalNeeded"}); err != nil || len(events) != 2 {
		t.Fatalf("event history changed: count=%d err=%v", len(events), err)
	}
}

func TestSessionDraftsStayReadableOutsideApprovalInbox(t *testing.T) {
	ds := draft.NewStore(nil)
	for _, kind := range []string{"WorkflowDesign", "Task", "Rule", "Proposal", "DesignDoc"} {
		if err := ds.Put(&draft.Draft{Kind: kind, Scope: "global", Name: "example", FieldManager: "console:chat", ReasonRef: "chat:sample", Content: []byte("saved text")}); err != nil {
			t.Fatal(err)
		}
	}
	face := &flowbind.SyncApprovals{Log: flowbind.NewApprovalLog(nil)}
	check := func(want int) {
		t.Helper()
		ts := httptest.NewServer(New(&scheme.Scheme{}, nil, nil, ds, workflow.NewTriggerHub(nil), nil, nil, nil, nil, WithInboxFace(face)))
		defer ts.Close()
		for _, path := range []string{"/v1/inbox", "/v1/snapshot?fields=inbox,drafts"} {
			code, box := get(t, ts, path)
			if code != 200 {
				t.Fatalf("%s code=%d", path, code)
			}
			if path != "/v1/inbox" {
				if len(box["drafts"].([]any)) != 5+want {
					t.Fatalf("missing drafts in snapshot")
				}
				box = box["inbox"].(map[string]any)
			}
			ap := box["approvals"].(map[string]any)
			if box["count"] != float64(want) || len(box["items"].([]any)) != want || ap["pending"] != float64(want) || len(ap["items"].([]any)) != want || box["watchdog"].(map[string]any)["pending"] != float64(want) {
				t.Fatalf("%s unexpected inbox: %+v", path, box)
			}
			if want > 0 && ap["items"].([]any)[0].(map[string]any)["key"] != "draft|DesignDoc|global|published.md" {
				t.Fatal("wrong review")
			}
		}
		code, body := get(t, ts, "/v1/drafts/Task/example?scope=global")
		if code != 200 || body["reasonRef"] != "chat:sample" || body["content"] != "saved text" {
			t.Fatalf("draft %d %v", code, body)
		}
	}
	check(0)
	if err := ds.Put(&draft.Draft{Kind: "DesignDoc", Scope: "global", Name: "published.md", FieldManager: "console:doc-chat", ReasonRef: "chat:sample", Content: []byte("mentions console:chat")}); err != nil {
		t.Fatal(err)
	}
	check(1)
}
