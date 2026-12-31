package surfacebridge

import (
	"context"
	"errors"
	"fmt"
	"io"
	"log"
	"net/http"
	"os"
	"strings"
	"sync"
)

// HostConfig configures one Host Bridge.
type HostConfig struct {
	HostID    string
	Connector string
	Provider  string
	Revision  int64
	Adapters  []Adapter
	Limits    Limits
}

// Host is the execution-host side of SBP. It owns local runtime surfaces
// (PTY/processes, local HTTP targets) and translates their native I/O into SBP
// control/data frames. It has no policy authority: all admission and control
// decisions arrive from the Surface Bridge.
type Host struct {
	cfg HostConfig

	mu       sync.Mutex
	conn     FrameConn
	writeMu  sync.Mutex
	ctx      context.Context
	surfaces map[string]*hostSurface
	streams  map[uint16]*hostStream
	adapters []Adapter
}

type hostSurface struct {
	id         string
	kind       string
	adapter    AdapterInfo
	runtime    HostSurface
	streams    map[uint16]*hostStream
	pump       sync.Once
	screenPump sync.Once
}

type hostStream struct {
	id        uint16
	surfaceID string
	profile   string
	bodyW     *io.PipeWriter
	ws        io.ReadWriteCloser
}

// NewHost builds a Host Bridge core.
func NewHost(cfg HostConfig) *Host {
	if cfg.Limits.MaxSurfaces <= 0 {
		cfg.Limits.MaxSurfaces = 8
	}
	if cfg.Limits.MaxStreams <= 0 {
		cfg.Limits.MaxStreams = 64
	}
	if cfg.Limits.MaxFrameBytes <= 0 {
		cfg.Limits.MaxFrameBytes = MaxFrameBytes
	}
	return &Host{
		cfg: cfg, adapters: append([]Adapter(nil), cfg.Adapters...),
		surfaces: map[string]*hostSurface{}, streams: map[uint16]*hostStream{},
	}
}

// Adapters returns the adapter metadata advertised in hello.
func (h *Host) Adapters() []AdapterInfo {
	out := make([]AdapterInfo, 0, len(h.adapters))
	for _, a := range h.adapters {
		out = append(out, a.Info())
	}
	return out
}

// Run performs the hello handshake and serves SBP until the connection or ctx ends.
func (h *Host) Run(ctx context.Context, conn FrameConn) error {
	h.mu.Lock()
	h.conn = conn
	h.ctx = ctx
	h.mu.Unlock()
	defer func() {
		h.mu.Lock()
		for _, s := range h.surfaces {
			_ = s.runtime.Close()
		}
		h.surfaces = map[string]*hostSurface{}
		h.streams = map[uint16]*hostStream{}
		h.mu.Unlock()
		_ = conn.Close()
	}()
	hello := Hello{
		Type: "hello", Protocol: Protocol,
		Host:     HostInfo{HostID: h.cfg.HostID, Connector: h.cfg.Connector, Provider: h.cfg.Provider, Revision: h.cfg.Revision},
		Adapters: h.Adapters(), Limits: h.cfg.Limits,
	}
	frame, err := jsonFrame(FrameHello, hello)
	if err != nil {
		return err
	}
	if err := h.send(frame); err != nil {
		return err
	}
	for {
		f, err := conn.ReadFrame()
		if err != nil {
			if errors.Is(err, io.EOF) || ctx.Err() != nil {
				return nil
			}
			return err
		}
		if os.Getenv("CORE_DEBUG_SURFACE_INPUT") != "" {
			log.Printf("surface-bridge frame in type=%d stream=%d len=%d", f.Type, f.StreamID, len(f.Payload))
		}
		switch f.Type {
		case FrameHello, FrameHelloAck, FramePing, FramePong:
			if f.Type == FramePing {
				_ = h.send(Frame{Type: FramePong, Payload: f.Payload})
			}
		case FrameControl:
			h.handleControl(f)
		case FrameData:
			h.handleData(f)
		case FrameEnd:
			h.handleEnd(f)
		}
	}
}

func (h *Host) send(f Frame) error {
	h.mu.Lock()
	conn := h.conn
	h.mu.Unlock()
	if conn == nil {
		return errors.New("host bridge not connected")
	}
	h.writeMu.Lock()
	defer h.writeMu.Unlock()
	return conn.WriteFrame(f)
}

func (h *Host) sendControl(streamID uint16, msg ControlMessage) {
	f, err := controlFrame(streamID, msg)
	if err == nil {
		_ = h.send(f)
	}
}

func (h *Host) handleControl(f Frame) {
	msg, err := parseControl(f.Payload)
	if err != nil {
		return
	}
	sid := f.StreamID
	if sid == 0 {
		sid = msg.Stream
	}
	switch msg.Type {
	case "surface.open":
		h.openSurface(msg)
	case "surface.close":
		h.closeSurface(msg.SurfaceID)
	case "stream.open":
		h.openStream(sid, msg)
	case "stream.close":
		h.closeStream(sid)
	case "http.req":
		h.handleHTTPRequest(sid, msg)
	case "input":
		h.handleInput(msg)
	case "ws.open":
		h.handleWSRequest(sid, msg)
	case "artifact.req":
		h.handleArtifactRequest(sid, msg)
	case "resize":
		h.resize(msg, sid)
	case "ping":
		h.sendControl(0, ControlMessage{Type: "pong"})
	case "flow":
		// Credit accounting is advisory in v1: stream open advertises a generous
		// window and senders pause only when the OS transport applies backpressure.
	}
}

func (h *Host) openSurface(msg ControlMessage) {
	h.mu.Lock()
	adapter := h.findAdapter(msg.Kind, msg.Adapter)
	h.mu.Unlock()
	if adapter == nil {
		h.sendControl(0, ControlMessage{Type: "surface.error", SurfaceID: msg.SurfaceID, Code: "unsupported_kind",
			Message: "宿主未加载该界面类型适配器"})
		return
	}
	info := adapter.Info()
	if msg.SurfaceID == "" {
		h.sendControl(0, ControlMessage{Type: "surface.error", Code: "bad_request", Message: "surface.open 缺少 surfaceId"})
		return
	}
	h.mu.Lock()
	if len(h.surfaces) >= h.cfg.Limits.MaxSurfaces {
		h.mu.Unlock()
		h.sendControl(0, ControlMessage{Type: "surface.error", SurfaceID: msg.SurfaceID, Code: "busy", Message: "宿主活动界面数量已达上限"})
		return
	}
	h.mu.Unlock()
	rt, err := adapter.Open(h.ctx, msg.SurfaceID, msg.Request)
	if err != nil {
		h.sendControl(0, ControlMessage{Type: "surface.error", SurfaceID: msg.SurfaceID, Code: "adapter_failed", Message: err.Error()})
		return
	}
	hs := &hostSurface{id: msg.SurfaceID, kind: info.Kind, adapter: info, runtime: rt, streams: map[uint16]*hostStream{}}
	h.mu.Lock()
	if old, ok := h.surfaces[msg.SurfaceID]; ok {
		_ = old.runtime.Close()
	}
	h.surfaces[msg.SurfaceID] = hs
	h.mu.Unlock()
	h.sendControl(0, ControlMessage{Type: "surface.ready", SurfaceID: msg.SurfaceID,
		Meta: rt.Meta(), Capabilities: rt.Capabilities()})
}

func (h *Host) findAdapter(kind, adapter string) Adapter {
	for _, a := range h.adapters {
		info := a.Info()
		if info.Kind != kind {
			continue
		}
		if adapter == "" || info.Adapter == adapter {
			return a
		}
	}
	return nil
}

func (h *Host) closeSurface(surfaceID string) {
	h.mu.Lock()
	hs := h.surfaces[surfaceID]
	if hs != nil {
		for id := range hs.streams {
			delete(h.streams, id)
		}
		delete(h.surfaces, surfaceID)
	}
	h.mu.Unlock()
	if hs == nil {
		return
	}
	_ = hs.runtime.Close()
	h.sendControl(0, ControlMessage{Type: "surface.closed", SurfaceID: surfaceID, Code: "closed"})
}

func (h *Host) openStream(streamID uint16, msg ControlMessage) {
	if streamID == 0 {
		streamID = msg.Stream
	}
	h.mu.Lock()
	hs := h.surfaces[msg.SurfaceID]
	if hs == nil {
		h.mu.Unlock()
		h.sendControl(streamID, ControlMessage{Type: "stream.rejected", Stream: streamID, SurfaceID: msg.SurfaceID,
			Code: "not_found", Message: "界面未打开"})
		return
	}
	if len(h.streams) >= h.cfg.Limits.MaxStreams {
		h.mu.Unlock()
		h.sendControl(streamID, ControlMessage{Type: "stream.rejected", Stream: streamID, SurfaceID: msg.SurfaceID,
			Code: "busy", Message: "宿主流数量已达上限"})
		return
	}
	profile := ""
	want := strings.TrimSpace(msg.Profile)
	for _, p := range hs.adapter.Profiles {
		if want == "" || p == want {
			if p == "pty" || p == "frames" {
				profile = p
				break
			}
		}
	}
	if profile == "" {
		h.mu.Unlock()
		h.sendControl(streamID, ControlMessage{Type: "stream.rejected", Stream: streamID, SurfaceID: msg.SurfaceID,
			Code: "unsupported_profile", Message: "该界面不支持该流协议"})
		return
	}
	st := &hostStream{id: streamID, surfaceID: msg.SurfaceID, profile: profile}
	hs.streams[streamID] = st
	h.streams[streamID] = st
	h.mu.Unlock()
	if profile == "pty" {
		if msg.Cols > 0 && msg.Rows > 0 {
			_ = hs.runtime.Resize(msg.Cols, msg.Rows)
		}
		h.sendControl(streamID, ControlMessage{Type: "stream.opened", Stream: streamID, SurfaceID: msg.SurfaceID, Profile: "pty"})
		hs.pump.Do(func() { go h.pumpPTY(hs) })
		return
	}
	h.sendControl(streamID, ControlMessage{Type: "stream.opened", Stream: streamID, SurfaceID: msg.SurfaceID, Profile: "frames"})
	hs.screenPump.Do(func() { go h.pumpScreen(hs) })
}

func (h *Host) pumpPTY(hs *hostSurface) {
	buf := make([]byte, 32*1024)
	for {
		n, err := hs.runtime.Read(buf)
		if n > 0 {
			chunk := append([]byte(nil), buf[:n]...)
			h.mu.Lock()
			ids := make([]uint16, 0, len(hs.streams))
			for id := range hs.streams {
				ids = append(ids, id)
			}
			h.mu.Unlock()
			for _, id := range ids {
				_ = h.send(dataFrame(id, chunk))
			}
		}
		if err != nil {
			h.mu.Lock()
			ids := make([]uint16, 0, len(hs.streams))
			for id := range hs.streams {
				ids = append(ids, id)
			}
			for id := range hs.streams {
				delete(h.streams, id)
			}
			hs.streams = map[uint16]*hostStream{}
			h.mu.Unlock()
			for _, id := range ids {
				_ = h.send(endFrame(id, "exited", "进程已退出"))
			}
			h.sendControl(0, ControlMessage{Type: "surface.event", SurfaceID: hs.id, Name: "process-exited"})
			return
		}
	}
}

func (h *Host) pumpScreen(hs *hostSurface) {
	ctx := h.ctx
	if ctx == nil {
		ctx = context.Background()
	}
	for {
		frame, err := hs.runtime.NextFrame(ctx)
		if err != nil {
			h.mu.Lock()
			ids := make([]uint16, 0, len(hs.streams))
			for id := range hs.streams {
				ids = append(ids, id)
			}
			for id := range hs.streams {
				delete(h.streams, id)
			}
			hs.streams = map[uint16]*hostStream{}
			h.mu.Unlock()
			for _, id := range ids {
				_ = h.send(endFrame(id, "screen_stopped", "屏幕采集结束"))
			}
			h.sendControl(0, ControlMessage{Type: "surface.event", SurfaceID: hs.id, Name: "screen-stopped"})
			return
		}
		h.mu.Lock()
		ids := make([]uint16, 0, len(hs.streams))
		for id := range hs.streams {
			ids = append(ids, id)
		}
		h.mu.Unlock()
		for _, id := range ids {
			_ = h.send(dataFrame(id, frame))
		}
	}
}

func (h *Host) handleHTTPRequest(streamID uint16, msg ControlMessage) {
	if streamID == 0 {
		streamID = msg.Stream
	}
	h.mu.Lock()
	hs := h.surfaces[msg.SurfaceID]
	if hs == nil {
		h.mu.Unlock()
		h.sendControl(streamID, ControlMessage{Type: "stream.rejected", Stream: streamID, SurfaceID: msg.SurfaceID,
			Code: "not_found", Message: "界面未打开"})
		return
	}
	supported := false
	for _, p := range hs.adapter.Profiles {
		if p == "http" {
			supported = true
		}
	}
	if !supported {
		h.mu.Unlock()
		h.sendControl(streamID, ControlMessage{Type: "stream.rejected", Stream: streamID, SurfaceID: msg.SurfaceID,
			Code: "unsupported_profile", Message: "该界面不支持 HTTP 代理"})
		return
	}
	pr, pw := io.Pipe()
	st := &hostStream{id: streamID, surfaceID: msg.SurfaceID, profile: "http", bodyW: pw}
	h.streams[streamID] = st
	h.mu.Unlock()
	go func() {
		defer pr.Close()
		ctx := h.ctx
		if ctx == nil {
			ctx = context.Background()
		}
		resp, err := hs.runtime.HTTP(ctx, HTTPRequest{Method: msg.Method, Path: msg.Path, Headers: HeaderFromList(msg.Headers)}, pr)
		if err != nil {
			_ = pw.CloseWithError(err)
			h.sendControl(streamID, ControlMessage{Type: "stream.rejected", Stream: streamID, SurfaceID: msg.SurfaceID,
				Code: "adapter_failed", Message: err.Error()})
			h.finishStream(streamID)
			return
		}
		h.sendControl(streamID, ControlMessage{Type: "http.resp", Stream: streamID, SurfaceID: msg.SurfaceID,
			Status: resp.Status, Headers: HeaderList(resp.Headers)})
		buf := make([]byte, 32*1024)
		for {
			n, rerr := resp.Body.Read(buf)
			if n > 0 {
				_ = h.send(dataFrame(streamID, append([]byte(nil), buf[:n]...)))
			}
			if rerr != nil {
				_ = resp.Body.Close()
				if rerr == io.EOF {
					_ = h.send(endFrame(streamID, "eof", ""))
				} else {
					_ = h.send(endFrame(streamID, "stream_error", rerr.Error()))
				}
				h.finishStream(streamID)
				return
			}
		}
	}()
}

func (h *Host) handleInput(msg ControlMessage) {
	h.mu.Lock()
	hs := h.surfaces[msg.SurfaceID]
	h.mu.Unlock()
	if hs == nil || len(msg.Events) == 0 {
		return
	}
	if os.Getenv("CORE_DEBUG_SURFACE_INPUT") != "" {
		kinds := make([]string, 0, len(msg.Events))
		for _, ev := range msg.Events {
			if ev.Type == "command" {
				kinds = append(kinds, "command:"+ev.Code)
			} else {
				kinds = append(kinds, ev.Type)
			}
		}
		log.Printf("surface-bridge input surface=%s events=%v", msg.SurfaceID, kinds)
	}
	_ = hs.runtime.Input(msg.Events)
}

func (h *Host) handleWSRequest(streamID uint16, msg ControlMessage) {
	if streamID == 0 {
		streamID = msg.Stream
	}
	h.mu.Lock()
	hs := h.surfaces[msg.SurfaceID]
	if hs == nil {
		h.mu.Unlock()
		h.sendControl(streamID, ControlMessage{Type: "stream.rejected", Stream: streamID, SurfaceID: msg.SurfaceID,
			Code: "not_found", Message: "界面未打开"})
		return
	}
	supported := false
	for _, p := range hs.adapter.Profiles {
		if p == "http" || p == "ws" {
			supported = true
		}
	}
	if !supported {
		h.mu.Unlock()
		h.sendControl(streamID, ControlMessage{Type: "stream.rejected", Stream: streamID, SurfaceID: msg.SurfaceID,
			Code: "unsupported_profile", Message: "该界面不支持 WebSocket 代理"})
		return
	}
	h.mu.Unlock()
	up, err := hs.runtime.WS(h.ctx, HTTPRequest{Method: http.MethodGet, Path: msg.Path, Headers: HeaderFromList(msg.Headers)})
	if err != nil {
		h.sendControl(streamID, ControlMessage{Type: "stream.rejected", Stream: streamID, SurfaceID: msg.SurfaceID,
			Code: "adapter_failed", Message: err.Error()})
		return
	}
	h.sendControl(streamID, ControlMessage{Type: "ws.opened", Stream: streamID, SurfaceID: msg.SurfaceID,
		Status: up.Status, Headers: HeaderList(up.Headers)})
	if up.Status != http.StatusSwitchingProtocols || up.Conn == nil {
		if up.Conn != nil {
			_ = up.Conn.Close()
		}
		return
	}
	st := &hostStream{id: streamID, surfaceID: msg.SurfaceID, profile: "ws", ws: up.Conn}
	h.mu.Lock()
	h.streams[streamID] = st
	h.mu.Unlock()
	go func() {
		buf := make([]byte, 32*1024)
		for {
			n, rerr := up.Conn.Read(buf)
			if n > 0 {
				_ = h.send(dataFrame(streamID, append([]byte(nil), buf[:n]...)))
			}
			if rerr != nil {
				_ = h.send(endFrame(streamID, "eof", ""))
				h.finishStream(streamID)
				return
			}
		}
	}()
}

func (h *Host) handleArtifactRequest(streamID uint16, msg ControlMessage) {
	if streamID == 0 {
		streamID = msg.Stream
	}
	h.mu.Lock()
	hs := h.surfaces[msg.SurfaceID]
	h.mu.Unlock()
	if hs == nil {
		h.sendControl(streamID, ControlMessage{Type: "stream.rejected", Stream: streamID, SurfaceID: msg.SurfaceID,
			Code: "not_found", Message: "界面未打开"})
		return
	}
	go func() {
		body, ct, size, err := hs.runtime.Artifact(msg.Path)
		if err != nil {
			h.sendControl(streamID, ControlMessage{Type: "stream.rejected", Stream: streamID, SurfaceID: msg.SurfaceID,
				Code: "adapter_failed", Message: err.Error()})
			return
		}
		defer body.Close()
		headers := map[string][]string{}
		if ct != "" {
			headers["Content-Type"] = []string{ct}
		}
		if size > 0 {
			headers["Content-Length"] = []string{fmt.Sprintf("%d", size)}
		}
		h.sendControl(streamID, ControlMessage{Type: "artifact.resp", Stream: streamID, SurfaceID: msg.SurfaceID,
			Status: 200, Headers: headers})
		buf := make([]byte, 32*1024)
		for {
			n, rerr := body.Read(buf)
			if n > 0 {
				_ = h.send(dataFrame(streamID, append([]byte(nil), buf[:n]...)))
			}
			if rerr != nil {
				if rerr == io.EOF {
					_ = h.send(endFrame(streamID, "eof", ""))
				} else {
					_ = h.send(endFrame(streamID, "stream_error", rerr.Error()))
				}
				return
			}
		}
	}()
}

func (h *Host) finishStream(streamID uint16) {
	h.mu.Lock()
	st := h.streams[streamID]
	delete(h.streams, streamID)
	for _, s := range h.surfaces {
		delete(s.streams, streamID)
	}
	h.mu.Unlock()
	if st != nil {
		if st.bodyW != nil {
			_ = st.bodyW.Close()
		}
		if st.ws != nil {
			_ = st.ws.Close()
		}
	}
}

func (h *Host) resize(msg ControlMessage, streamID uint16) {
	h.mu.Lock()
	hs := h.surfaces[msg.SurfaceID]
	if hs == nil {
		if st := h.streams[streamID]; st != nil {
			hs = h.surfaces[st.surfaceID]
		}
	}
	h.mu.Unlock()
	if hs != nil && msg.Cols > 0 && msg.Rows > 0 {
		_ = hs.runtime.Resize(msg.Cols, msg.Rows)
	}
}

func (h *Host) closeStream(streamID uint16) {
	h.finishStream(streamID)
}

func (h *Host) handleData(f Frame) {
	h.mu.Lock()
	st := h.streams[f.StreamID]
	var hs *hostSurface
	if st != nil {
		hs = h.surfaces[st.surfaceID]
	}
	h.mu.Unlock()
	if st == nil {
		return
	}
	if st.profile == "http" && st.bodyW != nil {
		_, _ = st.bodyW.Write(f.Payload)
		return
	}
	if st.profile == "ws" && st.ws != nil {
		_, _ = st.ws.Write(f.Payload)
		return
	}
	if st.profile == "pty" && hs != nil {
		_, _ = hs.runtime.Write(f.Payload)
	}
}

func (h *Host) handleEnd(f Frame) {
	h.mu.Lock()
	st := h.streams[f.StreamID]
	if st != nil && st.profile == "http" && st.bodyW != nil {
		_ = st.bodyW.Close()
		// Keep the stream registered until the response goroutine finishes.
		st.bodyW = nil
		h.mu.Unlock()
		return
	}
	if st != nil {
		delete(h.streams, f.StreamID)
		if hs := h.surfaces[st.surfaceID]; hs != nil {
			delete(hs.streams, f.StreamID)
		}
	}
	h.mu.Unlock()
	if st != nil && st.ws != nil {
		_ = st.ws.Close()
	}
}
