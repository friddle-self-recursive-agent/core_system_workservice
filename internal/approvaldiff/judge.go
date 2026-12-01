// judge.go —— 自审批真判决实现（2026-11-28 用户裁定「自审批未接线」修复 / workservice #4）。
//
// ops_core_inner_agent 在闸锚挂起窗口内直调 Provider（taskModelMapping["approval-judge"]
// 真名优先——网关不认 tier 词形），按 spec.approval.autoCriteria 产出机器判决
// {granted,risk,reason} + 人话判决 DocumentDiff（inneragent-approval-run<N>，同名幂等）。
// 失败/不可解析=风险 high 失败收敛（引擎回退人审，绝不编造批准）。
package approvaldiff

import (
	"context"
	"encoding/json"
	"fmt"
	"os"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/brand"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// JudgeApproval 实现 workflow.ApprovalJudge（编译期断言见文件末）。
func (g *Generator) JudgeApproval(run workflow.RunRecord, policy workflow.ApprovalPolicy, objKey string) (workflow.ApprovalVerdict, error) {
	docName := approvalJudgeDocName(run.Run)
	ctx := context.Background()
	if g == nil || g.Repo == nil {
		return workflow.ApprovalVerdict{}, fmt.Errorf("approvaljudge: 未挂文档库（Repo 缺席）")
	}
	// 2026-12-01（用户令「审批卡必须自证批什么」）：判决失败也必落判决文档——回退人审时卡片
	// 要能显示「为什么没有判决」（fail-closed 不等于静默 unknown）。defer 兜底，成功路径不受影响。
	defer func() {
		if r := recover(); r != nil {
			g.writeFallbackVerdict(ctx, docName, run, objKey, fmt.Sprintf("判决 panic: %v", r))
			panic(r)
		}
	}()
	// 同名幂等：重启/重复挂起读回既有判决，不重复调 LLM（幂等域=run）。
	if o, err := g.Repo.Get(ctx, "DocumentDiff", "global", docName); err == nil && o != nil {
		if v, ok := parseVerdictDoc(string(o.Content)); ok {
			v.DocName = docName
			return v, nil
		}
	}
	// #111 波次合并（在途滤重审批硬闸）：短窗内已有更新的在途同对象父波 = 本波为旧波，
	// 不调 LLM 直接 ApprovalRejected（risk=low 走声明边→Failed，如实收口留痕）。
	// Runs 缺席=零翻转（既有审批判决面不变）；同名判决实体幂等在前，重复挂起不重写。
	if newer, merged := supersedingWave(g.Runs, run, waveMergeWindow(g)); merged {
		v := workflow.ApprovalVerdict{
			Granted: false, Risk: "low",
			Reason:  waveRejectReason(run.Run, newer.Run, waveMergeWindow(g)),
			DocName: docName,
		}
		subject := "（波次合并：更新的在途波 run " + fmt.Sprint(newer.Run) + " 已承接本批 issue，旧波 ApprovalRejected→Failed 收口）"
		content := approvalVerdictDoc(run, objKey, docName, policy, "reject", v, subject)
		if _, _, err := g.Repo.Write(ctx, &repository.Object{Kind: "DocumentDiff", Scope: "global", Name: docName, Content: []byte(content)}, "workflow-engine", "approval-judge:run:"+fmt.Sprint(run.Run)); err != nil {
			return workflow.ApprovalVerdict{}, fmt.Errorf("approvaljudge: 波次合并判决落库失败: %w", err)
		}
		g.Logf("approvaljudge: run %d 波次合并驳回（旧波→run %d，ApprovalRejected→Failed）", run.Run, newer.Run)
		return v, nil
	}
	// rule/issue-judge.md §1 作者分流（2026-11-30 用户裁定「friddle@qq.com 的直接过」）：
	// 本批全部 issue 作者命中 friddle/friddle@qq.com 白名单 → 不调 LLM，直接 granted
	// （risk=low 走声明边自动续行；判决 DocumentDiff 留痕词形 owner-auto-grant）。
	// 作者无法判定/混有非白名单作者 → 零翻转，继续走 LLM 六闸；无法判断的 LLM 失败仍
	// 按 risk=high 回退人审并反向通知（现有通路）。
	// 2026-12-01 用户令「judge 能不能自己判断后直接放行。直接 apply 都不需要走到 PLANNING 了」：
	// **确定性琐碎 diff 直过**——草稿与现值仅差注释/空白/resourceVersion 时零 LLM 直接批准
	// （这类改动无判定价值：注释、对齐、版本号由引擎自己写）。判定在 LLM 之前，省一次调用。
	if v, ok := g.trivialDraftAutoGrant(ctx, run, objKey, docName); ok {
		content := approvalVerdictDoc(run, objKey, docName, policy, "approve", v, g.readSubject(ctx, objKey))
		if _, _, err := g.Repo.Write(ctx, &repository.Object{Kind: "DocumentDiff", Scope: "global", Name: docName, Content: []byte(content)}, "workflow-engine", "approval-judge-trivial:run:"+fmt.Sprint(run.Run)); err == nil {
			g.Logf("approvaljudge: run %d 琐碎 diff 直过（trivial-auto-grant，零 LLM）: %s", run.Run, v.Reason)
			return v, nil
		}
	}
	if v, ok := g.ownerAutoGrant(ctx, run, objKey, docName); ok {
		content := approvalVerdictDoc(run, objKey, docName, policy, "approve", v,
			"作者白名单自动通过（rule/issue-judge.md §1：friddle/friddle@qq.com 无条件执行；非本人 issue 仍走六闸）")
		if _, _, err := g.Repo.Write(ctx, &repository.Object{Kind: "DocumentDiff", Scope: "global", Name: docName, Content: []byte(content)}, "workflow-engine", "approval-judge:owner-auto:"+fmt.Sprint(run.Run)); err != nil {
			return workflow.ApprovalVerdict{}, fmt.Errorf("approvaljudge: 作者白名单判决落库失败: %w", err)
		}
		g.Logf("approvaljudge: run %d 作者白名单自动通过（owner-auto-grant，零 LLM）", run.Run)
		return v, nil
	}
	cfg, err := g.provider()
	if err != nil {
		return workflow.ApprovalVerdict{}, fmt.Errorf("approvaljudge: Provider 解析失败: %w", err)
	}
	model := cfg.Model
	if m, ok := g.ModelOverride("approval-judge"); ok {
		model = m // taskModelMapping 真名优先（ops_core_inner_agent 通用兜底见 provider()）
	}
	criteria := strings.TrimSpace(policy.AutoCriteria)
	if criteria == "" {
		criteria = "仅当变更局限文档或非破坏性代码且测试全绿时自动批准；涉及删库/权限/生产配置拒绝并转人工"
	}
	maxRisk := strings.TrimSpace(policy.MaxRiskLevel)
	if maxRisk == "" {
		maxRisk = "low" // scheme approvalGate 强制默认
	}
	sys := brand.WithSelf("你是审批判决小 agent（ops_core_inner_agent）。严格按给定准则判断该审批能否自动通过；只依据输入文本，不编造。" +
		criteriaPrompt() +
		"只输出 JSON 对象，字段 granted(bool)/risk(low|medium|high)/reason(中文≤200字)/criteria(对象，六键齐全、值=上述判定词形)，不要 Markdown 包裹。")
	subject := g.readSubject(ctx, objKey) // 被审物（对象现值/原始 issue 正文）——判决与人审兜底共用同一份
	// 批量 run 被审物（2026-11-28 E2E 活体缺口——objKey=整仓词形 readSubject 读不到）：
	// 本 run 的执行计划实体（plan-run<N>）在场=被审物改用计划摘要+项清单（judge 判什么批什么——
	// 人审兜底卡同一份）。计划缺席=原词形（诚实缺席）。
	if strings.Contains(subject, "不可读") {
		if o, err := g.Repo.Get(ctx, "WorkflowPlan", "global", fmt.Sprintf("plan-run%d", run.Run)); err == nil && o != nil {
			if s := planSubject(string(o.Content)); s != "" {
				subject = s
			}
		}
	}
	user := fmt.Sprintf("对象=%s run=%d 审批准则=%s 允许自动批准的最高风险=%s\n待批内容：\n%s",
		objKey, run.Run, criteria, maxRisk, clip(subject, 6000))
	raw := g.complete(ctx, cfg, model, sys, user)
	v, perr := parseVerdictJSON(raw)
	if perr != nil {
		// 判决不可解析=失败收敛（风险 high 让引擎回退人审，产物仍落库留痕）。
		v = workflow.ApprovalVerdict{Risk: "high", Reason: "（LLM 判决不可解析——" + perr.Error() + "）"}
	}
	v.DocName = docName
	decision := "approve"
	if !v.Granted {
		decision = "reject"
	}
	if workflow.RiskExceeds(v.Risk, maxRisk) {
		// 2026-12-01 用户裁决「escalate 要做成自己判断是否 ok 然后又报告」：判据外风险分级处置——
		// medium/low=自判放行+报告双留痕（判决文档 reason 带 [auto-ok+report] 词形，闸不阻塞）；
		// high（删库/权限/生产配置类）仍转人工——危险级不冒充自动放行。
		if v.Risk == "high" {
			decision = "escalate"
		} else {
			decision = "approve"
			v.Granted = true
			v.SelfJudged = true
			v.Reason = "[auto-ok+report] 判据外风险=" + v.Risk + " 已自判放行并报告——" + v.Reason
		}
	}
	content := approvalVerdictDoc(run, objKey, docName, policy, decision, v, subject)
	if _, _, err := g.Repo.Write(ctx, &repository.Object{Kind: "DocumentDiff", Scope: "global", Name: docName, Content: []byte(content)}, "workflow-engine", "approval-judge:run:"+fmt.Sprint(run.Run)); err != nil {
		g.writeFallbackVerdict(ctx, docName, run, objKey, "判决文档落库失败: "+err.Error())
		return workflow.ApprovalVerdict{}, fmt.Errorf("approvaljudge: 判决文档落库失败: %w", err)
	}
	g.Logf("approvaljudge: run %d 判决=%s risk=%s 文档=%s 被审物=%d字", run.Run, decision, v.Risk, docName, len(subject))
	return v, nil
}

// ownerAutoGrant 作者白名单直过判决（rule/issue-judge.md §1）。
// 判据：本 run 计划的 fix 项对应的 issue 作者全部为 friddle/friddle@qq.com；
// 任一作者缺席/非白名单/计划不可读 → 零翻转（返回 false，继续 LLM 六闸）。
func (g *Generator) ownerAutoGrant(ctx context.Context, run workflow.RunRecord, objKey, docName string) (workflow.ApprovalVerdict, bool) {
	repo := involvedRepo(run.Involved)
	if repo == "" {
		return workflow.ApprovalVerdict{}, false
	}
	// 本批 issue 号：单 issue involved#<n> 优先；批量 run 从 WorkflowPlan items 读 key。
	nums := []int{}
	if n := issueNumberFromInvolved(run.Involved); n > 0 {
		nums = append(nums, n)
	} else if o, err := g.Repo.Get(ctx, "WorkflowPlan", "global", fmt.Sprintf("plan-run%d", run.Run)); err == nil && o != nil {
		_, _, items, perr := parsePlanJSON(string(o.Content))
		if perr != nil || len(items) == 0 {
			return workflow.ApprovalVerdict{}, false
		}
		for _, it := range items {
			if it.Action != "fix" {
				continue
			}
			var n int
			if _, err := fmt.Sscanf(it.Key, "%d", &n); err == nil && n > 0 {
				nums = append(nums, n)
			}
		}
	}
	if len(nums) == 0 {
		return workflow.ApprovalVerdict{}, false
	}
	trusted := ghIssueAuthors(ctx, repo, nums)
	for _, n := range nums {
		if _, ok := trusted[n]; !ok {
			return workflow.ApprovalVerdict{}, false
		}
	}
	return workflow.ApprovalVerdict{
		Granted: true, Risk: "low", DocName: docName,
		Reason: fmt.Sprintf("作者白名单自动通过：run %d 的 issue %v 作者均为 friddle（friddle@qq.com），rule/issue-judge.md §1 无条件执行", run.Run, nums),
	}, true
}

// issueNumberFromInvolved Repository/global/<repo>#<n> → n；非该词形=0。
func issueNumberFromInvolved(involved string) int {
	p := strings.SplitN(involved, "#", 2)
	if len(p) != 2 || p[1] == "" {
		return 0
	}
	var n int
	if _, err := fmt.Sscanf(p[1], "%d", &n); err != nil || n <= 0 {
		return 0
	}
	return n
}

// readSubject 被审物读取（2026-11-28 用户裁定「原始 issue 是什么。我怎么没看到」）：判决与
// 人审兜底共用同一份「被审物」文本——Repository/<name>#<n> 词形（issue 目标）走 GitHub 公共
// REST 拉原始 title+body（零凭据可用；org 从 connectops-gh 对象 config.owner 解析，零硬编码）；
// 其余对象词形走对象库现值（readBase）。两路都空=显式「（被审物不可读）」占位，不冒充空串。
func (g *Generator) readSubject(ctx context.Context, objKey string) string {
	kind, scope, name := splitKind(objKey), splitScope(objKey), splitName(objKey)
	if kind == "Repository" && strings.Contains(name, "#") {
		if s := g.ghIssueSubject(ctx, name); s != "" {
			return s
		}
	}
	if g.Repo != nil {
		if s := readBase(g.Repo, ctx, kind, scope, name); s != "" {
			return s
		}
	}
	return "（被审物不可读——对象库无现值且非可拉取的 issue 词形）"
}

// ghOwner org 前缀解析：ConnectorOps/global/connectops-gh 的 config.owner（行级读，零 yaml
// 依赖——involved 名只带仓不带 org，前缀由此声明面补全）。
func (g *Generator) ghOwner(ctx context.Context) string {
	if g.Repo == nil {
		return ""
	}
	o, err := g.Repo.Get(ctx, "ConnectorOps", "global", "connectops-gh")
	if err != nil || o == nil {
		return ""
	}
	for _, line := range strings.Split(string(o.Content), "\n") {
		s := strings.TrimSpace(line)
		if strings.HasPrefix(s, "owner:") {
			return strings.TrimSpace(strings.TrimPrefix(s, "owner:"))
		}
	}
	return ""
}

// ghIssueSubject 经 connectops-gh issue-get op 读单 issue 原文（2026-11-30 用户裁决
// 「在调用 gh-connect 的命令获得完整数据」——cored 零直连 REST；连接器/op 缺席=空，
// 不降级到 REST）。repo 无 org 前缀时由连接器 config.owner 注入；失败只记空，不伪造。
func (g *Generator) ghIssueSubject(ctx context.Context, name string) string {
	p := strings.SplitN(name, "#", 2)
	if len(p) != 2 || p[0] == "" || p[1] == "" {
		return ""
	}
	repo := p[0]
	if !strings.Contains(repo, "/") {
		if owner := g.ghOwner(ctx); owner != "" {
			repo = owner + "/" + repo
		}
	}
	raw := ghIssueGetViaOps(ctx, repo, p[1])
	if raw == nil {
		return ""
	}
	var d struct {
		Title  string `json:"title"`
		Body   string `json:"body"`
		Labels []struct {
			Name string `json:"name"`
		} `json:"labels"`
	}
	if err := json.Unmarshal(raw, &d); err != nil {
		return ""
	}
	labels := make([]string, 0, len(d.Labels))
	for _, l := range d.Labels {
		labels = append(labels, l.Name)
	}
	return fmt.Sprintf("标题: %s\n标签: %s\n正文:\n%s", d.Title, strings.Join(labels, ","), d.Body)
}

// parseVerdictJSON 严格 JSON 判决解析（容忍 ```json 围栏与前后散文：取首个 { 到末个 }）。
func parseVerdictJSON(raw string) (workflow.ApprovalVerdict, error) {
	s := strings.TrimSpace(raw)
	if i := strings.Index(s, "{"); i >= 0 {
		s = s[i:]
	}
	if i := strings.LastIndex(s, "}"); i >= 0 {
		s = s[:i+1]
	}
	var d struct {
		Granted  *bool             `json:"granted"`
		Risk     string            `json:"risk"`
		Reason   string            `json:"reason"`
		Criteria map[string]string `json:"criteria"` // 六判据逐项词形（R-ENG-10——权威释义在 rule_eng）
	}
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		return workflow.ApprovalVerdict{}, err
	}
	if d.Granted == nil {
		return workflow.ApprovalVerdict{}, fmt.Errorf("判决缺 granted 字段")
	}
	risk := strings.ToLower(strings.TrimSpace(d.Risk))
	if risk != "low" && risk != "medium" && risk != "high" {
		risk = "high" // 词形非法=失败收敛
	}
	return workflow.ApprovalVerdict{Granted: *d.Granted, Risk: risk, Reason: strings.TrimSpace(d.Reason), Criteria: normalizeCritMap(d.Criteria)}, nil
}

// parseVerdictDoc 幂等回读（从自身落库的 DocumentDiff 还原机器判决词形）。
func parseVerdictDoc(content string) (workflow.ApprovalVerdict, bool) {
	var v workflow.ApprovalVerdict
	found := false
	for _, line := range strings.Split(content, "\n") {
		s := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(s, "decision:"):
			d := strings.TrimSpace(strings.TrimPrefix(s, "decision:"))
			if d == "approve" || d == "reject" || d == "escalate" {
				v.Granted = d == "approve"
				found = true
			}
		case strings.HasPrefix(s, "risk:"):
			v.Risk = strings.TrimSpace(strings.TrimPrefix(s, "risk:"))
		case strings.HasPrefix(s, "reason:"):
			v.Reason = strings.Trim(strings.TrimSpace(strings.TrimPrefix(s, "reason:")), "\"")
		}
	}
	v.Criteria = parseCritRows(content) // 六判据逐项词形幂等回读（R-ENG-10——同表判定随判决往返）
	return v, found && v.Risk != ""
}

func approvalVerdictDoc(run workflow.RunRecord, objKey, docName string, policy workflow.ApprovalPolicy, decision string, v workflow.ApprovalVerdict, subject string) string {
	return strings.Join([]string{
		"apiVersion: core/v1", "kind: DocumentDiff", "metadata:", "  name: " + docName,
		"  scope: global", "  labels: {core/origin: workflow-engine}", "spec:",
		"  target: " + quoteYAML(objKey), "  run: " + fmt.Sprint(run.Run),
		"  agent: ops_core_inner_agent", "  provider: " + quoteYAML(policy.DiffProvider),
		"  criteria: " + quoteYAML(policy.AutoCriteria), "  maxRiskLevel: " + quoteYAML(policy.MaxRiskLevel),
		"  criteriaRule: " + quoteYAML(criteriaRuleRef), // 权威源引用——不复制六判据全文（防双源漂移）
		"  decision: " + decision, "  risk: " + v.Risk, "  reason: " + quoteYAML(v.Reason),
		"  verdict: |", indentBlock(criteriaTable(v.Criteria)+"\n——判决理由——\n"+v.Reason, "    "),
		"  subject: |", indentBlock(clip(subject, 1500), "    "), // 被审物原文（人审兜底「我批准啥」的信息面——2026-11-28 用户裁定）
	}, "\n")
}

// —— objKey 三段投影（splitObjKey 的容错版：缺席段=空串，不阻断判决留痕）——
func splitKind(k string) string {
	p := strings.Split(k, "/")
	if len(p) > 0 {
		return p[0]
	}
	return ""
}
func splitScope(k string) string {
	p := strings.Split(k, "/")
	if len(p) > 1 {
		return p[1]
	}
	return ""
}
func splitName(k string) string {
	p := strings.Split(k, "/")
	if len(p) > 2 {
		return p[2]
	}
	return ""
}

var _ workflow.ApprovalJudge = (*Generator)(nil)

// planSubject 执行计划实体 → 被审物词形（批量 run 的审批面——judge 判什么批什么）：
// decision/summary + 逐项一行（key/title/action/risk）。解析失败=空串（诚实缺席）。
func planSubject(content string) string {
	_, summary, items, ok := parsePlanDoc(content)
	if !ok {
		return ""
	}
	var b strings.Builder
	b.WriteString("批量执行计划（decision/汇总：" + summary + "）\n")
	for _, it := range items {
		fmt.Fprintf(&b, "#%s [%s/%s] %s — %s\n", it.Key, it.Action, it.Risk, it.Title, it.Reason)
	}
	return b.String()
}

// writeFallbackVerdict 判决失败兜底文档（2026-12-01）：让人审卡显示「为什么没有判决」而非 unknown。
// 幂等：既有判决文档在册=不覆盖（真实判决优先）。失败只 stderr，不翻转判决结果（非权威面）。
func (g *Generator) writeFallbackVerdict(ctx context.Context, docName string, run workflow.RunRecord, objKey, reason string) {
	if g == nil || g.Repo == nil || docName == "" {
		return
	}
	if o, err := g.Repo.Get(ctx, "DocumentDiff", "global", docName); err == nil && o != nil {
		return // 既有判决在册（含真判决）——不覆盖
	}
	content := "apiVersion: core/v1\nkind: DocumentDiff\nmetadata:\n  name: " + docName +
		"\n  scope: global\n  labels: {core/origin: workflow-engine}\nspec:\n  target: \"" + objKey +
		"\"\n  run: " + fmt.Sprint(run.Run) + "\n  agent: ops_core_inner_agent\n  decision: escalate\n  risk: unknown\n" +
		"  reason: \"判决未产出（" + strings.ReplaceAll(reason, "\"", "'") + "）——回退人审，本次无自动判定依据\"\n" +
		"  verdict: |\n    判决缺席：审批判决 agent 未产出有效判决（原因见 reason）。\n    人审请直接看计划项与 diff 证据；本条不冒充自动判定。\n"
	obj := &repository.Object{Kind: "DocumentDiff", Scope: "global", Name: docName, Content: []byte(content)}
	if _, _, err := g.Repo.Write(ctx, obj, "workflow-engine", "approval-judge-fallback:run:"+fmt.Sprint(run.Run)); err != nil {
		fmt.Fprintf(os.Stderr, "cored: approvaljudge: 兜底判决文档落库失败 run=%d: %v\n", run.Run, err)
	}
}

// trivialDraftAutoGrant 确定性琐碎 diff 直过（2026-12-01 用户令）：草稿 vs 现值归一化后全等
// （仅差注释行/空行/行尾空白/resourceVersion 字段）=零判定价值，直接批准（零 LLM）。
// 保守纪律：任一侧不可读/无草稿/归一化后仍有差异=不命中（返回 false，落 ownerAutoGrant/LLM 通路）。
func (g *Generator) trivialDraftAutoGrant(ctx context.Context, run workflow.RunRecord, objKey, docName string) (workflow.ApprovalVerdict, bool) {
	if g == nil || g.Repo == nil || g.Drafts == nil {
		return workflow.ApprovalVerdict{}, false
	}
	kind, scope, name := splitKind(objKey), splitScope(objKey), splitName(objKey)
	if kind == "" || name == "" {
		return workflow.ApprovalVerdict{}, false
	}
	d, err := g.Drafts.Get(kind, scope, name)
	if err != nil || d == nil || len(d.Content) == 0 {
		return workflow.ApprovalVerdict{}, false
	}
	cand := string(d.Content)
	base := ""
	if o, err := g.Repo.Get(ctx, kind, scope, name); err == nil && o != nil {
		base = string(o.Content)
	} else {
		return workflow.ApprovalVerdict{}, false // 新建对象（无现值）不属琐碎面
	}
	kb, kc := trivialNormalize(base), trivialNormalize(cand)
	if kb == "" || kb != kc {
		return workflow.ApprovalVerdict{}, false
	}
	return workflow.ApprovalVerdict{
		Granted: true, Risk: "low", DocName: docName, SelfJudged: true,
		Reason: "琐碎差异自动通过（trivial-auto-grant）：草稿与现值归一化后全等——仅差注释行/空行/" +
			"行尾空白/resourceVersion 字段（注释与版本号由引擎自写，无判定价值，零 LLM 直过）",
	}, true
}

// trivialNormalize 归一化（去注释/空行/行尾空白/resourceVersion 字段）——琐碎性判定唯一真相。
// 只处理行级：# / // 开头注释、纯空白行、行尾空白、含 resourceVersion 的行。
func trivialNormalize(s string) string {
	var b strings.Builder
	for _, ln := range strings.Split(s, "\n") {
		t := strings.TrimRight(ln, " \t\r")
		tt := strings.TrimSpace(t)
		if tt == "" {
			continue
		}
		if strings.HasPrefix(tt, "#") || strings.HasPrefix(tt, "//") {
			continue
		}
		if strings.Contains(tt, "resourceVersion") {
			continue
		}
		b.WriteString(t)
		b.WriteString("\n")
	}
	return b.String()
}
