// verifygate.go —— Verify 相位硬 gate（G-09/G-12，R-TYPE-3 rule_type.md 三段链接线——
// rule/rule_type.md 规则 4「Verify 节点必备」与 perf-lint-baseline.md §3.5「connectops-code-audit
// 在 Verify 相位强制执行并作为出报告前置门」的引擎侧落点）。
//
// 设计：gate=workflow 域可选能力（RunOptions.VerifyGate，nil=既有行为面零翻转——能力增量
// 不破既有推进语义）；装配层（cored）挂接真实 gate（connectops-code-audit 连接器，
// connectors/codeaudit 包——注册表 runtime.ruleChecks 三行投影为 audit checks 输入；被审
// 目录=--verify-target 声明，缺席=gate 缺席且 stderr 缺口可见——不静默）。
// 判定时机=推进轮 run 试图离开 Verifying 相位（Verifying→后继 advance 行命中）：
//   - gate 判定 OK（无 error 级 findings ∧ unbound 空——codeaudit.Result.OK 同口径）→ 放行，
//     判定投影随 run 留痕（VerifyJSON 列写穿透，恢复取最新形态——卡 Verify 证据重启仍在）；
//   - findings 非空（error 级）→ **卡 Verify 不放行**（run 相位/状态原样保留，本轮零迁移，
//     gated 计数可见）+ Escalate 上报（RunOptions.OnVerifyBlocked 装配钩子——cored 发布
//     Escalate 事件进总线，走既有注册类型 root 通道；每轮重审=修复后下轮即过，审计只读幂等）。
//
// 与审批闸锚分立：AwaitingApproval 挂起=等人（外部信号恢复）；卡 Verify=等代码过审
// （checker 重审恢复）——两者都是相位机的挂断面，但恢复信号源不同（审批事件 vs 重审通过），
// 词汇不混用（卡 Verify 不翻 suspended——诚实投影：非审批挂起）。
package workflow

import (
	"crypto/sha256"
	"encoding/hex"
	"fmt"
	"sort"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/delivery"
)

// VerifyVerdict Verify 相位硬 gate 的一次判定投影（R-TYPE-3 三段链回锚：auditId 可回查
// connectops-code-audit findings op；note=卡 Verify 摘要——Escalate 事件与人读面共用形态）。
// #353 P2 验收证据结构化：绿/红都有逐条 findings 稿——通过时 pass 行在案（证据面不再为空），
// 条件逐条 pass/fail 可复盘（verify-condition 形态）。
type VerifyVerdict struct {
	RejectedAttempt string           `json:"rejectedAttempt,omitempty"`
	InputDigest     string           `json:"inputDigest,omitempty"`
	Proofs          []delivery.Proof `json:"proofs,omitempty"`
	OK              bool             `json:"ok"`                      // 放行判定（无 error findings ∧ unbound 空）
	AuditID         string           `json:"auditId,omitempty"`       // 审核结果句柄（findings 回查锚）
	ErrorFindings   int              `json:"errorFindings,omitempty"` // error 级 findings 数（非空=卡）
	WarnFindings    int              `json:"warnFindings,omitempty"`  // warn 级 findings 数（不翻转判定——进 Report）
	PassChecks      int              `json:"passChecks,omitempty"`    // #353 通过的条件数（绿时证据面非空——0=零条件在案显式可读）
	Unbound         int              `json:"unbound,omitempty"`       // 未绑定数（非空恒卡——unbound=未生效不是跳过）
	Note            string           `json:"note,omitempty"`          // 判定摘要（放行="audit ok"；卡=违规摘要）
	Findings        []VerifyFinding  `json:"findings,omitempty"`      // 逐条 findings 明细（verify-retry 死循环治理：随 retry-develop 下发给修复会话——光有计数修不动；#353 起含 severity=pass 行——绿时逐条证据）
}

// VerifyFinding 一条审核发现明细（rule/file/line/message——retry-develop briefing 载荷行；
// 与 codeaudit.Finding 同锚去耦——引擎不 import 连接器，装配层投影）。
// #353：severity 词域扩 pass（通过条件行——Rule=条件 id/命令锚，Message=通过形态；不进
// FindingLines 失败面投影，走 ConditionLines 证据面投影）。
type VerifyFinding struct {
	Rule     string `json:"rule"`
	Severity string `json:"severity"` // error|warn|pass
	File     string `json:"file,omitempty"`
	Line     int    `json:"line,omitempty"`
	Message  string `json:"message,omitempty"`
}

// FindingLines findings 明细行投影（上限 max 条防载荷膨胀；空=nil）。
func (v *VerifyVerdict) FindingLines(max int) []string {
	if v == nil || len(v.Findings) == 0 {
		return nil
	}
	if max <= 0 {
		max = len(v.Findings)
	}
	out := make([]string, 0, max)
	for i, f := range v.Findings {
		if i >= max {
			break
		}
		loc := f.File
		if f.Line > 0 {
			loc += ":" + strconv.Itoa(f.Line)
		}
		row := f.Rule + " " + f.Severity
		if loc != "" {
			row += " " + loc
		}
		if f.Message != "" {
			row += " " + f.Message
		}
		out = append(out, row)
	}
	return out
}

// Fingerprint finding 集合指纹（error 级逐条 rule|file|line|message 排序后 sha256——
// 同集合同指纹；集合变化=修复有进展，预算重新计数）。空 findings=""（无集合不参与预算）。
// #353：pass 行不进指纹（通过集不是修复面输入——只 error/warn 集参与预算判定）。
func (v *VerifyVerdict) Fingerprint() string {
	if v == nil || len(v.Findings) == 0 {
		return ""
	}
	rows := make([]string, 0, len(v.Findings))
	for _, f := range v.Findings {
		if f.Severity != "error" {
			continue
		}
		rows = append(rows, f.Rule+"|"+f.File+"|"+strconv.Itoa(f.Line)+"|"+f.Message)
	}
	if len(rows) == 0 {
		return ""
	}
	sort.Strings(rows)
	sum := sha256.Sum256([]byte(strings.Join(rows, "\n")))
	return hex.EncodeToString(sum[:])[:16]
}

// FindingsSummary findings 单行摘要（升级原因/轨迹行用——上限 max 条，超出注记省略数）。
func (v *VerifyVerdict) FindingsSummary(max int) string {
	lines := v.FindingLines(max)
	if len(lines) == 0 {
		return ""
	}
	s := strings.Join(lines, "；")
	if v != nil && len(v.Findings) > max {
		s += fmt.Sprintf("（共 %d 条）", len(v.Findings))
	}
	return s
}

// VerifyGate Verify 相位硬 gate 口面（R-TYPE-3 接线）。实现须承载真实审核执行
// （connectops-code-audit audit op——只读）；判定在推进轮锁外调用（审核执行不持 run 锁——
// 订阅主干/查询面不被 checker 时长阻塞）；返回判定即迁移闸：OK=false=卡 Verify。
type VerifyGate interface {
	Verify(run RunRecord) VerifyVerdict
}

// VerifyGateFunc 函数形态适配器（装配侧闭包注入——cored 用 codeaudit 连接器包一行）。
type VerifyGateFunc func(run RunRecord) VerifyVerdict

// Verify 实现 VerifyGate（函数即 gate）。
func (f VerifyGateFunc) Verify(run RunRecord) VerifyVerdict { return f(run) }

// 编译期断言：函数形态满足 gate 口面。
var _ VerifyGate = VerifyGateFunc(nil)

// VerifyConditionResult 单条验收条件的执行结果（DeclaredVerifyGate 的输入→判定聚合项）。
// OK=false 且条件 required=true → error 级 finding（卡）；required=false → warn 级（进报告
// 不翻转判定）。AuditID 可回查执行器证据（connectops-code-audit findings op 等）。
type VerifyConditionResult struct {
	Condition VerifyConditionView
	OK        bool
	Note      string
	AuditID   string
}

// VerifyCommandRunner 验收条件执行回调（装配层按 command 锚派发真实检查——connectops op /
// 内置 agent / 外部命令；引擎不感知执行细节，锁外逐条调用）。回调缺席=显式失败（不得默认
// 通过——workflow.md 规则 18）。
type VerifyCommandRunner func(run RunRecord, cond VerifyConditionView) VerifyConditionResult

// DeclaredVerifyGate H1 消费面：按 spec.verification.mode 过滤条件、逐条按 command 执行、
// 聚合为 VerifyVerdict。零声明/执行回调缺席=显式失败（gate 语义「不得默认通过」）；
// 这是 G-09/G-12 VerifyGate 口面的一种实现，装配层可与既有 codeaudit gate 二选一挂接。
type DeclaredVerifyGate struct {
	Run VerifyCommandRunner
}

// Verify 实现 VerifyGate：mode 过滤 → 逐条 command 执行 → required 失败数=errorFindings、
// 非 required 失败数=warnFindings、OK=无 error ∧ 无 unbound。条件清单为空=缺口可见（不静默
// 放行）；runner 缺席同理。
func (g DeclaredVerifyGate) Verify(run RunRecord) VerifyVerdict {
	if g.Run == nil {
		return VerifyVerdict{OK: false, Note: "验收执行回调未挂接（规则 18：不得默认通过）"}
	}
	conds := run.Verification.ConditionsForMode()
	if len(conds) == 0 {
		return VerifyVerdict{OK: false, Note: "验收条件清单为空或 mode 过滤后为空（配置缺口——不得默认通过）"}
	}
	v := VerifyVerdict{OK: true, Note: "audit ok"}
	var errNotes, warnNotes []string
	for _, cond := range conds {
		r := g.Run(run, cond)
		condKey := cond.ID
		if condKey == "" {
			condKey = cond.Command
		}
		if r.OK {
			// #353 P2 验收证据结构化：通过条件也落一行 pass 证据（绿的时候证据面不再为空
			// ——「通过与否都有条件逐条 pass/fail 稿」）。
			v.Findings = append(v.Findings, VerifyFinding{
				Rule: condKey, Severity: "pass", Message: "验收条件通过（required=" + boolWord(cond.Required) + "）",
			})
			v.PassChecks++
			continue
		}
		detail := condKey
		if r.Note != "" {
			detail += "：" + r.Note
		}
		if cond.Required {
			v.ErrorFindings++
			errNotes = append(errNotes, detail)
			// #353 P2：fail 条件同样落一行结构化 findings（条件逐条 pass/fail——红绿同稿）。
			v.Findings = append(v.Findings, VerifyFinding{
				Rule: condKey, Severity: "error", Message: r.Note,
			})
		} else {
			v.WarnFindings++
			warnNotes = append(warnNotes, detail)
			v.Findings = append(v.Findings, VerifyFinding{
				Rule: condKey, Severity: "warn", Message: r.Note,
			})
		}
		if r.AuditID != "" && v.AuditID == "" {
			v.AuditID = r.AuditID // 首个证据锚回查用
		}
	}
	if v.ErrorFindings > 0 {
		v.OK = false
		v.Note = "验收未通过：" + strings.Join(append(errNotes, warnNotes...), "；")
	} else if len(warnNotes) > 0 {
		v.Note = "验收通过（warn 进报告）：" + strings.Join(warnNotes, "；")
	} else if v.PassChecks > 0 {
		v.Note = fmt.Sprintf("验收通过：%d 条条件全 pass（#353 证据稿在案）", v.PassChecks)
	}
	return v
}

// ConditionLines 逐条件 pass/fail 证据行投影（#353 P2——绿/红都给逐条稿；上限 max 条防
// 载荷膨胀）。fail 行形态与 FindingLines 同构；pass 行带 ✓ 形态。
func (v *VerifyVerdict) ConditionLines(max int) []string {
	if v == nil || len(v.Findings) == 0 {
		return nil
	}
	if max <= 0 {
		max = len(v.Findings)
	}
	out := make([]string, 0, max)
	for _, f := range v.Findings {
		if len(out) >= max {
			break
		}
		switch f.Severity {
		case "pass":
			row := "✓ " + f.Rule
			if f.Message != "" {
				row += "（" + f.Message + "）"
			}
			out = append(out, row)
		case "warn":
			out = append(out, "△ "+f.Rule+" "+f.Message)
		default: // error 及未知形态一律 fail 面
			loc := f.File
			if f.Line > 0 {
				loc += ":" + strconv.Itoa(f.Line)
			}
			row := "✗ " + f.Rule
			if loc != "" {
				row += " " + loc
			}
			if f.Message != "" {
				row += " " + f.Message
			}
			out = append(out, row)
		}
	}
	return out
}

// boolWord 布尔形态（required 标注）。
func boolWord(b bool) string {
	if b {
		return "true"
	}
	return "false"
}

// 编译期断言：声明式 gate 满足 VerifyGate 口面。
var _ VerifyGate = DeclaredVerifyGate{}
