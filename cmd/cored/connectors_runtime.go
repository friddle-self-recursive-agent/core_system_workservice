package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// The run system comes from the controller, never a tool payload or a model.
type runtimeSystemKey struct{}

func withRunSystem(ctx context.Context, run workflow.RunRecord) context.Context {
	system := ""
	if run.RunRequest != nil {
		system = run.RunRequest.System
	}
	return context.WithValue(ctx, runtimeSystemKey{}, system)
}
func runtimeSystem(ctx context.Context) string {
	v, _ := ctx.Value(runtimeSystemKey{}).(string)
	return v
}
func providerAllowed(ctx context.Context, owner string) bool {
	return owner == "" || owner == "all" || owner == runtimeSystem(ctx)
}
func runtimeSecret(ctx context.Context, store secretResolver, ref string) (string, error) {
	if scoped, ok := store.(interface {
		ResolveForSystem(string, string) (string, error)
	}); ok {
		return scoped.ResolveForSystem(ref, runtimeSystem(ctx))
	}
	return store.Resolve(ref)
}

func invokeConnectorRuntime(ctx context.Context, repo repository.Repository, secrets secretResolver,
	config connectorAuthConfig, op string, payload, runtime json.RawMessage) ([]byte, error) {
	if config.Spec.Remote.Provider == "" {
		return config.cli.InvokeWithRuntime(ctx, op, payload, runtime)
	}
	channel, err := pinnedMachineRuntimeChannel(ctx, repo, secrets, config.Spec.Remote.Provider, config.cli.Binary, config.machineRevision)
	if err != nil {
		return nil, err
	}
	channel.OnSession, _ = ctx.Value(sessionNoticeKey{}).(func(string) error)
	return channel.InvokeWithRuntime(ctx, op, payload, runtime)
}

func machineRuntimeChannel(ctx context.Context, repo repository.Repository, secrets secretResolver,
	provider, binary string) (*connectors.SSHCLIChannel, error) {
	return pinnedMachineRuntimeChannel(ctx, repo, secrets, provider, binary, 0)
}
func pinnedMachineRuntimeChannel(ctx context.Context, repo repository.Repository, secrets secretResolver, provider, binary string, revision int64) (*connectors.SSHCLIChannel, error) {
	if repo == nil || secrets == nil {
		return nil, fmt.Errorf("ConnectorOps machine Provider 或秘密库缺席")
	}
	name := globalProviderName(provider)
	if name == "" {
		return nil, fmt.Errorf("ConnectorOps machine 需要全局 Provider 引用")
	}
	obj, err := repo.Get(ctx, schemelib.KindProvider, "global", name)
	if err != nil || obj == nil || revision != 0 && obj.ResourceVersion != revision {
		return nil, fmt.Errorf("ConnectorOps machine Provider 不可读或版本不符")
	}
	decl, ok := scheme.ParseProviderMachineDecl(obj.Content)
	if !ok || decl.Subtype != scheme.ProviderSubtypeMachine {
		return nil, fmt.Errorf("ConnectorOps remote 需要 type=machine 的 Provider")
	}
	endpoint, err := scheme.ParseSSHEndpoint(decl.Endpoint)
	if err != nil || endpoint.User == "" {
		return nil, fmt.Errorf("ConnectorOps machine 需要带账号的 SSH 地址")
	}
	spec := scheme.SpecOfYAMLDoc(obj.Content)
	if owner, present := spec[schemelib.ProviderFieldSystem]; present {
		if system, ok := owner.(string); !ok || !providerAllowed(ctx, system) {
			return nil, fmt.Errorf("执行机不属于当前系统")
		}
	}
	settings, _ := spec[schemelib.ProviderFieldConfig].(map[string]any)
	hostKeyRef, _ := settings["knownHostsSecretRef"].(string)
	if !strings.HasPrefix(decl.Auth.SecretRef, "secret:") || !strings.HasPrefix(hostKeyRef, "secret:") {
		return nil, fmt.Errorf("ConnectorOps machine 需要 SSH 身份与已固定主机公钥的 Secret 引用")
	}
	key, err := runtimeSecret(ctx, secrets, decl.Auth.SecretRef)
	if err != nil || strings.TrimSpace(key) == "" {
		return nil, fmt.Errorf("ConnectorOps machine SSH 身份不可用")
	}
	hosts, err := runtimeSecret(ctx, secrets, hostKeyRef)
	if err != nil || strings.TrimSpace(hosts) == "" {
		return nil, fmt.Errorf("ConnectorOps machine SSH 主机公钥不可用")
	}
	return &connectors.SSHCLIChannel{
		Host: endpoint.Host, Port: endpoint.Port, User: endpoint.User, Binary: binary,
		PrivateKey: key, KnownHosts: hosts,
	}, nil
}
