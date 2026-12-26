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

// ProxyRequest is an HTTP request forwarded to a web surface.
type ProxyRequest struct {
	Method  string
	Path    string
	Headers map[string][]string
	Body    io.Reader
}

// ProxyResponse is the streamed response from a web surface.
type ProxyResponse struct {
	Status  int
	Headers http.Header
	Body    io.ReadCloser
}

type proxyBody struct {
	bridge *Bridge
	hc     *hostConn
	st     *serverStream
	once   sync.Once
}

func (p *proxyBody) nextEvent() (httpEvent, bool) {
	// Always drain queued events before honoring stream closure: END and
	// removeStream can race so the final DATA chunk must not be dropped.
	select {
	case ev := <-p.st.events:
		return ev, true
	default:
	}
	select {
	case ev := <-p.st.events:
		return ev, true
	case <-p.st.done:
		select {
		case ev := <-p.st.events:
			return ev, true
		default:
		}
		return httpEvent{}, false
	}
}

func (p *proxyBody) Read(b []byte) (int, error) {
	for {
		ev, ok := p.nextEvent()
		if !ok {
			return 0, io.EOF
		}
		if len(ev.data) > 0 {
			return copy(b, ev.data), nil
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

func (p *proxyBody) Close() error {
	p.once.Do(func() {
		f, err := controlFrame(p.st.id, ControlMessage{Type: "stream.close", Stream: p.st.id})
		if err == nil {
			_ = p.hc.write(f)
		}
		p.hc.removeStream(p.st.id)
	})
	return nil
}

// Proxy forwards one HTTP request to a web surface and returns its response.
func (b *Bridge) Proxy(ctx context.Context, surfaceID, ticket string, req ProxyRequest) (*ProxyResponse, error) {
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
		return nil, surfaces.Errorf("bad_request", "该界面不支持 HTTP 代理")
	}
	hc := b.hostFor(s.Source.Connector, s.Source.Provider)
	if hc == nil {
		return nil, surfaces.Errorf("host_offline", "界面宿主不在线")
	}
	st, err := hc.allocateStream(surfaceID, "http", info.Mode)
	if err != nil {
		return nil, err
	}
	headers := map[string][]string{}
	for k, vs := range req.Headers {
		if IsHopHeader(k) || strings.EqualFold(k, "Host") || strings.EqualFold(k, "Accept-Encoding") {
			continue
		}
		headers[k] = append([]string(nil), vs...)
	}
	f, err := controlFrame(st.id, ControlMessage{Type: "http.req", Stream: st.id, SurfaceID: surfaceID,
		Method: req.Method, Path: req.Path, Headers: headers})
	if err == nil {
		err = hc.write(f)
	}
	if err == nil {
		go func() {
			if req.Body != nil {
				buf := make([]byte, 32*1024)
				for {
					n, rerr := req.Body.Read(buf)
					if n > 0 {
						if werr := hc.write(dataFrame(st.id, append([]byte(nil), buf[:n]...))); werr != nil {
							break
						}
					}
					if rerr != nil {
						break
					}
				}
			}
			_ = hc.write(endFrame(st.id, "eof", ""))
		}()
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
			return nil, surfaces.Errorf("adapter_failed", "界面宿主返回了无效响应")
		}
		body := &proxyBody{bridge: b, hc: hc, st: st}
		return &ProxyResponse{Status: ev.resp.Status, Headers: HeaderFromList(ev.resp.Headers), Body: body}, nil
	case <-ctx.Done():
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("timeout", "等待界面响应超时")
	case <-time.After(60 * time.Second):
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("timeout", "等待界面响应超时")
	case <-hc.closed:
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("host_offline", "界面宿主连接已断开")
	}
}
