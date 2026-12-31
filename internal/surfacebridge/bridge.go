package surfacebridge

import (
	"context"
	"crypto/rand"
	"encoding/hex"
	"encoding/json"
	"errors"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/surfaces"
	"log"
	"os"
)

// Bridge is the cored-side Surface Bridge: it routes surfaces to online Host
// Bridges, multiplexes browser channels onto SBP streams and enforces the
// ticket/control decisions made by the surface Manager.
type Bridge struct {
	mgr *surfaces.Manager

	mu          sync.Mutex
	regs        map[string]hostRegistration
	hosts       map[string]*hostConn
	byKey       map[string]*hostConn
	hostOf      map[string]string
	now         func() time.Time
	openTimeout time.Duration

	pullStart   func(ctx context.Context, connector, provider string) (FrameConn, func(), error)
	pullPending map[string]chan struct{}
}

type hostRegistration struct {
	Connector string
	Provider  string
	Created   time.Time
}

type hostConn struct {
	bridge *Bridge
	hostID string
	hello  Hello

	conn    FrameConn
	writeMu sync.Mutex

	mu      sync.Mutex
	streams map[uint16]*serverStream
	next    uint32
	closed  chan struct{}
	once    sync.Once
	cleanup func()
}

type serverStream struct {
	id        uint16
	surfaceID string
	kind      string // terminal | screen | http | ws | artifact
	mode      string

	out      chan []byte
	openWait chan ControlMessage
	events   chan httpEvent

	done      chan struct{}
	closeOnce sync.Once

	mu      sync.Mutex
	pending []byte
}

type httpEvent struct {
	resp *ControlMessage
	data []byte
	end  *ControlMessage
	err  error
}

// NewBridge builds a Surface Bridge bound to a Manager.
func NewBridge(mgr *surfaces.Manager) *Bridge {
	b := &Bridge{
		mgr: mgr, regs: map[string]hostRegistration{}, hosts: map[string]*hostConn{},
		byKey: map[string]*hostConn{}, hostOf: map[string]string{},
		pullPending: map[string]chan struct{}{},
		now:         time.Now, openTimeout: 20 * time.Second,
	}
	if mgr != nil {
		mgr.SetCloseHook(b.closeSurfaceOnHost)
	}
	return b
}

// RegisterHost records a host identity for the reverse connection endpoint and
// returns its hostId. Credential validation happens in the HTTP route.
func (b *Bridge) RegisterHost(connector, provider string) (string, error) {
	connector = strings.TrimSpace(connector)
	provider = strings.TrimSpace(provider)
	if connector == "" {
		return "", surfaces.Errorf("bad_request", "surface host 需要 connector")
	}
	var raw [12]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return "", surfaces.Errorf("internal", "宿主标识生成失败")
	}
	hostID := "host_" + hex.EncodeToString(raw[:])
	b.mu.Lock()
	b.regs[hostID] = hostRegistration{Connector: connector, Provider: provider, Created: b.now()}
	b.mu.Unlock()
	return hostID, nil
}

// ServeHost performs the hello handshake and serves one reverse Host Bridge.
func (b *Bridge) ServeHost(ctx context.Context, hostID string, conn FrameConn) error {
	defer conn.Close()
	first, err := conn.ReadFrame()
	if err != nil {
		return err
	}
	if first.Type != FrameHello {
		return errors.New("SBP 首帧必须是 hello")
	}
	var hello Hello
	if err := json.Unmarshal(first.Payload, &hello); err != nil {
		return errors.New("SBP hello 不可解析")
	}
	if hello.Protocol != Protocol {
		return errors.New("SBP 协议版本不匹配")
	}
	b.mu.Lock()
	reg, ok := b.regs[hostID]
	b.mu.Unlock()
	if !ok {
		return errors.New("surface host 未登记")
	}
	if hello.Host.Connector == "" {
		hello.Host.Connector = reg.Connector
	}
	if hello.Host.Provider == "" {
		hello.Host.Provider = reg.Provider
	}
	if hello.Host.Connector != reg.Connector || (reg.Provider != "" && hello.Host.Provider != reg.Provider) {
		return errors.New("surface host 身份与登记不符")
	}
	hello.Host.HostID = hostID
	if hello.Limits.MaxFrameBytes <= 0 || hello.Limits.MaxFrameBytes > MaxFrameBytes {
		hello.Limits.MaxFrameBytes = MaxFrameBytes
	}
	if hello.Limits.MaxStreams <= 0 {
		hello.Limits.MaxStreams = 64
	}
	ack, _ := jsonFrame(FrameHelloAck, HelloAck{
		Type: "hello.ack", Protocol: Protocol, HostID: hostID,
		HeartbeatMs: 10000, MaxFrameBytes: hello.Limits.MaxFrameBytes, MaxStreams: hello.Limits.MaxStreams,
	})
	if err := conn.WriteFrame(ack); err != nil {
		return err
	}
	hc := &hostConn{
		bridge: b, hostID: hostID, hello: hello, conn: conn,
		streams: map[uint16]*serverStream{}, closed: make(chan struct{}),
	}
	return b.serveHostConn(ctx, hc)
}

// serveHostConn registers one handshaken host connection and reads frames
// until the connection closes.
func (b *Bridge) serveHostConn(ctx context.Context, hc *hostConn) error {
	key := hostKey(hc.hello.Host.Connector, hc.hello.Host.Provider)
	b.mu.Lock()
	old := b.byKey[key]
	b.hosts[hc.hostID] = hc
	b.byKey[key] = hc
	b.mu.Unlock()
	if old != nil && old != hc {
		old.shutdown()
	}
	defer b.dropHost(hc)
	for {
		select {
		case <-ctx.Done():
			return nil
		case <-hc.closed:
			return nil
		default:
		}
		f, err := hc.conn.ReadFrame()
		if err != nil {
			return err
		}
		hc.handleFrame(f)
	}
}

// SetPullStarter configures the callback that starts a Host Bridge over the
// existing ConnectorOps channel (SSH/CLI stdio). It is only used when no
// reverse Host Bridge is online for the connector/provider.
func (b *Bridge) SetPullStarter(fn func(ctx context.Context, connector, provider string) (FrameConn, func(), error)) {
	b.mu.Lock()
	b.pullStart = fn
	b.mu.Unlock()
}

// ServePullHost completes the hello handshake of a cored-started (Pull) Host
// Bridge and serves it until the connection closes. No registration token is
// needed because the caller owns the transport.
func (b *Bridge) ServePullHost(ctx context.Context, conn FrameConn, cleanup func()) error {
	first, err := conn.ReadFrame()
	if err != nil {
		if cleanup != nil {
			cleanup()
		}
		_ = conn.Close()
		return err
	}
	if first.Type != FrameHello {
		if cleanup != nil {
			cleanup()
		}
		_ = conn.Close()
		return errors.New("SBP 首帧必须是 hello")
	}
	var hello Hello
	if err := json.Unmarshal(first.Payload, &hello); err != nil || hello.Protocol != Protocol || hello.Host.Connector == "" {
		if cleanup != nil {
			cleanup()
		}
		_ = conn.Close()
		return errors.New("SBP pull hello 不合法")
	}
	if hello.Host.HostID == "" {
		var raw [8]byte
		_, _ = rand.Read(raw[:])
		hello.Host.HostID = "pull_" + hex.EncodeToString(raw[:])
	}
	if hello.Limits.MaxFrameBytes <= 0 || hello.Limits.MaxFrameBytes > MaxFrameBytes {
		hello.Limits.MaxFrameBytes = MaxFrameBytes
	}
	if hello.Limits.MaxStreams <= 0 {
		hello.Limits.MaxStreams = 64
	}
	ack, _ := jsonFrame(FrameHelloAck, HelloAck{
		Type: "hello.ack", Protocol: Protocol, HostID: hello.Host.HostID,
		HeartbeatMs: 10000, MaxFrameBytes: hello.Limits.MaxFrameBytes, MaxStreams: hello.Limits.MaxStreams,
	})
	if err := conn.WriteFrame(ack); err != nil {
		if cleanup != nil {
			cleanup()
		}
		_ = conn.Close()
		return err
	}
	hc := &hostConn{
		bridge: b, hostID: hello.Host.HostID, hello: hello, conn: conn, cleanup: cleanup,
		streams: map[uint16]*serverStream{}, closed: make(chan struct{}),
	}
	return b.serveHostConn(ctx, hc)
}

// ensurePullHost starts (or joins an in-flight start of) a Pull Host Bridge for
// the connector/provider and returns the online host connection.
func (b *Bridge) ensurePullHost(ctx context.Context, connector, provider string) (*hostConn, error) {
	key := hostKey(strings.TrimSpace(connector), strings.TrimSpace(provider))
	for {
		b.mu.Lock()
		if hc := b.byKey[key]; hc != nil {
			b.mu.Unlock()
			return hc, nil
		}
		fn := b.pullStart
		if fn == nil {
			b.mu.Unlock()
			return nil, surfaces.Errorf("host_offline", "界面宿主不在线")
		}
		if wait, ok := b.pullPending[key]; ok {
			b.mu.Unlock()
			select {
			case <-wait:
			case <-ctx.Done():
				return nil, surfaces.Errorf("host_offline", "等待界面宿主连接超时")
			}
			b.mu.Lock()
			hc := b.byKey[key]
			b.mu.Unlock()
			if hc != nil {
				return hc, nil
			}
			return nil, surfaces.Errorf("host_offline", "界面宿主连接失败")
		}
		wait := make(chan struct{})
		b.pullPending[key] = wait
		b.mu.Unlock()
		hc, err := b.startPullHost(fn, connector, provider)
		b.mu.Lock()
		delete(b.pullPending, key)
		close(wait)
		b.mu.Unlock()
		if err != nil {
			return nil, err
		}
		return hc, nil
	}
}

func readFrameTimeout(conn FrameConn, timeout time.Duration) (Frame, error) {
	type result struct {
		f   Frame
		err error
	}
	ch := make(chan result, 1)
	go func() {
		f, err := conn.ReadFrame()
		ch <- result{f, err}
	}()
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	select {
	case r := <-ch:
		return r.f, r.err
	case <-timer.C:
		return Frame{}, errors.New("读取 hello 超时")
	}
}

func (b *Bridge) startPullHost(fn func(context.Context, string, string) (FrameConn, func(), error), connector, provider string) (*hostConn, error) {
	conn, cleanup, err := fn(context.Background(), connector, provider)
	if err != nil {
		return nil, surfaces.Errorf("host_offline", "拉起 Pull 界面宿主失败: "+err.Error())
	}
	first, err := readFrameTimeout(conn, 15*time.Second)
	if err != nil {
		if cleanup != nil {
			cleanup()
		}
		_ = conn.Close()
		return nil, surfaces.Errorf("host_offline", "Pull 界面宿主握手失败: "+err.Error())
	}
	if first.Type != FrameHello {
		if cleanup != nil {
			cleanup()
		}
		_ = conn.Close()
		return nil, surfaces.Errorf("host_offline", "Pull 界面宿主首帧不是 hello")
	}
	var hello Hello
	if err := json.Unmarshal(first.Payload, &hello); err != nil || hello.Protocol != Protocol || hello.Host.Connector == "" {
		if cleanup != nil {
			cleanup()
		}
		_ = conn.Close()
		return nil, surfaces.Errorf("host_offline", "Pull 界面宿主 hello 不合法")
	}
	if hello.Host.HostID == "" {
		var raw [8]byte
		_, _ = rand.Read(raw[:])
		hello.Host.HostID = "pull_" + hex.EncodeToString(raw[:])
	}
	if hello.Limits.MaxFrameBytes <= 0 || hello.Limits.MaxFrameBytes > MaxFrameBytes {
		hello.Limits.MaxFrameBytes = MaxFrameBytes
	}
	if hello.Limits.MaxStreams <= 0 {
		hello.Limits.MaxStreams = 64
	}
	ack, _ := jsonFrame(FrameHelloAck, HelloAck{
		Type: "hello.ack", Protocol: Protocol, HostID: hello.Host.HostID,
		HeartbeatMs: 10000, MaxFrameBytes: hello.Limits.MaxFrameBytes, MaxStreams: hello.Limits.MaxStreams,
	})
	if err := conn.WriteFrame(ack); err != nil {
		if cleanup != nil {
			cleanup()
		}
		_ = conn.Close()
		return nil, surfaces.Errorf("host_offline", "Pull 界面宿主握手失败")
	}
	hc := &hostConn{
		bridge: b, hostID: hello.Host.HostID, hello: hello, conn: conn, cleanup: cleanup,
		streams: map[uint16]*serverStream{}, closed: make(chan struct{}),
	}
	key := hostKey(hello.Host.Connector, hello.Host.Provider)
	b.mu.Lock()
	b.hosts[hc.hostID] = hc
	b.byKey[key] = hc
	b.mu.Unlock()
	go func() { _ = b.serveHostConn(context.Background(), hc) }()
	return hc, nil
}

func (b *Bridge) dropHost(hc *hostConn) {
	hc.shutdown()
	key := hostKey(hc.hello.Host.Connector, hc.hello.Host.Provider)
	b.mu.Lock()
	if b.hosts[hc.hostID] == hc {
		delete(b.hosts, hc.hostID)
	}
	if b.byKey[key] == hc {
		delete(b.byKey, key)
	}
	b.mu.Unlock()
	if b.mgr != nil {
		b.mgr.HostOffline(hc.hello.Host.Connector, hc.hello.Host.Provider)
	}
}

func hostKey(connector, provider string) string { return connector + "\x00" + provider }

func (hc *hostConn) shutdown() {
	hc.once.Do(func() {
		close(hc.closed)
		_ = hc.conn.Close()
		if hc.cleanup != nil {
			hc.cleanup()
		}
		hc.mu.Lock()
		for _, st := range hc.streams {
			st.finish("host_offline", "界面宿主已断开")
		}
		hc.streams = map[uint16]*serverStream{}
		hc.mu.Unlock()
	})
}

func (st *serverStream) finish(code, message string) {
	st.closeOnce.Do(func() { close(st.done) })
	if st.kind != "terminal" && st.kind != "screen" {
		select {
		case st.events <- httpEvent{err: surfaces.Errorf(code, message)}:
		default:
		}
	}
}

func (hc *hostConn) write(f Frame) error {
	if os.Getenv("CORE_DEBUG_SURFACE_INPUT") != "" {
		log.Printf("surface-bridge frame out type=%d stream=%d len=%d", f.Type, f.StreamID, len(f.Payload))
	}
	hc.writeMu.Lock()
	defer hc.writeMu.Unlock()
	return hc.conn.WriteFrame(f)
}

func (hc *hostConn) allocateStream(surfaceID, kind, mode string) (*serverStream, error) {
	hc.mu.Lock()
	defer hc.mu.Unlock()
	if len(hc.streams) >= hc.hello.Limits.MaxStreams {
		return nil, surfaces.Errorf("busy", "SBP 流数量已达上限")
	}
	for tries := 0; tries < 65535; tries++ {
		hc.next++
		if hc.next > 65535 || hc.next == 0 {
			hc.next = 1
		}
		id := uint16(hc.next)
		if _, used := hc.streams[id]; !used {
			st := &serverStream{id: id, surfaceID: surfaceID, kind: kind, mode: mode,
				out: make(chan []byte, 128), openWait: make(chan ControlMessage, 1),
				events: make(chan httpEvent, 16), done: make(chan struct{})}
			hc.streams[id] = st
			return st, nil
		}
	}
	return nil, surfaces.Errorf("busy", "SBP 流编号耗尽")
}

func (hc *hostConn) removeStream(id uint16) {
	hc.mu.Lock()
	st := hc.streams[id]
	delete(hc.streams, id)
	hc.mu.Unlock()
	if st != nil {
		st.closeOnce.Do(func() { close(st.done) })
	}
}

func (hc *hostConn) findStream(id uint16) *serverStream {
	hc.mu.Lock()
	defer hc.mu.Unlock()
	return hc.streams[id]
}

func (hc *hostConn) handleFrame(f Frame) {
	switch f.Type {
	case FramePing:
		_ = hc.write(Frame{Type: FramePong, Payload: f.Payload})
	case FrameControl:
		msg, err := parseControl(f.Payload)
		if err != nil {
			return
		}
		sid := f.StreamID
		if sid == 0 {
			sid = msg.Stream
		}
		switch msg.Type {
		case "surface.ready":
			if hc.bridge.mgr != nil {
				_ = hc.bridge.mgr.MarkReady(msg.SurfaceID, msg.Meta)
			}
		case "surface.error":
			if hc.bridge.mgr != nil {
				hc.bridge.mgr.Fail(msg.SurfaceID, msg.Code, msg.Message)
			}
		case "surface.complete":
			if hc.bridge.mgr != nil {
				_ = hc.bridge.mgr.Complete(msg.SurfaceID, msg.Result, "host")
			}
		case "surface.closed":
			if hc.bridge.mgr != nil {
				_ = hc.bridge.mgr.Close(msg.SurfaceID, "host")
			}
		case "surfaces.offline":
			// reserved for future batch host notices
		case "stream.opened":
			if st := hc.findStream(sid); st != nil {
				select {
				case st.openWait <- msg:
				default:
				}
			}
		case "http.resp", "ws.opened", "artifact.resp":
			if st := hc.findStream(sid); st != nil {
				copyMsg := msg
				hc.deliverHTTP(st, httpEvent{resp: &copyMsg})
			}
		case "stream.rejected":
			if st := hc.findStream(sid); st != nil {
				if st.kind == "terminal" || st.kind == "screen" {
					select {
					case st.openWait <- msg:
					default:
					}
				} else {
					hc.deliverHTTP(st, httpEvent{err: surfaces.Errorf(msg.Code, msg.Message)})
					hc.removeStream(sid)
				}
			}
		case "surface.event":
			// Informational; lifecycle transitions use surface.complete/closed.
		}
	case FrameData:
		st := hc.findStream(f.StreamID)
		if st == nil {
			return
		}
		payload := append([]byte(nil), f.Payload...)
		if st.kind == "http" || st.kind == "ws" || st.kind == "artifact" {
			hc.deliverHTTP(st, httpEvent{data: payload})
			return
		}
		select {
		case st.out <- payload:
		case <-st.done:
		case <-hc.closed:
		}
	case FrameEnd:
		st := hc.findStream(f.StreamID)
		if st == nil {
			return
		}
		if st.kind == "http" || st.kind == "ws" || st.kind == "artifact" {
			var msg ControlMessage
			if len(f.Payload) > 0 {
				msg, _ = parseControl(f.Payload)
			}
			hc.deliverHTTP(st, httpEvent{end: &msg})
			hc.removeStream(f.StreamID)
			return
		}
		hc.removeStream(f.StreamID)
	}
}

func (hc *hostConn) deliverHTTP(st *serverStream, ev httpEvent) {
	select {
	case st.events <- ev:
	case <-st.done:
	case <-hc.closed:
	}
}

func (b *Bridge) hostFor(connector, provider string) *hostConn {
	key := hostKey(strings.TrimSpace(connector), strings.TrimSpace(provider))
	b.mu.Lock()
	defer b.mu.Unlock()
	if hc := b.byKey[key]; hc != nil {
		return hc
	}
	// Fall back to a connector match when the provider is not specified.
	for _, hc := range b.hosts {
		if hc.hello.Host.Connector == strings.TrimSpace(connector) {
			return hc
		}
	}
	return nil
}

// HostOnline reports whether a Host Bridge for connector/provider is connected.
func (b *Bridge) HostOnline(connector, provider string) bool {
	return b.hostFor(connector, provider) != nil
}

// WaitHost waits until a matching Host Bridge finishes the hello handshake.
func (b *Bridge) WaitHost(ctx context.Context, connector, provider string, timeout time.Duration) error {
	if timeout <= 0 {
		timeout = 10 * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	tick := time.NewTicker(10 * time.Millisecond)
	defer tick.Stop()
	for {
		if b.HostOnline(connector, provider) {
			return nil
		}
		select {
		case <-ctx.Done():
			return surfaces.Errorf("host_offline", "等待界面宿主连接超时")
		case <-timer.C:
			return surfaces.Errorf("host_offline", "界面宿主不在线")
		case <-tick.C:
		}
	}
}

// EnsureOpen asks the bound Host Bridge to open the surface if needed and waits
// for ready/error. link surfaces have no host and are always ready.
func (b *Bridge) EnsureOpen(ctx context.Context, surfaceID string) error {
	if b.mgr == nil {
		return surfaces.Errorf("internal", "surface manager 未装配")
	}
	s, err := b.mgr.Get(surfaceID)
	if err != nil {
		return err
	}
	if s.Kind == surfaces.KindLink {
		return nil
	}
	switch s.State {
	case surfaces.StateReady, surfaces.StateActive, surfaces.StateDetached:
		return nil
	case surfaces.StateClosed, surfaces.StateExpired, surfaces.StateFailed:
		return surfaces.Errorf("closed", "界面已关闭")
	}
	hc := b.hostFor(s.Source.Connector, s.Source.Provider)
	if hc == nil {
		var perr error
		hc, perr = b.ensurePullHost(ctx, s.Source.Connector, s.Source.Provider)
		if perr != nil {
			return perr
		}
	}
	if s.State == surfaces.StateRequested || s.State == surfaces.StateUnavailable {
		_ = b.mgr.MarkStarting(s.ID)
		msg := ControlMessage{Type: "surface.open", SurfaceID: s.ID, Kind: s.Kind, Adapter: s.Adapter,
			Request: s.OpenRequest}
		f, err := controlFrame(0, msg)
		if err == nil {
			err = hc.write(f)
		}
		if err != nil {
			return surfaces.Errorf("host_offline", "界面宿主连接已断开")
		}
	}
	timeout := b.openTimeout
	if timeout <= 0 {
		timeout = 20 * time.Second
	}
	timer := time.NewTimer(timeout)
	defer timer.Stop()
	tick := time.NewTicker(20 * time.Millisecond)
	defer tick.Stop()
	for {
		s, err = b.mgr.Get(surfaceID)
		if err != nil {
			return err
		}
		switch s.State {
		case surfaces.StateReady, surfaces.StateActive, surfaces.StateDetached:
			b.mu.Lock()
			b.hostOf[surfaceID] = hc.hostID
			b.mu.Unlock()
			return nil
		case surfaces.StateFailed:
			code := s.Reason
			if code == "" {
				code = "adapter_failed"
			}
			return surfaces.Errorf(code, "界面宿主打开失败")
		case surfaces.StateClosed, surfaces.StateExpired:
			return surfaces.Errorf("closed", "界面已关闭")
		}
		select {
		case <-ctx.Done():
			return surfaces.Errorf("timeout", "等待界面宿主就绪超时")
		case <-timer.C:
			return surfaces.Errorf("timeout", "等待界面宿主就绪超时")
		case <-hc.closed:
			return surfaces.Errorf("host_offline", "界面宿主连接已断开")
		case <-tick.C:
		}
	}
}

func (b *Bridge) closeSurfaceOnHost(surfaceID string) {
	b.mu.Lock()
	hostID := b.hostOf[surfaceID]
	delete(b.hostOf, surfaceID)
	hc := b.hosts[hostID]
	b.mu.Unlock()
	if hc == nil {
		return
	}
	if f, err := controlFrame(0, ControlMessage{Type: "surface.close", SurfaceID: surfaceID}); err == nil {
		_ = hc.write(f)
	}
}
