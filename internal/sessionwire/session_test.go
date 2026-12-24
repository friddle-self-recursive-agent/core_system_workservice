package sessionwire

import (
	"errors"
	"io"
	"strings"
	"testing"
	"time"
)

func TestSessionBeforeExit(t *testing.T) {
	r, w := io.Pipe()
	defer r.Close()
	defer w.Close()
	observed := make(chan string, 1)
	done := make(chan error, 1)
	go func() {
		raw, err := Read(r, 50, func(id string) error { observed <- id; return nil })
		if string(raw) != "{}" {
			err = errors.New("missing final envelope")
		}
		done <- err
	}()
	go func() { _ = Forward(w)("demo-123") }()
	select {
	case id := <-observed:
		if id != "demo-123" {
			t.Fatal(id)
		}
	case <-time.After(3 * time.Second):
		t.Fatal("session buffered until exit")
	}
	_, _ = io.WriteString(w, "{}")
	w.Close()
	if err := <-done; err != nil {
		t.Fatal(err)
	}
}
func TestNoticesBounded(t *testing.T) {
	for _, bad := range []string{"\x1e{}\n{}", "\x1e{\"sessionId\":\"../x\"}\n{}", "\x1e" + strings.Repeat("A", 1024), strings.Repeat("x", 21)} {
		if _, err := Read(strings.NewReader(bad), 20, func(string) error { return nil }); err == nil {
			t.Fatal("invalid stream accepted")
		}
	}
	raw, err := Read(strings.NewReader("{}"), 2, nil)
	if err != nil || string(raw) != "{}" {
		t.Fatal(err)
	}
}
