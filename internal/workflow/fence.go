// fence.go —— workflow scope=节点执行权限上限收敛面（#458 围栏设计，2026-12-10 用户裁定；
// core_system_instance runtime/workflow.md 规则 24 / core_design concepts/Permission.md 规则 8 /
// concepts/workflow.md 契约第 6 项——判定语义权威在文档面，本件只做其引擎侧机读落点）。
//
// 语义：workflow 不携带/不继承权限（无 workflow.role 字段、无创建人投影）——节点 agent
// （含直挂 agent 节点与 service 节点调用）在本 workflow 内的有效权限 =
// `agent 自身 role ∩ workflow.scope`。①段三元组/ops 查表之后，再与 workflow scope
// （Global/System/Instance，存储路径派生）做收敛过滤——越 scope 的条目不参与判定，
// 可查注记（WFEdgesFenced 事件词），不静默。权限授予仍走 agent 绑 Role（规则 5/P7
// 一次性人审）；上限只许收敛不许放大（scope.md「就近遮蔽只许收敛」同源语义）。
//
// 手动 run/无 workflow 上下文（manual_run_face 等）：无围栏面=按 agent 自身 role 判定
// （上限缺席=不收窄——与「上限只许收敛」一致：收窄面缺省不存在）。程序化引擎通路
// （StartRun 的 TriggerRecord.Programmatic）同属无围栏面——引擎无主体（进程级本地信任
// fallback=规则 8 既有缺省），硬造空收敛面反而把 builtin 主链误伤成零授权（引擎侧拒绝
// 程序化调用=回归红线）。围栏在人侧调用面（HTTP 网关/②段授权记忆/service 资格）按
// Subject ∩ FencedSubject 判定——带主体的判定面才受收敛，无主体判定面沿用既有权威。
//
// 解耦：引擎不感知 Role 对象库（快照判定归 permission.System）；本件只做「scope 形态→
// 收敛面域」的纯映射与形态判交（ Role 并集展开归 permission 包快照面），装配层把
// FencedSubject 注入各判定面。
package workflow

import (
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// EdgeFenced 越 scope 条目不参与判定的轨迹行词（run history on=——可查注记：放行/拒绝
// 皆可回指「该 workflow 围栏吃掉了哪些授权面」。新载荷键=代际判别器）。
const EdgeFenced = "wf-fenced"

// SignalWFEdgesFenced 越围栏注记事件词（①段/②段判定带围栏收敛时的机读事件类型——
// scheme.eventTypes 注册后经总线出账，观测面可查；与 Escalate 同族留痕语义零新状态）。
const SignalWFEdgesFenced = schemelib.EventTypeWFEdgesFenced

// WFEdgesFenced 事件类型导出（scheme 注册面用词——未注册=零出账零翻转，注记仍留 run 行）。
func WFEdgesFenced() string { return SignalWFEdgesFenced }

// FenceDomain 收敛面域形态归一（路径形——与 permission.domainPath 同词汇表：
// ""/builtin→global 全局面；<system>→systems/<system>；<system>/<instance>→实例路径形
// systems/<s>/instances/<i>；已是路径形原样）。装配层把本域交给 Role 域比对（交集判定
// 单点在 permission.System.CheckFenced——引擎不快照不展开 Role 并集）。
func FenceDomain(scope string) string {
	s := strings.TrimSpace(scope)
	switch {
	case s == "" || s == "builtin" || s == "global":
		return "global" // 无围栏面（就近遮蔽全域）——上限缺席=不收窄
	case strings.HasPrefix(s, "systems/") || strings.HasPrefix(s, "core/"):
		return s // 已是路径形（systems/、core/ 前缀）原样
	case strings.Contains(s, "/"):
		i := strings.IndexByte(s, '/')
		return "systems/" + s[:i] + "/instances/" + s[i+1:] // 实例层 "<s>/<i>"
	default:
		return "systems/" + s // 系统层 "<system>"
	}
}

// FenceNote 越围栏注记人话（history Note/事件 note 共用同一形态——可查注记不静默）。
func FenceNote(wf, scope string) string {
	return "workflow 围栏（" + strings.TrimSpace(wf) + " scope=" + strings.TrimSpace(scope) +
		"）收敛：越 scope 的授权条目不参与判定（#458 规则 24——上限只许收敛，无继承无创建人投影）"
}
