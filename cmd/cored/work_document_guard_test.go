package main

import (
	"strings"
	"sync/atomic"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestValidateDocumentReplacementBoundaries(t *testing.T) {
	const webLine = "- 工作区既有实现与回归通过、且本轮无新增设计差异时，直接核对当前工作区、全量回归与最近一轮证据后签署 `advance`，不重复改写代码，不把旧证据写成新测试结果。\n"
	cases := []struct {
		name, doc, before, after string
		wantErr                  bool
	}{
		{
			"partial sentence left dangling",
			webLine,
			"工作区既有实现与回归通过、且本轮无新增设计差异时，直接核对当前工作区、全量回归与最近一轮证据后签署",
			"补充：静态导出完成后串行执行独立Go回归，并分别记录初次失败与复跑结果。",
			true,
		},
		{
			"duplicate clause punctuation",
			"**报告签署**　实测；失败或缺证编号：仅 DEP-1..DEP-4 待部署验证；复核人：执行 Agent 自测。\n",
			"失败或缺证编号：仅 DEP-1..DEP-4 待部署验证",
			"签署须引用当前运行证据；开发测试失败或存在架构实现缺口时保持阻塞。",
			true,
		},
		{
			"whole line replacement",
			webLine,
			strings.TrimSuffix(webLine, "\n"),
			"- 工作区既有实现与回归通过后签署 `advance`，不重复改写代码。",
			false,
		},
		{
			"whole sentence replacement",
			"前句。旧要求必须验证重启。后句。\n",
			"旧要求必须验证重启。",
			"旧要求必须验证重启与撤销回读。",
			false,
		},
		{
			"complete line word replacement",
			"## Page\nold text\n",
			"old text",
			"new text",
			false,
		},
		{
			"mid-line block markdown rejected",
			"说明：旧内容继续。\n",
			"旧内容",
			"- 新增列表",
			true,
		},
	}
	for _, tc := range cases {
		t.Run(tc.name, func(t *testing.T) {
			idx := strings.Index(tc.doc, tc.before)
			if idx < 0 {
				t.Fatal("fixture before missing")
			}
			err := validateDocumentReplacement(tc.doc, tc.before, tc.after, idx)
			if (err != nil) != tc.wantErr {
				t.Fatalf("err=%v wantErr=%v", err, tc.wantErr)
			}
		})
	}
}

func TestProposeContextRejectsMalformedReplacement(t *testing.T) {
	const ref = "DesignDoc/sample/systems/demo/docs/a.md"
	const original = "- 工作区既有实现与回归通过、且本轮无新增设计差异时，直接核对当前工作区、全量回归与最近一轮证据后签署 `advance`，不重复改写代码，不把旧证据写成新测试结果。\n"
	doc := docrepo.Doc{ContentStr: original, Sha: "blob1"}
	fixture := &contextDocFixture{doc: doc}
	var ds apiserver.DesignDocs = fixture
	ptr := &atomic.Pointer[apiserver.DesignDocs]{}
	ptr.Store(&ds)
	r := &connectorAgentRuntime{workDocs: ptr, drafts: draft.NewStore(nil)}
	run := workflow.RunRecord{Run: 1, WorkflowScope: "demo", Involved: "ChangePlan/demo/a"}
	p := &workcontext.Pack{Sources: map[string]workcontext.Source{
		ref: {Revision: "blob1", Body: original, RawHash: workcontext.Hash(original)},
	}}
	bad := documentIssue{
		Ref:    ref,
		Before: "工作区既有实现与回归通过、且本轮无新增设计差异时，直接核对当前工作区、全量回归与最近一轮证据后签署",
		After:  "补充：静态导出完成后串行执行独立Go回归，并分别记录初次失败与复跑结果。",
		Reason: "本轮并发读取重建中的dist失败，串行复跑全部通过。",
	}
	if err := r.proposeContext(run, p, bad); err == nil {
		t.Fatal("malformed partial-sentence replacement was accepted")
	}
	if _, err := r.drafts.Get(docrepo.DraftKind, "sample", "systems/demo/docs/a.md"); err == nil {
		t.Fatal("rejected proposal was staged")
	}
	good := documentIssue{
		Ref:    ref,
		Before: strings.TrimSuffix(original, "\n"),
		After:  "- 工作区既有实现与回归通过后签署 `advance`，不重复改写代码，不把旧证据写成新测试结果。静态导出完成后串行执行独立 Go 回归，并分别记录初次失败与复跑结果。",
		Reason: "本轮并发读取重建中的dist失败，串行复跑全部通过。",
	}
	if err := r.proposeContext(run, p, good); err != nil {
		t.Fatalf("valid replacement rejected: %v", err)
	}
	d, err := r.drafts.Get(docrepo.DraftKind, "sample", "systems/demo/docs/a.md")
	if err != nil {
		t.Fatal(err)
	}
	if strings.Contains(d.Summary, "。。") {
		t.Fatalf("summary keeps duplicate punctuation: %q", d.Summary)
	}
	if !strings.Contains(string(d.Content), "静态导出完成后串行执行独立 Go 回归") {
		t.Fatalf("valid replacement not staged: %s", d.Content)
	}
}

func TestValidateNewProposalMarkdown(t *testing.T) {
	if err := validateNewProposalMarkdown("正常正文\n"); err != nil {
		t.Fatal(err)
	}
	if err := validateNewProposalMarkdown("```go\nfunc main() {}\n"); err == nil {
		t.Fatal("unclosed code fence accepted")
	}
}
