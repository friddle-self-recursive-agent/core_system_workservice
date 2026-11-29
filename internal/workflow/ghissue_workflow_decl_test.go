// ghissue_workflow_decl_test.go —— 权威实例 YAML（I/examples/workflows/gh-issue-trigger.yaml）
// 的执行面声明对账：batch-judge→fanout→join→merge→issue-feedback 真节点/真边在册，
// 防止「引擎有能力、权威 workflow 没声明」导致 #5/#6 空转（standalone 检出缺 I 仓则 skip）。
package workflow

import (
	"errors"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

func ghIssueWorkflowPath() string {
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_INSTANCE_DIR")); v != "" {
		return filepath.Join(v, "examples", "workflows", "gh-issue-trigger.yaml")
	}
	return filepath.Join("..", "..", "..", "core_system_instance", "examples", "workflows", "gh-issue-trigger.yaml")
}

// TestAuthoritativeWorkflowDeclsPass 实例仓权威 workflow（含基础 workflow）声明过语义准入：
// unit=session 等退役词形不得回流——否则 fanout/join 节点写进权威 YAML 也在 apply 被拒。
func TestAuthoritativeWorkflowDeclsPass(t *testing.T) {
	dir := filepath.Dir(ghIssueWorkflowPath())
	entries, err := os.ReadDir(dir)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			t.Skipf("实例仓 workflow 目录不可达: %s", dir)
		}
		t.Fatal(err)
	}
	n := 0
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		if err := ValidateDecl(raw, nil); err != nil {
			t.Errorf("%s 声明未过准入: %v", e.Name(), err)
		}
		n++
	}
	if n == 0 {
		t.Fatalf("权威 workflow 目录无 YAML: %s", dir)
	}
}

func TestGhIssueTriggerDeclWiresExecutionPlane(t *testing.T) {
	path := ghIssueWorkflowPath()
	raw, err := os.ReadFile(path)
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			t.Skipf("权威 workflow YAML 不可达（standalone 检出）: %s", path)
		}
		t.Fatal(err)
	}
	if err := ValidateDecl(raw, nil); err != nil {
		t.Fatalf("gh-issue-trigger 声明未过语义准入: %v", err)
	}
	var doc declSemantics
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	var nodes map[string]NodeView = map[string]NodeView{}
	for _, n := range doc.Spec.Phases {
		if nv, ok := parsePhaseNode(n); ok && nv.Name != "" {
			nodes[nv.Name] = nv
		}
	}
	checks := []struct {
		name, unit, op, connector, executor string
		fanout                              bool
	}{
		{name: "batch-judge", unit: "agent", op: "judge-issues-batch", executor: "inner"},
		{name: "fanout-fixes", unit: "workflow", op: "gh-issue-trigger", fanout: true},
		{name: "merge-results", unit: "agent", op: "merge-results", executor: "inner"},
		{name: "gh-release", unit: "connectops", op: "release-publish", connector: "connectops-docs"},
		{name: "issue-feedback", unit: "connectops", op: "issue-comment", connector: "connectops-gh"},
	}
	for _, c := range checks {
		nv, ok := nodes[c.name]
		if !ok {
			t.Fatalf("权威 YAML 缺节点 %s（执行面空转）", c.name)
		}
		if nv.Unit != c.unit || nv.Op != c.op || nv.Executor != c.executor || nv.Connector != c.connector {
			t.Fatalf("节点 %s 声明漂移: %+v", c.name, nv)
		}
		if c.fanout && (nv.Fanout == nil || nv.Fanout.From == "" || nv.Fanout.Key == "") {
			t.Fatalf("扇出节点缺 fanout.from/key 计划读源: %+v", nv)
		}
	}
	// 判断边/入口/回评通向：整批不做也必须走 defer 子链发回评（#5 验收 2）。
	edges := map[string]bool{}
	for _, tr := range doc.Spec.Transitions {
		edges[tr.From+"/"+tr.On+"/"+tr.To] = true
	}
	for _, edge := range []string{
		"Analyzing/ignore/Planning",
		"Planning/fanout-complete/Reporting",
		"Idle/entry:sub:plan-item/Planning",
		"Planning/defer/Feedback",
		"Verifying/release/Deploying",
		"Reporting/release/Releasing",
	} {
		if !edges[edge] {
			t.Errorf("权威 YAML 缺迁移边 %s（#5/#6 闭环断链）", edge)
		}
	}
}
