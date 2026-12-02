// skills_face_test.go —— #261 控制台 Skill 面词形：
// 清单/单条/草稿只读；落盘与启停走 --allow-apply + global/write 权限门；dry-run 只投影步骤。
package apiserver

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/skill"
)

type skillTestApplier struct{}

func (skillTestApplier) Apply(context.Context, *repository.Object, apply.Options) (*apply.Result, error) {
	return &apply.Result{}, nil
}
func (skillTestApplier) ApplyDraft(context.Context, string, string, string, apply.Options) (*apply.Result, error) {
	return &apply.Result{}, nil
}

func newSkillTestStore(t *testing.T) *skill.FileStore {
	t.Helper()
	s := skill.NewFileStore(t.TempDir())
	if _, err := s.Save(skill.Entry{Name: "patrol-drift", Description: "每日巡检漂移", When: "巡检", Body: "1. 读运行记录\n2. 出建议"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.Save(skill.Entry{Name: "disabled-one", Body: "1. 不注入"}); err != nil {
		t.Fatal(err)
	}
	if _, err := s.SetEnabled("disabled-one", false); err != nil {
		t.Fatal(err)
	}
	return s
}

func newSkillServer(t *testing.T, store *skill.FileStore, applier Applier) *httptest.Server {
	t.Helper()
	sch, err := scheme.Load([]byte(connectopsFixture))
	if err != nil {
		t.Fatal(err)
	}
	opts := []Option{WithSkills(store), WithPerm(fixturePerm(t))}
	ts := httptest.NewServer(New(sch, nil, applier, nil, nil, nil, nil, nil, nil, opts...))
	t.Cleanup(ts.Close)
	return ts
}

func skillGetJSON(t *testing.T, ts *httptest.Server, path string) (int, map[string]any) {
	t.Helper()
	resp, err := http.Get(ts.URL + path)
	if err != nil {
		t.Fatal(err)
	}
	defer resp.Body.Close()
	var row map[string]any
	_ = json.NewDecoder(resp.Body).Decode(&row)
	return resp.StatusCode, row
}

func TestSkillsListAndDetail(t *testing.T) {
	ts := newSkillServer(t, newSkillTestStore(t), nil)
	code, row := skillGetJSON(t, ts, "/v1/skills")
	if code != http.StatusOK || int(row["count"].(float64)) != 2 {
		t.Fatalf("清单状态=%d row=%v", code, row)
	}
	code, one := skillGetJSON(t, ts, "/v1/skills/patrol-drift")
	if code != http.StatusOK || one["enabled"] != true || one["when"] != "巡检" {
		t.Fatalf("单条状态=%d row=%v", code, one)
	}
	if content := skillString(one["content"]); !strings.Contains(content, "name: patrol-drift") || !strings.Contains(content, "##") && !strings.Contains(content, "1. 读运行记录") {
		t.Fatalf("SKILL.md 原文不符: %q", content)
	}
	if code, _ := skillGetJSON(t, ts, "/v1/skills/nope"); code != http.StatusNotFound {
		t.Fatalf("缺失技能应 404，got %d", code)
	}
}

func TestSkillsDraftAndDryRunAreReadOnly(t *testing.T) {
	ts := newSkillServer(t, newSkillTestStore(t), nil)
	code, row := postAuth(t, ts, "/v1/skills/draft", map[string]any{"name": "new-one", "requirement": "每天检查运行失败；出修复建议"})
	if code != http.StatusOK {
		t.Fatalf("草稿状态=%d row=%v", code, row)
	}
	if !contains(skillString(row["content"]), "## 步骤") || !contains(skillString(row["content"]), "每天检查运行失败") {
		t.Fatalf("草稿内容不符: %v", row)
	}
	code, dry := postAuth(t, ts, "/v1/skills/patrol-drift/dry-run", map[string]any{})
	if code != http.StatusOK || dry["note"] == "" {
		t.Fatalf("dry-run 状态=%d row=%v", code, dry)
	}
	steps, _ := dry["steps"].([]any)
	if len(steps) == 0 || !strings.Contains(skillString(steps[0]), "读运行记录") {
		t.Fatalf("dry-run 步骤=%v", steps)
	}
}

func TestSkillsWriteGateAndSaveToggle(t *testing.T) {
	// 写面关闭（applier=nil，--allow-apply 缺席）：405 代际判别器。
	tsOff := newSkillServer(t, newSkillTestStore(t), nil)
	code, _ := postAuth(t, tsOff, "/v1/skills", map[string]any{"name": "x", "body": "1. x"})
	if code != http.StatusMethodNotAllowed {
		t.Fatalf("写面关闭应 405，got %d", code)
	}

	ts := newSkillServer(t, newSkillTestStore(t), skillTestApplier{})
	// 匿名/无授权角色：403（fail-closed，不落盘）。
	code, _ = postHeader(t, ts, "/v1/skills", map[string]any{"name": "x", "body": "1. x"}, authHeader("unknown", "role/nope"))
	if code != http.StatusForbidden {
		t.Fatalf("无授权主体应 403，got %d", code)
	}
	// 授权主体：落盘 + 回执；再启停。
	code, row := postAuth(t, ts, "/v1/skills", map[string]any{
		"name": "daily-report", "description": "每日报告", "when": "日报", "body": "1. 汇总\n2. 出报告",
	})
	if code != http.StatusOK || row["ok"] != true {
		t.Fatalf("保存状态=%d row=%v", code, row)
	}
	code, row = postAuth(t, ts, "/v1/skills/daily-report/toggle", map[string]any{"enabled": false})
	if code != http.StatusOK {
		t.Fatalf("停用状态=%d row=%v", code, row)
	}
	sk, _ := row["skill"].(map[string]any)
	if sk["enabled"] != false {
		t.Fatalf("停用未落盘: %v", row)
	}
}

func skillString(v any) string {
	if v == nil {
		return ""
	}
	s, _ := v.(string)
	return s
}

// #261：会话上下文面板与 agent ContextPack 同源——只列启用 skill；停用即消失。
func TestSessionContextSkillsMatchEnabled(t *testing.T) {
	store := newSkillTestStore(t)
	sch, err := scheme.Load([]byte(connectopsFixture))
	if err != nil {
		t.Fatal(err)
	}
	ix := contextidx.New(nil, func() []string { return nil })
	ts := httptest.NewServer(New(sch, nil, nil, nil, nil, nil, nil, nil, nil,
		WithSkills(store), WithContextIdx(ix), WithPerm(fixturePerm(t))))
	t.Cleanup(ts.Close)
	code, row := skillGetJSON(t, ts, "/v1/sessions/s-1/context")
	if code != http.StatusOK {
		t.Fatalf("context 状态=%d row=%v", code, row)
	}
	pack, _ := row["pack"].(map[string]any)
	list, _ := pack["skills"].([]any)
	if len(list) != 1 {
		t.Fatalf("启用 skill 投影应恰 1 条，got %v", pack["skills"])
	}
	first, _ := list[0].(map[string]any)
	if first["name"] != "patrol-drift" {
		t.Fatalf("注入投影不符: %v", first)
	}
}
