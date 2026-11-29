// w7rv_apply_test.go —— issue #104：HTTP Apply 通路端到端验收。
//
// 复现原 bug 的真实形态：SQLite docs 库中 Scheme/builtin/default 出厂 rv=0；
// POST /v1/apply 携带 rv=0 原被 400、rv=1 原被 409，通路对出厂对象关闭。
// 本测试把 apply.Engine.Repo 换成 NewRVAdmissionRepo 包装（交主 agent 在装配层接线），
// 验证 rv=0 成功 0→1、rv=1 正常 1→2、陈旧 rv 409、未知 kind 404、幂等 noop、
// 已版本化对象 rv=0 盲写仍 400，且 DocApplied 回执与运行面 Scheme 替换照常。
package apiserver

import (
	"database/sql"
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

func w7rvApplyPayload(content string, rv int64, fm string) map[string]any {
	return map[string]any{
		"kind": "Scheme", "scope": "builtin", "name": "default",
		"resourceVersion": rv, "content": content, "fieldManager": fm,
		// builtin scope 不在 fixture-admin 的 global/* 授权内，用内置全权角色走请求级主体。
		"subject": map[string]any{"user": "w7rv:test", "roles": []string{permission.DefaultAdmin}},
	}
}

func TestW7RVApplyFactoryObjectRVZero(t *testing.T) {
	dbPath := filepath.Join(t.TempDir(), "docs.db")
	sch, err := scheme.Load([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	ops, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	defer ops.Close()
	repo, err := repository.OpenSQLite(dbPath, sch, &repository.Options{Ops: ops}, "")
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()

	// 出厂形态：doc 表在册、resource_version=0、正文无 rv 反写行。
	db, err := sql.Open("sqlite", dbPath)
	if err != nil {
		t.Fatal(err)
	}
	if _, err := db.Exec(`INSERT INTO doc (kind, scope, name, content, resource_version, updated_at)
VALUES ('Scheme', 'builtin', 'default', ?, 0, ?)`, fixture, "2026-11-29T00:00:00Z"); err != nil {
		t.Fatal(err)
	}
	_ = db.Close()

	engine := &apply.Engine{
		Sch: sch, Repo: repo, Bus: eventbus.NewBus(nil), Ops: ops,
		Perm:    fixturePerm(t),
		Subject: permission.Subject{User: "cored:local", Roles: []string{permission.DefaultAdmin}},
	}
	RVAdmitApplyEngine(engine) // 装配侧一行接线（本测试经公开入口挂接，与 cored 接线同款）
	ts := httptest.NewServer(New(sch, repo, engine, draft.NewStore(nil), nil, nil, nil, nil, nil))
	defer ts.Close()

	// ① rv=0：原 400 的出厂对象首次写入 → 200 update rv=1 + DocApplied。
	v2 := strings.Replace(fixture, "version: core/v1", "version: core/v2", 1)
	code, body := postAuth(t, ts, "/v1/apply", w7rvApplyPayload(v2, 0, "w7rv:test"))
	if code != http.StatusOK || body["rv"] != float64(1) || body["action"] != "update" {
		t.Fatalf("出厂 rv=0 Apply: code=%d body=%v", code, body)
	}
	if evt, ok := body["event"].(map[string]any); !ok || evt["type"] != "DocApplied" {
		t.Fatalf("应带 DocApplied 回执: %v", body)
	}
	code, read := get(t, ts, "/v1/objects/Scheme/default?scope=builtin")
	if code != http.StatusOK || !strings.Contains(read["content"].(string), "core/v2") {
		t.Fatalf("运行面读回新值: code=%d body=%v", code, read)
	}

	// ② rv=1 → 正常乐观锁 1→2；陈旧 rv=1 → 409（current=2）。
	v3 := strings.Replace(fixture, "version: core/v1", "version: core/v3", 1)
	code, body = postAuth(t, ts, "/v1/apply", w7rvApplyPayload(v3, 1, "w7rv:test"))
	if code != http.StatusOK || body["rv"] != float64(2) || body["action"] != "update" {
		t.Fatalf("rv=1 更新: code=%d body=%v", code, body)
	}
	v4 := strings.Replace(fixture, "version: core/v1", "version: core/v4", 1)
	code, body = postAuth(t, ts, "/v1/apply", w7rvApplyPayload(v4, 1, "w7rv:test"))
	if code != http.StatusConflict || body["current"] != float64(2) {
		t.Fatalf("陈旧 rv=1 冲突: code=%d body=%v", code, body)
	}

	// ③ 幂等：现内容原样携带现 rv=2 → noop，rv 不前进。
	code, body = postAuth(t, ts, "/v1/apply", w7rvApplyPayload(v3, 2, "w7rv:test"))
	if code != http.StatusOK || body["rv"] != float64(2) || body["action"] != "noop" {
		t.Fatalf("幂等 noop: code=%d body=%v", code, body)
	}

	// ④ 已版本化(rv=2)对象带 rv=0 盲写 → 400（既有盲写保护不因本修复放行）。
	code, body = postAuth(t, ts, "/v1/apply", w7rvApplyPayload(v4, 0, "w7rv:test"))
	if code != http.StatusBadRequest {
		t.Fatalf("已版本化对象盲写: code=%d body=%v", code, body)
	}

	// ⑤ 未知 kind 带 rv=0 → 404（scheme 闸门先于任何写，不因新包装漏过）。
	wild := w7rvApplyPayload(v4, 0, "w7rv:test")
	wild["kind"] = "Unicorn"
	code, body = postAuth(t, ts, "/v1/apply", wild)
	if code != http.StatusNotFound {
		t.Fatalf("未知 kind: code=%d body=%v", code, body)
	}
}
