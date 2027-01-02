package main

import (
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestMachineAuthOnlyForRemoteScopedWorker(t *testing.T) {
	const ref = "ConnectorOps/global/docs"
	const provider = "Provider/global/check"
	const agent = "Agent/global/verify"
	f := workFixture{
		ref:      "{mode: cli, remote: {provider: worker}, ops: [verify], config: {binary: /bin/false, agentAuthScheme: machine}}",
		provider: "{connector: ConnectorOps/global/docs, system: demo, auth: {scheme: machine}}",
		agent:    "{defaultProvider: Provider/global/check}",
	}
	r := connectorAgentRuntime{repo: accountRepo{fixture: f}, ops: &opsRunBridge{secrets: fakeResolver{}}}
	node := workflow.NodeView{AgentRef: agent, Connector: "docs", AgentWorkRef: "AgentWorkScheme/global/test", SchemeVersions: map[string]int64{agent: 1, provider: 1, "Provider/global/worker": 2}}
	ctx := withRunSystem(t.Context(), workflow.RunRecord{RunRequest: &workflow.RunRequest{System: "demo"}})
	_, _, private, files, err := r.prepareRuntime(ctx, node, modelRoute{})
	if err != nil || len(private)+len(files) != 0 {
		t.Fatal(err)
	}
	if _, _, _, _, err = r.prepareRuntime(t.Context(), node, modelRoute{}); err == nil {
		t.Fatal("missing system")
	}
	for ref, bad := range map[string]string{
		ref:      "{mode: cli, ops: [verify], config: {binary: /bin/false, agentAuthScheme: machine}}",
		provider: "{connector: ConnectorOps/global/docs, system: demo, auth: {scheme: machine, secret: {source: 'secret:test'}}}",
		agent:    "{defaultProvider: Provider/global/check, remote: {provider: substitute}}",
	} {
		prev := f[ref]
		f[ref] = bad
		if _, _, _, _, err = r.prepareRuntime(ctx, node, modelRoute{}); err == nil {
			t.Fatal(ref)
		}
		f[ref] = prev
	}
}
