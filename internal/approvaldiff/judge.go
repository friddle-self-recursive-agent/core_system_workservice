// judge.go —— 自动审批实际判决决实现（2026-11-28 用户裁定「自动审批未接线」修复 / workservice #4）。
//
// ops_core_inner_agent 在闸锚挂起窗口内直调 Provider（taskModelMapping["approval-judge"]
// 真名优先——网关不认 tier 形态），按 spec.approval.autoCriteria 产出机器判决
// {granted,risk,reason} + 人话判决 DocumentDiff（inneragent-approval-run<N>，同名幂等）。
// 失败/不可解析=风险 high 失败收敛（引擎回退人审，绝不编造批准）。
package approvaldiff

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/brand"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// approvalJudgeGeneration 判决规则代次（#229：同名判决文档幂等不得冻结旧代次 escalate）。
// 判决规则/提示词/判据口径变化时递增；既有同名判决文档代次不等=旧判决自动失效并重判。
// 形态：YYYY-MM-DD.N（N=当日第 N 次规则代次变更）。
const approvalJudgeGeneration = "2026-12-01.2"

// approvalEscalateTTL escalate 判决同代次内的重判 TTL（#229 建议 2）：超过 TTL 重判一次，
// 仍 escalate 才转人审（文档 rejudged=true 防每次挂起重复调 LLM）。
const approvalEscalateTTL = 30 * time.Minute

// 审批策略缺省形态（与 JudgeApproval 生效口径同源——指纹/判决共用，防双源）。
const (
	defaultApprovalCriteria = "仅当变更局限文档或非破坏性代码且测试全绿时自动批准；涉及删库/权限/生产配置拒绝并转人工"
	defaultApprovalMaxRisk  = "low"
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
			g.writeFallbackVerdict(ctx, docName, run, objKey, policy, fmt.Sprintf("判决 panic: %v", r))
			panic(r)
		}
	}()
	// 同名幂等：重启/重复挂起读回既有判决，不重复调 LLM（幂等域=run）。#229：幂等必须绑定
	// 判决规则代次 + 审批策略指纹——旧代次 escalate（或 risk=unknown 的兜底稿）不得作为终判，
	// 否则策略修复后旧 run 仍被永久钉在 AwaitingApproval。escalate 同代次超 TTL 也只重判一次。
	rejudged := false
	if o, err := g.Repo.Get(ctx, schemelib.KindDocumentDiff, "global", docName); err == nil && o != nil {
		if v, ok := parseVerdictDoc(string(o.Content)); ok {
			meta, _ := parseVerdictDocMeta(string(o.Content))
			reason, ttl := verdictDocStale(meta, policy, time.Now())
			if reason == "" {
				v.DocName = docName
				return v, nil
			}
			rejudged = ttl
			g.Logf("approvaljudge: run %d 既有判决失效→重判（%s）", run.Run, reason)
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
		content := approvalVerdictDocAt(run, objKey, docName, policy, "reject", v, subject, time.Now().UTC(), false)
		if _, _, err := g.Repo.Write(ctx, &repository.Object{Kind: schemelib.KindDocumentDiff, Scope: "global", Name: docName, Content: []byte(content)}, "workflow-engine", "approval-judge:run:"+fmt.Sprint(run.Run)); err != nil {
			return workflow.ApprovalVerdict{}, fmt.Errorf("approvaljudge: 波次合并判决入库失败: %w", err)
		}
		g.Logf("approvaljudge: run %d 波次合并驳回（旧波→run %d，ApprovalRejected→Failed）", run.Run, newer.Run)
		return v, nil
	}
	// 门闸无待批稿 → 自判放行（2026-12-01 卡点实证：run 1026/1034 批处理闸锚的对象
	// Repository/global/<repo> 没有草稿，判决文档只能写「待批稿缺席」，六判据全「人审待判」
	// → risk 超限 → approval-escalate 转人工 → 批次永久停在 AwaitingApproval（inbox 甚至不
	// 出卡）。没有变更面的审批不成立风险：按「无草稿=无风险」自判放行并报告（SelfJudged 标记
	// 贯通三闸，审批卡仍可自证批了什么）。
	if g.Drafts != nil {
		if d, derr := g.Drafts.Get("Repository", "global", strings.TrimPrefix(objKey, "Repository/global/")); errors.Is(derr, draft.ErrNoDraft) || (derr == nil && (d == nil || len(d.Content) == 0)) {
			v := workflow.ApprovalVerdict{
				Granted: true, Risk: "low", SelfJudged: true, DocName: docName,
				Reason: "门闸无待批稿（批处理闸锚的对象本身无草稿，不存在被改内容）：无草稿=无风险，自判放行并报告；本次仅放行批次派发，不放行任何文档变更",
			}
			// 判决文档必须与动作同源：decision=grant（不能借 writeFallbackVerdict 写成 escalate/unknown
			// ——run 1036 实证：run 已放行派发，判决文档却记 escalate/unknown，审计自相矛盾）。
			subject := "（门闸无待批稿：本闸只放行批次派发，不放行任何文档变更）"
			content := approvalVerdictDocAt(run, objKey, docName, policy, "grant", v, subject, time.Now().UTC(), rejudged)
			if _, _, werr := g.Repo.Write(ctx, &repository.Object{Kind: schemelib.KindDocumentDiff, Scope: "global", Name: docName, Content: []byte(content)}, "workflow-engine", "approval-judge:run:"+fmt.Sprint(run.Run)); werr != nil {
				return workflow.ApprovalVerdict{}, fmt.Errorf("approvaljudge: 无草稿自判放行判决入库失败: %w", werr)
			}
			g.Logf("approvaljudge: run %d 门闸无待批稿→自判放行（SelfJudged，risk=low）", run.Run)
			return v, nil
		}
	}

	// rule/issue-judge.md §1 作者分流（2026-11-30 用户裁定「friddle@qq.com 的直接过」）：
	// 本批全部 issue 作者命中 friddle/friddle@qq.com 白名单 → 不调 LLM，直接 granted
	// （risk=low 走声明边自动续行；判决 DocumentDiff 留痕形态 owner-auto-grant）。
	// 作者无法判定/混有非白名单作者 → 零翻转，继续走 LLM 六闸；无法判断的 LLM 失败仍
	// 按 risk=high 回退人审并反向通知（现有通路）。
	if v, ok := g.ownerAutoGrant(ctx, run, objKey, docName); ok {
		content := approvalVerdictDocAt(run, objKey, docName, policy, "approve", v,
			"作者白名单自动通过（rule/issue-judge.md §1：friddle/friddle@qq.com 无条件执行；非本人 issue 仍走六闸）", time.Now().UTC(), rejudged)
		if _, _, err := g.Repo.Write(ctx, &repository.Object{Kind: schemelib.KindDocumentDiff, Scope: "global", Name: docName, Content: []byte(content)}, "workflow-engine", "approval-judge:owner-auto:"+fmt.Sprint(run.Run)); err != nil {
			return workflow.ApprovalVerdict{}, fmt.Errorf("approvaljudge: 作者白名单判决入库失败: %w", err)
		}
		g.Logf("approvaljudge: run %d 作者白名单自动通过（owner-auto-grant，零 LLM）", run.Run)
		return v, nil
	}
	// issue #231 分段 trace：重启后 inner judge 首个 chat 调用零回执挂死无法定位——
	// provider 解析 / 上下文装配 / chat 发起三段各落一行 stderr/trace（问题域可见）。
	g.trace("inner stage=provider-resolve run=" + fmt.Sprint(run.Run))
	cfg, err := g.provider()
	if err != nil {
		return workflow.ApprovalVerdict{}, fmt.Errorf("approvaljudge: Provider 解析失败: %w", err)
	}
	model := cfg.Model
	if m, ok := g.ModelOverride("approval-judge"); ok {
		model = m // taskModelMapping 真名优先（ops_core_inner_agent 通用兜底见 provider()）
	}
	if tier := schRef.ApprovalModelTier(); tier != "" {
		m := strings.TrimSpace(cfg.Tiers[tier])
		if m == "" {
			return workflow.ApprovalVerdict{}, fmt.Errorf("approvaljudge: Provider 未声明 Scheme 审批模型档 %q", tier)
		}
		model = m
	}

	g.trace("inner stage=context-assembly run=" + fmt.Sprint(run.Run) + " model=" + model)
	criteria := strings.TrimSpace(policy.AutoCriteria)
	if criteria == "" {
		criteria = defaultApprovalCriteria
	}
	maxRisk := strings.TrimSpace(policy.MaxRiskLevel)
	if maxRisk == "" {
		maxRisk = defaultApprovalMaxRisk // scheme approvalGate 强制默认
	}
	sys := brand.WithSelf("你是审批判决小 agent（ops_core_inner_agent）。严格按给定准则判断该审批能否自动通过；只依据输入文本，不编造。" +
		criteriaPrompt() +
		trivialJudgementRule() +
		"只输出 JSON 对象，字段 granted(bool)/risk(low|medium|high)/reason(中文≤200字)/criteria(对象，六键齐全、值=上述判定形态)，不要 Markdown 包裹。")
	subject := g.readSubject(ctx, objKey) // 被审物（对象现值/原始 issue 正文）——判决与人审兜底共用同一份
	// 批量 run 被审物（2026-11-28 E2E 实际缺口——objKey=整仓形态 readSubject 读不到）：
	// 本 run 的执行计划实体（plan-run<N>）在场=被审物改用计划摘要+项清单（judge 判什么批什么——
	// 人审兜底卡同一份）。计划缺席=原形态（诚实缺席）。
	if strings.Contains(subject, "不可读") {
		if o, err := g.Repo.Get(ctx, schemelib.KindWorkflowPlan, "global", fmt.Sprintf("plan-run%d", run.Run)); err == nil && o != nil {
			if s := planSubject(string(o.Content)); s != "" {
				subject = s
			}
		}
	}
	user := fmt.Sprintf("对象=%s run=%d 审批准则=%s 允许自动批准的最高风险=%s\n待批内容：\n%s",
		objKey, run.Run, criteria, maxRisk, clip(subject, 6000))
	g.trace("inner stage=chat-start run=" + fmt.Sprint(run.Run))
	judgeNode := workflow.NodeView{Name: "approval-judge", Op: "approval-judge", Phase: run.Phase}
	g.landLLMSnapshot(run, judgeNode, "judge", sys, user, model) // #354：审批轻量判决同落 token 快照
	raw := g.judgeChatGuarded(g.withUsage(ctx, run, judgeNode, "judge", model), run.Run, cfg, model, sys, user)
	v, perr := parseVerdictJSON(raw)
	if perr != nil {
		// 判决不可解析=失败收敛（风险 high 让引擎回退人审，产物仍入库留痕）。
		v = workflow.ApprovalVerdict{Risk: "high", Reason: "（LLM 判决不可解析——" + perr.Error() + "）"}
	}
	v.DocName = docName
	decision := "approve"
	if !v.Granted {
		decision = "reject"
	}
	if workflow.RiskExceeds(v.Risk, maxRisk) {
		// 2026-12-01 用户裁决「escalate 要做成自己判断是否 ok 然后又报告」：判据外风险分级处置——
		// medium/low=自判放行+报告双留痕（判决文档 reason 带 [auto-ok+report] 形态，闸不阻塞）；
		// high（删库/权限/生产配置类）仍转人工——危险级。
		if v.Risk == "high" {
			decision = "escalate"
		} else {
			decision = "approve"
			v.Granted = true
			v.SelfJudged = true
			v.Reason = "[auto-ok+report] 判据外风险=" + v.Risk + " 已自判放行并报告——" + v.Reason
		}
	}
	content := approvalVerdictDocAt(run, objKey, docName, policy, decision, v, subject, time.Now().UTC(), rejudged)
	if _, _, err := g.Repo.Write(ctx, &repository.Object{Kind: schemelib.KindDocumentDiff, Scope: "global", Name: docName, Content: []byte(content)}, "workflow-engine", "approval-judge:run:"+fmt.Sprint(run.Run)); err != nil {
		g.writeFallbackVerdict(ctx, docName, run, objKey, policy, "判决文档入库失败: "+err.Error())
		return workflow.ApprovalVerdict{}, fmt.Errorf("approvaljudge: 判决文档入库失败: %w", err)
	}
	g.Logf("approvaljudge: run %d 判决=%s risk=%s 文档=%s 被审物=%d字", run.Run, decision, v.Risk, docName, len(subject))
	return v, nil
}

// ApprovalVerdictStale 实现 workflow.ApprovalVerdictStaleness（#229 自动重判轮）：只读既有
// 同名判决文档，按规则代次/策略指纹/escalate TTL 判定是否需要重判。文档缺席/不可解析=
// 需要重判（判决没入库或形态坏了，不能当终判）；有效判决（含已 TTL 重判过的 escalate）=
// false，存量清理挂起不重复挂卡。本方法不调 LLM、不写文档，只做幂等判据。
func (g *Generator) ApprovalVerdictStale(run workflow.RunRecord, policy workflow.ApprovalPolicy) (bool, string) {
	if g == nil || g.Repo == nil {
		return false, ""
	}
	o, err := g.Repo.Get(context.Background(), schemelib.KindDocumentDiff, "global", approvalJudgeDocName(run.Run))
	if err != nil || o == nil {
		return true, "判决文档缺席"
	}
	meta, ok := parseVerdictDocMeta(string(o.Content))
	if !ok {
		return true, "判决文档不可解析"
	}
	reason, _ := verdictDocStale(meta, policy, time.Now())
	return reason != "", reason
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
	} else if o, err := g.Repo.Get(ctx, schemelib.KindWorkflowPlan, "global", fmt.Sprintf("plan-run%d", run.Run)); err == nil && o != nil {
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

// issueNumberFromInvolved Repository/global/<repo>#<n> → n；非该形态=0。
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
// 人审兜底共用同一份「被审物」文本——Repository/<name>#<n> 形态（issue 目标）走 GitHub 公共
// REST 拉原始 title+body（零凭据可用；org 从 connectops-gh 对象 config.owner 解析，零硬编码）；
// 其余对象形态走对象库现值（readBase）。两路都空=显式「（被审物不可读）」占位。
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
	return "（被审物不可读——对象库无现值且非可拉取的 issue 形态）"
}

// ghOwner org 前缀解析：ConnectorOps/global/connectops-gh 的 config.owner（行级读，零 yaml
// 依赖——involved 名只带仓不带 org，前缀由此声明面补全）。
func (g *Generator) ghOwner(ctx context.Context) string {
	if g.Repo == nil {
		return ""
	}
	o, err := g.Repo.Get(ctx, schemelib.KindConnectorOps, "global", "connectops-gh")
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
		Criteria map[string]string `json:"criteria"` // 六判据逐项形态（R-ENG-10——权威释义在 rule_eng）
	}
	if err := json.Unmarshal([]byte(s), &d); err != nil {
		return workflow.ApprovalVerdict{}, err
	}
	if d.Granted == nil {
		return workflow.ApprovalVerdict{}, fmt.Errorf("判决缺 granted 字段")
	}
	risk := strings.ToLower(strings.TrimSpace(d.Risk))
	if risk != "low" && risk != "medium" && risk != "high" {
		risk = "high" // 形态非法=失败收敛
	}
	return workflow.ApprovalVerdict{Granted: *d.Granted, Risk: risk, Reason: strings.TrimSpace(d.Reason), Criteria: normalizeCritMap(d.Criteria)}, nil
}

// parseVerdictDoc 幂等回读（从自身入库的 DocumentDiff 还原机器判决形态）。
func parseVerdictDoc(content string) (workflow.ApprovalVerdict, bool) {
	var v workflow.ApprovalVerdict
	found := false
	for _, line := range strings.Split(content, "\n") {
		// spec 顶层字段固定两空格缩进；四空格起=verdict/subject 正文块，不参与判决回读
		// （防被审物正文里的同名形态污染幂等判决）。
		if !strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "    ") {
			continue
		}
		s := strings.TrimSpace(line)
		switch {
		case strings.HasPrefix(s, "decision:"):
			d := strings.TrimSpace(strings.TrimPrefix(s, "decision:"))
			// approve/grant 都是放行形态（grant=无草稿自判专用——c13d477 入库形态，
			// 幂等回读必须认，否则每次挂起都重复判决）。
			if d == "approve" || d == "grant" || d == "reject" || d == "escalate" {
				v.Granted = d == "approve" || d == "grant"
				found = true
			}
		case strings.HasPrefix(s, "risk:"):
			v.Risk = strings.TrimSpace(strings.TrimPrefix(s, "risk:"))
		case strings.HasPrefix(s, "reason:"):
			v.Reason = strings.Trim(strings.TrimSpace(strings.TrimPrefix(s, "reason:")), "\"")
		}
	}
	v.Criteria = parseCritRows(content) // 六判据逐项形态幂等回读（R-ENG-10——同表判定随判决往返）
	return v, found && v.Risk != ""
}

// verdictDocMeta 判决文档代次元数据（#229）：幂等回读除机器判决外还要能判断「这份判决是
// 哪个规则代次/哪套策略下产出的、什么时候产出的、是否已经 TTL 重判过」。
type verdictDocMeta struct {
	Decision          string
	Risk              string
	Generation        string
	PolicyFingerprint string
	JudgedAt          time.Time
	Rejudged          bool
}

// parseVerdictDocMeta 从判决文档回读代次元数据（只看 spec 两空格缩进行——不误吃 subject/
// verdict 引用的正文块）。旧文档缺这些字段=零值，由 verdictDocStale 判为旧代次。
func parseVerdictDocMeta(content string) (verdictDocMeta, bool) {
	var m verdictDocMeta
	found := false
	for _, line := range strings.Split(content, "\n") {
		// spec 顶层字段固定两空格缩进；四空格起=verdict/subject 正文块，不参与元数据解析。
		if !strings.HasPrefix(line, "  ") || strings.HasPrefix(line, "    ") {
			continue
		}
		s := strings.TrimSpace(line)
		k, val, ok := strings.Cut(s, ":")
		if !ok {
			continue
		}
		val = strings.Trim(strings.TrimSpace(val), "\"")
		switch k {
		case "decision":
			if val == "approve" || val == "grant" || val == "reject" || val == "escalate" {
				m.Decision = val
				found = true
			}
		case "risk":
			m.Risk = val
		case "judgeGeneration":
			m.Generation = val
		case "policyFingerprint":
			m.PolicyFingerprint = val
		case "judgedAt":
			if t, err := time.Parse(time.RFC3339, val); err == nil {
				m.JudgedAt = t
			}
		case "rejudged":
			m.Rejudged = val == "true"
		}
	}
	return m, found && m.Risk != ""
}

// verdictDocStale 既有判决是否失效必须重判（#229）。返回原因 + 是否属于 escalate TTL
// 重判（TTL 重判落新文档时置 rejudged=true，防同一代次内每次挂起都重复调 LLM）。
//   - 规则代次不同：判决口径可能已变，旧 escalate 不得冻结成终判；
//   - 审批策略指纹不同：maxRiskLevel/autoCriteria 变了，旧判决自动失效（验收「改策略
//     后同 run 能自动重判通过」）；
//   - risk=unknown 的兜底稿不是有效判决，必须重判（但 rejudged=true 的兜底稿=
//     已重判过一次仍失败，不再每次扫描重复调 LLM）；
//   - 同代次 escalate 超 TTL：重判一次，仍 escalate 才转人审（rejudged 去重）。
func verdictDocStale(meta verdictDocMeta, policy workflow.ApprovalPolicy, now time.Time) (string, bool) {
	if meta.Generation != approvalJudgeGeneration {
		return "判决规则代次过期（文档=" + blankWord(meta.Generation) + "，当前=" + approvalJudgeGeneration + "）", false
	}
	if want := approvalPolicyFingerprint(policy); meta.PolicyFingerprint != want {
		return "审批策略指纹变化（文档=" + blankWord(meta.PolicyFingerprint) + "，当前=" + want + "）", false
	}
	if meta.Rejudged {
		return "", false // 本代次已 TTL/失败重判过，仍 escalate/unknown=人审待处置
	}
	if meta.Decision != "escalate" {
		return "", false
	}
	if meta.Risk == "unknown" {
		return "判决缺席兜底稿（risk=unknown）不得作为幂等终判", false
	}
	if meta.JudgedAt.IsZero() {
		return "escalate 判决缺判定时刻，按过期重判", true
	}
	if now.Sub(meta.JudgedAt) >= approvalEscalateTTL {
		return "escalate 判决超过 TTL " + approvalEscalateTTL.String() + "，重判一次", true
	}
	return "", false
}

// blankWord 空串→「（缺席）」——日志/判据形态不出现裸空值歧义。
func blankWord(s string) string {
	if s == "" {
		return "（缺席）"
	}
	return s
}

// normalizeApprovalPolicy 审批策略生效形态（缺省归一——指纹与判决调用同一口径）。
func normalizeApprovalPolicy(policy workflow.ApprovalPolicy) (criteria, maxRisk string) {
	criteria = strings.TrimSpace(policy.AutoCriteria)
	if criteria == "" {
		criteria = defaultApprovalCriteria
	}
	maxRisk = strings.TrimSpace(policy.MaxRiskLevel)
	if maxRisk == "" {
		maxRisk = defaultApprovalMaxRisk
	}
	return criteria, maxRisk
}

// approvalPolicyFingerprint 审批策略指纹（autoCriteria+maxRiskLevel 的 SHA-256 前 8 字节）。
// 策略变化→旧判决代次失效重判；规则文本/提示词变化由 approvalJudgeGeneration 承担。
func approvalPolicyFingerprint(policy workflow.ApprovalPolicy) string {
	criteria, maxRisk := normalizeApprovalPolicy(policy)
	sum := sha256.Sum256([]byte(criteria + "\x00" + maxRisk))
	return "sha256:" + hex.EncodeToString(sum[:8])
}

// approvalVerdictDoc 判决文档（缺省 judgedAt=now、rejudged=false——兼容既有调用/测试）。
func approvalVerdictDoc(run workflow.RunRecord, objKey, docName string, policy workflow.ApprovalPolicy, decision string, v workflow.ApprovalVerdict, subject string) string {
	return approvalVerdictDocAt(run, objKey, docName, policy, decision, v, subject, time.Now().UTC(), false)
}

// approvalVerdictDocAt 判决文档入库形态。代次元数据与判决同源入库：#229 幂等键从
// 「docName」升级为「docName + 规则代次 + 策略指纹 + 判定时刻」。
func approvalVerdictDocAt(run workflow.RunRecord, objKey, docName string, policy workflow.ApprovalPolicy, decision string, v workflow.ApprovalVerdict, subject string, judgedAt time.Time, rejudged bool) string {
	return strings.Join([]string{
		"apiVersion: core/v1", "kind: DocumentDiff", "metadata:", "  name: " + docName,
		"  scope: global", "  labels: {core/origin: workflow-engine}", "spec:",
		"  target: " + quoteYAML(objKey), "  run: " + fmt.Sprint(run.Run),
		"  agent: ops_core_inner_agent", "  provider: " + quoteYAML(policy.DiffProvider),
		"  criteria: " + quoteYAML(policy.AutoCriteria), "  maxRiskLevel: " + quoteYAML(policy.MaxRiskLevel),
		"  criteriaRule: " + quoteYAML(criteriaRuleRef), // 权威源引用——不复制六判据全文（防双源漂移）
		"  judgeGeneration: " + approvalJudgeGeneration,
		"  policyFingerprint: " + approvalPolicyFingerprint(policy),
		"  judgedAt: " + judgedAt.UTC().Format(time.RFC3339),
		"  rejudged: " + fmt.Sprint(rejudged),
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
var _ workflow.ApprovalVerdictStaleness = (*Generator)(nil)

// planSubject 执行计划实体 → 被审物形态（批量 run 的审批面——judge 判什么批什么）：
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
// 幂等：同代次同策略的真实判决在册=不覆盖；旧代次/旧策略稿允许被兜底稿替换（#229——旧
// escalate 不得永远钉住幂等面，下次重判仍会按 risk=unknown 失效重判）。失败只 stderr，
// 不翻转判决结果（非权威面）。
func (g *Generator) writeFallbackVerdict(ctx context.Context, docName string, run workflow.RunRecord, objKey string, policy workflow.ApprovalPolicy, reason string) {
	if g == nil || g.Repo == nil || docName == "" {
		return
	}
	rejudged := false
	if o, err := g.Repo.Get(ctx, schemelib.KindDocumentDiff, "global", docName); err == nil && o != nil {
		if meta, ok := parseVerdictDocMeta(string(o.Content)); ok {
			if reason, _ := verdictDocStale(meta, policy, time.Now()); reason == "" {
				return // 在册判决仍有效（含实际判决决）——不覆盖
			}
			if meta.Decision != "escalate" {
				return // 旧代次放行/驳回也是终态结论，不因一次判决失败兜底而抹掉
			}
			// 旧代次 escalate：允许兜底稿覆盖；本次兜底即该代次的一次重判尝试，
			// 落 rejudged=true 防自动重判轮每 5min 对持续失败的判决重复调 LLM。
			rejudged = true
		}
	}
	content := "apiVersion: core/v1\nkind: DocumentDiff\nmetadata:\n  name: " + docName +
		"\n  scope: global\n  labels: {core/origin: workflow-engine}\nspec:\n  target: \"" + objKey +
		"\"\n  run: " + fmt.Sprint(run.Run) + "\n  agent: ops_core_inner_agent\n" +
		"  judgeGeneration: " + approvalJudgeGeneration + "\n" +
		"  policyFingerprint: " + approvalPolicyFingerprint(policy) + "\n" +
		"  judgedAt: " + time.Now().UTC().Format(time.RFC3339) + "\n  rejudged: " + fmt.Sprint(rejudged) + "\n" +
		"  decision: escalate\n  risk: unknown\n" +
		"  reason: \"判决未产出（" + strings.ReplaceAll(reason, "\"", "'") + "）——回退人审，本次无自动判定依据\"\n" +
		"  verdict: |\n    判决缺席：审批判决 agent 未产出有效判决（原因见 reason）。\n    人审请直接看计划项与 diff 证据；本条。\n"
	obj := &repository.Object{Kind: schemelib.KindDocumentDiff, Scope: "global", Name: docName, Content: []byte(content)}
	if _, _, err := g.Repo.Write(ctx, obj, "workflow-engine", "approval-judge-fallback:run:"+fmt.Sprint(run.Run)); err != nil {
		fmt.Fprintf(os.Stderr, "cored: approvaljudge: 兜底判决文档入库失败 run=%d: %v\n", run.Run, err)
	}
}

// trivialJudgementRule 琐碎变更的 LLM 判定指引（2026-12-01 用户令「不是。。LLM 判断即可」）：
// 不做代码侧归一化比对，由判决 LLM 按下列口径自判——它读到的就是 diff 原文，判断力足够。
func trivialJudgementRule() string {
	return "\n【琐碎变更判定（重要）】若「待批内容」的差异**仅限**下列四类，" +
		"直接判 granted=true、risk=low，reason 写明「琐碎变更自动通过：<命中的类别>」——" +
		"这类改动无判定价值，不需要人审：\n" +
		"  ① 新增/删除/改写注释行（# 或 // 开头）；\n" +
		"  ② 空行增删、缩进与行尾空白调整、字段顺序重排（值不变）；\n" +
		"  ③ metadata.resourceVersion / generation / 时间戳等**引擎自写字段**的增删；\n" +
		"  ④ 同义格式改写（引号风格、YAML 单行/多行切换、别名展开）而语义值不变。\n" +
		"若差异**包含任何字段值变化**（enabled true→false、数值/枚举/引用路径/规则条款变化），" +
		"一律按常规准则判风险，不得套用本节。判 risk=medium/low 且 granted=true 时引擎直接放行不转人审；" +
		"只有真正的破坏性变更（删库/权限/生产配置/不可解析）才判 risk=high。\n"
}
