package lessongap

// proposal_readability_test.go —— #351 五段人读审批文案锚测：正文段（结论/改什么/
// 为什么/证据）不出现机器 kv 词形（core/trigger-*），机器细节只进技术附注。

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
)

var readabilityProv = docrepo.Provenance{
	TriggerRun:   "29053",
	TriggerEvent: "evt-ServiceSessionCompleted-demo",
	TriggerIssue: "Repository/global/core_system_workservice#331",
}

var readabilityClause = "验收证据=build/vet 绿+cmd/cored 整包 ok（#331 锚测 10/10）+workflow LLMSnapshot 4/4+web 构建绿，internal 仅 patrol 脚本缺席为既知基线非回归"

func TestProposalSummaryFiveSection(t *testing.T) {
	sup := ProposalFor("rule-gap: 装配注入必须满足锚实体非空", readabilityProv)
	s := RenderProposalSummary(sup)
	for _, anchor := range []string{"【结论】", "【改什么】", "【为什么】", "【证据】", "【技术附注】", "【待你操作】"} {
		if !strings.Contains(s, anchor) {
			t.Fatalf("五段结构缺锚 %s: %q", anchor, s)
		}
	}
	if strings.Index(s, "【待你操作】") < strings.Index(s, "批准") {
		t.Fatalf("待操作段应含批准/驳回/改后批准选项: %q", s)
	}
}

func TestProposalSummaryHumanWhy(t *testing.T) {
	s := RenderProposalSummary(ProposalFor("rule-gap: 条款", readabilityProv))
	why := s[strings.Index(s, "【为什么】"):strings.Index(s, "【证据】")]
	if !strings.Contains(why, "issue #331") || !strings.Contains(why, "run 29053") {
		t.Fatalf("为什么段须人类词形（issue #331/run 29053）: %q", why)
	}
	if strings.Contains(why, "core/trigger-") || strings.Contains(why, "evt-ServiceSessionCompleted") {
		t.Fatalf("为什么段不得出现裸 metadata 键/event id: %q", why)
	}
}

func TestProposalSummaryBodyNoMachineKv(t *testing.T) {
	s := RenderProposalSummary(ProposalFor("rule-gap: 条款", readabilityProv))
	body := s[:strings.Index(s, "【技术附注】")]
	if strings.Contains(body, "core/trigger-run=") || strings.Contains(body, "core/trigger-event=") ||
		strings.Contains(body, "core/trigger-issue=") {
		t.Fatalf("人读正文段不得出现机器 kv: %q", body)
	}
	note := s[strings.Index(s, "【技术附注】"):]
	for _, want := range []string{"core/trigger-run=29053", "core/trigger-issue=Repository/global/core_system_workservice#331", "可忽略"} {
		if !strings.Contains(note, want) {
			t.Fatalf("技术附注段须承载机器细节 %q: %q", want, note)
		}
	}
}

func TestProposalSummaryOldWordShapeGone(t *testing.T) {
	sup := ProposalFor("rule-gap: 条款", readabilityProv)
	s := RenderProposalSummary(sup)
	if strings.Contains(s, "judge rule-gap 文档补全提案：") {
		t.Fatalf("旧机器 kv 堆砌词形必须消失: %q", s)
	}
	if strings.Contains(s, "验收证据=") {
		t.Fatalf("机器 kv 词形「验收证据=」须归一为人类词形: %q", s)
	}
}

func TestProposalSummaryMainEvidenceCapped(t *testing.T) {
	s := RenderProposalSummary(ProposalFor("rule-gap: "+readabilityClause, readabilityProv))
	main := s[strings.Index(s, "【证据】"):strings.Index(s, "【技术附注】")]
	if strings.Count(main, "+") > 3 {
		t.Fatalf("主证据应≤3 段（+链溢出进附注）: %q", main)
	}
	if !strings.Contains(main, "其余证据见技术附注") {
		t.Fatalf("溢出证据应指向附注: %q", main)
	}
	note := s[strings.Index(s, "【技术附注】"):]
	if !strings.Contains(note, "web 构建绿") || !strings.Contains(note, "既知基线非回归") {
		t.Fatalf("溢出证据须落在附注: %q", note)
	}
	if !strings.Contains(main, "build/vet 绿") || !strings.Contains(main, "workflow LLMSnapshot 4/4") {
		t.Fatalf("主证据应保留前 3 段: %q", main)
	}
}

func TestProposalSummaryEmptyProvenance(t *testing.T) {
	s := RenderProposalSummary(ProposalFor("rule-gap: 条款", docrepo.Provenance{}))
	if strings.Contains(s, "【为什么】") || strings.Contains(s, "core/trigger-") {
		t.Fatalf("零触发源=诚实缺席，不出为什么段与 metadata: %q", s)
	}
	if !strings.Contains(s, "【结论】") || !strings.Contains(s, "【待你操作】") {
		t.Fatalf("五段主体仍在: %q", s)
	}
}

func TestProposalSummaryStructuralBlankLines364(t *testing.T) {
	// #364 回归：六段各自独立成行、段间 \n\n（空行），不得连排成一行。
	s := RenderProposalSummary(ProposalFor("rule-gap: 条款", readabilityProv))
	if strings.Count(s, "\n\n") < 5 {
		t.Fatalf("段间须 \\n\\n 空行（≥5 处）否则渲染折叠成一坨: %q", s)
	}
	for _, anchor := range []string{"【结论】", "【改什么】", "【为什么】", "【证据】", "【技术附注】", "【待你操作】"} {
		if !strings.HasPrefix(s, anchor) && !strings.Contains(s, "\n\n"+anchor) {
			t.Fatalf("段 %s 须独立成行（串首或段间空行后），不得接在正文后连排: %q", anchor, s)
		}
	}
	if strings.Contains(s, "。\n【") {
		t.Fatalf("段间只允许 \\n\\n 空行，不得单 \\n 连排: %q", s)
	}
}

func TestDraftProposeUsesReadableSummary(t *testing.T) {
	dr := &fakeDrafts{}
	sink := &DraftProposalSink{Repo: "core_design", Docs: &fakeDocs{content: "# rule\n"}, Drafts: dr}
	sup := ProposalFor("rule-gap: 装配注入必须满足锚实体非空", readabilityProv)
	if _, err := sink.Propose(context.Background(), sup); err != nil {
		t.Fatalf("propose: %v", err)
	}
	if dr.got == nil {
		t.Fatal("draft missing")
	}
	if !strings.Contains(dr.got.Summary, "【结论】") || strings.Contains(dr.got.Summary, "judge rule-gap 文档补全提案：") {
		t.Fatalf("落稿 Summary 须为新五段词形: %q", dr.got.Summary)
	}
}
