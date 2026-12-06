// approvalinner.go —— spec.runtime.approval / spec.runtime.innerJudge 声明面
// （issue #270 B4 第四批迁移：审批/内判出口参数 → scheme）。
//
// 取值优先级：scheme 声明 > env/flag > 缺省——ApprovalOver 以 flag 解析值为基线逐字段
// 覆盖（cored 装配单点）；innerJudge 两叶经 approvaldiff.SetScheme 注入声明面
// （Generator/Runner 每次判决现读=热刷新）。
//
// 词形（scheme.yaml runtime.approval / runtime.innerJudge 注释同源）：
//
//	approval:   {timeout: 6h, proposalAutoApprove: ""}   # timeout=审批挂起全局缺省 TTL（workflow 级 approval 声明可逐锚覆盖）
//	innerJudge: {agent: ops-core-inner-agent, timeout: 60s}
package scheme

import "time"

// ApprovalConfig 审批/内判生效配置（runtime.approval + runtime.innerJudge 投影）。
type ApprovalConfig struct {
	Timeout              time.Duration // 审批挂起超时全局缺省（<=0=引擎缺省）
	ProposalAutoApprove  string        // Proposal 低危自动批准分流 priority 逗号清单（空=全人审）
}

// ApprovalOver 以 flag 解析基线为底，runtime.approval 声明在册叶子逐字段覆盖
// （nil scheme=原值透传零翻转——#270 B4 取值优先级单点）。
func (s *Scheme) ApprovalOver(base ApprovalConfig) ApprovalConfig {
	if s == nil || s.Spec.Runtime == nil {
		return base
	}
	rt, _ := s.Spec.Runtime["approval"].(map[string]any)
	if rt == nil {
		return base
	}
	out := base
	if v, ok := durationLeaf(rt, "timeout"); ok && v > 0 {
		out.Timeout = v
	}
	if v, ok := stringLeaf(rt, "proposalAutoApprove"); ok {
		out.ProposalAutoApprove = v // 空串=全人审是合法声明
	}
	return out
}

// InnerJudgeAgent 声明在册判 agent 名（声明缺席=ok=false 回落 env/缺省既有解析）。
func (s *Scheme) InnerJudgeAgent() (string, bool) {
	if s == nil || s.Spec.Runtime == nil {
		return "", false
	}
	rt, _ := s.Spec.Runtime["innerJudge"].(map[string]any)
	if rt == nil {
		return "", false
	}
	return stringLeaf(rt, "agent")
}

// InnerJudgeTimeout 声明在册判单次调用独立超时（声明缺席=ok=false 回落 env/缺省既有解析）。
func (s *Scheme) InnerJudgeTimeout() (time.Duration, bool) {
	if s == nil || s.Spec.Runtime == nil {
		return 0, false
	}
	rt, _ := s.Spec.Runtime["innerJudge"].(map[string]any)
	if rt == nil {
		return 0, false
	}
	return durationLeaf(rt, "timeout")
}
