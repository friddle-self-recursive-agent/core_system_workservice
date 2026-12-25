package main

import (
	"encoding/json"
	"fmt"
	"os"
	"path/filepath"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func TestAgentWorkspaceReuseAndDurableRelease(t *testing.T) {
	ctx := t.Context()
	tmp := t.TempDir()
	db := filepath.Join(tmp, "rt.db")
	open := func() runtimestore.Store {
		s, err := runtimestore.Open("sqlite", db)
		if err != nil {
			t.Fatal(err)
		}
		return s
	}
	s := open()
	bin := filepath.Join(tmp, "worker")
	repo := accountRepo{fixture: workFixture{"ConnectorOps/global/worker": fmt.Sprintf("{config: {binary: %q, runWorkspace: true}}", bin)}}
	r := connectorAgentRuntime{repo: repo, ops: &opsRunBridge{}, workspaces: s.(runtimestore.WorkspaceStore)}
	obj, err := repo.Get(ctx, "ConnectorOps", "global", "worker")
	if err != nil {
		t.Fatal(err)
	}
	cfg, err := parseConnectorAuthConfig(obj)
	if err != nil {
		t.Fatal(err)
	}
	node := workflow.NodeView{Name: "read", Connector: "worker", AgentRef: "Agent/global/a", Op: "reader-exec"}
	bind := func(id int64) workspaceOwner {
		raw, err := r.bindWorkspace(ctx, workflow.RunRecord{Run: id}, node, cfg, json.RawMessage(`{"auth":{"value":"fixture"}}`))
		var v struct {
			Owner workspaceOwner `json:"runWorkspace"`
		}
		if err != nil || json.Unmarshal(raw, &v) != nil || v.Owner.Run != id || !agentResumeKey.MatchString(v.Owner.Key) {
			t.Fatalf("missing owner: %v", err)
		}
		return v.Owner
	}
	for _, id := range []int64{17, 18} {
		if err = s.AppendRun(runtimestore.RunRow{Run: id, Status: "converged"}); err != nil {
			t.Fatal(err)
		}
	}
	first, other := bind(17), bind(18)
	if first != bind(17) || first.Key == other.Key {
		t.Fatal("reuse or isolation failed")
	}
	r.cleanWorkspaces(ctx)
	if first != bind(17) {
		t.Fatal("retired live workspace")
	}
	if _, err = s.DeleteRun(17); err != nil {
		t.Fatal(err)
	}
	r.cleanWorkspaces(ctx) // worker offline
	s.Close()
	s = open()
	defer s.Close()
	r.workspaces = s.(runtimestore.WorkspaceStore)
	if other != bind(18) {
		t.Fatal("lost reusable workspace on restart")
	}
	if _, err = r.bindWorkspace(ctx, workflow.RunRecord{Run: 17}, node, cfg, json.RawMessage("{}")); err == nil {
		t.Fatal("resurrected deleted workspace")
	}
	rows, err := r.workspaces.RetiredWorkspaces()
	if err != nil || len(rows) != 1 || rows[0].Handle != first.Key {
		t.Fatal("lost pending release", err)
	}
	ack := func(owner workspaceOwner) {
		reply, _ := json.Marshal(map[string]any{"ok": true, "result": map[string]any{"released": true, "runWorkspace": owner}})
		script := fmt.Sprintf("#!/bin/sh\n[ \"$1\" = release-run ] || exit 1\ncat > \"$0.last\"\nprintf '%%s' '%s'\n", reply)
		if err := os.WriteFile(bin, []byte(script), 0700); err != nil {
			t.Fatal(err)
		}
		r.cleanWorkspaces(ctx)
	}
	ack(other)
	if rows, err = r.workspaces.RetiredWorkspaces(); err != nil || len(rows) != 1 {
		t.Fatal("accepted wrong release")
	}
	ack(first)
	if rows, err = r.workspaces.RetiredWorkspaces(); err != nil || len(rows) != 0 {
		t.Fatal("missing release acknowledgement")
	}
	data, err := os.ReadFile(bin + ".last")
	var sent struct {
		Runtime map[string]workspaceOwner `json:"runtime"`
		Payload map[string]any            `json:"payload"`
	}
	if err != nil || json.Unmarshal(data, &sent) != nil || len(sent.Runtime) != 1 || sent.Runtime["runWorkspace"] != first || len(sent.Payload) != 0 {
		t.Fatal("unexpected release request")
	}
}
