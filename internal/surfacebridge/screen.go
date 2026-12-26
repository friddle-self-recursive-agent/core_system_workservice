package surfacebridge

import (
	"context"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
)

// ScreenSession is one viewer attachment to a screen (framed) surface.
type ScreenSession struct {
	bridge    *Bridge
	hc        *hostConn
	st        *serverStream
	surfaceID string
	mode      string
	closeOnce sync.Once
}

// OpenScreen validates the ticket, ensures the surface is open and opens a
// frames stream on its host.
func (b *Bridge) OpenScreen(ctx context.Context, surfaceID, ticket string) (*ScreenSession, error) {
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
	if s.Kind != surfaces.KindScreen {
		return nil, surfaces.Errorf("bad_request", "该界面不是屏幕类型")
	}
	hc := b.hostFor(s.Source.Connector, s.Source.Provider)
	if hc == nil {
		return nil, surfaces.Errorf("host_offline", "界面宿主不在线")
	}
	st, err := hc.allocateStream(surfaceID, "screen", info.Mode)
	if err != nil {
		return nil, err
	}
	f, err := controlFrame(st.id, ControlMessage{Type: "stream.open", Stream: st.id, SurfaceID: surfaceID, Profile: "frames"})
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
		return nil, surfaces.Errorf("timeout", "等待屏幕流就绪超时")
	case <-time.After(10 * time.Second):
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("timeout", "等待屏幕流就绪超时")
	case <-hc.closed:
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("host_offline", "界面宿主连接已断开")
	}
	return &ScreenSession{bridge: b, hc: hc, st: st, surfaceID: surfaceID, mode: info.Mode}, nil
}

// ReadFrame returns one complete screen frame payload.
func (s *ScreenSession) ReadFrame(ctx context.Context) ([]byte, error) {
	select {
	case chunk := <-s.st.out:
		return chunk, nil
	default:
	}
	select {
	case chunk := <-s.st.out:
		return chunk, nil
	case <-s.st.done:
		select {
		case chunk := <-s.st.out:
			return chunk, nil
		default:
		}
		return nil, context.Canceled
	case <-ctx.Done():
		return nil, ctx.Err()
	}
}

// SendInput sends semantic input events when the viewer holds control.
func (s *ScreenSession) SendInput(events []InputEvent) error {
	if len(events) == 0 {
		return nil
	}
	if s.mode != "control" {
		return ErrReadOnly
	}
	if s.bridge.mgr != nil {
		if cur, err := s.bridge.mgr.Get(s.surfaceID); err == nil {
			if cur.Control.Paused || (cur.Control.Mode != surfaces.ControlUser && cur.Control.Mode != surfaces.ControlShared) {
				return ErrReadOnly
			}
		}
	}
	f, err := controlFrame(s.st.id, ControlMessage{Type: "input", Stream: s.st.id, SurfaceID: s.surfaceID, Events: events})
	if err != nil {
		return err
	}
	if err := s.hc.write(f); err != nil {
		return ErrReadOnly
	}
	return nil
}

// Close detaches this viewer and closes its SBP stream.
func (s *ScreenSession) Close() {
	s.closeOnce.Do(func() {
		f, err := controlFrame(s.st.id, ControlMessage{Type: "stream.close", Stream: s.st.id, SurfaceID: s.surfaceID})
		if err == nil {
			_ = s.hc.write(f)
		}
		_ = s.hc.write(endFrame(s.st.id, "client_closed", ""))
		s.hc.removeStream(s.st.id)
		if s.bridge.mgr != nil {
			s.bridge.mgr.Detach(s.surfaceID)
		}
	})
}
