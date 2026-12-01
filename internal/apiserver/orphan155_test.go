package apiserver

import (
	"context"
	"net/http/httptest"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/flowbind"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// emptyObjects #155 用最小对象源（Proposal 零在册——prop-e52-b 类 intake 孤儿场景）。
type emptyObjects struct{}

func (emptyObjects) List(_ context.Context, _, _ string) ([]*repository.Object, error) {
	return nil, nil
}

func (emptyObjects) Get(_ context.Context, _, _, _ string) (*repository.Object, error) {
	return nil, repository.ErrNotFound
}

// TestInboxOrphanProposalHonestLink #155：ApprovalNeeded 指向未落库 Proposal（intake
// prop-<hash> 孤儿）时 inbox 行不造对象深链——显式「不在册」词形 + 链接降级事件详情。
func TestInboxOrphanProposalHonestLink(t *testing.T) {
	sch := &scheme.Scheme{}
	log := flowbind.NewApprovalLog(nil)
	sync := &flowbind.SyncApprovals{Log: log}
	ev, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	if err := ev.AppendEvent(opslog.EventLog{Ts: time.Now(), EventID: "ev-orphan", Type: "ApprovalNeeded",
		Involved: "Proposal/global/prop-e52-b", Severity: "warn"}); err != nil {
		t.Fatal(err)
	}
	ts := httptest.NewServer(New(sch, emptyObjects{}, nil, nil, workflow.NewTriggerHub(nil), workflow.NewRunLog(nil), nil, nil, nil,
		WithInboxFace(sync), WithEventLog(ev)))
	defer ts.Close()
	code, box := get(t, ts, "/v1/inbox")
	if code != 200 {
		t.Fatalf("inbox 应 200，得 %d", code)
	}
	items, _ := box["items"].([]any)
	found := false
	for _, it := range items {
		row, _ := it.(map[string]any)
		dg, _ := row["digest"].(string)
		lk, _ := row["link"].(string)
		if strings.Contains(dg, "prop-e52-b") {
			found = true
			if !strings.Contains(dg, "不在册") {
				t.Fatalf("#155 孤儿条目应显式「不在册」词形: %s", dg)
			}
			if lk != "#/event/ev-orphan" {
				t.Fatalf("#155 孤儿条目链接应降级事件详情，得 %q", lk)
			}
		}
	}
	if !found {
		t.Fatalf("#155 ApprovalNeeded(Proposal 孤儿) 行应入 inbox: %v", box)
	}
}
