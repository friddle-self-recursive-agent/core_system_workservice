// bind345.go —— issue #345：judge 识别「需人工裁决/需裁决/待裁决」形态 → 产生
// bind-friddle 审批项（draft:Proposal/global/bind-friddle-...），防裸 defer 空运行，
// 并在批准/驳回后按裁决收敛（批准→携带所选方案下发修复链；驳回→不再重复产稿与空运行）。
//
// 病灶（#336 实证）：issue 正文待办明写「需人工裁决分叉策略」，但审批中心 pending=0、
// judge 连续 8+ 轮裸 defer（「无闸命中；保持 open 等待外部输入」），裁决请求从未进入
// 审批面。本文件补齐判定/计划层单点闸与 Proposal 草稿形态编解码：
//   - NeedsHumanRuling：识别「需人工裁决/需裁决/待裁决」等形态（含待办清单），忽略
//     引号内元讨论形态（防误杀讨论该形态本身的 bug fix），defer 理由命中必拦；
//   - ExtractRulingOptions：优先消费 judge 输出 options，其次从正文解析选项枚举，
//     缺席按场景给出可执行选项（如分叉策略：以本地为准强推 / rebase 远端 / 双向保留）；
//   - guardBindFriddle：在 runJudge 防重复闸之后、guardSilentDefer 之前运行——
//     ① 已批准 Proposal → 升级 fix 并携带所选方案；
//     ② 已驳回 Proposal/ApprovalLog → 保持 defer（带不改码依据，不重产稿、不空运行）；
//     ③ 已有待批草稿/提案 → 幂等保持 pending（不重复写入、不刷屏回帖）；
//     ④ 命中需人工裁决/bind 且尚无审批项 → 必落 draft:Proposal/global/bind-friddle-...
//     到 Drafts（审批中心与 /v1/inbox 同轮可见），禁止裸 defer 空运行。
package approvaldiff

import (
	"context"
	"fmt"
	"regexp"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/proposal"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

const (
	// BindFriddleFieldManager bind-friddle 审批草稿代改者（不触发探针隔离，读面可识别）。
	BindFriddleFieldManager = "judge:bind-friddle"
	// BindFriddleNamePrefix bind-friddle 提案对象名前缀（与审批中心/hook 过滤同源）。
	BindFriddleNamePrefix = "bind-friddle-"
	// BindFriddleProposer 提案 proposer 锚（approval_assignee.go 解析为 friddle）。
	BindFriddleProposer = "bind:friddle"
)

// BindApprovalLookup 审批判定账面查询钩子（装配层注入 opslog.QueryApprovals；nil=仅读 Repo/Drafts）。
// 用于识别直接 DELETE /v1/drafts 弃稿驳回的记录，避免下一轮重产草稿。
type BindApprovalLookup func(ctx context.Context, objKey string) (decision, reason string, ok bool)

// humanRulingPhrases 需人工裁决形态表（#345 修法 1/3 单源口径）。
var humanRulingPhrases = []string{
	"需人工裁决",
	"需要人工裁决",
	"待人工裁决",
	"请人工裁决",
	"需裁决",
	"待裁决",
	"请裁决",
	"需用户裁决",
	"待用户裁决",
	"需 friddle 裁决",
	"需friddle裁决",
}

// bindReasonSignalRe judge 理由中的 bind / 需人工裁决形态。
var bindReasonSignalRe = regexp.MustCompile(`(?i)needs-friddle|judge:\s*bind|bind-friddle|@friddle|需人工裁决|需要人工裁决|待人工裁决|请人工裁决|需裁决|待裁决|请裁决|等待人工裁决|等待用户裁决`)

// quotedSpanRe 引号/反引号包裹片段（剥除后做正文非引用检测，防止「issue 中『需人工裁决』形态」
// 这类讨论形态本身而非请求裁决的 bug issue 被误拦截）。
var quotedSpanRe = regexp.MustCompile("「[^」\n]{1,80}」|『[^』\n]{1,80}』|\"[^\"\n]{1,80}\"|`[^`\n]{1,80}`")

// optionClauseRe 正文内联选项句式（如「分叉策略：A / B / C」「选项：A、B、C」）。
var optionClauseRe = regexp.MustCompile(`(?:可选方案|可选策略|选项|方案|策略|分叉策略|决策选项)\s*[:：]\s*([^\n]+)`)

// mdListPrefixRe 行首 markdown 列表/待办/编号前缀清洗。
var mdListPrefixRe = regexp.MustCompile(`^\s*(?:[-*+]\s*(?:\[[ xX]\]\s*)?|\d+[.)、]\s*|#+\s*)`)

// rpub1SanitizePathRe / rpub1SanitizeIPRe / rpub1SanitizeIdentRe 生成 Proposal 草稿前的
// R-PUB-1 脱敏（与 docrepo.Lint 三清单同源，防止引用外部 issue 片段时被 apply 闸误拦）。
var (
	rpub1SanitizePathRe  = repository.SanitizePathRe // #400 单点声明（repository.SanitizePathPattern 同源——此前逐字手抄）
	rpub1SanitizeIPRe    = regexp.MustCompile(`\b(?:[0-9]{1,3}\.){3}[0-9]{1,3}\b`)
	rpub1SanitizeIdentRe = regexp.MustCompile(`code27\.cn|bigmodel|GLM_CODING|DEEPSEEK_API_KEY|DASHSCOPE_API_KEY|MOONSHOT_API_KEY|glm-[0-9]`)
)

// BindFriddleMeta bind-friddle Proposal 对象的结构化元数据（创建/解析/审批消费同源）。
type BindFriddleMeta struct {
	Name           string   `yaml:"-" json:"name,omitempty"`
	Status         string   `yaml:"-" json:"status,omitempty"`
	Title          string   `yaml:"-" json:"title,omitempty"`
	Summary        string   `yaml:"-" json:"summary,omitempty"`
	Repo           string   `yaml:"repo" json:"repo,omitempty"`
	Issue          string   `yaml:"issue" json:"issue,omitempty"`
	Involved       string   `yaml:"involved" json:"involved,omitempty"`
	Run            int64    `yaml:"run" json:"run,omitempty"`
	Workflow       string   `yaml:"workflow" json:"workflow,omitempty"`
	RulingPoint    string   `yaml:"rulingPoint" json:"rulingPoint,omitempty"`
	Options        []string `yaml:"options" json:"options,omitempty"`
	SelectedOption string   `yaml:"selectedOption" json:"selectedOption,omitempty"`
	DecisionReason string   `yaml:"decisionReason" json:"decisionReason,omitempty"`
}

// BindFriddleProposalName 生成确定性、合 repository nameSeg 规范的 bind-friddle 提案名。
func BindFriddleProposalName(repo, key string) string {
	r := strings.TrimSpace(repo)
	if i := strings.LastIndex(r, "/"); i >= 0 {
		r = r[i+1:]
	}
	k := strings.TrimPrefix(strings.TrimSpace(key), "#")
	if r == "" {
		return BindFriddleNamePrefix + "issue-" + slugKey(k)
	}
	rs := slugKey(r)
	if len(rs) > 28 {
		rs = strings.Trim(rs[:28], "-.")
	}
	return BindFriddleNamePrefix + rs + "-" + slugKey(k)
}

// BindFriddleApprovalID 返回 draft:Proposal/global/<name> 形态（与 approval_log / #345 先例同源）。
func BindFriddleApprovalID(name string) string {
	return "draft:Proposal/global/" + strings.TrimSpace(name)
}

// IsBindFriddleProposalName 判断提案名是否属于 bind-friddle 人工裁决族。
func IsBindFriddleProposalName(name string) bool {
	return strings.HasPrefix(strings.TrimSpace(name), BindFriddleNamePrefix)
}

// NeedsHumanRuling 识别 issue 标题/正文（含待办清单）或 judge 理由中的「需人工裁决/需裁决/待裁决」形态。
// 返回 (裁决点摘要, 是否命中)。
//   - reason 命中 bind/裁决形态（含 needs-friddle / judge: bind / 需人工裁决 等）→ 必命中；
//   - 正文/标题逐行去引号后命中需裁决形态 → 必命中（返回该待办/句子作为裁决点摘要）；
//   - isDefer=true 且理由含「等待外部输入/外部输入」同时正文存在裁决形态 → 兜底命中（禁裸 defer 空运行）。
func NeedsHumanRuling(title, body, reason string, isDefer bool) (string, bool) {
	if pt, ok := findRulingLine(body); ok {
		return pt, true
	}
	if pt, ok := findRulingLine(title); ok {
		return pt, true
	}
	r := strings.TrimSpace(reason)
	if bindReasonSignalRe.MatchString(r) {
		pt := cleanRulingSummary(title)
		if pt == "" {
			pt = cleanRulingSummary(r)
		}
		return pt, true
	}
	// defer 项若理由写「等待外部输入/外部输入」且原文任处（含加粗/引号）出现裁决形态，仍按需裁决收敛。
	if isDefer && (strings.Contains(r, "等待外部输入") || strings.Contains(r, "外部输入")) {
		combined := title + "\n" + body
		for _, p := range humanRulingPhrases {
			if strings.Contains(combined, p) {
				if pt := firstLineContaining(combined, p); pt != "" {
					return pt, true
				}
				return cleanRulingSummary(title), true
			}
		}
	}
	return "", false
}

func findRulingLine(text string) (string, bool) {
	for _, raw := range strings.Split(text, "\n") {
		line := strings.TrimSpace(raw)
		if line == "" {
			continue
		}
		// 去掉引号内元讨论形态与 markdown 加粗星号后再匹配。
		stripped := strings.ReplaceAll(quotedSpanRe.ReplaceAllString(line, " "), "**", "")
		for _, p := range humanRulingPhrases {
			if strings.Contains(stripped, p) {
				return cleanRulingSummary(line), true
			}
		}
	}
	return "", false
}

func firstLineContaining(text, phrase string) string {
	for _, raw := range strings.Split(text, "\n") {
		if strings.Contains(raw, phrase) {
			return cleanRulingSummary(raw)
		}
	}
	return ""
}

func cleanRulingSummary(s string) string {
	s = strings.TrimSpace(mdListPrefixRe.ReplaceAllString(s, ""))
	s = strings.ReplaceAll(s, "**", "")
	s = strings.ReplaceAll(s, "__", "")
	s = strings.TrimSpace(strings.TrimRight(s, "；;。"))
	if len([]rune(s)) > 120 {
		s = string([]rune(s)[:120])
	}
	return s
}

// ExtractRulingOptions 提取供审批中心展示与选择的裁决选项枚举。
// 优先级：① judge 结构化输出 options；② 正文选项句式（策略/选项/方案：A / B / C）；
// ③ 场景默认枚举（分叉收敛三策 / 通用裁决二策）。
func ExtractRulingOptions(title, body, rulingPoint string, llmOptions []string) []string {
	if opts := cleanOptions(llmOptions); len(opts) > 0 {
		return opts
	}
	for _, m := range optionClauseRe.FindAllStringSubmatch(body+"\n"+title, -1) {
		if len(m) < 2 {
			continue
		}
		raw := strings.TrimSpace(m[1])
		// 去掉行尾括号说明尾巴前的截断保留括号内选项。
		raw = strings.TrimRight(raw, "）)。；;")
		if opts := splitOptionClause(raw); len(opts) >= 2 {
			return opts
		}
	}
	// 检查正文括号内的示例选项，如「（如分叉策略：以本地为准强推 / rebase 远端 / 双向保留）」。
	combined := rulingPoint + "\n" + title + "\n" + body
	if strings.Contains(combined, "分叉") &&
		(strings.Contains(combined, "main") || strings.Contains(combined, "分支") ||
			strings.Contains(combined, "合回") || strings.Contains(combined, "rebase") ||
			strings.Contains(combined, "强推")) {
		return []string{"以本地为准强推", "rebase 远端", "双向保留"}
	}
	return []string{"批准按 issue 建议方案下发修复", "按审批说明中指定方案执行"}
}

func splitOptionClause(raw string) []string {
	for _, sep := range []string{" / ", "/", "｜", "|", "、"} {
		if strings.Contains(raw, sep) {
			parts := strings.Split(raw, sep)
			if opts := cleanOptions(parts); len(opts) >= 2 {
				return opts
			}
		}
	}
	return nil
}

func cleanOptions(in []string) []string {
	out := make([]string, 0, len(in))
	seen := map[string]bool{}
	for _, s := range in {
		s = strings.TrimSpace(mdListPrefixRe.ReplaceAllString(s, ""))
		s = strings.Trim(s, "「」『』\"'`()（）[]【】；;，,。")
		s = strings.TrimSpace(s)
		if s == "" || len([]rune(s)) > 80 || seen[s] {
			continue
		}
		seen[s] = true
		out = append(out, s)
		if len(out) >= 6 {
			break
		}
	}
	return out
}

func sanitizeLintSafe(s string) string {
	s = rpub1SanitizePathRe.ReplaceAllString(s, "<path>/")
	s = rpub1SanitizeIPRe.ReplaceAllStringFunc(s, func(ip string) string {
		if ip == "127.0.0.1" || ip == "0.0.0.0" {
			return ip
		}
		return "<ip>"
	})
	s = rpub1SanitizeIdentRe.ReplaceAllString(s, "<redacted>")
	return s
}

// RenderBindFriddleProposal 生成合 Proposal scheme 与 R-PUB-1 lint 的 bind-friddle 审批草稿 YAML。
// 草稿预置 status=approved：待审态驻留 draft.Store（/v1/drafts 与 /v1/inbox pending 可见）；
// 审批人批准（fromDraft apply console:approve）一次入库即翻 approved 触发修复链，避免二次审批；
// 审批人驳回时由前端/接口翻 status=rejected + decisionReason 后 apply console:reject 入库留痕并回帖。
// #380：正文确定性（同 repo+issue 同形态逐字节一致）——指纹（core/dedup-fp）由前端/减产闸
// 按同一 Fingerprint 函数现算，不写进正文（写了反而因 label 缺席/补齐造成两形指纹漂移）。
func RenderBindFriddleProposal(meta BindFriddleMeta) string {
	name := strings.TrimSpace(meta.Name)
	if name == "" {
		name = BindFriddleProposalName(meta.Repo, meta.Issue)
	}
	status := strings.TrimSpace(meta.Status)
	if status == "" {
		status = proposal.StatusApproved
	}
	rulingPoint := sanitizeLintSafe(strings.TrimSpace(meta.RulingPoint))
	if rulingPoint == "" {
		rulingPoint = sanitizeLintSafe(strings.TrimSpace(meta.Title))
	}
	if rulingPoint == "" {
		rulingPoint = "issue #" + strings.TrimSpace(meta.Issue) + " 需人工裁决"
	}
	title := sanitizeLintSafe(strings.TrimSpace(meta.Title))
	if title == "" {
		title = fmt.Sprintf("bind-friddle 裁决 · #%s %s", strings.TrimSpace(meta.Issue), rulingPoint)
	}
	opts := cleanOptions(meta.Options)
	if len(opts) == 0 {
		opts = []string{"批准按 issue 建议方案下发修复", "按审批说明中指定方案执行"}
	}
	var sumBuf strings.Builder
	fmt.Fprintf(&sumBuf, "来源 issue：%s（run #%d）\n", sanitizeLintSafe(meta.Involved), meta.Run)
	fmt.Fprintf(&sumBuf, "裁决点：%s\n", rulingPoint)
	sumBuf.WriteString("可选方案：\n")
	for i, opt := range opts {
		fmt.Fprintf(&sumBuf, "%d. %s\n", i+1, sanitizeLintSafe(opt))
	}
	triggerIssue := strings.TrimSpace(meta.Issue)
	if meta.Repo != "" && triggerIssue != "" {
		r := meta.Repo
		if idx := strings.LastIndex(r, "/"); idx >= 0 {
			r = r[idx+1:]
		}
		triggerIssue = r + "#" + strings.TrimPrefix(triggerIssue, "#")
	}
	var b strings.Builder
	b.WriteString("apiVersion: core/v1\nkind: Proposal\nmetadata:\n")
	b.WriteString("  name: " + name + "\n")
	b.WriteString("  scope: global\n")
	b.WriteString("  labels:\n")
	b.WriteString("    core/origin: workflow-engine\n")
	b.WriteString("    core/bind: bind-friddle\n")
	if meta.Run > 0 {
		b.WriteString("    core/trigger-run: " + quoteYAML(strconv.FormatInt(meta.Run, 10)) + "\n")
	}
	if triggerIssue != "" {
		b.WriteString("    core/trigger-issue: " + quoteYAML(triggerIssue) + "\n")
	}
	b.WriteString("    core/trigger-kind: \"bind-friddle\"\n")
	b.WriteString("spec:\n")
	b.WriteString("  title: " + quoteYAML(title) + "\n")
	b.WriteString("  summary: |\n" + indentBlock(sumBuf.String(), "    "))
	b.WriteString("  acceptance:\n")
	b.WriteString("    - \"人工选择裁决方案并批准后，按所选方案派发修复链执行\"\n")
	b.WriteString("    - \"若驳回，自动回帖驳回原因到来源 issue 并终止 defer 空运行\"\n")
	b.WriteString("  impact: " + quoteYAML(fmt.Sprintf("%s (run #%d)", sanitizeLintSafe(meta.Involved), meta.Run)) + "\n")
	b.WriteString("  priority: high\n")
	b.WriteString("  proposer: " + BindFriddleProposer + "\n")
	b.WriteString("  origin: agent\n")
	b.WriteString("  status: " + status + "\n")
	b.WriteString("  landing:\n")
	b.WriteString("    target: task\n")
	b.WriteString("    ref: " + quoteYAML(sanitizeLintSafe(meta.Involved)) + "\n")
	b.WriteString("    docsUpdate: false\n")
	b.WriteString("  bindFriddle:\n")
	b.WriteString("    repo: " + quoteYAML(sanitizeLintSafe(meta.Repo)) + "\n")
	b.WriteString("    issue: " + quoteYAML(strings.TrimPrefix(strings.TrimSpace(meta.Issue), "#")) + "\n")
	b.WriteString("    involved: " + quoteYAML(sanitizeLintSafe(meta.Involved)) + "\n")
	b.WriteString("    run: " + strconv.FormatInt(meta.Run, 10) + "\n")
	wf := strings.TrimSpace(meta.Workflow)
	if wf == "" {
		wf = "gh-issue-trigger"
	}
	b.WriteString("    workflow: " + quoteYAML(wf) + "\n")
	b.WriteString("    rulingPoint: " + quoteYAML(rulingPoint) + "\n")
	b.WriteString("    options:\n")
	for _, opt := range opts {
		b.WriteString("      - " + quoteYAML(sanitizeLintSafe(opt)) + "\n")
	}
	b.WriteString("    selectedOption: " + quoteYAML(sanitizeLintSafe(strings.TrimSpace(meta.SelectedOption))) + "\n")
	b.WriteString("    decisionReason: " + quoteYAML(sanitizeLintSafe(strings.TrimSpace(meta.DecisionReason))) + "\n")
	return b.String()
}

// ParseBindFriddleProposal 解析 bind-friddle Proposal 原文，提取状态与裁决元数据。
func ParseBindFriddleProposal(content []byte) (BindFriddleMeta, bool) {
	var doc struct {
		Metadata struct {
			Name string `yaml:"name"`
		} `yaml:"metadata"`
		Spec struct {
			Title       string           `yaml:"title"`
			Summary     string           `yaml:"summary"`
			Status      string           `yaml:"status"`
			BindFriddle *BindFriddleMeta `yaml:"bindFriddle"`
		} `yaml:"spec"`
	}
	if err := yaml.Unmarshal(content, &doc); err != nil {
		return BindFriddleMeta{}, false
	}
	if doc.Spec.BindFriddle == nil {
		return BindFriddleMeta{}, false
	}
	m := *doc.Spec.BindFriddle
	m.Name = strings.TrimSpace(doc.Metadata.Name)
	m.Status = strings.TrimSpace(doc.Spec.Status)
	m.Title = strings.TrimSpace(doc.Spec.Title)
	m.Summary = strings.TrimSpace(doc.Spec.Summary)
	if m.Issue == "" && m.Involved == "" {
		return BindFriddleMeta{}, false
	}
	return m, true
}

// EffectiveBindChoice 返回批准后的生效方案词（显式 selectedOption > options[0] > 兜底文案）。
func (m BindFriddleMeta) EffectiveChoice() string {
	if s := strings.TrimSpace(m.SelectedOption); s != "" {
		return s
	}
	if len(m.Options) > 0 && strings.TrimSpace(m.Options[0]) != "" {
		return strings.TrimSpace(m.Options[0])
	}
	return "批准默认方案"
}

// bindFriddleState bind-friddle 审批项的当前状态。
type bindFriddleState int

const (
	bindStateNone bindFriddleState = iota
	bindStatePending
	bindStateApproved
	bindStateRejected
)

func (r *Runner) bindDrafts() *draft.Store {
	if r == nil {
		return nil
	}
	if r.Drafts != nil {
		return r.Drafts
	}
	if r.G != nil {
		return r.G.Drafts
	}
	return nil
}

// lookupBindFriddleState 查某个 (repo, key) 对应 bind-friddle 审批项当前（Repo > Drafts > ApprovalLookup）。
func (r *Runner) lookupBindFriddleState(ctx context.Context, propName string) (bindFriddleState, BindFriddleMeta) {
	objKey := "Proposal/global/" + propName
	if repo := r.planRepo(); repo != nil {
		if obj, err := repo.Get(ctx, schemelib.KindProposal, "global", propName); err == nil && obj != nil {
			if m, ok := ParseBindFriddleProposal(obj.Content); ok {
				switch m.Status {
				case proposal.StatusApproved, proposal.StatusLanded:
					return bindStateApproved, m
				case proposal.StatusRejected:
					return bindStateRejected, m
				case proposal.StatusSubmitted:
					return bindStatePending, m
				}
			} else if spec, ok := proposal.Parse(obj.Content); ok {
				m := BindFriddleMeta{Name: propName, Status: spec.Status, Title: spec.Title, Summary: spec.Summary}
				switch spec.Status {
				case proposal.StatusApproved, proposal.StatusLanded:
					return bindStateApproved, m
				case proposal.StatusRejected:
					return bindStateRejected, m
				case proposal.StatusSubmitted:
					return bindStatePending, m
				}
			}
		}
	}
	if ds := r.bindDrafts(); ds != nil {
		if d, err := ds.Get(schemelib.KindProposal, "global", propName); err == nil && d != nil && !d.Stale() {
			m, _ := ParseBindFriddleProposal(d.Content)
			m.Name = propName
			return bindStatePending, m
		}
	}
	if r.ApprovalLookup != nil {
		if dec, reason, ok := r.ApprovalLookup(ctx, objKey); ok {
			switch strings.ToLower(strings.TrimSpace(dec)) {
			case "granted", "approved":
				return bindStateApproved, BindFriddleMeta{Name: propName, Status: proposal.StatusApproved, SelectedOption: reason}
			case "rejected":
				return bindStateRejected, BindFriddleMeta{Name: propName, Status: proposal.StatusRejected, DecisionReason: reason}
			}
		}
	}
	return bindStateNone, BindFriddleMeta{Name: propName}
}

// isGuardDeferred 判该项是否已由防重复硬闸（在途/zero-commit-gap/handled）收敛——此类项不重产 bind。
func isGuardDeferred(it planItem, st *issueHandlingState) bool {
	if st != nil && ((st.Handled && !st.Reopened) || st.Merged || st.ExtFixed || len(st.InFlight) > 0) {
		return true
	}
	if strings.Contains(it.Reason, "judge 在途滤重") || strings.Contains(it.Reason, "zero-commit-gap") {
		return true
	}
	return false
}

// guardBindFriddle #345 核心防空运行闸（runJudge 防重复后、guardSilentDefer 前执行）：
//  1. 已批准 bind-friddle Proposal → 升级 fix 并携带所选方案（按裁决派修复链）；
//  2. 已驳回 bind-friddle Proposal/ApprovalLog → 保持 defer（带不改码依据，不重产稿、不空运行）；
//  3. 已有待批草稿 → 幂等保持 pending（不重复写入、不刷屏）；
//  4. 命中「需人工裁决/需裁决/待裁决」或 action=bind 且尚无审批项 → 必落
//     draft:Proposal/global/bind-friddle-...，禁止裸 defer 空运行。
func (r *Runner) guardBindFriddle(ctx context.Context, run workflow.RunRecord, items []planItem, meta map[string]batchIssueMeta, states map[string]*issueHandlingState, repo string) (created, approved, rejected int) {
	if r == nil || len(items) == 0 {
		return 0, 0, 0
	}
	for i := range items {
		it := &items[i]
		st := states[it.Key]
		if isGuardDeferred(*it, st) {
			continue
		}
		propName := BindFriddleProposalName(repo, it.Key)
		approvalID := BindFriddleApprovalID(propName)
		involved := strings.TrimSpace(it.Involved)
		if involved == "" && repo != "" {
			involved = "Repository/global/" + repo + "#" + it.Key
		}

		// ① 先查是否已有 bind-friddle 审批项/裁决结果（Repo / Drafts / ApprovalLookup）。
		bstate, bmeta := r.lookupBindFriddleState(ctx, propName)
		switch bstate {
		case bindStateApproved:
			choice := bmeta.EffectiveChoice()
			it.Action = "fix"
			it.BindFriddle = false
			it.BindProposal = "Proposal/global/" + propName
			it.BindDecision = "approved"
			it.BindChoice = choice
			if bmeta.RulingPoint != "" {
				it.BindTitle = bmeta.RulingPoint
			}
			it.Reason = fmt.Sprintf("bind-friddle 人工裁决已批准（所选方案：%s；提案 %s）——按裁决下发修复链", choice, it.BindProposal)
			approved++
			continue
		case bindStateRejected:
			reason := strings.TrimSpace(bmeta.DecisionReason)
			if reason == "" {
				reason = "人工裁决驳回"
			}
			it.Action = "defer"
			it.BindFriddle = true
			it.BindProposal = "Proposal/global/" + propName
			it.BindDecision = "rejected"
			it.BindChoice = reason
			it.Reason = fmt.Sprintf("bind-friddle 人工裁决已驳回（不改码依据：%s；提案 %s）；无需改码，停止 defer 空运行", reason, it.BindProposal)
			rejected++
			continue
		case bindStatePending:
			it.Action = "defer"
			it.BindFriddle = true
			it.BindProposal = approvalID
			it.BindDecision = "pending"
			if bmeta.RulingPoint != "" {
				it.BindTitle = bmeta.RulingPoint
			}
			if len(bmeta.Options) > 0 {
				it.BindOptions = bmeta.Options
			}
			it.Reason = ensureBindReason(it.Reason, approvalID, it.BindTitle, true)
			continue
		}

		// ② 尚无审批项：检查 LLM bind 判定 或 正文/标题/理由中的「需人工裁决/需裁决/待裁决」形态。
		m := meta[it.Key]
		rulingPoint, matched := NeedsHumanRuling(m.Title, m.Body, it.Reason, it.Action == "defer")
		if !matched && !it.BindFriddle {
			continue
		}
		if strings.TrimSpace(it.BindTitle) != "" {
			rulingPoint = strings.TrimSpace(it.BindTitle)
		}
		if rulingPoint == "" {
			rulingPoint = cleanRulingSummary(it.Title)
		}
		if rulingPoint == "" {
			rulingPoint = "issue #" + it.Key + " 需人工裁决"
		}
		options := ExtractRulingOptions(m.Title, m.Body, rulingPoint, it.BindOptions)
		bm := BindFriddleMeta{
			Name:        propName,
			Status:      proposal.StatusApproved,
			Title:       fmt.Sprintf("bind-friddle 裁决 · #%s %s", it.Key, rulingPoint),
			Repo:        repo,
			Issue:       it.Key,
			Involved:    involved,
			Run:         run.Run,
			Workflow:    run.Workflow,
			RulingPoint: rulingPoint,
			Options:     options,
		}
		content := RenderBindFriddleProposal(bm)
		staged := false
		if ds := r.bindDrafts(); ds != nil {
			d := &draft.Draft{
				Kind:         schemelib.KindProposal,
				Scope:        "global",
				Name:         propName,
				Content:      []byte(content),
				FieldManager: BindFriddleFieldManager,
				ReasonRef:    fmt.Sprintf("bind-friddle:run:%d:issue:%s", run.Run, it.Key),
				Summary:      bm.Title + fmt.Sprintf("（run #%d）", run.Run),
				Anchor:       involved,
			}
			if err := ds.Put(d); err != nil {
				if r.G != nil && r.G.Logf != nil {
					r.G.Logf("judge: issue #%s bind-friddle 草稿落缓存失败（%s）: %v", it.Key, propName, err)
				}
			} else {
				staged = true
				created++
				if r.G != nil && r.G.Logf != nil {
					r.G.Logf("judge: issue #%s 命中「需人工裁决」→ 产出审批项 %s（裁决点=%s 选项=%d）", it.Key, approvalID, rulingPoint, len(options))
				}
			}
		} else if r.G != nil && r.G.Logf != nil {
			r.G.Logf("judge: issue #%s 命中「需人工裁决」但 Drafts 未装配（无法落 %s——缺口留痕）", it.Key, approvalID)
		}
		it.Action = "defer"
		it.BindFriddle = true
		it.bindCreated = staged
		it.BindProposal = approvalID
		it.BindDecision = "pending"
		it.BindTitle = rulingPoint
		it.BindOptions = options
		it.Reason = ensureBindReason(it.Reason, approvalID, rulingPoint, false)
	}
	return created, approved, rejected
}

func ensureBindReason(orig, approvalID, rulingPoint string, pendingExisting bool) string {
	prefix := fmt.Sprintf("needs-friddle + @friddle 人工裁决（bind-friddle 已入审批中心：%s", approvalID)
	if rulingPoint != "" {
		prefix += "；裁决点：" + rulingPoint
	}
	if pendingExisting {
		prefix += "；待批中，不重复产稿"
	}
	prefix += "）"
	if strings.Contains(orig, approvalID) && strings.Contains(orig, "needs-friddle") {
		return orig
	}
	if strings.Contains(orig, "judge: ") && strings.Contains(orig, " | 依据: ") {
		return prefix + "；" + strings.TrimSpace(orig)
	}
	base := "judge: bind | 依据: §3/需人工裁决"
	if s := strings.TrimSpace(orig); s != "" {
		return prefix + "；" + base + "；" + s
	}
	return prefix + "；" + base
}

// childItemBindFallback #345 批准派发子流程兜底：当 bind-friddle 批准后启动 sub:plan-item 子 run，
// 若进程重启或并发窗口导致 runMemo.planItem 未命中，从已入库的 approved Proposal 还原 fix 计划项。
func (r *Runner) childItemBindFallback(ctx context.Context, run workflow.RunRecord) *planItem {
	repo := r.planRepo()
	if repo == nil {
		return nil
	}
	rName, num, ok := workflow.ParseInvolvedIssue(run.Involved)
	if !ok || num <= 0 {
		return nil
	}
	propName := BindFriddleProposalName(rName, strconv.FormatInt(num, 10))
	obj, err := repo.Get(ctx, schemelib.KindProposal, "global", propName)
	if err != nil || obj == nil {
		return nil
	}
	bm, ok := ParseBindFriddleProposal(obj.Content)
	if !ok || bm.Status != proposal.StatusApproved {
		return nil
	}
	choice := bm.EffectiveChoice()
	return &planItem{
		Key:          strconv.FormatInt(num, 10),
		Title:        bm.Title,
		Action:       "fix",
		Risk:         "low",
		Involved:     run.Involved,
		BindProposal: "Proposal/global/" + propName,
		BindDecision: "approved",
		BindChoice:   choice,
		BindTitle:    bm.RulingPoint,
		Reason:       fmt.Sprintf("bind-friddle 人工裁决已批准（所选方案：%s；提案 Proposal/global/%s）——按裁决执行修复", choice, propName),
	}
}
