package main

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/nodeexecute"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"os"
	"path/filepath"
	"testing"
)

func TestInitializerOperation(t *testing.T) {
	for _, tc := range []struct{ agent, ops, want string }{
		{"{}", "codex-exec", "codex-exec"},
		{"{runtime: opencode}", "opencode-exec, codex-exec", "opencode-exec"},
		{"{runtime: cursor, startup: {operation: cursor-exec}}", "cursor-exec", "cursor-exec"},
		{"{runtime: dsh}", "dsh-exec", "dsh-exec"},
		{"{runtime: codex}", "cursor-exec", ""},
		{"{runtime: opencode, startup: {cliRef: ConnectorOps/global/other}}", "opencode-exec", ""},
		{"{}", "opencode-exec, codex-exec", ""},
		{"{}", "install", ""},
	} {
		src := workFixture{"Agent/global/a": tc.agent, "ConnectorOps/global/worker": "{mode: cli, ops: [" + tc.ops + "]}"}
		op, err := initializerOperation(t.Context(), src, nodeexecute.BootstrapAgent{AgentRef: "Agent/global/a", Connector: "worker"})
		if op != tc.want || (err != nil) != (tc.want == "") {
			t.Fatalf("%+v op=%q err=%v", tc, op, err)
		}
	}
}
func TestProviderModelLimits(t *testing.T) {
	for _, tc := range []struct{ code, summary, want string }{
		{"", "model proxy HTTP 429", "rate-limited"}, {"", "model proxy HTTP 402", "quota-exhausted"},
		{"insufficient_quota", "model proxy HTTP 429", "quota-exhausted"}, {"max_output_tokens", "", "output-limit"},
		{"", "model proxy HTTP 401", "authorization-required"}, {"", "untrusted 429 quota", ""},
	} {
		if got := modelFailureReason(tc.code, tc.summary); got != tc.want {
			t.Fatal(tc, got)
		}
	}
}

func TestListModelsDoesNotAttachTaskCredentials(t *testing.T) {
	binary := filepath.Join(t.TempDir(), "models")
	const worker = `#!/bin/sh
set -eu
test "$1" = codex-models && test "$2" = --payload-file && test "$3" = -
body=$(cat)
case "$body" in
  *gitCredentials*|*kubeconfig*|*prompt*|*checkout*|*private-repo*) exit 2;;
esac
printf '%s' '{"ok":true,"result":{"models":["fresh","fresh","fake-authority","<invalid>"]}}'
`
	if err := os.WriteFile(binary, []byte(worker), 0700); err != nil {
		t.Fatal(err)
	}
	p := &repository.Object{Scope: "global", Kind: "Provider", Name: "account", Content: []byte("spec: {connector: ConnectorOps/global/c, auth: {scheme: codex-auth-file, secret: {source: 'secret:key'}}, config: {credentialFiles: {gitCredentials: 'secret:repo'}}}")}
	c := &repository.Object{Scope: "global", Kind: "ConnectorOps", Name: "c", Content: []byte("spec: {mode: cli, ops: [codex-models], config: {modelProvider: codex, modelProtocol: agent-models-v1, agentAuthScheme: codex-auth-file, chrootImage: worker, binary: '" + binary + "'}}")}
	r := connectorAgentRuntime{ops: &opsRunBridge{secrets: fakeResolver{vals: map[string]string{"secret:key": `{"fixture":"fake-authority"}`, "secret:repo": "private-repo"}}}}
	result := r.listModels(t.Context(), p, c, "codex")
	if result.Reason != "catalogue-ready" || len(result.Models) != 1 || result.Models[0] != "fresh" {
		t.Fatal(result)
	}
	if got := r.listModels(t.Context(), p, c, "cursor"); got.Reason != "missing-binding" {
		t.Fatal(got)
	}
}
