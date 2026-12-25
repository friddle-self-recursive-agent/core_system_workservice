package main

import (
	"bufio"
	"bytes"
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"fmt"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionwire"
	"io"
	"os"
	"os/exec"
	"os/signal"
	"path/filepath"
	"regexp"
	"strings"
	"syscall"
	"time"
)

var (
	imageName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/@-]{0,255}$`)
	resumeKey = regexp.MustCompile(`^[a-f0-9]{24}$`)
)

type invocation struct {
	SessionEvents bool   `json:"sessionEvents,omitempty"`
	Op            string `json:"op"`
	Payload       struct {
		ResumeKey string `json:"resumeKey"`
		SessionID string `json:"sessionId"`
		Columns   int    `json:"columns"`
		Rows      int    `json:"rows"`
	} `json:"payload"`
	Runtime struct {
		Owner *workspaceOwner `json:"runWorkspace,omitempty"`
		Image string          `json:"image"`
	} `json:"runtime"`
}

func main() {
	if len(os.Args) != 4 || os.Args[2] != "--payload-file" || os.Args[3] != "-" {
		fmt.Fprintln(os.Stderr, "usage: connectops-agent OP --payload-file -")
		os.Exit(2)
	}
	ctx, stop := signal.NotifyContext(context.Background(), os.Interrupt, syscall.SIGTERM, syscall.SIGHUP)
	defer stop()
	go watchReply(ctx, stop)
	if err := run(ctx, os.Args[1], os.Stdin, os.Stdout); err != nil {
		if strings.HasSuffix(os.Args[1], "-resume") {
			fmt.Fprintln(os.Stdout, err)
		} else {
			_ = json.NewEncoder(os.Stdout).Encode(map[string]any{"ok": false, "error": err.Error()})
		}
	}
}

func run(ctx context.Context, op string, in io.Reader, out io.Writer) error {
	if op == "release-run" {
		return releaseRun(in, out)
	}
	backend, action, _ := strings.Cut(op, "-")
	switch backend {
	case "opencode", "pi", "claude", "codex", "cursor":
	default:
		return errors.New("unknown agent ConnectOps operation")
	}
	switch action {
	case "models":
		if backend != "codex" && backend != "cursor" && backend != "opencode" {
			return errors.New("unsupported model list")
		}
	case "prompt", "exec", "resume", "waiting-input", "reply":
	default:
		return errors.New("unknown agent ConnectOps operation")
	}

	const limit = 1 << 20
	reader := bufio.NewReaderSize(in, limit+1)
	var raw []byte
	var err error
	switch action {
	case "resume":
		raw, err = reader.ReadSlice('\n')
	case "waiting-input", "reply":
		raw, err = io.ReadAll(io.LimitReader(reader, limit+1))
		if err == nil && !json.Valid(raw) {
			err = errors.New("invalid agent ConnectOps request")
		}
	default:
		raw, err = io.ReadAll(io.LimitReader(reader, limit+1))
	}
	var request invocation
	if err != nil || len(raw) > limit || json.Unmarshal(raw, &request) != nil || request.Op != op {
		return errors.New("invalid agent ConnectOps request")
	}
	// waiting-input / reply 是问询上报/回粮 op——不需要 runtime image，也不落任何容器。
	if action == "waiting-input" || action == "reply" {
		return forwardQuestion(ctx, action, op, raw, out)
	}
	if !imageName.MatchString(request.Runtime.Image) {
		return errors.New("agent ConnectOps runtime image is not configured")
	}
	if os.Getuid() == 0 {
		return errors.New("agent ConnectOps requires a non-root host user")
	}

	home, err := os.UserHomeDir()
	if err != nil {
		return errors.New("agent worker home is unavailable")
	}
	random := make([]byte, 12)
	if _, err := rand.Read(random); err != nil {
		return errors.New("could not allocate an agent session")
	}
	key := hex.EncodeToString(random)
	name := "connectops-agent-" + key
	duration := 14 * time.Minute
	if action == "models" {
		duration = 22 * time.Second
	}
	if action == "resume" {
		key = request.Payload.ResumeKey
		duration = 30 * time.Minute
	}
	if !resumeKey.MatchString(key) {
		return errors.New("invalid agent resume reference")
	}
	ctx, cancel := context.WithTimeout(ctx, duration)
	defer cancel()
	if owner := request.Runtime.Owner; owner != nil {
		if action != "exec" && action != "prompt" || createOwnedSession(home, *owner) != nil {
			return errors.New("could not allocate run workspace")
		}
		key = owner.Key
	}
	root := filepath.Join(sessionDirectory(home), key)
	state := filepath.Join(root, "state")
	workspace := filepath.Join(root, "workspace")
	readonly := action == "prompt" || action == "models"
	if action == "resume" {
		meta := filepath.Join(state, "resume.json")
		info, err := os.Lstat(meta)
		if err != nil || !info.Mode().IsRegular() || info.Size() > 16<<10 {
			return errors.New("the agent's saved session is unavailable on this worker")
		}
		var saved struct {
			Backend   string `json:"backend"`
			SessionID string `json:"sessionId"`
			Readonly  bool   `json:"readonly"`
		}
		data, err := os.ReadFile(meta)
		if err != nil || json.Unmarshal(data, &saved) != nil || saved.Backend != backend ||
			saved.SessionID == "" || saved.SessionID != request.Payload.SessionID {
			return errors.New("the agent's saved session does not match the request")
		}
		readonly = saved.Readonly
	} else {
		for _, dir := range []string{state, workspace} {
			if err := os.MkdirAll(dir, 0o700); err != nil {
				return errors.New("could not allocate agent session storage")
			}
		}
		defer func() {
			if _, err := os.Stat(filepath.Join(state, "resume.json")); err != nil {
				_ = os.RemoveAll(root)
			}
		}()
	}
	lock, err := os.OpenFile(filepath.Join(root, "lock"), os.O_CREATE|os.O_RDWR, 0o600)
	if err != nil {
		return errors.New("the agent session lock is unavailable")
	}
	defer lock.Close()
	if err := syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB); err != nil {
		return errors.New("this agent session is already open")
	}

	args := []string{"run", "--rm", "--init", "--name", name, "--pull=never", "--interactive",
		"--read-only", "--cap-drop=ALL", "--security-opt=no-new-privileges", "--user", "node", "--network", "bridge",
		"--pids-limit", "256", "--memory", "1536m", "--cpus", "2",
		"--tmpfs", "/tmp:rw,nosuid,nodev,mode=1777,size=256m",
		"--mount", "type=bind,src=" + state + ",dst=/session",
		"--mount", "type=bind,src=" + workspace + ",dst=/workspace"}
	if readonly {
		args[len(args)-1] += ",readonly"
	}
	entry := []string{"--entrypoint", "node", request.Runtime.Image, "/opt/connectops-agent/session.mjs", op, key}
	defer func() {
		cleanup, stop := context.WithTimeout(context.Background(), 5*time.Second)
		defer stop()
		_ = exec.CommandContext(cleanup, "docker", "rm", "-f", name).Run()
	}()
	if action == "resume" {
		return terminal(ctx, cancel, request, args, entry, raw, reader, out)
	}

	var notice func(string) error
	if request.SessionEvents && (action == "exec" || action == "prompt") {
		entry = append(entry, "--session-events")
		notice = sessionwire.Forward(out)
	}
	cmd := exec.CommandContext(ctx, "docker", append(args, entry...)...)
	cmd.Stdin = bytes.NewReader(raw)
	stdout, err := cmd.StdoutPipe()
	if err != nil {
		return errors.New("cannot open agent response")
	}
	if err = cmd.Start(); err != nil {
		return errors.New("cannot start agent container")
	}
	reply, readErr := sessionwire.Read(stdout, 512<<10, notice)
	_ = stdout.Close()
	if readErr != nil {
		cancel()
	}
	if err := cmd.Wait(); err != nil {
		if ctx.Err() != nil {
			return ctx.Err()
		}
		return errors.New("agent session container exited unexpectedly")
	}
	if readErr != nil || !json.Valid(reply) {
		return errors.New("agent session returned an invalid receipt")
	}
	_, err = out.Write(reply)
	return err
}

func terminal(ctx context.Context, cancel context.CancelFunc, req invocation, args, entry []string, raw []byte, in io.Reader, out io.Writer) error {
	file, err := os.CreateTemp("", "connectops-resume-")
	if err != nil {
		return errors.New("could not stage the agent terminal request")
	}
	defer os.Remove(file.Name())
	_, writeErr := file.Write(raw)
	if err := file.Close(); err != nil || writeErr != nil {
		return errors.New("could not stage the agent terminal request")
	}
	cols := max(40, min(req.Payload.Columns, 240))
	rows := max(12, min(req.Payload.Rows, 80))
	args = append(args, "--tty", "--env", "TERM=xterm-256color",
		"--mount", "type=bind,src="+file.Name()+",dst=/run/connectops-request.json,readonly")
	tokens := append([]string{"docker"}, append(args, entry...)...)
	for i, token := range tokens {
		tokens[i] = "'" + strings.ReplaceAll(token, "'", "'\\''") + "'"
	}
	command := fmt.Sprintf("stty -echo rows %d cols %d; exec %s", rows, cols, strings.Join(tokens, " "))
	cmd := exec.CommandContext(ctx, "script", "-qefc", command, "/dev/null")
	cmd.Stdout = out
	stdin, err := cmd.StdinPipe()
	if err != nil {
		return errors.New("could not connect the agent terminal")
	}
	if err := cmd.Start(); err != nil {
		return errors.New("could not start the agent terminal")
	}
	go func() {
		_, _ = io.Copy(stdin, in)
		_ = stdin.Close()
		cancel()
	}()
	if err := cmd.Wait(); err != nil && ctx.Err() == nil {
		return errors.New("the agent terminal exited with an error")
	}
	return nil
}
