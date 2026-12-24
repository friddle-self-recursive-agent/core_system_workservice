package nodeexecute

import (
	"context"
	"encoding/json"
	"fmt"
	"slices"
	"strings"
)

const DesignLoop = "workflow-design-loop"

// The lifecycle worker supplies ownership, approval and terminal evidence.
// The verdict alone never grants permission to start a workflow.
type DesignEvidence struct {
	Checks    []string `json:"checks"`
	Passed    []string `json:"passed"`
	Failed    []string `json:"failed"`
	Verified  bool     `json:"verified"`
	CanRework bool     `json:"canRework"`
	Repairs   int      `json:"repairs"`
	Limit     int      `json:"maxRepairs"`
}

type DesignVerdict struct {
	Action  string   `json:"action"`
	Reason  string   `json:"reason"`
	Missing []string `json:"missing,omitempty"`
}

func CheckDesign(in DesignEvidence) DesignVerdict {
	hold := func(reason string) DesignVerdict { return DesignVerdict{Action: "hold", Reason: reason} }
	if len(in.Checks) == 0 || len(in.Checks) > 64 || in.Repairs < 0 || in.Limit < 0 || in.Limit > 10 {
		return hold("检查项或返工预算无效")
	}
	var missing []string
	for i, key := range in.Checks {
		if strings.TrimSpace(key) == "" || strings.TrimSpace(key) != key || len(key) > 128 || strings.ContainsAny(key, "\n\r\x00") || slices.Contains(in.Checks[:i], key) {
			return hold("验收编号为空、重复或无效")
		}
		if !slices.Contains(in.Passed, key) || slices.Contains(in.Failed, key) {
			missing = append(missing, key)
		}
	}
	if in.Verified && len(missing) == 0 && len(in.Failed) == 0 {
		return DesignVerdict{Action: "verified", Reason: "所有指定检查均有通过回执"}
	}
	out := DesignVerdict{Action: "hold", Reason: "验收证据不足", Missing: missing}
	for _, key := range missing {
		if !slices.Contains(in.Failed, key) || slices.Contains(in.Passed, key) {
			continue
		}
		switch {
		case !in.CanRework:
			out.Reason = "未满足安全返工条件"
		case in.Repairs >= in.Limit:
			out.Reason = "已达到自动返工上限"
		default:
			out.Action = "repair"
			out.Reason = "验收失败，返回开发并复验"
		}
		break
	}
	return out
}

func SimulateDesignLoop(ctx context.Context, _ string, raw json.RawMessage) (json.RawMessage, error) {
	var in DesignEvidence
	if err := json.Unmarshal(raw, &in); err != nil {
		return nil, err
	}
	db, meta, closeDB, err := simulation(ctx, "verification.sqlite")
	if err != nil {
		return nil, err
	}
	defer closeDB()
	if _, err = db.ExecContext(ctx, "CREATE TABLE evidence (id TEXT, passed INTEGER)"); err != nil {
		return nil, err
	}
	if len(in.Passed)+len(in.Failed) > 2048 {
		return nil, fmt.Errorf("验收样本过多")
	}
	for _, pass := range []bool{true, false} {
		keys := in.Failed
		if pass {
			keys = in.Passed
		}
		for _, key := range keys {
			if _, err = db.ExecContext(ctx, "INSERT INTO evidence VALUES (?,?)", key, pass); err != nil {
				return nil, err
			}
		}
	}
	rows, err := db.QueryContext(ctx, "SELECT DISTINCT id,passed FROM evidence")
	if err != nil {
		return nil, err
	}
	defer rows.Close()
	in.Passed, in.Failed = nil, nil
	for rows.Next() {
		var key string
		var pass bool
		if err := rows.Scan(&key, &pass); err != nil {
			return nil, err
		}
		if pass {
			in.Passed = append(in.Passed, key)
		} else {
			in.Failed = append(in.Failed, key)
		}
	}
	if err := rows.Err(); err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"decision": "advance", "result": CheckDesign(in), "sandbox": meta})
}
