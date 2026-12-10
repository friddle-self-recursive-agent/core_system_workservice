// Package permission —— agent 权限模式四态（permission.md 规则 6，2026-12-10 用户裁定）。
//
// 设计权威：core_system/concepts/permission.md 规则 6（auto/pass/deny/ask + authLevel 1..5）。
// 本文件是判定实现面；文档权威在 core_system，本仓不重复落文档词形。
//
// 四态语义（用户裁定原文）：
//   - pass：不判断，所有操作直接放行（跳过 role 查表与敏感度评估）
//   - deny：所有操作都拒绝
//   - ask：按 authLevel 阈值判定——5=几乎每个动作都问人；1=只有高敏动作升级问人
//   - auto（缺省）：agent 完全自己判断（role 自评）；自判不了且敏感度较高时升级 ask
//
// authLevel 是 agent 的操作敏感度档（1..5）——档越高，越多动作被判为敏感。缺省 auto+1
// 即原「默认直给、零审批摩擦」：auto 下只有高敏动作且 authLevel>=3 才升级 ask。
package permission

import (
	"fmt"
	"strconv"
	"strings"
)

// Mode 权限模式四态（scheme 注册词表闭合，解析走 ParseMode 校验）。
type Mode string

const (
	ModeAuto Mode = "auto" // 缺省：agent 自评，自判不了的高敏动作升级 ask
	ModePass Mode = "pass" // 不判断，全放行
	ModeDeny Mode = "deny" // 全拒绝
	ModeAsk  Mode = "ask"  // 按 authLevel 阈值问人

	DefaultMode      = ModeAuto
	DefaultAuthLevel = 1

	// askThreshold 有效敏感度达到该档（4|5）=高敏动作（ask 升级问人的下界）。
	askThreshold = 4
)

// Valid 模式是否在闭合词表内。
func (m Mode) Valid() bool {
	switch m {
	case ModeAuto, ModePass, ModeDeny, ModeAsk:
		return true
	}
	return false
}

// ParseMode 解析并校验四态词形；未声明/非法 → ok=false（调用方回落缺省 auto）。
// 命中大小写不敏感，统一归一为小写词形（与 scheme 词表零漂移）。
func ParseMode(v any) (Mode, bool) {
	s, ok := v.(string)
	if !ok {
		return DefaultMode, false
	}
	m := Mode(strings.ToLower(strings.TrimSpace(s)))
	if !m.Valid() {
		return DefaultMode, false
	}
	return m, true
}

// ParseAuthLevel 解析敏感度档 1..5；未声明/越界/非法 → ok=false（调用方回落缺省 1）。
func ParseAuthLevel(v any) (int, bool) {
	var n int
	switch x := v.(type) {
	case int:
		n = x
	case int64:
		n = int(x)
	case float64:
		n = int(x)
	case string:
		t, err := strconv.Atoi(strings.TrimSpace(x))
		if err != nil {
			return DefaultAuthLevel, false
		}
		n = t
	default:
		return DefaultAuthLevel, false
	}
	if n < 1 || n > 5 {
		return DefaultAuthLevel, false
	}
	return n, true
}

// ActionSensitivity 动作内在敏感度 1..5（与 authLevel 叠加后决定是否升级 ask）。
// 词形复用 permission.md 既有高危口径（规则 3 留痕 / 规则 5 授权面写=高敏）：
//
//	delete/approve/disable/revoke           = 5（高危动作）
//	write/apply/call 命中 scheme/role/权限域 = 5；其余 = 3
//	read/get/list                            = 1
//	其它                                     = 2
func ActionSensitivity(scope, action string, sub Subject) int {
	a := strings.ToLower(strings.TrimSpace(action))
	switch a {
	case "delete", "approve", "disable", "revoke":
		return 5
	case "write", "apply", "call", "invoke":
		if sensitiveScope(scope) {
			return 5
		}
		return 3
	case "read", "get", "list":
		return 1
	default:
		return 2
	}
}

// sensitiveScope 权限结构域（scheme/role/group/permission 等）=自身即授权面=高敏。
func sensitiveScope(scope string) bool {
	s := strings.ToLower(scope)
	for _, kw := range []string{"scheme", "role", "group", "permission"} {
		if strings.Contains(s, kw) {
			return true
		}
	}
	return false
}

// effectiveSensitivity 内在敏感度 × authLevel 档叠加：authLevel=1 即原值（只有高敏动作
// 达阈值）；authLevel=5 时任意动作被抬到 5（几乎每个动作都问人）。clamp 到 1..5。
func effectiveSensitivity(base, authLevel int) int {
	eff := base + authLevel - 1
	if eff < 1 {
		return 1
	}
	if eff > 5 {
		return 5
	}
	return eff
}

// Verdict 四态判定回执（含审计三要素：mode / authLevel / 评估结论）。
// NeedApproval=true 调用方据此产 ApprovalNeeded（复用审批闸锚与 GrantStore 记忆键）。
type Verdict struct {
	Allow        bool
	NeedApproval bool
	Mode         Mode
	AuthLevel    int
	Sensitivity  int // 有效敏感度 1..5（评估结论的数值锚）
	Reason       string
}

// AuditLine 判定留痕行（permission.md 规则 3：判定结论+敏感度评估落审计账）。
func (v Verdict) AuditLine() string {
	return fmt.Sprintf(
		"permission verdict mode=%s authLevel=%d sensitivity=%d allow=%t approval=%t reason=%s",
		v.Mode, v.AuthLevel, v.Sensitivity, v.Allow, v.NeedApproval, v.Reason,
	)
}

// CheckMode agent 执行链判定入口（四态）。mode/authLevel 非法一律 fail-closed 回落
// auto/1（不静默放行）。subject 来源按 #453 执行链口径（调用方注入 Subject）。
func (s *System) CheckMode(sub Subject, scope, action string, by JudgedBy, mode Mode, authLevel int) Verdict {
	if !mode.Valid() {
		mode = DefaultMode
	}
	if authLevel < 1 || authLevel > 5 {
		authLevel = DefaultAuthLevel
	}
	base := ActionSensitivity(scope, action, sub)
	eff := effectiveSensitivity(base, authLevel)

	switch mode {
	case ModePass:
		// 跳过 role 查表与敏感度评估——显式全放行（审计仍记档位与评估结论）。
		return Verdict{Allow: true, Mode: mode, AuthLevel: authLevel, Sensitivity: eff,
			Reason: "pass: 跳过判定全放行"}
	case ModeDeny:
		return Verdict{Allow: false, Mode: mode, AuthLevel: authLevel, Sensitivity: eff,
			Reason: "deny: 全拒"}
	case ModeAsk:
		if eff >= askThreshold {
			return Verdict{Allow: false, NeedApproval: true, Mode: mode, AuthLevel: authLevel, Sensitivity: eff,
				Reason: fmt.Sprintf("ask: 有效敏感度 %d>=%d 升级审批", eff, askThreshold)}
		}
		return Verdict{Allow: true, Mode: mode, AuthLevel: authLevel, Sensitivity: eff,
			Reason: fmt.Sprintf("ask: 有效敏感度 %d<%d 放行", eff, askThreshold)}
	default: // auto（缺省）：agent 自评 = 既有 role 查表；自判不了的高敏动作升级 ask。
		if err := s.Check(sub, scope, action, by); err == nil {
			return Verdict{Allow: true, Mode: mode, AuthLevel: authLevel, Sensitivity: eff,
				Reason: "auto: role 自评通过"}
		}
		// 缺省 auto+1 = 原「直给零摩擦」：只有高敏动作且 authLevel>=3 才升级 ask；
		// 其余维持既有拒绝语义（不翻转历史行为）。
		if eff >= askThreshold && authLevel >= 3 {
			return Verdict{Allow: false, NeedApproval: true, Mode: mode, AuthLevel: authLevel, Sensitivity: eff,
				Reason: fmt.Sprintf("auto: 自评未通过且高敏敏感度 %d（档 %d）升级 ask", eff, authLevel)}
		}
		return Verdict{Allow: false, Mode: mode, AuthLevel: authLevel, Sensitivity: eff,
			Reason: "auto: role 自评未通过（拒绝）"}
	}
}

// ModeToSandbox 四态 → 宿主沙箱权限档（default-dsh-agent/v1 契约）。
// 四态为权威词表，宿主沙箱档只是 pass/auto 的落地参数，不混用两套词表：
//
//	pass/auto → danger-full-access（缺省组合 auto+1=默认直给零摩擦）
//	ask       → workspace-write（工作区内作业，敏感动作升级问人）
//	deny      → plan（只读规划，不落笔）
func ModeToSandbox(mode Mode) string {
	switch mode {
	case ModePass, ModeAuto:
		return "danger-full-access"
	case ModeAsk:
		return "workspace-write"
	case ModeDeny:
		return "plan"
	default:
		return "danger-full-access"
	}
}

// SandboxToMode 宿主沙箱档 → 四态（兼容既有 scheme 的 permissionMode 词形；
// 未知档 fail-safe 到缺省 auto，不放大权限）。
func SandboxToMode(s string) Mode {
	switch Mode(strings.ToLower(strings.TrimSpace(s))) {
	case "workspace-write":
		return ModeAsk
	case "plan":
		return ModeDeny
	case "accept-edits", "danger-full-access", "":
		return ModeAuto
	default:
		return ModeAuto
	}
}
