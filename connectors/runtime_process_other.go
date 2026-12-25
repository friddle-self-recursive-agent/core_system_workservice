//go:build !unix

package connectors

import (
	"os/exec"
	"time"
)

func isolateRuntime(cmd *exec.Cmd) { cmd.WaitDelay = time.Second }
