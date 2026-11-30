// design_test.go —— #200 索引扩源验收：设计文档进 RAG 索引 → 关键词检索命中 + 装配器 Rules 段。
package contextidx

import (
	"context"
	"fmt"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
)

// designRuleEngFixture 真实形态 rule_eng.md（frontmatter + R-ENG-7 800 行硬约束正文）。
const designRuleEngFixture = `---
name: rule-eng
docType: Rule
scope: core_system
---
# Rule — 工程规则（R-ENG）

## R-ENG-1 默认代码语言
默认用 Go / TS 写代码。

## R-ENG-7 单文件行数硬上限（dist 不入库）
一切代码文件不允许超过 800 行（含注释与空行）。
`

const designRuleUXFixture = `---
name: rule-ux
docType: Rule
scope: core_system
---
# Rule — 人机交互（R-UX）

## R-UX-1 以人为本
界面设计以人为本。
`

const designConceptFixture = `---
name: context
docType: Concept
scope: core_system
---
# 上下文（Context）
全局相关性 0–100。
`

// designFakeSource 测试读源（List/Read 同 docrepo.Set 窄口；key=repo+"\x00"+path）。
type designFakeSource struct {
	files []DesignFile
	docs  map[string][]byte
}

func (s *designFakeSource) List() ([]DesignFile, error) { return s.files, nil }

func (s *designFakeSource) Read(repo, path string) ([]byte, error) {
	b, ok := s.docs[repo+"\x00"+path]
	if !ok {
		return nil, fmt.Errorf("not found: %s/%s", repo, path)
	}
	return b, nil
}

func designFixtureSource() *designFakeSource {
	return &designFakeSource{
		files: []DesignFile{
			{Repo: "core_design", Path: "README.md"}, // 仓根文档——白名单外，须滤掉
			{Repo: "core_design", Path: "concepts/context.md"},
			{Repo: "core_design", Path: "rule/rule_eng.md"},
			{Repo: "core_design", Path: "rule/rule_ux.md"},
			{Repo: "core_design", Path: "rule/rule_eng.md.metadatainfo"}, // 侧车——白名单外
		},
		docs: map[string][]byte{
			"core_design\x00README.md":                     []byte("# README\n"),
			"core_design\x00concepts/context.md":           []byte(designConceptFixture),
			"core_design\x00rule/rule_eng.md":              []byte(designRuleEngFixture),
			"core_design\x00rule/rule_ux.md":               []byte(designRuleUXFixture),
			"core_design\x00rule/rule_eng.md.metadatainfo": []byte("tags: []\n"),
		},
	}
}

func hasToken(tokens []string, want string) bool {
	for _, t := range tokens {
		if t == want {
			return true
		}
	}
	return false
}

func hasChunk(refs []ChunkRef, name string) bool {
	for _, r := range refs {
		if r.Name == name {
			return true
		}
	}
	return false
}

func TestDesignIndexedPathWhitelist(t *testing.T) {
	cases := map[string]bool{
		"rule/rule_eng.md":               true,
		"concepts/context.md":            true,
		"systems/devops/docs/metrics.md": true,
		"systems/devops/design.md":       false, // 非 docs/ 子目录
		"README.md":                      false,
		"architecture.md":                false,
		"rule/rule_eng.md.metadatainfo":  false,
		"rule/rule_eng.txt":              false,
	}
	for path, want := range cases {
		if got := designIndexedPath(path); got != want {
			t.Errorf("designIndexedPath(%q)=%v，期望 %v", path, got, want)
		}
	}
}

func TestBuildDesignDocsFindAndAssemble(t *testing.T) {
	ix := New(nil, nil)
	if err := ix.BuildDesignDocs(designFixtureSource()); err != nil {
		t.Fatalf("BuildDesignDocs: %v", err)
	}
	if got := ix.DesignLen(); got != 3 {
		t.Fatalf("设计文档入索引数=%d，期望 3（rule_eng/rule_ux/concepts/context；README 与侧车滤掉）", got)
	}

	// 索引字段：kind=Doc、scope=design/<repo>、name=仓内路径；正文「800 行」切进关键词。
	d, ok := ix.Get("Doc", "design/core_design", "rule/rule_eng.md")
	if !ok {
		t.Fatal("rule_eng.md 未入索引（期望 kind=Doc/scope=design/core_design）")
	}
	if !hasToken(d.Keywords, "800") || !hasToken(d.Keywords, "行") {
		t.Fatalf("R-ENG-7「800 行」未切进索引关键词（find 零正文扫描红线）: %v", d.Keywords)
	}
	if !hasChunk([]ChunkRef{{Name: d.Name}}, "rule/rule_eng.md") {
		t.Fatal("name 词形非仓内路径")
	}

	// 验收①：800 行关键词检索 → rule_eng.md 第一名。
	plain := ix.Find(FindQuery{Q: "800 行", K: 5})
	if len(plain) == 0 || plain[0].Doc.Name != "rule/rule_eng.md" {
		t.Fatalf("find(800 行) 首位非 rule_eng.md: %+v", plain)
	}
	// 带装配 tagSig（area:rule/doc:rule）时 score 应显著命中（≥60）。
	tagged := ix.Find(FindQuery{Q: "800 行", Tags: []string{"area:rule", "doc:rule"}, K: 5})
	if len(tagged) == 0 || tagged[0].Doc.Name != "rule/rule_eng.md" {
		t.Fatalf("find(800 行 + rule tagSig) 首位非 rule_eng.md: %+v", tagged)
	}
	if tagged[0].Score < 60 {
		t.Fatalf("find 命中分 %v < 60（验收①）", tagged[0].Score)
	}

	// 验收②：装配器 Rules 段含 rule_eng.md/rule_ux.md 锚（tags=[engine], docTypes=[]）。
	pack := Assemble(ix, []string{"engine"}, []string{}, nil, 8)
	if !hasChunk(pack.Rules, "rule/rule_eng.md") || !hasChunk(pack.Rules, "rule/rule_ux.md") {
		t.Fatalf("装配器 Rules 段缺设计文档锚: %+v", pack.Rules)
	}
	if !strings.Contains(pack.Prompt, "rule_eng.md") {
		t.Fatalf("装配 prompt 未含规则锚词形: %s", pack.Prompt)
	}
}

func TestDesignDocIncrementalAndEvent(t *testing.T) {
	src := designFixtureSource()
	ix := New(nil, nil)
	if err := ix.BuildDesignDocs(src); err != nil {
		t.Fatalf("BuildDesignDocs: %v", err)
	}

	// 单份 Upsert：正文改掉「800 行」→ 关键词随之刷新（增量只重切自身 chunk）。
	updated := "---\ndocType: Rule\n---\n# Rule — 工程规则\n\n## R-ENG-7 行数上限\n一切代码文件有行数约束。\n"
	if !ix.UpsertDesignDoc("core_design", "rule/rule_eng.md", []byte(updated)) {
		t.Fatal("UpsertDesignDoc 应落索引")
	}
	d, _ := ix.Get("Doc", "design/core_design", "rule/rule_eng.md")
	if hasToken(d.Keywords, "行") || hasToken(d.Keywords, "800") {
		t.Fatalf("增量后旧关键词未摘除: %v", d.Keywords)
	}
	if !ix.RemoveDesignDoc("core_design", "rule/rule_eng.md") {
		t.Fatal("RemoveDesignDoc 应命中在册条目")
	}
	if _, ok := ix.Get("Doc", "design/core_design", "rule/rule_eng.md"); ok {
		t.Fatal("删除后仍能取到 rule_eng.md")
	}

	// Watch 增量：DesignDoc/<repo>/<path> 事件（path 含多级 /）经 Start 跟随路落索引。
	if _, _, ok := splitDesignInvolved("DesignDoc/core_design/rule/rule_eng.md"); !ok {
		t.Fatal("splitDesignInvolved 应正确拆解多级 path")
	}
	ctx, cancel := context.WithCancel(context.Background())
	defer cancel()
	bus := eventbus.NewBus(nil)
	ix.BindDesignSource(src)
	go ix.Start(ctx, bus)
	// 等订阅就绪（Start 在 goroutine 内 Subscribe），再发事件。
	time.Sleep(10 * time.Millisecond)
	if err := bus.Publish(&eventbus.Event{Type: "DocApplied", Involved: "DesignDoc/core_design/rule/rule_eng.md"}); err != nil {
		t.Fatalf("Publish: %v", err)
	}
	deadline := time.Now().Add(time.Second)
	for time.Now().Before(deadline) {
		if got, ok := ix.Get("Doc", "design/core_design", "rule/rule_eng.md"); ok && hasToken(got.Keywords, "800") {
			cancel()
			return
		}
		time.Sleep(5 * time.Millisecond)
	}
	t.Fatal("DocApplied 事件未增量更新设计文档索引")
}
