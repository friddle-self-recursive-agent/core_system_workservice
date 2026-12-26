package surfaces

import (
	"context"
	"crypto/rand"
	"crypto/sha256"
	"encoding/hex"
	"encoding/json"
	"net/url"
	"sort"
	"strings"
	"sync"
	"time"
)

// ListFilter narrows List results.
type ListFilter struct {
	Run       int64
	SessionID string
	Connector string
	State     string
	Kind      string
}

type ticketRecord struct {
	SurfaceID string
	User      string
	Mode      string
	ExpiresAt time.Time
}

// Manager owns surface metadata, admission policy, tickets and lifecycle.
// Transport (byte/frame forwarding) lives in internal/surfacebridge.
//
// Callbacks (SetEventSink/SetCloseHook/SetDeclarationLookup) run synchronously
// and must not call back into Manager.
type Manager struct {
	mu       sync.Mutex
	store    Store
	policy   Policy
	policyMu sync.RWMutex
	policyFn func() Policy
	all      map[string]*Surface
	tickets  map[string]ticketRecord
	viewers  map[string]int
	now      func() time.Time
	newID    func() string
	onEvent  func(Event)
	declare  func(context.Context, string) (Declaration, bool)
	onClose  func(surfaceID string)
}

// NewManager builds a manager and restores persisted surfaces.
func NewManager(store Store, policy Policy) (*Manager, error) {
	if store == nil {
		store = MemoryStore{}
	}
	m := &Manager{
		store: store, policy: policy, all: map[string]*Surface{},
		tickets: map[string]ticketRecord{}, viewers: map[string]int{},
		now: time.Now,
	}
	m.newID = func() string {
		var b [16]byte
		if _, err := rand.Read(b[:]); err != nil {
			return "srf_" + hex.EncodeToString([]byte(time.Now().Format("150405.000000")))
		}
		return "srf_" + hex.EncodeToString(b[:])
	}
	rows, err := store.Load()
	if err != nil {
		return nil, err
	}
	now := m.now()
	for _, row := range rows {
		if row == nil || row.ID == "" {
			continue
		}
		if row.ExpiresAt.IsZero() || now.After(row.ExpiresAt) {
			row.State = StateExpired
			row.UpdatedAt = now
			_ = store.Put(row)
		}
		m.all[row.ID] = row
	}
	return m, nil
}

// SetClock injects a clock (tests).
func (m *Manager) SetClock(now func() time.Time) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if now != nil {
		m.now = now
	}
}

// SetEventSink registers an event callback.
func (m *Manager) SetEventSink(fn func(Event)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onEvent = fn
}

// SetDeclarationLookup injects the ConnectorOps spec.surfaces lookup.
func (m *Manager) SetDeclarationLookup(fn func(context.Context, string) (Declaration, bool)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.declare = fn
}

// SetCloseHook registers a callback invoked when a surface is closed/expired so
// the data plane can release host resources.
func (m *Manager) SetCloseHook(fn func(string)) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.onClose = fn
}

// SetPolicySource makes policy reads dynamic (Scheme hot reload). fn runs
// without the Manager lock.
func (m *Manager) SetPolicySource(fn func() Policy) {
	m.policyMu.Lock()
	m.policyFn = fn
	m.policyMu.Unlock()
}

func (m *Manager) policyNow() Policy {
	m.policyMu.RLock()
	fn := m.policyFn
	m.policyMu.RUnlock()
	if fn != nil {
		return fn()
	}
	return m.policy
}

// Policy returns the active policy.
func (m *Manager) Policy() Policy { return m.policyNow() }

// Request admits and records a new surface request (idempotent by key).
func (m *Manager) Request(ctx context.Context, req Request) (*Surface, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	if !m.policyNow().Enabled {
		return nil, Errorf("policy_denied", "远程界面能力未启用")
	}
	kind := strings.TrimSpace(req.Kind)
	if !KindAllowed(kind) || !m.policyNow().kindAllowed(kind) {
		return nil, Errorf("unsupported_kind", "kind 不在允许的界面类型中")
	}
	if req.Key != "" {
		for _, existing := range m.all {
			if existing.Key == req.Key && existing.Source.Connector == strings.TrimSpace(req.Connector) &&
				existing.Source.Run == req.Run && existing.Source.SessionID == req.SessionID && !terminalState(existing.State) {
				out := *existing
				return &out, nil
			}
		}
	}
	req.Connector = strings.TrimSpace(req.Connector)
	req.Adapter = strings.TrimSpace(req.Adapter)
	decl := Declaration{}
	hasDecl := false
	if req.Connector != "" && kind != KindLink {
		if m.declare == nil {
			return nil, Errorf("unsupported_kind", "连接器能力声明查询未装配")
		}
		decl, hasDecl = m.declare(ctx, req.Connector)
		if !hasDecl || !decl.Supports(kind, req.Adapter) {
			return nil, Errorf("unsupported_kind", "连接器未标注支持该界面类型")
		}
		if req.Adapter == "" {
			if found, ok := decl.Find(kind, ""); ok {
				req.Adapter = found.Adapter
			}
		}
		if req.TrustLevel == "" {
			req.TrustLevel = decl.TrustLevel
		}
	}
	trust := normalizeTrust(req.TrustLevel, req.Connector)
	pv, err := m.policyNow().effectivePolicy(req, trust)
	if err != nil {
		return nil, err
	}
	interactive := defaultInteractive(kind)
	if req.Interactive != nil {
		interactive = *req.Interactive
	}
	userOnly := req.UserOnly || req.Purpose == PurposeAuth
	if userOnly {
		interactive = true
	}
	if kind == KindLink {
		interactive = false
	}
	if req.Run > 0 && req.Key == "" {
		active := 0
		for _, row := range m.all {
			if row.Source.Run == req.Run && !terminalState(row.State) {
				active++
			}
		}
		if m.policyNow().MaxActivePerRun > 0 && active >= m.policyNow().MaxActivePerRun {
			return nil, Errorf("busy", "该运行的活动界面数量已达上限")
		}
	}
	s := &Surface{
		ID: m.newID(), Kind: kind, Adapter: req.Adapter, Renderer: RendererForKind(kind),
		Title: m.policyNow().sanitizeTitle(req.Title, kind), Hint: strings.TrimSpace(req.Hint),
		Purpose: strings.TrimSpace(req.Purpose), State: StateRequested,
		Interactive: interactive, CreatedBy: strings.TrimSpace(req.CreatedBy),
		Key: strings.TrimSpace(req.Key), Persistent: req.Persistent,
		CreatedAt: m.now(), UpdatedAt: m.now(),
		Source: Source{
			Connector: req.Connector, Provider: strings.TrimSpace(req.Provider), TrustLevel: trust,
			Run: req.Run, Workflow: strings.TrimSpace(req.Workflow), Node: strings.TrimSpace(req.Node),
			Attempt: strings.TrimSpace(req.Attempt), SessionID: strings.TrimSpace(req.SessionID),
			System: strings.TrimSpace(req.System),
		},
		Policy:      pv,
		OpenRequest: append(json.RawMessage(nil), req.Request...),
	}
	s.Control = Control{Mode: ControlObserve, SingleController: m.policyNow().SingleController, UserOnly: userOnly}
	if interactive {
		s.Control.Mode = ControlUser
	}
	if hasDecl {
		if declared, ok := decl.Find(kind, req.Adapter); ok {
			s.Capabilities = intersectCaps(declared.Capabilities, req.Capabilities)
			s.Persistent = s.Persistent || declared.Persistent
		}
	}
	if len(s.Capabilities) == 0 {
		s.Capabilities = intersectCaps(DefaultCapabilities(kind), req.Capabilities)
	}
	if !interactive {
		s.Capabilities = removeCap(s.Capabilities, CapControl)
	}
	if req.Meta != nil {
		s.Meta = map[string]any{}
		for k, v := range req.Meta {
			s.Meta[k] = v
		}
	}
	if req.Target != "" {
		if kind == KindLink {
			if err := ValidateLinkTarget(req.Target, m.policyNow()); err != nil {
				return nil, err
			}
			if pv, _ := url.Parse(req.Target); pv != nil {
				if s.Meta == nil {
					s.Meta = map[string]any{}
				}
				s.Meta["destination"] = pv.Hostname()
			}
		}
		s.Target = strings.TrimSpace(req.Target)
	}
	if kind == KindLink {
		s.State = StateReady
		s.Capabilities = nil
		s.Policy.AllowExternalOpen = pv.AllowExternalOpen
	}
	ttl := m.policyNow().TTL
	if req.ExpiresIn > 0 && (ttl <= 0 || req.ExpiresIn < ttl) {
		ttl = req.ExpiresIn
	}
	if ttl <= 0 {
		ttl = time.Hour
	}
	s.ExpiresAt = m.now().Add(ttl)
	if err := m.store.Put(s); err != nil {
		return nil, err
	}
	m.all[s.ID] = s
	m.notifyLocked(Event{Type: EventRequested, SurfaceID: s.ID, Kind: s.Kind,
		Run: s.Source.Run, SessionID: s.Source.SessionID, Actor: s.CreatedBy, At: m.now()})
	out := *s
	return &out, nil
}

// Get returns a surface copy by id (expired surfaces become expired).
func (m *Manager) Get(id string) (*Surface, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	if s, ok := m.all[id]; ok {
		out := *s
		return &out, nil
	}
	return nil, Errorf("not_found", "界面不存在")
}

// List returns surface copies matching filter, ordered by creation time/ID.
func (m *Manager) List(filter ListFilter) []*Surface {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	out := make([]*Surface, 0, len(m.all))
	for _, s := range m.all {
		if filter.Run > 0 && s.Source.Run != filter.Run {
			continue
		}
		if filter.SessionID != "" && s.Source.SessionID != filter.SessionID {
			continue
		}
		if filter.Connector != "" && s.Source.Connector != filter.Connector {
			continue
		}
		if filter.State != "" && s.State != filter.State {
			continue
		}
		if filter.Kind != "" && s.Kind != filter.Kind {
			continue
		}
		cp := *s
		out = append(out, &cp)
	}
	sort.Slice(out, func(i, j int) bool {
		if out[i].CreatedAt.Equal(out[j].CreatedAt) {
			return out[i].ID < out[j].ID
		}
		return out[i].CreatedAt.Before(out[j].CreatedAt)
	})
	return out
}

// Attach issues a short-lived viewer ticket bound to user + surface + mode.
func (m *Manager) Attach(id, user, requestedMode string) (AttachResult, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	user = strings.TrimSpace(user)
	if user == "" {
		return AttachResult{}, Errorf("permission_denied", "缺少用户身份")
	}
	s, ok := m.all[id]
	if !ok {
		return AttachResult{}, Errorf("not_found", "界面不存在")
	}
	if s.State != StateReady && s.State != StateActive && s.State != StateDetached {
		if s.State == StateUnavailable {
			return AttachResult{}, Errorf("host_offline", "界面宿主当前不可用")
		}
		if terminalState(s.State) {
			return AttachResult{}, Errorf("closed", "界面已关闭")
		}
		return AttachResult{}, Errorf("not_ready", "界面尚未就绪")
	}
	mode := strings.TrimSpace(requestedMode)
	if mode == "" {
		mode = "control"
	}
	if mode != "control" && mode != "observe" {
		return AttachResult{}, Errorf("bad_request", "mode 不在 control|observe")
	}
	if !s.Interactive || s.Control.Mode == ControlObserve || s.Control.Paused {
		mode = "observe"
	}
	if mode == "control" {
		if s.Control.Controller != "" && s.Control.Controller != user {
			return AttachResult{}, Errorf("busy", "控制权由其他用户持有")
		}
		s.Control.Controller = user
		if s.Control.Mode == ControlObserve {
			s.Control.Mode = ControlUser
		}
	}
	ttl := m.policyNow().TicketTTL
	if ttl <= 0 {
		ttl = time.Hour
	}
	exp := m.now().Add(ttl)
	if !s.ExpiresAt.IsZero() && exp.After(s.ExpiresAt) {
		exp = s.ExpiresAt
	}
	if !exp.After(m.now()) {
		return AttachResult{}, Errorf("expired", "界面已过期")
	}
	var raw [32]byte
	if _, err := rand.Read(raw[:]); err != nil {
		return AttachResult{}, Errorf("internal", "票据生成失败")
	}
	ticket := hex.EncodeToString(raw[:])
	sum := sha256.Sum256([]byte(ticket))
	m.tickets[hex.EncodeToString(sum[:])] = ticketRecord{SurfaceID: s.ID, User: user, Mode: mode, ExpiresAt: exp}
	m.viewers[s.ID]++
	if s.State == StateReady || s.State == StateDetached {
		s.State = StateActive
	}
	s.UpdatedAt = m.now()
	if err := m.store.Put(s); err != nil {
		return AttachResult{}, err
	}
	m.notifyLocked(Event{Type: EventAttached, SurfaceID: s.ID, Kind: s.Kind, Run: s.Source.Run,
		SessionID: s.Source.SessionID, Actor: user, At: m.now(), Detail: mode})
	return AttachResult{
		SurfaceID: s.ID, Kind: s.Kind, Renderer: s.Renderer, Ticket: ticket,
		StreamPath: "/v1/surfaces/" + s.ID + "/stream",
		ProxyPath:  proxyPathFor(s),
		ExpiresAt:  exp, Mode: mode,
		Capabilities: append([]string(nil), s.Capabilities...), Control: s.Control, Policy: s.Policy,
	}, nil
}

// ValidateTicket resolves a raw ticket to its bound viewer identity.
func (m *Manager) ValidateTicket(raw string) (TicketInfo, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	t := strings.TrimSpace(raw)
	if t == "" {
		return TicketInfo{}, Errorf("permission_denied", "缺少界面票据")
	}
	sum := sha256.Sum256([]byte(t))
	key := hex.EncodeToString(sum[:])
	rec, ok := m.tickets[key]
	if !ok {
		return TicketInfo{}, Errorf("permission_denied", "界面票据无效")
	}
	if !m.now().Before(rec.ExpiresAt) {
		delete(m.tickets, key)
		return TicketInfo{}, Errorf("expired", "界面票据已过期")
	}
	s, ok := m.all[rec.SurfaceID]
	if !ok || terminalState(s.State) {
		return TicketInfo{}, Errorf("closed", "界面已关闭")
	}
	if !s.ExpiresAt.IsZero() && !m.now().Before(s.ExpiresAt) {
		return TicketInfo{}, Errorf("expired", "界面已过期")
	}
	return TicketInfo{SurfaceID: rec.SurfaceID, User: rec.User, Mode: rec.Mode, ExpiresAt: rec.ExpiresAt}, nil
}

// Detach records that one viewer stopped; the last detach moves an active
// surface to detached (resources remain for reattach until idle/TTL expiry).
func (m *Manager) Detach(surfaceID string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	if m.viewers[surfaceID] > 0 {
		m.viewers[surfaceID]--
	}
	if m.viewers[surfaceID] != 0 {
		return
	}
	if s, ok := m.all[surfaceID]; ok && s.State == StateActive {
		s.State = StateDetached
		s.UpdatedAt = m.now()
		_ = m.store.Put(s)
	}
}

// Control changes the controller/handoff state: take, release, pause, resume.
func (m *Manager) Control(id, user, action string) (*Surface, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	user = strings.TrimSpace(user)
	action = strings.TrimSpace(action)
	s, ok := m.all[id]
	if !ok {
		return nil, Errorf("not_found", "界面不存在")
	}
	if terminalState(s.State) {
		return nil, Errorf("closed", "界面已关闭")
	}
	if !s.Interactive {
		return nil, Errorf("not_interactive", "该界面只读，不支持控制权交接")
	}
	switch action {
	case "take":
		if s.Control.Controller != "" && s.Control.Controller != user && !m.policyNow().AllowTakeover {
			return nil, Errorf("busy", "控制权由其他用户持有")
		}
		s.Control.Controller = user
		s.Control.Mode = ControlUser
		s.Control.Paused = false
	case "release":
		if s.Control.Controller != "" && s.Control.Controller != user && !m.policyNow().AllowTakeover {
			return nil, Errorf("busy", "只能归还自己持有的控制权")
		}
		s.Control.Controller = ""
		if s.Control.UserOnly || s.CreatedBy == "user" || s.CreatedBy == "" {
			s.Control.Mode = ControlUser
		} else {
			s.Control.Mode = ControlAgent
		}
		s.Control.Paused = false
	case "pause":
		if s.Control.Controller != user {
			return nil, Errorf("busy", "只有当前控制者可以暂停")
		}
		s.Control.Paused = true
	case "resume":
		if s.Control.Controller != "" && s.Control.Controller != user && !m.policyNow().AllowTakeover {
			return nil, Errorf("busy", "只有当前控制者可以恢复")
		}
		s.Control.Paused = false
		if s.Control.Mode == ControlAgent && s.Control.Controller != "" {
			s.Control.Mode = ControlUser
		}
	default:
		return nil, Errorf("bad_request", "action 不在 take|release|pause|resume")
	}
	s.UpdatedAt = m.now()
	if err := m.store.Put(s); err != nil {
		return nil, err
	}
	m.notifyLocked(Event{Type: EventControl, SurfaceID: s.ID, Kind: s.Kind, Run: s.Source.Run,
		SessionID: s.Source.SessionID, Actor: user, At: m.now(), Detail: action})
	out := *s
	return &out, nil
}

// Close terminates a surface and releases its host resources.
func (m *Manager) Close(id, actor string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.all[id]
	if !ok {
		return Errorf("not_found", "界面不存在")
	}
	if terminalState(s.State) {
		return nil
	}
	s.State = StateClosed
	s.Reason = "closed"
	s.UpdatedAt = m.now()
	err := m.store.Put(s)
	m.notifyLocked(Event{Type: EventClosed, SurfaceID: s.ID, Kind: s.Kind, Run: s.Source.Run,
		SessionID: s.Source.SessionID, Actor: actor, At: m.now()})
	if m.onClose != nil {
		m.onClose(s.ID)
	}
	return err
}

// Complete marks a surface finished (kept closed with completion metadata).
func (m *Manager) Complete(id string, result json.RawMessage, actor string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.all[id]
	if !ok {
		return Errorf("not_found", "界面不存在")
	}
	if terminalState(s.State) {
		return nil
	}
	if len(result) > 0 {
		s.Completion = append(json.RawMessage(nil), result...)
	}
	s.State = StateClosed
	s.Reason = "completed"
	s.UpdatedAt = m.now()
	err := m.store.Put(s)
	m.notifyLocked(Event{Type: EventCompleted, SurfaceID: s.ID, Kind: s.Kind, Run: s.Source.Run,
		SessionID: s.Source.SessionID, Actor: actor, At: m.now()})
	if m.onClose != nil {
		m.onClose(s.ID)
	}
	return err
}

// MarkStarting moves a requested/unavailable surface to starting.
func (m *Manager) MarkStarting(id string) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.all[id]
	if !ok {
		return Errorf("not_found", "界面不存在")
	}
	if terminalState(s.State) {
		return Errorf("closed", "界面已关闭")
	}
	s.State = StateStarting
	s.Reason = ""
	s.UpdatedAt = m.now()
	return m.store.Put(s)
}

// MarkReady marks a surface ready and merges non-sensitive host metadata.
func (m *Manager) MarkReady(id string, meta map[string]any) error {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.all[id]
	if !ok {
		return Errorf("not_found", "界面不存在")
	}
	if terminalState(s.State) {
		return Errorf("closed", "界面已关闭")
	}
	for k, v := range meta {
		switch k {
		case "target", "url", "token", "secret":
			continue
		}
		if s.Meta == nil {
			s.Meta = map[string]any{}
		}
		s.Meta[k] = v
	}
	if s.State != StateActive {
		s.State = StateReady
	}
	s.Reason = ""
	s.UpdatedAt = m.now()
	if err := m.store.Put(s); err != nil {
		return err
	}
	m.notifyLocked(Event{Type: EventReady, SurfaceID: s.ID, Kind: s.Kind, Run: s.Source.Run,
		SessionID: s.Source.SessionID, At: m.now()})
	return nil
}

// Fail marks a surface failed with a stable reason code.
func (m *Manager) Fail(id, code, message string) {
	m.mu.Lock()
	defer m.mu.Unlock()
	s, ok := m.all[id]
	if !ok || terminalState(s.State) {
		return
	}
	s.State = StateFailed
	s.Reason = strings.TrimSpace(code)
	if s.Reason == "" {
		s.Reason = "adapter_failed"
	}
	if strings.TrimSpace(message) != "" {
		if s.Meta == nil {
			s.Meta = map[string]any{}
		}
		s.Meta["error"] = strings.TrimSpace(message)
	}
	s.UpdatedAt = m.now()
	_ = m.store.Put(s)
	m.notifyLocked(Event{Type: EventFailed, SurfaceID: s.ID, Kind: s.Kind, Run: s.Source.Run,
		SessionID: s.Source.SessionID, At: m.now(), Detail: s.Reason})
}

// HostOffline marks live surfaces of a connector/provider unavailable.
func (m *Manager) HostOffline(connector, provider string) int {
	m.mu.Lock()
	defer m.mu.Unlock()
	count := 0
	for _, s := range m.all {
		if s.Source.Connector != connector || (provider != "" && s.Source.Provider != provider) {
			continue
		}
		if terminalState(s.State) || s.State == StateUnavailable || s.Kind == KindLink {
			continue
		}
		s.State = StateUnavailable
		s.Reason = "host_offline"
		s.UpdatedAt = m.now()
		_ = m.store.Put(s)
		count++
	}
	return count
}

// OpenTarget resolves a link surface's external URL after policy re-check.
func (m *Manager) OpenTarget(id string) (string, error) {
	m.mu.Lock()
	defer m.mu.Unlock()
	m.expireLocked()
	s, ok := m.all[id]
	if !ok {
		return "", Errorf("not_found", "界面不存在")
	}
	if s.Kind != KindLink {
		return "", Errorf("bad_request", "只有 link 类型界面支持外跳")
	}
	if terminalState(s.State) {
		return "", Errorf("closed", "界面已关闭")
	}
	if err := ValidateLinkTarget(s.Target, m.policyNow()); err != nil {
		return "", err
	}
	return s.Target, nil
}

// Expire lazily reaps surfaces whose TTL has elapsed.
func (m *Manager) Expire() int {
	m.mu.Lock()
	defer m.mu.Unlock()
	return m.expireLocked()
}

func (m *Manager) expireLocked() int {
	now := m.now()
	count := 0
	for _, s := range m.all {
		if terminalState(s.State) || s.ExpiresAt.IsZero() || !now.After(s.ExpiresAt) {
			continue
		}
		s.State = StateExpired
		s.UpdatedAt = now
		_ = m.store.Put(s)
		m.notifyLocked(Event{Type: EventExpired, SurfaceID: s.ID, Kind: s.Kind, Run: s.Source.Run,
			SessionID: s.Source.SessionID, At: now})
		if m.onClose != nil {
			m.onClose(s.ID)
		}
		count++
	}
	return count
}

func (m *Manager) notifyLocked(ev Event) {
	if m.onEvent != nil {
		m.onEvent(ev)
	}
}

func terminalState(state string) bool {
	switch state {
	case StateClosed, StateExpired, StateFailed:
		return true
	}
	return false
}

func defaultInteractive(kind string) bool {
	switch kind {
	case KindTerminal, KindWeb, KindScreen:
		return true
	}
	return false
}

func proxyPathFor(s *Surface) string {
	if s.Kind == KindWeb {
		return "/v1/surfaces/" + s.ID + "/proxy/"
	}
	return ""
}

func intersectCaps(declared, requested []string) []string {
	if len(requested) == 0 {
		return append([]string(nil), declared...)
	}
	set := map[string]bool{}
	for _, c := range declared {
		set[c] = true
	}
	var out []string
	for _, c := range requested {
		if set[c] {
			out = append(out, c)
		}
	}
	return out
}

func removeCap(caps []string, drop string) []string {
	out := caps[:0]
	for _, c := range caps {
		if c != drop {
			out = append(out, c)
		}
	}
	return out
}
