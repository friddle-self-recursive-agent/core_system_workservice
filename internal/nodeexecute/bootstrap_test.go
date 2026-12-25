package nodeexecute

import (
	"context"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"testing"
)

func TestBootstrapInitializesOnlyMissingDependencies(t *testing.T) {
	worker := filepath.Join(t.TempDir(), "worker")
	spec := BootstrapSpec{
		Checks: []BootstrapCheck{
			{Name: "shell", Command: "/bin/sh", Install: "exit 12"},
			{Name: "worker", Command: worker, Install: fmt.Sprintf("touch '%s'\nchmod 700 '%s'", worker, worker)},
		},
		Initializer: BootstrapAgent{AgentRef: "Agent/global/bootstrap", Connector: "connectops-codex", Prompt: "Check the report."},
	}
	shell := func(ctx context.Context, script string) ([]byte, error) {
		cmd := exec.CommandContext(ctx, "/bin/sh", "-s")
		cmd.Stdin = strings.NewReader(script)
		return cmd.Output()
	}
	if err := spec.Validate(); err != nil {
		t.Fatal(err)
	}
	probe, err := ProbeBootstrap(t.Context(), spec, shell)
	if err != nil || len(probe.Missing) != 1 || probe.Missing[0].Name != "worker" || !probe.Missing[0].CanInitialize {
		t.Fatalf("probe=%+v error=%v", probe, err)
	}
	final, err := InitializeBootstrap(t.Context(), spec, shell)
	if err != nil || len(final.Missing) != 0 {
		t.Fatalf("recheck=%+v error=%v", final, err)
	}
	info, err := os.Stat(worker)
	if err != nil || info.Mode().Perm() != 0o700 {
		t.Fatalf("initialized worker: %v, error=%v", info, err)
	}
}

func TestBootstrapRequiresCompleteProbeResponse(t *testing.T) {
	spec := BootstrapSpec{Checks: []BootstrapCheck{{Name: "worker", Command: "worker"}}}
	for _, output := range []string{"", "worker\n", "other\n_bootstrap_complete\n"} {
		_, err := ProbeBootstrap(t.Context(), spec, func(context.Context, string) ([]byte, error) {
			return []byte(output), nil
		})
		if err == nil {
			t.Fatalf("accepted incomplete or unrecognized probe response %q", output)
		}
	}
}

func TestProbeOnlyBootstrap(t *testing.T) {
	s := BootstrapSpec{Checks: []BootstrapCheck{{Name: "compiler", Command: "go"}}}
	if err := s.Validate(); err != nil {
		t.Fatal(err)
	}
	report, err := ProbeBootstrap(t.Context(), s, func(context.Context, string) ([]byte, error) { return []byte("compiler\n_bootstrap_complete\n"), nil })
	if err != nil || len(report.Missing) != 1 || report.Missing[0].CanInitialize {
		t.Fatalf("%+v %v", report, err)
	}
	s.Checks[0].Install = "exit 1"
	if s.Validate() == nil {
		t.Fatal("executable installer accepted without initializer")
	}
}
