// Verify the external document update loop where installed.
package workflow

import (
	"errors"
	"gopkg.in/yaml.v3"
	"io/fs"
	"os"
	"path/filepath"
	"strings"
	"testing"
)

func docUpdateLoopPath() string {
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_INSTANCE_DIR")); v != "" {
		return filepath.Join(v, "examples", "workflows", "doc-update-loop.yaml")
	}
	return filepath.Join("..", "..", "..", "core_system_instance", "examples", "workflows", "doc-update-loop.yaml")
}

// TestDocUpdateLoopDeclWiresChain #451 §6：doc-update-loop 判断面（CodeDiffReport 触发、
// needs-code-update/no-code-impact 判断词边）与 builtin-devops-core 引用在册。
func TestDocUpdateLoopDeclWiresChain(t *testing.T) {
	raw, err := os.ReadFile(docUpdateLoopPath())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			t.Skipf("权威 workflow YAML 不可达（standalone 检出）: %s", docUpdateLoopPath())
		}
		t.Fatal(err)
	}
	if err := ValidateDecl(raw, nil); err != nil {
		t.Fatalf("doc-update-loop 声明未过准入: %v", err)
	}
	var doc struct {
		Spec struct {
			EntryPoints []struct {
				Node   string   `yaml:"node"`
				Events []string `yaml:"events"`
			} `yaml:"entryPoints"`
			Phases      []yaml.Node `yaml:"phases"`
			Transitions []struct {
				From string `yaml:"from"`
				On   string `yaml:"on"`
				To   string `yaml:"to"`
			} `yaml:"transitions"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(raw, &doc); err != nil {
		t.Fatal(err)
	}
	sawCodeDiffEntry := false
	for _, ep := range doc.Spec.EntryPoints {
		for _, ev := range ep.Events {
			if ev == "CodeDiffReport" {
				sawCodeDiffEntry = true
			}
		}
	}
	if !sawCodeDiffEntry {
		t.Fatalf("doc-update-loop 缺 CodeDiffReport 入口（DocWatch 判断面派单落空）")
	}
	sawNeeds := false
	sawNoImpact := false
	for _, tr := range doc.Spec.Transitions {
		if tr.On == "needs-code-update" {
			sawNeeds = true
		}
		if tr.On == "no-code-impact" {
			sawNoImpact = true
		}
	}
	if !sawNeeds || !sawNoImpact {
		t.Fatalf("doc-update-loop 缺判断词迁移边: needs-code-update=%v no-code-impact=%v（判断词必须同现于 outputs 与迁移行）", sawNeeds, sawNoImpact)
	}
	// 引用面：Executing 相位节点引用 builtin-devops-core（富节点形态）。
	sawRef := false
	for _, pn := range doc.Spec.Phases {
		var m struct {
			Name     string `yaml:"name"`
			Unit     string `yaml:"unit"`
			Workflow string `yaml:"workflow"`
		}
		if err := pn.Decode(&m); err != nil {
			continue
		}
		if m.Unit == "workflow" && m.Workflow == "builtin-devops-core" {
			sawRef = true
		}
	}
	if !sawRef {
		t.Fatalf("doc-update-loop 缺 unit=workflow 引用 builtin-devops-core 节点（§6 需要则内联开发流程）")
	}
}
