package surfacebridge

import (
	"context"
	"errors"
	"io"
	"net/http"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
)

// WSProxyResponse is a raw WebSocket tunnel to a web surface target.
type WSProxyResponse struct {
	Status  int
	Headers http.Header
	Conn    io.ReadWriteCloser
}

type wsTunnel struct {
	bridge *Bridge
	hc     *hostConn
	st     *serverStream
	once   sync.Once
}

func (t *wsTunnel) Read(p []byte) (int, error) {
	next := func() (httpEvent, bool) {
		select {
		case ev := <-t.st.events:
			return ev, true
		default:
		}
		select {
		case ev := <-t.st.events:
			return ev, true
		case <-t.st.done:
			select {
			case ev := <-t.st.events:
				return ev, true
			default:
			}
			return httpEvent{}, false
		case <-t.hc.closed:
			return httpEvent{}, false
		}
	}
	for {
		ev, ok := next()
		if !ok {
			return 0, io.EOF
		}
		if len(ev.data) > 0 {
			return copy(p, ev.data), nil
		}
		if ev.end != nil {
			if ev.end.Code != "" && ev.end.Code != "eof" {
				return 0, errors.New(ev.end.Message)
			}
			return 0, io.EOF
		}
		if ev.err != nil {
			return 0, ev.err
		}
	}
}

func (t *wsTunnel) Write(p []byte) (int, error) {
	if err := t.hc.write(dataFrame(t.st.id, append([]byte(nil), p...))); err != nil {
		return 0, err
	}
	return len(p), nil
}

func (t *wsTunnel) Close() error {
	t.once.Do(func() {
		f, err := controlFrame(t.st.id, ControlMessage{Type: "stream.close", Stream: t.st.id})
		if err == nil {
			_ = t.hc.write(f)
		}
		t.hc.removeStream(t.st.id)
	})
	return nil
}

// ProxyWS forwards a browser WebSocket upgrade to the web surface's local
// target over a raw SBP stream. Upgrade/Connection/Sec-WebSocket headers are
// preserved; Host and Accept-Encoding are rewritten by the host adapter.
func (b *Bridge) ProxyWS(ctx context.Context, surfaceID, ticket string, req ProxyRequest) (*WSProxyResponse, error) {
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
	if s.Kind != surfaces.KindWeb {
		return nil, surfaces.Errorf("bad_request", "该界面不支持 WebSocket 代理")
	}
	hc := b.hostFor(s.Source.Connector, s.Source.Provider)
	if hc == nil {
		return nil, surfaces.Errorf("host_offline", "界面宿主不在线")
	}
	st, err := hc.allocateStream(surfaceID, "ws", info.Mode)
	if err != nil {
		return nil, err
	}
	headers := map[string][]string{}
	for k, vs := range req.Headers {
		if strings.EqualFold(k, "Host") || strings.EqualFold(k, "Accept-Encoding") ||
			strings.EqualFold(k, "Proxy-Authorization") || strings.EqualFold(k, "Proxy-Connection") {
			continue
		}
		headers[k] = append([]string(nil), vs...)
	}
	f, err := controlFrame(st.id, ControlMessage{Type: "ws.open", Stream: st.id, SurfaceID: surfaceID,
		Path: req.Path, Headers: headers})
	if err == nil {
		err = hc.write(f)
	}
	if err != nil {
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("host_offline", "界面宿主连接已断开")
	}
	select {
	case ev := <-st.events:
		if ev.err != nil {
			hc.removeStream(st.id)
			code := "adapter_failed"
			var se *surfaces.Error
			if errors.As(ev.err, &se) && se.Code != "" {
				code = se.Code
			}
			return nil, surfaces.Errorf(code, ev.err.Error())
		}
		if ev.resp == nil {
			hc.removeStream(st.id)
			return nil, surfaces.Errorf("adapter_failed", "界面宿主返回了无效 WebSocket 响应")
		}
		tunnel := &wsTunnel{bridge: b, hc: hc, st: st}
		return &WSProxyResponse{Status: ev.resp.Status, Headers: HeaderFromList(ev.resp.Headers), Conn: tunnel}, nil
	case <-ctx.Done():
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("timeout", "等待 WebSocket 升级超时")
	case <-time.After(30 * time.Second):
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("timeout", "等待 WebSocket 升级超时")
	case <-hc.closed:
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("host_offline", "界面宿主连接已断开")
	}
}
