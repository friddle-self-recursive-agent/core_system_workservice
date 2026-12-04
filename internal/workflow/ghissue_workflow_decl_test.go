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
	if _, err := os.ReadFile(path); err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			t.Skipf("权威 workflow YAML 不可达（standalone 检出）: %s", path)
		}
		t.Fatal(err)
	}
	dir := filepath.Dir(path)
	// 2026-12-04 设计收口：内部开发流程单点化——gh-issue-trigger 的子链 dev-flow 以
	// unit=workflow 引用 builtin-devops-core（开发/验收/认证/发版唯一权威定义）。
	// 执行面判据必须跟随引用展开，不能只看根 YAML（否则把「引用」误判成「节点缺席」）。
	nodes, edges, chain := effectiveExecutionPlane(t, dir, "gh-issue-trigger")
	if len(chain) < 2 || chain[1] != "builtin-devops-core" {
		t.Fatalf("执行面引用链应含 builtin-devops-core，得 %v", chain)
	}
	checks := []struct {
		name, unit, op, connector, executor, service string
		fanout                                       bool
	}{
		{name: "gh-issue-fetch", unit: "connectops", op: "issue-list", connector: "connectops-gh"},
		{name: "batch-judge", unit: "agent", op: "judge-issues-batch", executor: "inner"},
		{name: "fanout-fixes", unit: "workflow", op: "gh-issue-trigger", fanout: true},
		{name: "merge-results", unit: "agent", op: "merge-results", executor: "inner"},
		{name: "issue-feedback", unit: "connectops", op: "issue-comment", connector: "connectops-gh"},
		// —— 被引 builtin-devops-core 的开发段执行载体 ——
		{name: "developer-system", unit: "service", op: "develop", connector: "connectops-developer", service: "developer-system"},
		{name: "verify", unit: "service", op: "acceptance", service: "developer-system"},
		{name: "deploy-system", unit: "service", op: "release", connector: "connectops-deploy", service: "deploy-system"},
	}
	for _, c := range checks {
		nv, ok := nodes[c.name]
		if !ok {
			t.Fatalf("权威 YAML（含引用链 %v）缺节点 %s（执行面空转）", chain, c.name)
		}
		if nv.Unit != c.unit || nv.Op != c.op || nv.Executor != c.executor || nv.Connector != c.connector || nv.Service != c.service {
			t.Fatalf("节点 %s 声明漂移: %+v", c.name, nv)
		}
		if c.fanout && (nv.Fanout == nil || nv.Fanout.From == "" || nv.Fanout.Key == "") {
			t.Fatalf("扇出节点缺 fanout.from/key 计划读源: %+v", nv)
		}
	}
	// 发版载体在引用链内必须真实存在（#5：release 由 run 节点真发，不能只有相位编排）。
	releaseCarrier := false
	for _, nv := range nodes {
		if (nv.Op == "release" || nv.Op == "release-publish") && (nv.Unit == "service" || nv.Unit == "connectops") {
			releaseCarrier = true
			break
		}
	}
	if !releaseCarrier {
		t.Fatalf("执行面无 release/release-publish 真载体（#5 空转判据）: %v", chain)
	}
	// 判断边/入口/回评通向：整批不做也必须走 defer 子链发回评（#5 验收 2）。
	for _, edge := range []string{
		"Idle/entry:GhIssueEvent/Analyzing",
		"Analyzing/ignore/Planning",
		"Planning/fanout-complete/Reporting",
		"Idle/entry:sub:plan-item/Planning",
		"Planning/defer/Feedback",
		"Executing/fanout-complete/Feedback",
		"Reporting/release/Releasing",
		// 引用面入口 + 发版判断边（builtin-devops-core）
		"Idle/entry:sub:dev-execute/Executing",
		"Verifying/advance/Certifying",
		"Certifying/advance/Deploying",
		"Deploying/advance/Reporting",
	} {
		if !edges[edge] {
			t.Errorf("权威 YAML（含引用链 %v）缺迁移边 %s（#5/#6 闭环断链）", chain, edge)
		}
	}
}

// declDoc 权威 workflow 目录内单文档的解析投影（节点/边）。
type declDoc struct {
	name  string
	nodes map[string]NodeView
	edges map[string]bool
}

func loadDeclDocs(t *testing.T, dir string) map[string]*declDoc {
	t.Helper()
	entries, err := os.ReadDir(dir)
	if err != nil {
		t.Fatal(err)
	}
	docs := map[string]*declDoc{}
	for _, e := range entries {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".yaml") {
			continue
		}
		raw, err := os.ReadFile(filepath.Join(dir, e.Name()))
		if err != nil {
			t.Fatal(err)
		}
		var sd declSemantics
		if err := yaml.Unmarshal(raw, &sd); err != nil {
			t.Fatalf("%s 解析失败: %v", e.Name(), err)
		}
		d := &declDoc{name: sd.Metadata.Name, nodes: map[string]NodeView{}, edges: map[string]bool{}}
		if d.name == "" {
			d.name = strings.TrimSuffix(e.Name(), ".yaml")
		}
		for _, n := range sd.Spec.Phases {
			if nv, ok := parsePhaseNode(n); ok && nv.Name != "" {
				d.nodes[nv.Name] = nv
			}
		}
		for _, tr := range sd.Spec.Transitions {
			d.edges[tr.From+"/"+tr.On+"/"+tr.To] = true
		}
		docs[d.name] = d
	}
	return docs
}

// effectiveExecutionPlane 沿 unit=workflow 的 workflow:/fanout.workflow 引用展开权威
// workflow 目录（2026-12-04 设计：gh-issue-trigger → builtin-devops-core），返回节点/边并集、
// 引用链；引用目标/入口节点缺席=直接失败（执行面断链不得静默跳过）。
func effectiveExecutionPlane(t *testing.T, dir, root string) (map[string]NodeView, map[string]bool, []string) {
	t.Helper()
	docs := loadDeclDocs(t, dir)
	nodes := map[string]NodeView{}
	edges := map[string]bool{}
	var chain []string
	seen := map[string]bool{}
	queue := []string{root}
	for len(queue) > 0 {
		name := queue[0]
		queue = queue[1:]
		if seen[name] {
			continue
		}
		seen[name] = true
		d, ok := docs[name]
		if !ok {
			t.Fatalf("引用链断链：workflow %q 不在权威 workflow 目录（已展开 %v）", name, chain)
		}
		chain = append(chain, name)
		for k, v := range d.nodes {
			if _, exists := nodes[k]; !exists {
				nodes[k] = v
			}
		}
		for k := range d.edges {
			edges[k] = true
		}
		for _, nv := range d.nodes {
			if nv.Unit != "workflow" {
				continue
			}
			target := strings.TrimSpace(nv.Workflow)
			if target == "" && nv.Fanout != nil {
				target = strings.TrimSpace(nv.Fanout.Workflow)
			}
			if target == "" || target == name {
				continue // fanout 自引用复用自身修复链，不是跨文档引用
			}
			targetDoc, ok := docs[target]
			if !ok {
				t.Fatalf("节点 %s 引用 workflow %q 不在权威目录", nv.Name, target)
			}
			if nv.EntryNode != "" {
				if _, ok := targetDoc.nodes[nv.EntryNode]; !ok {
					t.Fatalf("节点 %s 引用入口 %s 不在 workflow %s", nv.Name, nv.EntryNode, target)
				}
			}
			queue = append(queue, target)
		}
	}
	return nodes, edges, chain
}
