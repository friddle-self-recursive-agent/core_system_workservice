package main

import (
	"context"
	"encoding/json"
	"errors"
	"io"
	"os"
	"path/filepath"
	"syscall"
	"time"

	"golang.org/x/sys/unix"
)

type workspaceOwner struct {
	Run int64  `json:"run"`
	Key string `json:"key"`
}

func (o workspaceOwner) valid() bool { return o.Run > 0 && resumeKey.MatchString(o.Key) }

func sessionDirectory(home string) string {
	return filepath.Join(home, ".local/share/core-system/agent-sessions")
}

func createOwnedSession(home string, o workspaceOwner) error {
	if !o.valid() {
		return errors.New("invalid workspace owner")
	}
	parent := sessionDirectory(home)
	if err := os.MkdirAll(parent, 0700); err != nil {
		return err
	}
	if info, err := os.Lstat(parent); err != nil || !info.IsDir() {
		return errors.New("invalid session parent")
	}
	root := filepath.Join(parent, o.Key)
	// Never adopt a prior session, including an unmarked legacy directory.
	if err := os.Mkdir(root, 0700); err != nil {
		return err
	}
	raw, _ := json.Marshal(o)
	if err := os.WriteFile(filepath.Join(root, "owner.json"), raw, 0600); err != nil {
		_ = os.Remove(root)
		return err
	}
	return nil
}

// The ownership marker, outside both container mounts, and the existing
// exclusive terminal lock are mandatory. A busy session is retried by cored.
func releaseOwnedSession(home string, o workspaceOwner) error {
	if !o.valid() {
		return errors.New("invalid workspace owner")
	}
	parent := sessionDirectory(home)
	if info, err := os.Lstat(parent); os.IsNotExist(err) {
		return nil
	} else if err != nil || !info.IsDir() {
		return errors.New("invalid session parent")
	}
	root := filepath.Join(parent, o.Key)
	if info, err := os.Lstat(root); os.IsNotExist(err) {
		return nil
	} else if err != nil || !info.IsDir() {
		return errors.New("invalid session root")
	}
	lock, err := os.OpenFile(filepath.Join(root, "lock"), os.O_RDWR|syscall.O_NOFOLLOW, 0600)
	if err != nil {
		return errors.New("session lock unavailable")
	}
	defer lock.Close()
	if syscall.Flock(int(lock.Fd()), syscall.LOCK_EX|syscall.LOCK_NB) != nil {
		return errors.New("session busy")
	}
	path := filepath.Join(root, "owner.json")
	if info, err := os.Lstat(path); err != nil || !info.Mode().IsRegular() || info.Size() > 256 {
		return errors.New("missing owner")
	}
	raw, err := os.ReadFile(path)
	var saved workspaceOwner
	if err != nil || json.Unmarshal(raw, &saved) != nil || saved != o {
		return errors.New("workspace owner mismatch")
	}
	return os.RemoveAll(root)
}

func releaseRun(in io.Reader, out io.Writer) error {
	var packet struct {
		Op      string         `json:"op"`
		Payload map[string]any `json:"payload"`
		Runtime struct {
			Owner workspaceOwner `json:"runWorkspace"`
		} `json:"runtime"`
	}
	decoder := json.NewDecoder(io.LimitReader(in, 4096))
	decoder.DisallowUnknownFields()
	if decoder.Decode(&packet) != nil || decoder.Decode(new(any)) != io.EOF || packet.Op != "release-run" || len(packet.Payload) != 0 || !packet.Runtime.Owner.valid() {
		return errors.New("invalid workspace release")
	}
	home, err := os.UserHomeDir()
	if err != nil || os.Getuid() == 0 {
		return errors.New("agent worker home unavailable")
	}
	if err := releaseOwnedSession(home, packet.Runtime.Owner); err != nil {
		return err
	}
	return json.NewEncoder(out).Encode(map[string]any{"ok": true, "result": map[string]any{"released": true, "runWorkspace": packet.Runtime.Owner}})
}

// SSH closes stdin right after sending the request. Its reply pipe remains
// open through model waits, while signals alone may not cross the transport.
func watchReply(ctx context.Context, cancel context.CancelFunc) {
	tick := time.NewTicker(250 * time.Millisecond)
	defer tick.Stop()
	fds := []unix.PollFd{{Fd: int32(os.Stdout.Fd())}}
	for {
		select {
		case <-ctx.Done():
			return
		case <-tick.C:
			if n, _ := unix.Poll(fds, 0); n > 0 && fds[0].Revents&(unix.POLLHUP|unix.POLLERR|unix.POLLNVAL) != 0 {
				cancel()
				return
			}
		}
	}
}
