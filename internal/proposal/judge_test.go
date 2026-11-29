package proposal

import (
	"context"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
)

// w4_ 前缀：#44 独立审核闸 + 查重合并验收（BUG-006 原始病灶：执行会话自总结直通 Apply）。

func dedupOf(title, summary string, tags []string, scope string) DedupCandidate {
	return DedupCandidate{Key: title, Title: title, Summary: summary, Impact: "probe", Tags: tags, Scope: scope}
}

func TestW4DedupThresholdAndMerge(t *testing.T) {
	draft := dedupOf("查重草稿", "合并同类提案不重复提单", []string{"mech:proposal", "domain:ctx"}, "core/mvp")
	existing := []DedupCandidate{
		dedupOf("在册提案", "合并同类提案不重复提单", []string{"mech:proposal", "domain:ctx"}, "core/mvp"),
		dedupOf("无关提案", "镜像缓存治理与日志归档", []string{"domain:ops"}, "ops/prod"),
	}
	m, ok := CheckDedup(draft, existing, DefaultDedupThreshold)
	if !ok || !m.Merge || m.ExistingKey != "在册提案" || m.Relevance < DefaultDedupThreshold {
		t.Fatalf("≥85 应命中合并: %+v ok=%v", m, ok)
	}
	if _, ok := CheckDedup(draft, existing, 101); ok {
		t.Fatal("threshold=101 应夹取 100（不得静默全合并）")
	}
	if _, ok := CheckDedup(draft, existing[:1], 0); !ok {
		t.Fatal("threshold<=0 应取缺省 85")
	}

	base := []byte(`apiVersion: core/v1
kind: Proposal
metadata: {name: base, scope: global}
spec:
  title: 在册提案
  summary: 合并同类提案不重复提单
  priority: low
  proposer: console
  status: submitted
  acceptance:
    - 原验收项
  landing: {target: doc}
`)
	incoming := []byte(`apiVersion: core/v1
kind: Proposal
metadata: {name: draft, scope: global}
spec:
  title: 查重草稿
  summary: 合并同类提案不重复提单
  priority: low
  proposer: console
  status: submitted
  acceptance:
    - 原验收项
    - 新增验收项
  landing: {target: doc}
`)
	merged, ok := MergeDedupProposal(base, incoming)
	if !ok || !strings.Contains(string(merged), "- 新增验收项") ||
		strings.Count(string(merged), "- 原验收项") != 1 ||
		!strings.Contains(string(merged), "status: submitted") {
		t.Fatalf("合并补充应去重且保留状态: ok=%v\n%s", ok, merged)
	}
	if _, ok := MergeDedupProposal(merged, incoming); ok {
		t.Fatal("重复合并应幂等（零新增=零写）")
	}
}

func judgeProposalYAML(name, executor string) []byte {
	return []byte(`apiVersion: core/v1
kind: Proposal
metadata: {name: ` + name + `, scope: global}
spec:
  title: 查重合并提案
  summary: 合并同类提案不重复提单
  priority: low
  proposer: console-operator
  executor: ` + executor + `
  status: submitted
  acceptance:
    - 合并后验收
  landing: {target: doc}
`)
}

func validVerdict(t *testing.T, key string, content []byte, executor, judge string) JudgeVerdict {
	t.Helper()
	return JudgeVerdict{
		Target: key, Executor: executor, Judge: judge, Decision: VerdictDecisionApprove,
		ContentHash: ContentHashOf(content), Reason: "实测 ref+hash 对得上，冲突点已逐条核对",
		Evidence: []JudgeEvidence{{Ref: "core/rule/rule_ctx.md", Hash: "abc123"}},
		Dedup:    JudgeDedup{MergedInto: "Proposal/global/base", Relevance: 92},
		At:       time.Now(),
	}
}

func TestW4JudgeGateRejectsSelfSummaryAndDrift(t *testing.T) {
	content := judgeProposalYAML("self-summary", "agent:exec-1")
	key := "Proposal/global/self-summary"

	cases := []struct {
		name   string
		v      JudgeVerdict
		code   string
		exec   string
		now    time.Time
		maxAge time.Duration
	}{
		{"自总结判决", validVerdict(t, key, content, "agent:exec-1", "agent:exec-1"), "self-judged", "agent:exec-1", time.Now(), 0},
		{"被审会话不一致", validVerdict(t, key, content, "agent:other", "agent:judge-1"), "executor-mismatch", "agent:exec-1", time.Now(), 0},
		{"执行会话身份缺失", validVerdict(t, key, content, "", "agent:judge-1"), "executor-mismatch", "", time.Now(), 0},
		{"正文哈希漂移", func() JudgeVerdict {
			v := validVerdict(t, key, content, "agent:exec-1", "agent:judge-1")
			v.ContentHash = "sha256:stale"
			return v
		}(), "hash-mismatch", "agent:exec-1", time.Now(), 0},
		{"未通过判决", func() JudgeVerdict {
			v := validVerdict(t, key, content, "agent:exec-1", "agent:judge-1")
			v.Decision = VerdictDecisionReject
			return v
		}(), "not-approved", "agent:exec-1", time.Now(), 0},
		{"缺证据", func() JudgeVerdict {
			v := validVerdict(t, key, content, "agent:exec-1", "agent:judge-1")
			v.Evidence = nil
			return v
		}(), "no-evidence", "agent:exec-1", time.Now(), 0},
		{"判决过期", validVerdict(t, key, content, "agent:exec-1", "agent:judge-1"), "stale-verdict", "agent:exec-1", time.Now().Add(48 * time.Hour), DefaultVerdictMaxAge},
	}
	for _, c := range cases {
		t.Run(c.name, func(t *testing.T) {
			err := CheckJudgeGate(c.v, key, content, c.exec, c.now, c.maxAge)
			if err == nil || !IsGateError(err) {
				t.Fatalf("应闸拒绝，实得 %v", err)
			}
			if ge := err.(*GateError); ge.Code != c.code {
				t.Fatalf("拒绝码=%s want %s（%v）", ge.Code, c.code, err)
			}
		})
	}

	// 无判决文档 / 闸未配置 = fail closed。
	g := &JudgeGate{Store: NewMemoryVerdictStore()}
	if err := g.Authorize(context.Background(), key, content, "agent:exec-1"); err == nil || err.(*GateError).Code != "missing-verdict" {
		t.Fatalf("无判决应拒绝，实得 %v", err)
	}
	if err := (&JudgeGate{}).Authorize(context.Background(), key, content, "agent:exec-1"); err == nil || err.(*GateError).Code != "gate-unconfigured" {
		t.Fatalf("闸未配置应拒绝，实得 %v", err)
	}
}

func TestW4JudgeGateIndependentVerdictLive(t *testing.T) {
	w := newWorld(t)
	key := "Proposal/global/merged-prop"
	content := judgeProposalYAML("merged-prop", "agent:exec-1")
	store := NewMemoryVerdictStore()
	v := validVerdict(t, key, content, "agent:exec-1", "agent:judge-2")

	doc, err := RenderVerdictDoc(v)
	if err != nil || !strings.Contains(string(doc), "kind: DocumentDiff") ||
		!strings.Contains(string(doc), "agent:judge-2") {
		t.Fatalf("判决文档渲染: err=%v\n%s", err, doc)
	}
	if back, ok := ParseVerdictDoc(doc); !ok || back.Judge != v.Judge || back.ContentHash != v.ContentHash {
		t.Fatalf("判决文档回读: ok=%v %+v", ok, back)
	}
	if _, ok := ParseVerdictDoc([]byte("kind: DocumentDiff\nspec: {judge: x}\n")); ok {
		t.Fatal("畸形判决文档不得解析通过")
	}
	store.Put(key, doc)

	g := &JudgeGate{Store: store, Approvals: w.ops, Now: func() time.Time { return v.At }}
	if err := g.Authorize(context.Background(), key, content, "agent:exec-1"); err != nil {
		t.Fatalf("独立审核判决应通过: %v", err)
	}
	rows, err := w.ops.QueryApprovals(opslog.ApprovalQuery{Obj: key})
	if err != nil || len(rows) != 1 || rows[0].Decision != opslog.DecisionGranted ||
		rows[0].JudgedBy != "agent:judge-2" || rows[0].FieldManager != FieldManagerJudge ||
		!strings.HasPrefix(rows[0].ReasonRef, "sha256:") {
		t.Fatalf("判决留痕行: err=%v rows=%+v", err, rows)
	}
}

func startGuardedWatcher(t *testing.T, w *world, gate *JudgeGate) (*recSink, func()) {
	t.Helper()
	sink := &recSink{}
	wat := &Watcher{
		Repo: w.repo, Apply: w.engine, Bus: w.bus, Sch: w.engine.Sch,
		Dispatch: sink, Approvals: w.ops, AutoApprove: []string{"low"},
		EnforceJudge: true, Judge: gate,
	}
	ctx, cancel := context.WithCancel(context.Background())
	go wat.Start(ctx, w.bus, nil, func(err error) { t.Logf("guarded watcher: %v", err) })
	return sink, cancel
}

func TestW4WatcherBlocksUnreviewedAndPassesIndependentVerdict(t *testing.T) {
	w := newWorld(t)
	store := NewMemoryVerdictStore()
	sink, cancel := startGuardedWatcher(t, w, &JudgeGate{Store: store, Approvals: w.ops})
	defer cancel()

	// 执行会话自总结：无独立判决文档 → submitted 不得自动批准、不得派单。
	mustApplyProp(t, w, "unreviewed", StatusSubmitted, "low", 0)
	time.Sleep(250 * time.Millisecond)
	obj, err := w.repo.Get(context.Background(), "Proposal", "global", "unreviewed")
	if err != nil {
		t.Fatal(err)
	}
	if sp, _ := Parse(obj.Content); sp.Status != StatusSubmitted || sink.count() != 0 {
		t.Fatalf("无判决的自总结不得直通 Apply: status=%s dispatch=%d", sp.Status, sink.count())
	}

	// 同一条查重合并提案：独立审核 Agent 判决文档在场 → 自动批准 + 派单受理（活体）。
	// 判决绑定**落库后正文**（repository 会注入 resourceVersion 行）——与 watcher 读取同源。
	key := "Proposal/global/merged-live"
	res, err := w.engine.Apply(context.Background(), &repository.Object{
		Kind: "Proposal", Name: "merged-live", Scope: "global", ResourceVersion: 0,
		Content: judgeProposalYAML("merged-live", "agent:exec-1"),
	}, apply.Options{FieldManager: "test:proposal-judge"})
	if err != nil || res.Action != "create" {
		t.Fatalf("合并提案落库: res=%+v err=%v", res, err)
	}
	stored, err := w.repo.Get(context.Background(), "Proposal", "global", "merged-live")
	if err != nil {
		t.Fatal(err)
	}
	v := validVerdict(t, key, stored.Content, "agent:exec-1", "agent:judge-2")
	doc, err := RenderVerdictDoc(v)
	if err != nil {
		t.Fatal(err)
	}
	store.Put(key, doc)
	// 模拟协调重投 DocApplied（判决在提交之后到达——真实链路同形），watcher 重新判定。
	w.bus.Publish(&eventbus.Event{Type: "DocApplied", Source: "core", Involved: key})
	waitFor(t, "独立裁决后自动批准派单", func() bool {
		o, err := w.repo.Get(context.Background(), "Proposal", "global", "merged-live")
		if err != nil {
			return false
		}
		sp, ok := Parse(o.Content)
		return ok && sp.Status == StatusApproved && sink.count() == 1
	})
	rec := sink.last()
	if rec.Proposal != "merged-live" || rec.RV != 2 || rec.Action != "approved" {
		t.Fatalf("独立裁决派单投影: %+v", rec)
	}
}
