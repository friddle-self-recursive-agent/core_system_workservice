// bind345_test.go —— issue #345 锚测：需人工裁决词形识别 → bind-friddle 审批项，
// 批准→按所选方案转 fix，驳回→收敛 defer 不重产稿，禁裸 defer 空转。
package approvaldiff

import (
	"context"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/proposal"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestBind345NeedsHumanRulingAndOptions(t *testing.T) {
	// issue #336 实证：正文待办清单明写「需人工裁决分叉策略」。
	body := "## 待修\n1. core_design main 分叉收敛——需人工裁决分叉策略后合回 main\n2. 待裁决：以本地为准强推 / rebase 远端 / 双向保留\n"
	pt, ok := NeedsHumanRuling("bug(docs-flow): 分叉收敛", body, "无闸命中；保持 open 等待外部输入", true)
	if !ok {
		t.Fatal("正文待办命中「需人工裁决」必须识别（#345 病灶）")
	}
	if !strings.Contains(pt, "需人工裁决") && !strings.Contains(pt, "待裁决") {
		t.Fatalf("裁决点摘要应取命中句，得 %q", pt)
	}
	opts := ExtractRulingOptions("", body, pt, nil)
	if len(opts) < 3 || opts[0] != "以本地为准强推" || opts[1] != "rebase 远端" || opts[2] != "双向保留" {
		t.Fatalf("选项枚举提取应含分叉三策，得 %v", opts)
	}
	// LLM 结构化 options 优先。
	if got := ExtractRulingOptions("", body, pt, []string{"方案甲", "方案乙"}); len(got) != 2 || got[0] != "方案甲" {
		t.Fatalf("judge 输出 options 应优先，得 %v", got)
	}
	// 引号里元讨论词形（讨论该词本身）不误命中。
	if _, ok := NeedsHumanRuling("bug: judge 中「需人工裁决」词形识别错误", "修识别正则", "", false); ok {
		t.Fatal("引号内元讨论词形不应误命中")
	}
	// 裸 defer 理由必须命中。
	if _, ok := NeedsHumanRuling("t", "", "judge: bind | 依据: §3", true); !ok {
		t.Fatal("judge: bind 理由必须命中，禁止裸 defer")
	}
}

func TestBind345RenderParseRoundTrip(t *testing.T) {
	meta := BindFriddleMeta{
		Name:        BindFriddleProposalName("core_system_workservice", "336"),
		Status:      proposal.StatusApproved,
		Title:       "bind-friddle 裁决 · #336 分叉策略",
		Repo:        "core_system_workservice",
		Issue:       "336",
		Involved:    "Repository/global/core_system_workservice#336",
		Run:         29141,
		Workflow:    "gh-issue-trigger",
		RulingPoint: "core_design main 分叉收敛需人工裁决",
		Options:     []string{"以本地为准强推", "rebase 远端", "双向保留"},
	}
	if !IsBindFriddleProposalName(meta.Name) || meta.Name != "bind-friddle-core-system-workservice-336" {
		t.Fatalf("对象名词形异常: %s", meta.Name)
	}
	content := RenderBindFriddleProposal(meta)
	for _, want := range []string{
		"kind: Proposal", "status: approved", "core/trigger-run: \"29141\"",
		"core/trigger-issue: \"core_system_workservice#336\"", "bindFriddle:", "rulingPoint:",
		"以本地为准强推", "rebase 远端", "双向保留", "proposer: bind:friddle",
	} {
		if !strings.Contains(content, want) {
			t.Errorf("草稿缺关键锚 %q\n%s", want, content)
		}
	}
	got, ok := ParseBindFriddleProposal([]byte(content))
	if !ok || got.Status != proposal.StatusApproved || got.Issue != "336" || got.Run != 29141 || len(got.Options) != 3 {
		t.Fatalf("回读失败: ok=%v meta=%+v", ok, got)
	}
	if got.EffectiveChoice() != "以本地为准强推" {
		t.Fatalf("缺省生效方案应取首个选项，得 %q", got.EffectiveChoice())
	}
	if id := BindFriddleApprovalID(meta.Name); id != "draft:Proposal/global/"+meta.Name {
		t.Fatalf("审批项 ID 词形异常: %s", id)
	}
}

func TestBind345GuardCreatesDraftNoBareDefer(t *testing.T) {
	ctx := context.Background()
	ds := draft.NewStore(nil)
	r := &Runner{G: &Generator{Drafts: ds, Logf: func(string, ...any) {}}}
	run := workflow.RunRecord{Run: 29141, Workflow: "gh-issue-trigger", Involved: "Repository/global/core_system_workservice#336"}
	items := []planItem{{
		Key: "336", Title: "bug(docs-flow): 分叉收敛", Action: "defer",
		Reason:   "judge: defer | 依据: 无闸命中；保持 open 等待外部输入",
		Involved: "Repository/global/core_system_workservice#336",
	}}
	meta := map[string]batchIssueMeta{"336": {
		Key: "336", Title: "bug(docs-flow): 分叉收敛",
		Body: "## 待修\n1. 需人工裁决分叉策略后合回 main（选项：强推 / rebase / 双向保留）",
	}}
	created, approved, rejected := r.guardBindFriddle(ctx, run, items, meta, nil, "core_system_workservice")
	if created != 1 || approved != 0 || rejected != 0 {
		t.Fatalf("应新产 1 条审批草稿: created=%d approved=%d rejected=%d", created, approved, rejected)
	}
	it := items[0]
	if it.Action != "defer" || !it.BindFriddle || it.BindDecision != "pending" {
		t.Fatalf("待批项应保持 defer+bind 词形: %+v", it)
	}
	for _, want := range []string{"needs-friddle", "bind-friddle", "审批中心"} {
		if !strings.Contains(it.Reason, want) {
			t.Errorf("理由缺 bind 留痕 %q: %s", want, it.Reason)
		}
	}
	d, err := ds.Get("Proposal", "global", BindFriddleProposalName("core_system_workservice", "336"))
	if err != nil || d == nil {
		t.Fatalf("审批草稿未落缓存: %v", err)
	}
	parsed, ok := ParseBindFriddleProposal(d.Content)
	if !ok || parsed.Status != proposal.StatusApproved || len(parsed.Options) < 3 {
		t.Fatalf("草稿 parse 异常: ok=%v %+v", ok, parsed)
	}
	// 下一拍重入：已有草稿 → 幂等，不重产。
	created2, _, _ := r.guardBindFriddle(ctx, run, items, meta, nil, "core_system_workservice")
	if created2 != 0 {
		t.Fatal("下一拍不得重复产稿")
	}
	// 即便 judge 判 fix，正文含「需人工裁决」也必须收敛到 bind-friddle（验收：任一含词形的 issue 下一拍进审批中心）。
	fixItems := []planItem{{Key: "337", Title: "分叉收敛", Action: "fix", Reason: "judge: fix | 依据: 无闸命中", Involved: "Repository/global/core_system_workservice#337"}}
	fixMeta := map[string]batchIssueMeta{"337": {Key: "337", Title: "分叉收敛", Body: "待裁决：需要人工裁决后再合回 main"}}
	if c, _, _ := r.guardBindFriddle(ctx, run, fixItems, fixMeta, nil, "core_system_workservice"); c != 1 || fixItems[0].Action != "defer" || !fixItems[0].BindFriddle {
		t.Fatalf("fix 项命中需裁决词形应收敛为 bind：created=%d item=%+v", c, fixItems[0])
	}
}

func TestBind345GuardApprovedUpgradesFix(t *testing.T) {
	ctx := context.Background()
	ds := draft.NewStore(nil)
	repo := &bindRepoStub{objs: map[string]*repository.Object{}}
	contentApproved := RenderBindFriddleProposal(BindFriddleMeta{
		Name: BindFriddleProposalName("core_system_workservice", "336"), Status: proposal.StatusApproved,
		Repo: "core_system_workservice", Issue: "336", Involved: "Repository/global/core_system_workservice#336",
		Options: []string{"rebase 远端", "以本地为准强推"},
	})
	repo.objs["Proposal/global/bind-friddle-core-system-workservice-336"] = &repository.Object{
		Kind: "Proposal", Scope: "global", Name: "bind-friddle-core-system-workservice-336",
		Content: []byte(contentApproved),
	}
	r := &Runner{G: &Generator{Drafts: ds}, Repo: repo, Drafts: ds}
	run := workflow.RunRecord{Run: 29142, Workflow: "gh-issue-trigger"}
	items := []planItem{{Key: "336", Action: "defer", Reason: "待人工裁决"}}
	created, approved, rejected := r.guardBindFriddle(ctx, run, items, nil, nil, "core_system_workservice")
	if created != 0 || approved != 1 || rejected != 0 {
		t.Fatalf("已批提案应转 fix: created=%d approved=%d rejected=%d", created, approved, rejected)
	}
	if items[0].Action != "fix" || items[0].BindDecision != "approved" || items[0].BindChoice != "rebase 远端" {
		t.Fatalf("批准项应按所选方案升级 fix: %+v", items[0])
	}
	if !strings.Contains(items[0].Reason, "rebase 远端") {
		t.Fatalf("理由应携带所选方案: %s", items[0].Reason)
	}
}

func TestBind345GuardRejectedStaysDefer(t *testing.T) {
	ctx := context.Background()
	ds := draft.NewStore(nil)
	repo := &bindRepoStub{objs: map[string]*repository.Object{}}
	contentRejected := RenderBindFriddleProposal(BindFriddleMeta{
		Name: BindFriddleProposalName("core_system_workservice", "336"), Status: proposal.StatusRejected,
		Repo: "core_system_workservice", Issue: "336", DecisionReason: "无需改码，配置层面解决",
	})
	repo.objs["Proposal/global/bind-friddle-core-system-workservice-336"] = &repository.Object{
		Kind: "Proposal", Scope: "global", Name: "bind-friddle-core-system-workservice-336",
		Content: []byte(contentRejected),
	}
	r := &Runner{G: &Generator{Drafts: ds}, Repo: repo, Drafts: ds}
	items := []planItem{{Key: "336", Action: "defer", Reason: "judge: bind | 依据: §3"}}
	created, approved, rejected := r.guardBindFriddle(ctx, workflow.RunRecord{Run: 29143}, items, nil, nil, "core_system_workservice")
	if created != 0 || approved != 0 || rejected != 1 {
		t.Fatalf("已驳回应保持 defer 不重产: created=%d approved=%d rejected=%d", created, approved, rejected)
	}
	if items[0].Action != "defer" || items[0].BindDecision != "rejected" ||
		!strings.Contains(items[0].Reason, "配置层面解决") || strings.Contains(items[0].Reason, "保持 open 等待外部输入") {
		t.Fatalf("驳回项应带原因收敛 defer: %+v", items[0])
	}
}

func TestBind345PromptsCarryHumanRuling(t *testing.T) {
	sys, err := JudgeSystemPromptWithRules("base", workflow.NodeView{GlobalRuleRefs: []string{"rule/issue-judge"}},
		RulePromptSource{ReadFile: func(string) ([]byte, error) { return []byte(w6RuleFixture), nil }, DocsRoot: "/tmp"})
	if err != nil || !strings.Contains(sys, "需人工裁决") || !strings.Contains(sys, "options") {
		t.Fatalf("judge prompt 缺需人工裁决/rulingPoint/options 词形: err=%v", err)
	}
}

// bindRepoStub 最小 Repository 替身：仅实现 Get（其余方法由嵌入接口兜底，本测不用）。
type bindRepoStub struct {
	repository.Repository
	objs map[string]*repository.Object
}

func (s *bindRepoStub) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	key := kind + "/" + scope + "/" + name
	if o := s.objs[key]; o != nil {
		return o, nil
	}
	return nil, repository.ErrNotFound
}
