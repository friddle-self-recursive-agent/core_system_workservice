package main

import "encoding/json"

const selfUpdateKind = "self-update"

type selfUpgradeProbeState struct {
	Repo, Bin, Target, Gap string
	Behind, Checked        bool
}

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

func selfUpdateDecision(state selfUpgradeProbeState) (json.RawMessage, error) {
	decision, reason := "close", state.Gap
	switch {
	case state.Target == "" || !state.Checked:
		if reason == "" {
			reason = "无法读取本机版本或远端基线，未执行升级"
		}
	case state.Behind:
		decision, reason = "upgrade", "本机版本落后于 "+state.Target
	default:
		decision, reason = "current", "版本已对齐 "+state.Target
	}
	result := map[string]any{"target": state.Target, "checked": state.Checked, "reason": reason}
	return json.Marshal(map[string]any{"decision": decision, "reason": reason, "result": result})
}
