package connectors

import (
	"bytes"
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"os/exec"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionwire"
)

// InvokeCommandRuntime sends a private CLI envelope through an authorized process
// launcher such as a container runtime or SSH. Stderr never enters the run receipt.
func InvokeCommandRuntime(ctx context.Context, command string, args []string, op string, payload, runtime json.RawMessage) ([]byte, error) {
	return invokeWithSession(ctx, command, args, op, payload, runtime, nil)
}
func invokeWithSession(ctx context.Context, command string, args []string, op string, payload, runtime json.RawMessage, onSession func(string) error) ([]byte, error) {
	if len(payload) == 0 {
		payload = json.RawMessage(`{}`)
	}
	input, err := json.Marshal(struct {
		OpsEnvelope
		SessionEvents bool `json:"sessionEvents,omitempty"`
	}{OpsEnvelope{Op: op, Payload: payload, Runtime: runtime}, onSession != nil})
	if err != nil {
		return nil, errors.New("invalid runtime CLI envelope")
	}
	raw, err := readRuntimeCommand(ctx, command, args, input, onSession)
	if err != nil {
		return nil, err
	}
	if onSession != nil && !json.Valid(raw) {
		return nil, errors.New("invalid remote agent response")
	}
	return decodeResultEnvelope(raw, command+" runtime launcher")
}

func runRuntimeCommand(ctx context.Context, command string, args []string, input []byte) ([]byte, error) {
	return readRuntimeCommand(ctx, command, args, input, nil)
}
func readRuntimeCommand(ctx context.Context, command string, args []string, input []byte, onSession func(string) error) ([]byte, error) {
	cmd := exec.CommandContext(ctx, command, args...)
	isolateRuntime(cmd)
	cmd.Stdin = bytes.NewReader(input)
	cmd.Stderr = io.Discard
	out, err := cmd.StdoutPipe()
	if err != nil {
		return nil, err
	}
	if err := cmd.Start(); err != nil {
		return nil, fmt.Errorf("%s runtime launcher could not start: %w", command, err)
	}
	var raw []byte
	var readErr error
	if onSession == nil {
		raw, readErr = io.ReadAll(io.LimitReader(out, channelBodyMax+1))
	} else {
		raw, readErr = sessionwire.Read(out, channelBodyMax, onSession)
		if readErr != nil {
			_ = out.Close()
			_ = cmd.Cancel()
			_ = cmd.Wait()
			return nil, readErr
		}
	}
	_ = out.Close()
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return nil, ctx.Err()
		}
		return nil, fmt.Errorf("%s runtime launcher failed: %w", command, err)
	}
	if readErr != nil || len(raw) > channelBodyMax {
		return nil, errors.New("invalid runtime CLI response size")
	}
	return raw, nil
}
