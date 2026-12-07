// apply_trigger_336_test.go —— #336 待修 3：POST /v1/apply 携带结构化触发元数据 labels
// 的 HTTP 准入（合法落 metadata.labels + apply_log，非法词形 400 拒）测试。
package apiserver

import (
	"net/http"
	"net/http/httptest"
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

func TestApplyEndpointTriggerLabels336(t *testing.T) {
	sch, err := scheme.Load([]byte(fixture))
	if err != nil {
		t.Fatal(err)
	}
	ops, err := opslog.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	defer ops.Close()
	repo, err := repository.NewGit(t.TempDir(), sch, &repository.Options{Ops: ops})
	if err != nil {
		t.Fatal(err)
	}
	defer repo.Close()
	engine := &apply.Engine{
		Sch: sch, Repo: repo, Bus: eventbus.NewBus(nil), Ops: ops,
		Perm:    fixturePerm(t),
		Subject: permission.Subject{User: "test", Roles: []string{permission.DefaultAdmin}},
	}
	ts := httptest.NewServer(New(sch, repo, engine, draft.NewStore(nil), nil, nil, nil, nil, nil))
	defer ts.Close()

	// 1. 合法触发元数据：写对象 metadata.labels + apply_log 留痕 + 回执携带 triggerLabels
	code, body := postAuth(t, ts, "/v1/apply", map[string]any{
		"kind": "Agent", "scope": "global", "name": "trig-http",
		"content":      "apiVersion: core/v1\nkind: Agent\nmetadata: {name: trig-http, scope: global}\nspec: {autoLevel: all}\n",
		"fieldManager": "corectl:apply",
		"triggerRun":   "28886",
		"triggerIssue": "Repository/global/core_system_workservice#336",
		"triggerKind":  "rule-gap",
		"lessonRepeat": "2",
	})
	if code != http.StatusOK || body["action"] != "create" {
		t.Fatalf("create with trigger labels = %d %v", code, body)
	}
	tl, _ := body["triggerLabels"].(map[string]any)
	if tl["core/trigger-run"] != "28886" || tl["core/lesson-repeat"] != "2" {
		t.Fatalf("回执缺 triggerLabels: %v", body)
	}

	// 回读对象确认 metadata.labels 已写入
	code, objBody := get(t, ts, "/v1/objects/Agent/trig-http?scope=global")
	if code != http.StatusOK {
		t.Fatalf("回读对象失败: %d %v", code, objBody)
	}
	content, _ := objBody["content"].(string)
	if !strings.Contains(content, "core/trigger-run") || !strings.Contains(content, "28886") {
		t.Fatalf("对象正文未写入 metadata.labels:\n%s", content)
	}

	// apply_log 含结构化三元组
	rows, err := ops.QueryApplies("Agent/global/trig-http", 5)
	if err != nil || len(rows) == 0 || !strings.Contains(rows[0].ReasonRef, "core/trigger-run=28886") {
		t.Fatalf("apply_log 未记录触发元数据: rows=%+v err=%v", rows, err)
	}

	// 2. 非法 core/trigger-run → HTTP 400
	code, badBody := postAuth(t, ts, "/v1/apply", map[string]any{
		"kind": "Agent", "scope": "global", "name": "trig-bad",
		"content":      "apiVersion: core/v1\nkind: Agent\nmetadata: {name: trig-bad, scope: global}\nspec: {autoLevel: all}\n",
		"fieldManager": "corectl:apply",
		"triggerRun":   "invalid-run",
	})
	if code != http.StatusBadRequest {
		t.Fatalf("非法 triggerRun 应返 400，实得 %d %v", code, badBody)
	}
}
