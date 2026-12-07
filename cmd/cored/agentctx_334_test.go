package main

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/skill"
)

// #334 验收①：同 lesson 重复注入=0（跨记忆行语义 collapse + repeat 可见）。
func Test334MemoryLessonDedup(t *testing.T) {
	fake := &wbFakeRepo{rows: []repository.SessionWriteback{
		{Resource: "core_system_workservice/cmd/a.go", Lessons: []string{
			"第 8 次同型空锚触发，父链应修 planItem 实体注入", "build 前先 go mod tidy",
		}},
		{Resource: "core_system_workservice/cmd/b.go", Lessons: []string{
			"第 10 次同型空锚触发，父链应修 planItem 真实体注入", "build 前先 go mod tidy",
		}},
		{Resource: "core_system_workservice/cmd/c.go", Lessons: []string{
			"第 9 次同型空锚触发，父链应修 planItem 实体注入",
		}},
	}}
	a := newAgentCtxAssembler(nil, fake, nil)
	mems := a.mem("Repository/global/core_system_workservice#334")
	if len(mems) != 3 {
		t.Fatalf("记忆条数不符: %d", len(mems))
	}
	all := strings.Join(flatLessons(mems), "\n")
	if strings.Count(all, "第 8 次")+strings.Count(all, "第 9 次")+strings.Count(all, "第 10 次") != 1 {
		t.Fatalf("近同文未 collapse: %s", all)
	}
	if !strings.Contains(all, "repeat=3") {
		t.Fatalf("repeat 计数不可见: %s", all)
	}
	if strings.Count(all, "build 前先 go mod tidy") != 1 {
		t.Fatalf("同 lesson 重复注入未消除: %s", all)
	}
	if !strings.Contains(all, "build 前先 go mod tidy（repeat=2）") {
		t.Fatalf("同文 repeat 不可见: %s", all)
	}
}

func flatLessons(mems []contextidx.MemoryItem) []string {
	var out []string
	for _, m := range mems {
		out = append(out, m.Lessons...)
	}
	return out
}

// #334 验收②：bug 修复会话不再注入 design-a-system/install-system-dialogue 全文。
func Test334SkillRelevanceFilter(t *testing.T) {
	store := skill.NewFileStore(t.TempDir())
	for _, e := range []skill.Entry{
		{Name: "core-system-design-rules", Description: "core 的设计红线", When: "评审方案是否违宪时", Body: "RULE_BODY_MARKER_334"},
		{Name: "design-a-system", Description: "设计一个 system", When: "要新增一个系统时", Body: "DESIGN_BODY_MARKER_334"},
		{Name: "install-system-dialogue", Description: "安装 system 逐层问", When: "要把外部系统接入时", Body: "INSTALL_BODY_MARKER_334"},
	} {
		if _, err := store.Save(e); err != nil {
			t.Fatal(err)
		}
	}
	ix := contextidx.New(nil, func() []string { return nil })
	a := newAgentCtxAssembler(ix, nil, nil)
	a.skills = func() []skill.Entry {
		rows, err := store.List()
		if err != nil {
			t.Fatal(err)
		}
		return rows
	}
	pack := a.Pack("Repository/global/core_system_workservice#334",
		"judge planItem plan diff approval perf(session-memory) 记忆插入面去重 相关性过滤 修复")
	if pack == nil {
		t.Fatal("Pack nil")
	}
	prompt, _ := pack["prompt"].(string)
	if !strings.Contains(prompt, "RULE_BODY_MARKER_334") {
		t.Fatalf("规则类技能应恒全文:\n%s", prompt)
	}
	for _, name := range []string{"design-a-system", "install-system-dialogue"} {
		if !strings.Contains(prompt, name) {
			t.Fatalf("不相关技能应保留标题可检索: %s", name)
		}
	}
	for _, marker := range []string{"DESIGN_BODY_MARKER_334", "INSTALL_BODY_MARKER_334"} {
		if strings.Contains(prompt, marker) {
			t.Fatalf("不相关技能全文仍被注入: %s\n%s", marker, prompt)
		}
	}
	names, _ := pack["skills"].([]string)
	if len(names) != 3 {
		t.Fatalf("payload skills 投影应仍列全启用技能: %v", names)
	}
}

// #334 验收③：文档 ref ≤10 条且按任务词相关度排序（非字典序全量倾倒）。
func Test334DesignRefsTopKRelevant(t *testing.T) {
	src := &ctx37FakeSrc{}
	for i := 0; i < 15; i++ {
		src.objs = append(src.objs, &repository.Object{
			Kind: "Doc", Scope: "code/core_system_workservice", Name: "cmd/cored/file" + string(rune('a'+i)) + ".go",
			ResourceVersion: int64(i + 1),
			Content: []byte("---\ntitle: 文件" + string(rune('A'+i)) +
				"\nimportance: 80\ndigest: generic unrelated source file\n---\n正文"),
		})
	}
	src.objs = append(src.objs, &repository.Object{
		Kind: "Doc", Scope: "code/core_system_workservice", Name: "cmd/cored/session_memory_dedup.go",
		ResourceVersion: 99,
		Content:         []byte("---\ntitle: session-memory 去重\nimportance: 95\ndigest: 记忆插入面 lesson 语义去重与相关性过滤\n---\n正文"),
	})
	ix := contextidx.New(src, func() []string { return []string{"Doc"} })
	if err := ix.Build(context.Background()); err != nil {
		t.Fatalf("索引构建: %v", err)
	}
	refs := relevantDesignRefs(ix, "session-memory 记忆 lesson 去重 相关性过滤", nil, 10)
	if len(refs) == 0 || len(refs) > 10 {
		t.Fatalf("top-k 条数应 1..10，得 %d", len(refs))
	}
	if refs[0].Name != "cmd/cored/session_memory_dedup.go" {
		t.Fatalf("首条应为任务词最相关文档，得 %s", refs[0].Name)
	}
}
