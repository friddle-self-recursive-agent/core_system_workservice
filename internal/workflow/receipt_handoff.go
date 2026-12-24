package workflow

import (
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// A binding always names one producer and one consumer. A workflow may still
// have several nodes in a phase if it doesn't use explicit bindings there.
func portNode(nodes []NodeView, phase string) (NodeView, error) {
	var result NodeView
	for _, n := range nodes {
		if n.Phase != phase {
			continue
		}
		if result.Name != "" || n.Name == "" || !(n.Unit == schemelib.NodeUnitConnectops || n.Unit == schemelib.NodeUnitNodeExecute || n.Unit == schemelib.NodeUnitAgent && (n.AgentWorkRef != "" || n.Connector != "")) {
			return NodeView{}, fmt.Errorf("相位 %s 需要唯一的产物节点", phase)
		}
		result = n
	}
	if result.Name == "" {
		return result, fmt.Errorf("相位 %s 缺产物节点", phase)
	}
	return result, nil
}

func validatePorts(nodes []NodeView, from, to string, bind map[string]string) error {
	if len(bind) == 0 {
		return nil
	}
	if from == to {
		return fmt.Errorf("交接不能指向当前相位")
	}
	src, err := portNode(nodes, from)
	if err != nil {
		return err
	}
	dst, err := portNode(nodes, to)
	if err != nil {
		return err
	}
	for key, role := range bind {
		if strings.TrimSpace(key) == "" || strings.TrimSpace(role) == "" || !slices.Contains(dst.ContextFields, key) || slices.Contains([]string{"trigger", "run", "workflow", "node", "delivery", "previousRound", "missingContextFields", "replayOf"}, key) {
			return fmt.Errorf("无效交接输入 %s.%s", dst.Name, key)
		}
		if _, fixed := dst.Params[key]; fixed {
			return fmt.Errorf("交接覆盖静态参数 %s.%s", dst.Name, key)
		}
		if (src.AgentWorkRef == "" || len(src.Outputs) > 0) && !slices.Contains(src.Outputs, role) {
			return fmt.Errorf("缺少交接输出 %s.%s", src.Name, role)
		}
	}
	return nil
}

func (r RunRecord) Publishes(phase, role string) bool {
	for _, e := range r.Transitions {
		if e.From == phase {
			for _, port := range e.Bind {
				if role == port {
					return true
				}
			}
		}
	}
	return false
}

// Only consume outputs supplied by this completion. Connector agents have
// already persisted their outputs before delivering the addressed event.
func resolveReceipt(run *RunRecord, decision string, outputs []NodeArtifact) (string, map[string]string, error) {
	edge := decision
	if edge == "" {
		edge = EdgeAdvance
	}
	for _, e := range run.Transitions {
		if e.From != run.Phase || e.On != edge {
			continue
		}
		if e.To == run.Phase && edge != EdgeAdvance && !strings.EqualFold(edge, "blocked") {
			return "", nil, fmt.Errorf("回执 %s 不能隐式跳过当前节点", RedactSecrets(edge))
		}
		if len(e.Bind) == 0 {
			return decision, nil, nil
		}
		if err := validatePorts(run.Nodes, e.From, e.To, e.Bind); err != nil {
			return "", nil, err
		}
		src, _ := portNode(run.Nodes, e.From)
		if src.Unit == schemelib.NodeUnitAgent {
			outputs = run.NodeArtifacts
		}
		bound := map[string]string{}
		for key, role := range e.Bind {
			for _, a := range outputs {
				if a.Kind != schemelib.ArtifactKindNodeResult || a.Node != src.Name || a.Phase != e.From || a.Role != role || a.Name == "" || !json.Valid([]byte(a.Summary)) || a.Summary == "null" {
					continue
				}
				if src.Unit == schemelib.NodeUnitAgent && (AttemptID(*run) == "" || a.Attempt != AttemptID(*run)) {
					continue
				}
				if bound[key] != "" {
					return "", nil, fmt.Errorf("重复的交接输出 %s", role)
				}
				bound[key] = a.Name
			}
			if bound[key] == "" {
				return "", nil, fmt.Errorf("本次执行未返回 %s.%s", src.Name, role)
			}
		}
		return edge, bound, nil
	}
	if edge != EdgeAdvance {
		return "", nil, fmt.Errorf("相位 %s 未声明回执 %s", run.Phase, RedactSecrets(edge))
	}
	return decision, nil, nil
}

// Look only at the latest transition into this phase. A previous visit or
// a different producer with the same role must never supply this input.
func (r RunRecord) BoundInput(key string) (json.RawMessage, bool) {
	for i := len(r.History) - 1; i >= 0; i-- {
		h := r.History[i]
		// Returning from the failure sentinel resumes the same step, with
		// its original input bindings. Never search across a different visit.
		if h.On == EdgeRetryFailed && h.From == string(Failed) && h.To == r.Phase {
			for i > 0 && r.History[i-1].To == string(Failed) {
				i--
				if r.History[i].From != string(Failed) {
					break
				}
			}
			if r.History[i].From != r.Phase {
				break
			}
			continue
		}
		if h.To != r.Phase {
			break
		}
		if h.From == h.To {
			continue
		}
		name, ok := h.Bindings[key]
		if !ok {
			break
		}
		for j := len(r.NodeArtifacts) - 1; j >= 0; j-- {
			a := r.NodeArtifacts[j]
			if a.Kind == schemelib.ArtifactKindNodeResult && a.Phase == h.From && a.Name == name {
				return json.RawMessage(a.Summary), true
			}
		}
		return nil, true
	}
	return nil, false
}

func receiptKey(rec TriggerRecord) string {
	if rec.DedupKey != "" {
		return rec.DedupKey
	}
	return rec.EventID
}

func (r RunRecord) Consumed(rec TriggerRecord) bool {
	if key := receiptKey(rec); key != "" {
		for _, h := range r.History {
			if h.Receipt == key {
				return true
			}
		}
	}
	return false
}

func opsDispatch(r RunRecord) string {
	for i := len(r.History) - 1; i >= 0; i-- {
		h := r.History[i]
		if h.To != r.Phase {
			break
		}
		switch h.On {
		case EdgeOpsRun, EdgeOpsRetry, EdgePrerequisiteReady, EdgeManualResume:
			return h.At
		}
	}
	return ""
}

func matchesOps(r RunRecord, attempt *RunRecord, note, evidence string) bool {
	if attempt != nil {
		return attempt.Run > 0 && r.Run == attempt.Run && r.Phase == attempt.Phase && opsDispatch(r) != "" && opsDispatch(r) == opsDispatch(*attempt)
	}
	// Unaddressed compatibility callers supply no attempt identifier.
	for i := len(r.History) - 1; i >= 0; i-- {
		h := r.History[i]
		if h.On == EdgeOpsResume {
			return h.Note != note || h.Evidence != evidence
		}
	}
	return true
}

func DispatchID(run RunRecord) string {
	switch run.SuspendWhy {
	case SuspendOps:
		return opsDispatch(run)
	case SuspendNodeExecute:
		return lastNodeExecuteDispatch(run)
	default:
		return AttemptID(run)
	}
}

func (v SpecView) ValidateHandoffs() error {
	for _, edge := range v.Transitions {
		if err := validatePorts(v.Nodes, edge.From, edge.To, edge.Bind); err != nil {
			return err
		}
	}
	return nil
}
