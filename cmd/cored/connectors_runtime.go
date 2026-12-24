package main

import (
	"context"
	"encoding/json"
	"fmt"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func invokeConnectorRuntime(ctx context.Context, repo repository.Repository, secrets secretResolver,
	config connectorAuthConfig, op string, payload, runtime json.RawMessage) ([]byte, error) {
	if config.Spec.Remote.Provider == "" {
		return config.cli.InvokeWithRuntime(ctx, op, payload, runtime)
	}
	channel, err := machineRuntimeChannel(ctx, repo, secrets, config.Spec.Remote.Provider, config.cli.Binary)
	if err != nil {
		return nil, err
	}
	channel.OnSession, _ = ctx.Value(sessionNoticeKey{}).(func(string) error)
	return channel.InvokeWithRuntime(ctx, op, payload, runtime)
}

func machineRuntimeChannel(ctx context.Context, repo repository.Repository, secrets secretResolver,
	provider, binary string) (*connectors.SSHCLIChannel, error) {
	if repo == nil || secrets == nil {
		return nil, fmt.Errorf("ConnectorOps machine Provider 或秘密库缺席")
	}
	name := globalProviderName(provider)
	if name == "" {
		return nil, fmt.Errorf("ConnectorOps machine 需要全局 Provider 引用")
	}
	obj, err := repo.Get(ctx, schemelib.KindProvider, "global", name)
	if err != nil {
		return nil, fmt.Errorf("ConnectorOps machine Provider 不可读")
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
	settings, _ := spec[schemelib.ProviderFieldConfig].(map[string]any)
	hostKeyRef, _ := settings["knownHostsSecretRef"].(string)
	if !strings.HasPrefix(decl.Auth.SecretRef, "secret:") || !strings.HasPrefix(hostKeyRef, "secret:") {
		return nil, fmt.Errorf("ConnectorOps machine 需要 SSH 身份与已固定主机公钥的 Secret 引用")
	}
	key, err := secrets.Resolve(decl.Auth.SecretRef)
	if err != nil || strings.TrimSpace(key) == "" {
		return nil, fmt.Errorf("ConnectorOps machine SSH 身份不可用")
	}
	hosts, err := secrets.Resolve(hostKeyRef)
	if err != nil || strings.TrimSpace(hosts) == "" {
		return nil, fmt.Errorf("ConnectorOps machine SSH 主机公钥不可用")
	}
	return &connectors.SSHCLIChannel{
		Host: endpoint.Host, Port: endpoint.Port, User: endpoint.User, Binary: binary,
		PrivateKey: key, KnownHosts: hosts,
	}, nil
}
