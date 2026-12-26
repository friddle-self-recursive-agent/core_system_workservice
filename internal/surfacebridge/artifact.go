package surfacebridge

import (
	"context"
	"errors"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
)

// Artifact fetches a document/model artifact from a file-backed surface. The
// returned Body streams the artifact bytes from SBP frames.
func (b *Bridge) Artifact(ctx context.Context, surfaceID, ticket, path string) (*ProxyResponse, error) {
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
	if s.Kind != surfaces.KindDocument && s.Kind != surfaces.KindModel {
		return nil, surfaces.Errorf("bad_request", "该界面不是文档或模型类型")
	}
	hc := b.hostFor(s.Source.Connector, s.Source.Provider)
	if hc == nil {
		return nil, surfaces.Errorf("host_offline", "界面宿主不在线")
	}
	st, err := hc.allocateStream(surfaceID, "artifact", info.Mode)
	if err != nil {
		return nil, err
	}
	f, err := controlFrame(st.id, ControlMessage{Type: "artifact.req", Stream: st.id, SurfaceID: surfaceID, Path: path})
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
			return nil, surfaces.Errorf("adapter_failed", "界面宿主返回了无效文件响应")
		}
		body := &proxyBody{bridge: b, hc: hc, st: st}
		return &ProxyResponse{Status: ev.resp.Status, Headers: HeaderFromList(ev.resp.Headers), Body: body}, nil
	case <-ctx.Done():
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("timeout", "等待界面文件超时")
	case <-time.After(60 * time.Second):
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("timeout", "等待界面文件超时")
	case <-hc.closed:
		hc.removeStream(st.id)
		return nil, surfaces.Errorf("host_offline", "界面宿主连接已断开")
	}
}
