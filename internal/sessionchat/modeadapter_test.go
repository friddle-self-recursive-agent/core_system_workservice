package sessionchat

import (
	"context"
	"os"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
)

type modeObjects map[string][]*repository.Object

func (o modeObjects) List(_ context.Context, kind, scope string) ([]*repository.Object, error) {
	if kind != "ChatMode" {
		return nil, repository.ErrNotRegistered
	}
	return o[scope], nil
}

func modeObject(name, spec string) *repository.Object {
	return &repository.Object{Name: name, Content: []byte("spec:\n  " + strings.ReplaceAll(spec, "\n", "\n  "))}
}

func TestModeAdapterScopeAndLiveRemoval(t *testing.T) {
	ctx := context.Background()
	objects := modeObjects{
		"global": {modeObject("docs", "mode: doc-edit\nenable: false")},
		"sales":  {modeObject("task", "mode: task\nenable: true\nroute: fixed\ncapabilities: {doc-edit: true}")},
	}
	adapter := ModeAdapter{Objects: objects}
	global, err := adapter.Resolve(ctx, "")
	if err != nil || global.Fixed != "" || global.Gate("", CapabilityDocEdit) {
		t.Fatalf("global=%+v err=%v", global, err)
	}
	scoped, err := adapter.Resolve(ctx, "sales")
	if err != nil || scoped.Fixed != ModeTask || !scoped.Gate("", CapabilityDocEdit) ||
		!scoped.Gate(ModeTask, CapabilityTaskCreate) || scoped.Gate(ModeDirect, CapabilityCredentialInput) {
		t.Fatalf("sales=%+v err=%v", scoped, err)
	}
	if prompt := scoped.prompt(); !strings.Contains(prompt, "固定") || strings.Contains(prompt, ModeTalk) {
		t.Fatalf("unexpected fixed-mode prompt %q", prompt)
	}
	other, err := adapter.Resolve(ctx, "support")
	if err != nil || other.Fixed != "" || other.Gate("", CapabilityDocEdit) {
		t.Fatalf("support=%+v err=%v", other, err)
	}

	objects["global"] = append(objects["global"], modeObject("talk-package", "mode: talk\nenable: true\nroute: fixed"))
	installed, err := adapter.Resolve(ctx, "")
	if err != nil || installed.Fixed != ModeTalk || installed.Gate("", CapabilityTaskCreate) {
		t.Fatalf("installed=%+v err=%v", installed, err)
	}
	delete(objects, "global")
	removed, err := adapter.Resolve(ctx, "")
	if err != nil || removed.Fixed != "" || !removed.Gate(ModeDocEdit, CapabilityDocEdit) {
		t.Fatalf("removed=%+v err=%v", removed, err)
	}
}

func TestTalkPackageTracksObjectLifecycle(t *testing.T) {
	data, err := os.ReadFile("../setup/default_scheme.yaml")
	if err != nil {
		t.Fatal(err)
	}
	sch, err := scheme.Load(data)
	if err != nil {
		t.Fatal(err)
	}
	repo, err := repository.OpenSQLite("", sch, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	t.Cleanup(func() { _ = repo.Close() })

	raw, err := os.ReadFile("../../docs/chat-modes/talk/mode.yaml")
	if err != nil {
		t.Fatal(err)
	}
	ctx := context.Background()
	adapter := ModeAdapter{Objects: repo}
	obj := &repository.Object{Kind: "ChatMode", Scope: "global", Name: "chat-mode-talk", Content: raw}
	rv, _, err := repo.Write(ctx, obj, "test", "")
	if err != nil {
		t.Fatal(err)
	}
	if _, err := repo.Get(ctx, obj.Kind, obj.Scope, obj.Name); err != nil {
		t.Fatal(err)
	}
	mode, err := adapter.Resolve(ctx, "global")
	if err != nil || mode.Fixed != ModeTalk || mode.Gate("", CapabilityDocEdit) {
		t.Fatalf("installed=%+v err=%v", mode, err)
	}
	if _, err := repo.Delete(obj.Kind, obj.Scope, obj.Name, rv, "test", ""); err != nil {
		t.Fatal(err)
	}
	mode, err = adapter.Resolve(ctx, "global")
	if err != nil || mode.Fixed != "" || !mode.Gate("", CapabilityDocEdit) {
		t.Fatalf("uninstalled=%+v err=%v", mode, err)
	}
}
