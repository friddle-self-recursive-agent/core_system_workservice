package surfacebridge

import (
	"context"
	"errors"
	"io"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
)

// TerminalSession is one browser attachment to a terminal surface.
type TerminalSession struct {
	bridge    *Bridge
	hc        *hostConn
	st        *serverStream
	surfaceID string
	mode      string
	closeOnce sync.Once
}

// OpenTerminal validates the ticket, ensures the surface is open, and opens a
// PTY stream on its host. Input is ignored for observe-mode tickets.
func (b *Bridge) OpenTerminal(ctx context.Context, surfaceID, ticket string, cols, rows int) (*TerminalSession, error) {
	info, err := b.mgr.ValidateTicket(ticket)
	if err != nil {
		return nil, err
	}
	if info.SurfaceID != surfaceID {
		return nil, surfaces.Errorf("permission_denied", "票据不属于该界面")
	}
	if err := b.EnsureOpen(ctx, surfaceID); err != nil {
		return nil, err
	}
	s, err := b.mgr.Get(surfaceID)
	if err != nil {
		return nil, err
	}
	if s.Kind != surfaces.KindTerminal {
		return nil, surfaces.Errorf("bad_request", "该界面不是终端类型")
	}
	hc := b.hostFor(s.Source.Connector, s.Source.Provider)
	if hc == nil {
		return nil, surfaces.Errorf("host_offline", "界面宿主不在线")
	}
	st, err := hc.allocateStream(surfaceID, "terminal", info.Mode)
	if err != nil {
		return nil, err
	}
	if cols <= 0 || cols > 500 {
		cols = 120
	}
	if rows <= 0 || rows > 200 {
		rows = 32
	}
	f, err := controlFrame(st.id, ControlMessage{Type: "stream.open", Stream: st.id, SurfaceID: surfaceID,
		Profile: "pty", Cols: cols, Rows: rows,
		Options: mustJSON(map[string]any{"cols": cols, "rows": rows})})
	if err == nil {
		err = hc.write(f)
	}
	if err != nil {
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("host_offline", "界面宿主连接已断开")
	}
	select {
	case msg := <-st.openWait:
		if msg.Type == "stream.rejected" {
			hc.removeStream(st.id)
			code := msg.Code
			if code == "" {
				code = "adapter_failed"
			}
			return nil, surfaces.Errorf(code, msg.Message)
		}
	case <-ctx.Done():
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("timeout", "等待终端流就绪超时")
	case <-time.After(10 * time.Second):
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("timeout", "等待终端流就绪超时")
	case <-hc.closed:
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("host_offline", "界面宿主连接已断开")
	}
	return &TerminalSession{bridge: b, hc: hc, st: st, surfaceID: surfaceID, mode: info.Mode}, nil
}

// Read returns PTY output bytes.
func (t *TerminalSession) Read(p []byte) (int, error) {
	t.st.mu.Lock()
	if len(t.st.pending) > 0 {
		n := copy(p, t.st.pending)
		t.st.pending = t.st.pending[n:]
		t.st.mu.Unlock()
		return n, nil
	}
	t.st.mu.Unlock()
	deliver := func(chunk []byte) (int, error) {
		n := copy(p, chunk)
		if n < len(chunk) {
			t.st.mu.Lock()
			t.st.pending = append(t.st.pending, chunk[n:]...)
			t.st.mu.Unlock()
		}
		return n, nil
	}
	select {
	case chunk := <-t.st.out:
		return deliver(chunk)
	default:
	}
	for {
		select {
		case chunk := <-t.st.out:
			return deliver(chunk)
		case <-t.st.done:
			select {
			case chunk := <-t.st.out:
				return deliver(chunk)
			default:
			}
			return 0, io.EOF
		}
	}
}

// ErrReadOnly is returned when an observer tries to send input.
var ErrReadOnly = errors.New("surface control mode is read-only")

// Write sends terminal input bytes.
func (t *TerminalSession) Write(p []byte) error {
	if t.mode != "control" {
		return ErrReadOnly
	}
	if t.bridge.mgr != nil {
		if s, err := t.bridge.mgr.Get(t.surfaceID); err == nil {
			if s.Control.Paused || (s.Control.Mode != surfaces.ControlUser && s.Control.Mode != surfaces.ControlShared) {
				return ErrReadOnly
			}
		}
	}
	payload := append([]byte(nil), p...)
	if err := t.hc.write(dataFrame(t.st.id, payload)); err != nil {
		return io.EOF
	}
	return nil
}

// Resize changes the PTY window size.
func (t *TerminalSession) Resize(cols, rows int) error {
	if cols <= 0 || rows <= 0 {
		return nil
	}
	f, err := controlFrame(t.st.id, ControlMessage{Type: "resize", Stream: t.st.id, SurfaceID: t.surfaceID,
		Cols: cols, Rows: rows})
	if err != nil {
		return err
	}
	return t.hc.write(f)
}

// Close detaches this viewer and closes its SBP stream.
func (t *TerminalSession) Close() {
	t.closeOnce.Do(func() {
		f, err := controlFrame(t.st.id, ControlMessage{Type: "stream.close", Stream: t.st.id, SurfaceID: t.surfaceID})
		if err == nil {
			_ = t.hc.write(f)
		}
		_ = t.hc.write(endFrame(t.st.id, "client_closed", ""))
		t.hc.removeStream(t.st.id)
		if t.bridge.mgr != nil {
			t.bridge.mgr.Detach(t.surfaceID)
		}
	})
}
