package main

import (
	"context"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// Each dispatch owns a distinct context, including concurrent retries on
// the same node. Ending one invocation must not unregister its successor.
type agentInvocation struct {
	run    int64
	cancel context.CancelFunc
}

func (b *agentCLIBridge) trackInvocation(run int64) (context.Context, func()) {
	ctx, cancel := context.WithCancel(context.Background())
	call := &agentInvocation{run, cancel}
	b.mu.Lock()
	if b.calls == nil {
		b.calls = make(map[*agentInvocation]struct{})
	}
	b.calls[call] = struct{}{}
	b.mu.Unlock()
	return ctx, func() {
		cancel()
		b.mu.Lock()
		delete(b.calls, call)
		b.mu.Unlock()
	}
}

// forgetRuns is called only after the run deletion commits. Do not wait on a
// login probe or a remote worker in the cleanup request.
func (b *agentCLIBridge) forgetRuns(ids map[int64]bool) {
	b.mu.Lock()
	var profiles []*cliLogin
	for call := range b.calls {
		if ids[call.run] {
			call.cancel()
			delete(b.calls, call)
		}
	}
	for k, p := range b.logins {
		if ids[p.run] {
			delete(b.logins, k)
			profiles = append(profiles, p)
		}
	}
	for k := range b.loginWaits {
		first, _, ok := strings.Cut(k, ":")
		if id, err := strconv.ParseInt(first, 10, 64); ok && err == nil && ids[id] {
			delete(b.loginWaits, k)
		}
	}
	b.mu.Unlock()
	for _, p := range profiles {
		go p.close()
	}
}

func runResourceCleanup(bridge *agentCLIBridge, cli *workflow.AgentCLISpawnLog, services *workflow.ServiceSpawnLog, memo *workflow.RunMemo) func(map[int64]bool) {
	return func(ids map[int64]bool) {
		if bridge != nil {
			bridge.forgetRuns(ids)
			bridge.local.wakeWorkspaceCleanup()
		}
		cli.ForgetRuns(ids)
		if services != nil {
			services.ForgetRuns(ids)
		}
		for id := range ids {
			memo.Drop(id)
		}
	}
}
