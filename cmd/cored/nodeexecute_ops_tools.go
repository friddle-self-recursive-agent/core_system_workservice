// nodeexecute_ops_tools.go —— 系统运维域 nodeExecute 工具集（issue #446，2026-12-09 用户令
// 「系统运维域独立出来一套 nodeExecute 来的工具集」）。
//
// 现状盘点：selfupgrade（selfupgrade372.go 派发面）、patrol（patrolauto.go 孵化器巡检 +
// patrol.Ticker）、hostmetrics（/v1/host-metrics face 直挂）、timersched（main.go 装配段）
// 等运维语义散在 cmd/cored 各装配段/专用桥——本文件把它们的**探活/读数面**收拢为一张
// 声明化 builtin 表：每个工具 = 一条 opsNodeExecuteToolDecl（name/op/requires/副作用等级
// + builtin 动作），registerOpsNodeExecuteTools 逐条注册进 nodeexecute.Runner——workflow
// 节点 unit=nodeExecute 按名（node.NodeExecute=<name>，node.Op=<op>）即可消费。
//
// 边界（语义零翻转，迁移=收拢+注册）：
//   - 只收拢**只读探活/读数**词形（probe/sample）；既有派发/触发面（#372 升级派发、
//     patrol 巡检闭环、timer 到点拉起）原样保留——本表不接管、不改写任何既有行为；
//   - accessor（timersched/patrol 的运行时读面）由装配段注入；缺席=执行时显式报
//     「未挂接（装配缺席）」——诚实缺口，不编造读数；
//   - 全部动作无副作用、无出站——与 #372 安全边界同纪律（出站零动作）。

package main

import (
	"context"
	"encoding/json"
	"fmt"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/hostmetrics"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/nodeexecute"
)

// opsNodeExecuteToolDecl 运维域工具声明条目（每个工具一个 op；单动作对象——NodeExecuteOps
// 词形同概念文档 §1）。
type opsNodeExecuteToolDecl struct {
	Name       string // NodeExecuteOps 名（unit=nodeExecute 节点按名消费）
	Op         string // op 词形
	Desc       string // 一句话用途（观测面/文档对齐用）
	Requires   string // 依赖词形（cli=本机 git/bin；builtin=纯进程内；accessor=装配段注入读面）
	SideEffect string // 副作用等级（none=只读探活/读数）
	Action     nodeexecute.BuiltinAction
}

// opsTimersProbe timersched 运行时读面（entries=当前在册 timer 声明数；state=装配段状态词）。
// 装配段经 setOpsTimersProbe 注入；缺席=probe 显式报未挂接。
type opsTimersProbe = func() (entries int, state string)

// opsPatrolProbe patrol.Ticker 读面（enabled/interval——装配段注入；缺席=probe 显式报未挂接）。
type opsPatrolProbe = func() (enabled bool, interval time.Duration)

// 装配段注入点（main.go timersched/patrol 装配完成后 set；进程级单写多读——nodeExecute
// 动作是懒触发，注册时可缺席、执行时才读）。
var (
	opsTimersRead opsTimersProbe
	opsPatrolRead opsPatrolProbe
)

// setOpsTimersProbe / setOpsPatrolProbe 装配段注入面（nil=撤销——诚实缺口恢复）。
func setOpsTimersProbe(p opsTimersProbe) { opsTimersRead = p }
func setOpsPatrolProbe(p opsPatrolProbe) { opsPatrolRead = p }

// opsToolDeps 运维工具集装配依赖（nil 字段=env/缺省词形兜底或显式缺口）。
type opsToolDeps struct {
	SelfUpgrade *selfUpgradeConfig372 // nil=selfUpgradeConfig372Of()（env 现读）
	Logf        func(string, ...any)
}

// opsNodeExecuteToolDecls 声明化 builtin 表（运维域工具集正本——增删工具只改此表）。
func opsNodeExecuteToolDecls(deps opsToolDeps) []opsNodeExecuteToolDecl {
	return []opsNodeExecuteToolDecl{
		{
			Name: "selfupgrade", Op: "probe",
			Desc:       "#372 自升级探活：线上 bin 版本是否落后 origin/main / 在途 / 冷却窗 / 最近一次执行件结果",
			Requires:   "cli(git,bin)",
			SideEffect: "none",
			Action:     opsSelfUpgradeProbeAction(deps),
		},
		{
			Name: "hostmetrics", Op: "sample",
			Desc:       "主机指标现场采样：cpu/mem/net 一次快照（/v1/host-metrics 同源数据面）",
			Requires:   "builtin",
			SideEffect: "none",
			Action:     opsHostMetricsSampleAction(),
		},
		{
			Name: "timersched", Op: "probe",
			Desc:       "workflow timer 调度源探活：在册 timer 声明数与装配状态词（不触发扫描不拉起）",
			Requires:   "accessor",
			SideEffect: "none",
			Action: func(_ context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
				if opsTimersRead == nil {
					return nil, fmt.Errorf("timersched 探活读面未挂接（装配缺席——timersched 装配段未注入）")
				}
				entries, state := opsTimersRead()
				return json.Marshal(map[string]any{"entries": entries, "state": state})
			},
		},
		{
			Name: "patrol", Op: "probe",
			Desc:       "定时巡检源探活：patrol.Ticker enabled/interval（不产生 ReconcileTick）",
			Requires:   "accessor",
			SideEffect: "none",
			Action: func(_ context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
				if opsPatrolRead == nil {
					return nil, fmt.Errorf("patrol 探活读面未挂接（装配缺席——patrol 装配段未注入）")
				}
				enabled, interval := opsPatrolRead()
				return json.Marshal(map[string]any{"enabled": enabled, "interval": interval.String()})
			},
		},
	}
}

// opsSelfUpgradeProbeAction selfupgrade/probe builtin 动作（只读：env 词形配置现读或注入；
// repo 缺席=behind 判定缺席如实上报，不猜测检出位置——#372 同口径）。
func opsSelfUpgradeProbeAction(deps opsToolDeps) nodeexecute.BuiltinAction {
	return func(_ context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
		cfg := deps.SelfUpgrade
		if cfg == nil {
			c := selfUpgradeConfig372Of()
			cfg = &c
		}
		out := map[string]any{
			"enabled": cfg.On,
			"repo":    cfg.Repo,
			"bin":     cfg.Bin,
		}
		if cfg.Repo != "" {
			target := gitHeadOf372(cfg.Repo, "origin/main")
			out["target"] = target
			if target != "" {
				behind, checked := selfUpgradeBehind372(cfg.Bin, target)
				out["behind"] = behind
				out["checked"] = checked
			} else {
				out["behind"], out["checked"] = false, false
			}
		} else {
			out["behind"], out["checked"] = false, false
			out["gap"] = "repo 缺席（CORE_SYSTEM_SELF_UPGRADE_REPO 未声明且检出映射未命中）——behind 判定缺席"
		}
		out["inFlight"] = selfUpgradeInFlight372(cfg.StateDir)
		out["cooldown"] = selfUpgradeCooldownActive372(cfg.StateDir, cfg.Cooldown)
		if res := selfUpgradeResult372(cfg.StateDir); res != nil {
			out["lastResult"] = map[string]string{
				"at": res.At, "verdict": res.Verdict, "target": res.Target, "note": res.Note,
			}
		}
		return json.Marshal(out)
	}
}

// opsHostMetricsSampleAction hostmetrics/sample builtin 动作（现场一次 Collect；与
// /v1/host-metrics face 同一数据面零分叉）。
func opsHostMetricsSampleAction() nodeexecute.BuiltinAction {
	return func(_ context.Context, _ string, _ json.RawMessage) (json.RawMessage, error) {
		snap, err := hostmetrics.New().Collect()
		if err != nil {
			return nil, fmt.Errorf("hostmetrics 采样失败: %w", err)
		}
		return json.Marshal(snap)
	}
}

// registerOpsNodeExecuteTools 运维域工具集声明化注册：逐条 RegisterBuiltin（name/op 动作）
// + Register（NodeExecuteOps 声明，type=builtin）。声明不合规=拒绝注册（缺口可见，Runner
// 同口径）；动作/声明一一对应，workflow 侧 unit=nodeExecute 按名即可消费。
func registerOpsNodeExecuteTools(runner *nodeexecute.Runner, deps opsToolDeps) {
	if runner == nil {
		return
	}
	for _, d := range opsNodeExecuteToolDecls(deps) {
		runner.RegisterBuiltin(d.Name, d.Op, d.Action)
		if err := runner.Register(nodeexecute.NodeExecuteOps{
			Name:           d.Name,
			Scope:          "global",
			Implementation: nodeexecute.Implementation{Type: nodeexecute.ImplBuiltin},
			Ops:            []string{d.Op},
		}); err != nil && deps.Logf != nil {
			deps.Logf("运维域 NodeExecuteOps %s 声明不合规（拒绝注册）: %v", d.Name, err)
		}
	}
}

// opsNodeExecuteToolNames 已收拢工具名清单（观测面；表序）。
func opsNodeExecuteToolNames(deps opsToolDeps) []string {
	decls := opsNodeExecuteToolDecls(deps)
	names := make([]string, 0, len(decls))
	for _, d := range decls {
		names = append(names, d.Name)
	}
	return names
}
