// Package monitor exposes fixed read-only operations. The trusted workflow
// bridge supplies the run identity. Caller parameters cannot set destinations.
package monitor

import (
	"bytes"
	"context"
	_ "embed"
	"encoding/json"
	"errors"
	"os/exec"
)

//go:embed collect.py
var script string

type Finding struct {
	Environment string `json:"environment"`
	Namespace   string `json:"namespace"`
	Service     string `json:"service"`
	Rule        string `json:"rule"`
	Count       int    `json:"count"`
	Frame       string `json:"frame,omitempty"`
}
type Result struct {
	Summary    map[string]map[string]any `json:"summary"`
	Items      []Finding                 `json:"items,omitempty"`
	Events     []string                  `json:"events,omitempty"`
	Suppressed int                       `json:"suppressed,omitempty"`
}
type Connector struct {
	Binding func(context.Context, bool) ([]byte, error)
	Route   func(context.Context) ([]byte, error)
	Name    string
	Inspect func(context.Context, string) (Result, error)
}

func (c Connector) Type() string    { return "connectops-" + c.Name }
func (c Connector) Version() string { return "1.0.0" }
func (c Connector) Ops() []string {
	if c.Name == "kubernetes" && c.Binding != nil {
		ops := []string{"inspect", "check-test-binding", "restore-test-binding"}
		if c.Route != nil {
			ops = append(ops, "route-test-recovery")
		}
		return ops
	}
	return []string{"inspect"}
}
func (c Connector) Probe(context.Context) error {
	if c.Inspect == nil {
		return errors.New("monitor driver missing")
	}
	return nil
}
func (c Connector) Invoke(ctx context.Context, op string, params []byte) ([]byte, error) {
	var args map[string]any
	if json.Unmarshal(params, &args) != nil || len(args) != 0 {
		return nil, errors.New("monitor operations reject arguments")
	}
	if c.Name == "kubernetes" && c.Route != nil && op == "route-test-recovery" {
		return c.Route(ctx)
	}
	if c.Name == "kubernetes" && c.Binding != nil && (op == "check-test-binding" || op == "restore-test-binding") {
		return c.Binding(ctx, op == "restore-test-binding")
	}
	if op != "inspect" || c.Inspect == nil {
		return nil, errors.New("monitor requires inspect without arguments")
	}
	r, err := c.Inspect(ctx, c.Name)
	if err != nil {
		return nil, err
	}
	return json.Marshal(map[string]any{"decision": "advance", "result": r})
}
func Collect(ctx context.Context, configs map[string]json.RawMessage) (Result, error) {
	var result Result
	input, err := json.Marshal(configs)
	if err != nil || len(configs) == 0 {
		return result, errors.New("monitor bindings unavailable")
	}
	cmd := exec.CommandContext(ctx, "python3", "-I", "-c", script)
	cmd.Stdin = bytes.NewReader(input)
	raw, err := cmd.Output()
	if err != nil || json.Unmarshal(raw, &result) != nil || len(result.Summary) != len(configs) {
		return Result{}, errors.New("monitor could not collect scoped samples")
	}
	return result, nil
}
