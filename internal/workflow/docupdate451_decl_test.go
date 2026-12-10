// docupdate451_decl_test.go —— #451 权威实例 YAML 对账：default-task v2（chat 直达
// chat-direct 序列）与 doc-update-loop（DocWatch→CodeDiffReport→builtin-devops-core 引用）
// 真节点/真边在册——防止「引擎有能力、权威 workflow 没声明」导致空转（standalone 检出缺
// 实例仓则 skip）。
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

func defaultTaskV2Path() string {
	if v := strings.TrimSpace(os.Getenv("CORE_SYSTEM_INSTANCE_DIR")); v != "" {
		return filepath.Join(v, "examples", "workflows", "default-task.yaml")
	}
	return filepath.Join("..", "..", "..", "core_system_instance", "examples", "workflows", "default-task.yaml")
}

// TestDefaultTaskV2DeclChatDirect #451 §5：chat 直达入口（entry:ChatTaskSubmitted→
// Analyzing）与 chat-direct 无闸序列在权威声明在册；经典链闸保留。
func TestDefaultTaskV2DeclChatDirect(t *testing.T) {
	raw, err := os.ReadFile(defaultTaskV2Path())
	if err != nil {
		if errors.Is(err, fs.ErrNotExist) {
			t.Skipf("权威 workflow YAML 不可达（standalone 检出）: %s", defaultTaskV2Path())
		}
		t.Fatal(err)
	}
	if err := ValidateDecl(raw, nil); err != nil {
		t.Fatalf("default-task v2 声明未过准入: %v", err)
	}
	var doc struct {
		Spec struct {
			EntryPoints []struct {
				Node   string   `yaml:"node"`
				Events []string `yaml:"events"`
			} `yaml:"entryPoints"`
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
	sawChatEntry := false
	for _, ep := range doc.Spec.EntryPoints {
		for _, ev := range ep.Events {
			if ev == ChatTaskEvent {
				sawChatEntry = true
			}
		}
	}
	if !sawChatEntry {
		t.Fatalf("default-task v2 缺 ChatTaskSubmitted 入口（chat M2 直达面缺席）")
	}
	sawChatDirectEdge := false
	for _, tr := range doc.Spec.Transitions {
		if tr.From == "Idle" && tr.On == "entry:"+ChatTaskEvent && tr.To == "Analyzing" {
			sawChatDirectEdge = true
		}
	}
	if !sawChatDirectEdge {
		t.Fatalf("default-task v2 缺 entry:ChatTaskSubmitted 迁移行（引擎表驱动查不中=零动作停）")
	}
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
	// 引用面：Executing 相位节点引用 builtin-devops-core（富节点词形）。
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
