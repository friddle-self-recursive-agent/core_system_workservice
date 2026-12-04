// agent_refs_test.go —— Agent.spec.refs 最小消费判据（T-ENG-02 #4）：refs 正文注入、
// 与 globalRuleRefs 去重、缺席文档 warn+skip（不 fail 会话）。
package approvaldiff

import (
	"context"
	"fmt"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

func refsTestRepo(t *testing.T) *repository.SQLiteRepo {
	t.Helper()
	sch, err := scheme.Load([]byte("apiVersion: core/v1\nkind: Scheme\nmetadata: {name: t, scope: builtin}\nspec:\n  version: core/v1\n  kinds:\n" +
		"    - {kind: Agent, builtin: true, storage: global/agents/<name>/agent.yaml}\n" +
		"    - {kind: Doc, builtin: true, storage: global/docs/<name>.yaml}\n"))
	if err != nil {
		t.Fatalf("载入 scheme: %v", err)
	}
	r, err := repository.OpenSQLite(t.TempDir()+"/docs.db", sch, &repository.Options{}, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = r.Close() })
	ctx := context.Background()
	agent := "apiVersion: core/v1\nkind: Agent\nmetadata:\n  name: ops-core-inner-agent\n  scope: global\nspec:\n  globalRuleRefs: [rule/issue-judge]\n  refs:\n    - rule/issue-judge\n    - doc/rule-eng\n    - rule/missing-doc\n    - Workflow/batch-incubator\n"
	if _, _, err := r.Write(ctx, &repository.Object{Kind: "Agent", Scope: "global", Name: "ops-core-inner-agent", Content: []byte(agent)}, "fm", ""); err != nil {
		t.Fatal(err)
	}
	rule := "apiVersion: core/v1\nkind: Doc\nmetadata:\n  name: rule-eng\n  scope: global\nspec:\n  summary: 必守规则正文（rule-eng 标题）"
	if _, _, err := r.Write(ctx, &repository.Object{Kind: "Doc", Scope: "global", Name: "rule-eng", Content: []byte(rule)}, "fm", ""); err != nil {
		t.Fatal(err)
	}
	return r
}

func TestAgentRefsSectionInjectsAndDedups(t *testing.T) {
	repo := refsTestRepo(t)
	var warns []string
	section := AgentRefsSection(repo, innerAgentName,
		[]string{"rule/issue-judge"}, // 节点 globalRuleRefs 已含 issue-judge（重叠锚——Agent refs 重复声明同 ref 应去重）
		func(f string, a ...any) { warns = append(warns, fmt.Sprintf(f, a...)) })
	if !strings.Contains(section, "必守规则正文") {
		t.Fatalf("doc/rule-eng 正文应注入：%s", section)
	}
	if strings.Count(section, "必守规则正文") != 1 || strings.Count(section, "issue-judge") > 1 {
		t.Fatalf("重叠 ref 应只注入一次：%s", section)
	}
	if strings.Contains(section, "batch-incubator") && strings.Contains(section, "kind: Workflow") {
		t.Fatalf("Workflow/ 派单锚不应注入正文：%s", section)
	}
	if len(warns) != 1 || !strings.Contains(warns[0], "missing-doc") {
		t.Fatalf("缺席文档应 warn+skip（不 fail）：warns=%v", warns)
	}
	// Agent 声明缺席=零注入零 warn（装配常态）。
	if s := AgentRefsSection(repo, "no-such-agent", nil, nil); s != "" {
		t.Fatalf("缺席 agent 应零注入：%s", s)
	}
	if s := AgentRefsSection(nil, innerAgentName, nil, nil); s != "" {
		t.Fatal("repo 缺席应零注入")
	}
}
