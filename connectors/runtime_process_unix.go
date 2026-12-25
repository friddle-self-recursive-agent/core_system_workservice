//go:build unix

package connectors

import (
	"os"
	"os/exec"
	"path/filepath"
	"syscall"
	"time"
)

// Only non-interactive, per-invocation launchers get a private process group.
// Children inheriting a pipe would otherwise keep Wait / ReadAll blocked
// long after cancellation. Never signal a pid supplied by an agent.
func isolateRuntime(cmd *exec.Cmd) {
	cmd.SysProcAttr = &syscall.SysProcAttr{Setpgid: true}
	// The native supervisor handles TERM and removes its private container.
	if filepath.Base(cmd.Path) == "connectops-agent" {
		cmd.WaitDelay = 6 * time.Second
		cmd.Cancel = func() error { return cmd.Process.Signal(syscall.SIGTERM) }
		return
	}
	cmd.Cancel = func() error {
		err := syscall.Kill(-cmd.Process.Pid, syscall.SIGKILL)
		if err == syscall.ESRCH {
			return os.ErrProcessDone
		}
		return err
	}
}
