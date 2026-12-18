package monitor

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os/exec"
	"regexp"
)

//go:embed binding_check.py
var bindingScript string

func RunBinding(ctx context.Context, cfg, broker json.RawMessage, apply bool) ([]byte, error) {
	data, err := json.Marshal(map[string]any{"cluster": cfg, "broker": broker, "apply": apply})
	if err != nil {
		return nil, errors.New("invalid binding input")
	}
	cmd := exec.CommandContext(ctx, "python3", "-I", "-c", bindingScript)
	cmd.Stdin = bytes.NewReader(data)
	out, err := cmd.Output()
	var result struct {
		Status        string `json:"status,omitempty"`
		Blocked       string `json:"blocked,omitempty"`
		Workload      string `json:"workload"`
		Keys          int    `json:"keys"`
		Before        int    `json:"before"`
		After         *int   `json:"after,omitempty"`
		Bound         bool   `json:"bound"`
		Changed       bool   `json:"changed"`
		ReadyReplicas int    `json:"readyReplicas,omitempty"`
	}
	if err != nil || json.Unmarshal(out, &result) != nil {
		return nil, errors.New("binding operation interrupted")
	}
	if regexp.MustCompile(`^[a-z-]{3,60}$`).MatchString(result.Blocked) {
		return nil, errors.New("test binding blocked: " + result.Blocked)
	}
	if result.Status != "validated" && result.Status != "already-bound" && result.Status != "listener-ready" {
		return nil, errors.New("unconfirmed binding")
	}
	return json.Marshal(map[string]any{"decision": "advance", "result": result})
}
