package main

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"path/filepath"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// A release can only go back to the connector and machine that created the
// workspace. The machine can be a pool override, so pin it separately.
type workspaceBinding struct {
	Connector, Machine, System string
	Revision, MachineRevision  int64
}
type workspaceOwner struct {
	Run int64  `json:"run"`
	Key string `json:"key"`
}

func (r *connectorAgentRuntime) bindWorkspace(ctx context.Context, run workflow.RunRecord, node workflow.NodeView, config connectorAuthConfig, private json.RawMessage) (json.RawMessage, error) {
	native := filepath.Base(config.settings.Binary) == "connectops-agent"
	enabled, declared := config.Spec.Config["runWorkspace"].(bool)
	if !declared {
		enabled = native
	}
	if !enabled || r.workspaces == nil || run.Run <= 0 {
		return private, nil
	}
	binding := workspaceBinding{Connector: node.Connector, Revision: config.revision, Machine: config.Spec.Remote.Provider, System: runtimeSystem(ctx)}
	if binding.Machine != "" {
		obj, err := r.repo.Get(ctx, schemelib.KindProvider, "global", globalProviderName(binding.Machine))
		if err != nil || obj == nil {
			return nil, errors.New("无法确认任务工作区执行机")
		}
		binding.MachineRevision = obj.ResourceVersion
	}
	raw, _ := json.Marshal(binding)
	salt := ""
	// Native terminal references are immutable per dispatch. Multiple native
	// sessions can be resumed independently until their common Run is removed.
	if native {
		salt = rand.Text()
	}
	identity, _ := json.Marshal([]string{string(raw), node.AgentRef, node.Name, node.Op, salt})
	target := sha256.Sum256(identity)
	w, err := r.workspaces.ReserveWorkspace(run.Run, hex.EncodeToString(target[:]), string(raw))
	if err != nil {
		return nil, errors.New("无法登记任务工作区")
	}
	var env map[string]json.RawMessage
	if json.Unmarshal(private, &env) != nil || env == nil {
		return nil, errors.New("任务工作区缺少运行配置")
	}
	env["runWorkspace"], _ = json.Marshal(workspaceOwner{w.Run, w.Handle})
	return json.Marshal(env)
}

func (r *connectorAgentRuntime) wakeWorkspaceCleanup() {
	if r == nil || r.workspaceWake == nil {
		return
	}
	select {
	case r.workspaceWake <- struct{}{}:
	default:
	}
}

func (r *connectorAgentRuntime) releaseWorkspace(ctx context.Context, w runtimestore.RunWorkspace) error {
	var binding workspaceBinding
	if json.Unmarshal([]byte(w.Binding), &binding) != nil || binding.Connector == "" || !agentResumeKey.MatchString(w.Handle) || w.Run <= 0 {
		return errors.New("invalid binding")
	}
	ctx = context.WithValue(ctx, runtimeSystemKey{}, binding.System)
	obj, err := r.repo.Get(ctx, schemelib.KindConnectorOps, "global", binding.Connector)
	if err != nil || obj == nil || obj.ResourceVersion != binding.Revision {
		return errors.New("connector changed")
	}
	config, err := parseConnectorAuthConfig(obj)
	if err != nil || config.cli == nil {
		return errors.New("connector unavailable")
	}
	config.Spec.Remote.Provider = binding.Machine
	if binding.Machine != "" {
		machine, err := r.repo.Get(ctx, schemelib.KindProvider, "global", globalProviderName(binding.Machine))
		if err != nil || machine == nil || machine.ResourceVersion != binding.MachineRevision {
			return errors.New("machine changed")
		}
	}
	// Do not resolve or forward model credentials, tools or the prompt.
	owner := workspaceOwner{w.Run, w.Handle}
	envelope, _ := json.Marshal(map[string]any{"runWorkspace": owner})
	raw, err := invokeConnectorRuntime(ctx, r.repo, r.ops.secrets, config, "release-run", nil, envelope)
	var ack struct {
		Released bool           `json:"released"`
		Owner    workspaceOwner `json:"runWorkspace"`
	}
	if err != nil || json.Unmarshal(raw, &ack) != nil || !ack.Released || ack.Owner != owner {
		return errors.New("release not confirmed")
	}
	return r.workspaces.AcknowledgeWorkspace(w)
}

// Deleted run markers double as a durable outbox. A busy worker, lost reply
// or restart must never turn a cleanup request into a permanent leak.
func (r *connectorAgentRuntime) cleanWorkspaces(ctx context.Context) {
	rows, err := r.workspaces.RetiredWorkspaces()
	if err != nil {
		fmt.Fprintln(os.Stderr, "cored: 待清理任务工作区查询失败")
		return
	}
	var wg sync.WaitGroup
	defer wg.Wait()
	slots := make(chan struct{}, 4)
	for _, w := range rows {
		select {
		case slots <- struct{}{}:
		case <-ctx.Done():
			return
		}
		wg.Go(func() {
			defer func() { <-slots }()
			attempt, cancel := context.WithTimeout(ctx, 10*time.Second)
			defer cancel()
			if err := r.releaseWorkspace(attempt, w); err != nil && ctx.Err() == nil {
				fmt.Fprintf(os.Stderr, "cored: run %d 专属工作区尚未释放，将重试\n", w.Run)
			}
		})
	}
}

func (r *connectorAgentRuntime) monitorWorkspaces(ctx context.Context) {
	if r == nil || r.workspaces == nil {
		return
	}
	ticker := time.NewTicker(time.Minute)
	defer ticker.Stop()
	// A canceled child may need a moment to drop its lock. One short retry
	// coalesces bursts, then offline workers fall back to the regular sweep.
	var retry <-chan time.Time
	for {
		r.cleanWorkspaces(ctx)
		select {
		case <-ctx.Done():
			return
		case <-ticker.C:
		case <-r.workspaceWake:
			if retry == nil {
				retry = time.After(time.Second)
			}
		case <-retry:
			retry = nil
		}
	}
}
