// doc_history_face_test.go —— issue #23 端到端回归锚（逐次账完整性）：
// 回滚/特殊语义写（fromDraft 稿→面、回滚式 apply）与常规 apply 共用一条写路径，
// GET /v1/doc-history 逐次账完整（对象 rv=N → rev1..N 全行，含回滚版）；
// 元数据显示面取最早/最新行不取反（另见 web/test/meta-header.test.mjs）。
package apiserver

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

// docHistoryServer issue #23 端到端宿主：sqlite 文档库（doc_history 逐次账）+ 草稿缓存 +
// 引擎写链 + 逐次账/快照读面接线。git 后端不装配 doc-history（503），故用 sqlite。
func docHistoryServer(t *testing.T) *httptest.Server {
	t.Helper()
	sch, err := scheme.Load([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	ops, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = ops.Close() })
	repo, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), sch, &repository.Options{Ops: ops}, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })
	drafts := draft.NewStore(nil)
	engine := &apply.Engine{
		Sch: sch, Repo: repo, Bus: eventbus.NewBus(nil), Ops: ops, Drafts: drafts,
		Perm:    fixturePerm(t),
		Subject: permission.Subject{User: "test", Roles: []string{permission.DefaultAdmin}},
	}
	ts := httptest.NewServer(New(sch, repo, engine, drafts, nil, nil, nil, nil, nil,
		WithDocHistory(repo), WithRevContent(repo)))
	t.Cleanup(ts.Close)
	return ts
}

func agentDocContent(v string) string {
	return fmt.Sprintf("apiVersion: core/v1\nkind: Agent\nmetadata: {name: gh, scope: global}\nspec: {autoLevel: %s}\n", v)
}

// TestDocHistoryFromDraftRollbackEndToEnd issue #23 关闭条件 1 端到端复现：
// fromDraft 创建 rv1 → 常规 apply 两版 rv2/rv3 → 回滚式改写（正文退回 rv2）rv4；
// GET /v1/doc-history 账面恰含 rev1..4 全行，rv4 行写者=回滚者、正文=回滚后词形。
func TestDocHistoryFromDraftRollbackEndToEnd(t *testing.T) {
	ts := docHistoryServer(t)

	// ① fromDraft 稿→面创建（rv=1，写者 corectl）。
	if code, _ := post(t, ts, "/v1/drafts", draftBody("gh", 0)); code != http.StatusOK {
		t.Fatalf("落稿: %d", code)
	}
	code, body := postAuth(t, ts, "/v1/apply", map[string]any{
		"kind": "Agent", "scope": "global", "name": "gh",
		"fromDraft": true, "fieldManager": "corectl",
	})
	if code != http.StatusOK || body["rv"] != float64(1) || body["action"] != "create" {
		t.Fatalf("fromDraft create = %d %v", code, body)
	}

	// ② 常规 apply 两版（rv=2/3）——回滚前的逐次账底账。
	for i, v := range []string{"auto-v2", "auto-v3"} {
		code, body = postAuth(t, ts, "/v1/apply", map[string]any{
			"kind": "Agent", "scope": "global", "name": "gh",
			"content": agentDocContent(v), "resourceVersion": i + 1,
			"fieldManager": "console:doc-chat",
		})
		if code != http.StatusOK || body["rv"] != float64(i+2) || body["action"] != "update" {
			t.Fatalf("第 %d 版 apply = %d %v", i+2, code, body)
		}
	}

	// ③ 回滚式改写：正文退回 rv2 词形，rv=3→4（issue #23 实证的那次回滚）。
	code, body = postAuth(t, ts, "/v1/apply", map[string]any{
		"kind": "Agent", "scope": "global", "name": "gh",
		"content": agentDocContent("auto-v2"), "resourceVersion": 3,
		"fieldManager": "agent:rollback",
	})
	if code != http.StatusOK || body["rv"] != float64(4) || body["action"] != "update" {
		t.Fatalf("回滚 apply = %d %v", code, body)
	}

	// ④ GET /v1/doc-history：rv=4 → rev1..4 全行，最新=回滚写者、最早=创建者（不取反）。
	code, hist := get(t, ts, "/v1/doc-history/Agent/gh?scope=global")
	if code != http.StatusOK || hist["count"] != float64(4) {
		t.Fatalf("doc-history = %d %v", code, hist)
	}
	rows, ok := hist["history"].([]any)
	if !ok || len(rows) != 4 {
		t.Fatalf("history 行集 = %v", hist["history"])
	}
	seen := map[float64]bool{}
	for _, raw := range rows {
		row, ok := raw.(map[string]any)
		if !ok {
			t.Fatalf("行形状 = %v", raw)
		}
		rev, ok := row["rev"].(float64)
		if !ok || seen[rev] {
			t.Fatalf("rev 非法或重复: %v", row["rev"])
		}
		seen[rev] = true
		if row["at"] == nil || row["fieldManager"] == nil || row["bytes"] == nil {
			t.Fatalf("行缺 at/fieldManager/bytes: %v", row)
		}
	}
	for rv := float64(1); rv <= 4; rv++ {
		if !seen[rv] {
			t.Fatalf("逐次账缺 rev=%v 行（回滚 rv4 漏账）", rv)
		}
	}
	latest := rows[0].(map[string]any)
	if latest["rev"] != float64(4) || latest["fieldManager"] != "agent:rollback" {
		t.Fatalf("最新行应为回滚写者 rv4: %v", latest)
	}
	earliest := rows[len(rows)-1].(map[string]any)
	if earliest["rev"] != float64(1) || earliest["fieldManager"] != "corectl" {
		t.Fatalf("最早行应为 fromDraft 创建者 rv1: %v", earliest)
	}

	// ⑤ rev4 正文=回滚后词形（逐字节同源，账内行非占位）。
	code, rc := get(t, ts, "/v1/rev-content/Agent/gh?scope=global&rv=4")
	if code != http.StatusOK {
		t.Fatalf("rev-content r4 = %d %v", code, rc)
	}
	content, _ := rc["content"].(string)
	if !strings.Contains(content, "auto-v2") || strings.Contains(content, "auto-v3") {
		t.Fatalf("rv4 正文应为回滚后 rv2 词形，得 %.100q", content)
	}
}
