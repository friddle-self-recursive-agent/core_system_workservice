// The self-update judge and the operations probe share the same version check.
package main

import (
	"encoding/json"
	"strings"
)

// selfUpdateKind 节点 params.kind 词形（工作流对象声明值——声明驱动，不另立词表）。
const selfUpdateKind = "self-update"

// selfUpgradeProbeState 自升级判定读面投影（selfupgrade/probe builtin 动作输出的
// 最小面——behind/checked/target/repo/bin/gap；两处消费同一形状零分叉）。
type selfUpgradeProbeState struct {
	Enabled bool
	Repo    string
	Bin     string
	Target  string
	Behind  bool
	Checked bool
	Gap     string
}

// selfUpgradeProbeDefault 缺省探针（#372 同款判定面——gitHeadOf372 +
// selfUpgradeBehind372）；测试注入替换（零触网零旁路）。
var selfUpgradeProbeDefault = selfUpgradeProbe372

// opsSelfUpgradeState 共享状态读面：配置（env/装配缺省）+ 节点声明覆写 → behind 判定。
// probes=注入面（nil=selfUpgradeProbeDefault）；repo/bin 空值以节点声明覆写（声明值
// 优先，零隐式改写）。只读零副作用。
func opsSelfUpgradeState(params map[string]any, probes func(string, string) selfUpgradeProbeState) selfUpgradeProbeState {
	cfg := selfUpgradeConfig372Of()
	repo, bin := cfg.Repo, cfg.Bin
	if v, _ := params["repo"].(string); strings.TrimSpace(v) != "" {
		repo = strings.TrimSpace(v)
	}
	if v, _ := params["bin"].(string); strings.TrimSpace(v) != "" {
		bin = strings.TrimSpace(v)
	}
	if probes == nil {
		probes = selfUpgradeProbeDefault
	}
	return probes(repo, bin)
}

// selfUpgradeProbe372 缺省探针：#372 同款判定面（gitHeadOf372 + selfUpgradeBehind372）。
func selfUpgradeProbe372(repo, bin string) selfUpgradeProbeState {
	out := selfUpgradeProbeState{Repo: repo, Bin: bin}
	if repo == "" {
		out.Gap = "repo 缺席（CORE_SYSTEM_SELF_UPGRADE_REPO 未声明且检出映射未命中）——behind 判定缺席"
		return out
	}
	target := gitHeadOf372(repo, "origin/main")
	if target == "" {
		out.Gap = "远端基线不可读（origin/main HEAD 解析缺席）——缺席不升级"
		return out
	}
	out.Target = target
	behind, checked := selfUpgradeBehind372(bin, target)
	out.Behind, out.Checked = behind, checked
	return out
}

// judgeSelfUpdateBody 判定主体（params=节点声明面合并后的载荷；只读零副作用，
// 留痕面=run history note 由引擎侧承担）。
func judgeSelfUpdateBody(params map[string]any) json.RawMessage {
	state := opsSelfUpgradeState(params, nil)
	decision, basis := "", ""
	result := map[string]any{"repo": state.Repo, "bin": state.Bin, "target": state.Target}
	switch {
	case state.Target != "" && !state.Checked:
		decision, basis = "close", "无法核对本机版本，未执行升级"
	case state.Target != "" && state.Behind:
		decision, basis = "upgrade", "线上二进制落后远端基线（target="+shortSha(state.Target)+"）"
	case state.Target != "":
		decision, basis = "current", "版本已对齐（target="+shortSha(state.Target)+"）"
	default:
		// 基线不可读/检出缺席=诚实关闭（缺席不升级——零副作用收尾，因随留痕可见）。
		decision, basis = "close", "self-update 判定缺席："+state.Gap
	}
	result["reason"] = basis
	out, err := json.Marshal(map[string]any{"decision": decision, "reason": basis, "result": result})
	if err != nil {
		return json.RawMessage(`{"decision":"close","reason":"self-update 判定输出编码失败","result":{}}`)
	}
	return out
}

// shortSha 判定因由里的 sha 短词形（7 位——与 #372 日志词形一致）。
func shortSha(sha string) string {
	if len(sha) > 7 {
		return sha[:7]
	}
	return sha
}
