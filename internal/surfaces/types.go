// Package surfaces implements remote interaction surfaces (terminal, web page,
// screen, document, model, link): runtime metadata, policy, tickets, lifecycle
// and ConnectorOps capability declarations.
//
// A Surface is runtime state, not a design-doc object. Its lifecycle is owned by
// the control plane (Manager); byte/frame forwarding is owned by surfacebridge.
// This package never carries user input or remote content and never exposes
// remote targets or tickets in public projections.
package surfaces

import (
	"encoding/json"
	"time"
)

// Surface kinds. kind is the semantic category; the transport profile is derived
// from the kind + adapter declaration (see surfacebridge).
const (
	KindTerminal = "terminal"
	KindWeb      = "web"
	KindScreen   = "screen"
	KindDocument = "document"
	KindModel    = "model"
	KindLink     = "link"
	KindCustom   = "custom"
)

// Kinds is the closed set of built-in surface kinds.
var Kinds = []string{KindTerminal, KindWeb, KindScreen, KindDocument, KindModel, KindLink, KindCustom}

// Standard capabilities.
const (
	CapView      = "view"
	CapControl   = "control"
	CapResize    = "resize"
	CapReattach  = "reattach"
	CapKeyboard  = "keyboard"
	CapPointer   = "pointer"
	CapTouch     = "touch"
	CapAudio     = "audio"
	CapWebSocket = "websocket"
	CapUpload    = "upload"
	CapDownload  = "download"
)

// Capabilities is the closed built-in capability vocabulary.
var Capabilities = []string{
	CapView, CapControl, CapResize, CapReattach, CapKeyboard, CapPointer, CapTouch,
	CapAudio, CapWebSocket, CapUpload, CapDownload,
}

// Lifecycle states.
const (
	StateRequested   = "requested"
	StateStarting    = "starting"
	StateReady       = "ready"
	StateActive      = "active"
	StateDetached    = "detached"
	StateUnavailable = "unavailable"
	StateClosed      = "closed"
	StateExpired     = "expired"
	StateFailed      = "failed"
)

// Control modes.
const (
	ControlUser    = "user"
	ControlAgent   = "agent"
	ControlShared  = "shared"
	ControlObserve = "observe"
)

// Request purposes.
const (
	PurposeAuth    = "auth"
	PurposePreview = "preview"
	PurposeDisplay = "display"
	PurposeAssist  = "assist"
	PurposeReview  = "review"
)

// Event types (audit / stream fan-out; never contain targets or tickets).
const (
	EventRequested = "SurfaceRequested"
	EventReady     = "SurfaceReady"
	EventAttached  = "SurfaceAttached"
	EventControl   = "SurfaceControlChanged"
	EventCompleted = "SurfaceCompleted"
	EventClosed    = "SurfaceClosed"
	EventFailed    = "SurfaceFailed"
	EventExpired   = "SurfaceExpired"
)

// Source describes where a surface comes from and what it is bound to.
type Source struct {
	Connector  string `json:"connector,omitempty"`
	Provider   string `json:"provider,omitempty"`
	TrustLevel string `json:"trustLevel,omitempty"`
	Run        int64  `json:"run,omitempty"`
	Workflow   string `json:"workflow,omitempty"`
	Node       string `json:"node,omitempty"`
	Attempt    string `json:"attempt,omitempty"`
	SessionID  string `json:"sessionId,omitempty"`
	System     string `json:"system,omitempty"`
}

// Control is the viewer/controller projection of a surface.
type Control struct {
	Mode             string `json:"mode"`
	Controller       string `json:"controller,omitempty"`
	SingleController bool   `json:"singleController"`
	UserOnly         bool   `json:"userOnly,omitempty"`
	Paused           bool   `json:"paused,omitempty"`
}

// PolicyView is the effective presentation decision for one surface.
type PolicyView struct {
	OpenMode          string `json:"openMode"`
	AutoPopup         bool   `json:"autoPopup"`
	AllowExternalOpen bool   `json:"allowExternalOpen"`
}

// Surface is one runtime interaction surface. Target and OpenRequest are
// server-side only: Public() removes them before any API projection.
type Surface struct {
	ID           string          `json:"id"`
	Kind         string          `json:"kind"`
	Adapter      string          `json:"adapter,omitempty"`
	Renderer     string          `json:"renderer"`
	Title        string          `json:"title"`
	Hint         string          `json:"hint,omitempty"`
	Purpose      string          `json:"purpose,omitempty"`
	State        string          `json:"state"`
	Reason       string          `json:"reason,omitempty"`
	Capabilities []string        `json:"capabilities,omitempty"`
	Interactive  bool            `json:"interactive"`
	Control      Control         `json:"control"`
	Source       Source          `json:"source"`
	CreatedBy    string          `json:"createdBy,omitempty"`
	Key          string          `json:"key,omitempty"`
	Persistent   bool            `json:"persistent,omitempty"`
	CreatedAt    time.Time       `json:"createdAt"`
	UpdatedAt    time.Time       `json:"updatedAt"`
	ExpiresAt    time.Time       `json:"expiresAt"`
	Policy       PolicyView      `json:"policy"`
	Meta         map[string]any  `json:"meta,omitempty"`
	Target       string          `json:"target,omitempty"`
	OpenRequest  json.RawMessage `json:"openRequest,omitempty"`
	Completion   json.RawMessage `json:"completion,omitempty"`
}

// Public returns a projection safe for API/event/log surfaces: no target URL,
// no raw open request, no completion payload.
func Public(s *Surface) *Surface {
	if s == nil {
		return nil
	}
	c := *s
	c.Target = ""
	c.OpenRequest = nil
	c.Completion = nil
	if len(c.Capabilities) > 0 {
		c.Capabilities = append([]string(nil), c.Capabilities...)
	}
	if c.Meta != nil {
		meta := make(map[string]any, len(c.Meta))
		for k, v := range c.Meta {
			if k == "target" || k == "url" || k == "token" {
				continue
			}
			meta[k] = v
		}
		c.Meta = meta
	}
	return &c
}

// Request asks the control plane to make a surface available to users.
type Request struct {
	Kind         string
	Adapter      string
	Title        string
	Hint         string
	Purpose      string
	Connector    string
	Provider     string
	TrustLevel   string
	Run          int64
	Workflow     string
	Node         string
	Attempt      string
	SessionID    string
	System       string
	CreatedBy    string
	Key          string
	Interactive  *bool
	UserOnly     bool
	Persistent   bool
	Request      json.RawMessage
	Target       string
	Meta         map[string]any
	ExpiresIn    time.Duration
	Capabilities []string
}

// Event is a lifecycle/audit event emitted by the Manager.
type Event struct {
	Type      string    `json:"type"`
	SurfaceID string    `json:"surfaceId"`
	Kind      string    `json:"kind,omitempty"`
	Run       int64     `json:"run,omitempty"`
	SessionID string    `json:"sessionId,omitempty"`
	Actor     string    `json:"actor,omitempty"`
	At        time.Time `json:"at"`
	Detail    string    `json:"detail,omitempty"`
}

// AttachResult is returned to an authorized viewer after attach succeeds.
type AttachResult struct {
	SurfaceID    string     `json:"surfaceId"`
	Kind         string     `json:"kind"`
	Renderer     string     `json:"renderer"`
	Ticket       string     `json:"ticket"`
	StreamPath   string     `json:"streamPath,omitempty"`
	ProxyPath    string     `json:"proxyPath,omitempty"`
	ExpiresAt    time.Time  `json:"expiresAt"`
	Mode         string     `json:"mode"`
	Capabilities []string   `json:"capabilities,omitempty"`
	Control      Control    `json:"control"`
	Policy       PolicyView `json:"policy"`
}

// TicketInfo is the validated identity of a ticket.
type TicketInfo struct {
	SurfaceID string
	User      string
	Mode      string
	ExpiresAt time.Time
}

// Error is a typed control-plane error with a stable code for HTTP mapping.
type Error struct {
	Code    string
	Message string
}

func (e *Error) Error() string {
	if e.Message == "" {
		return e.Code
	}
	return e.Code + ": " + e.Message
}

// Errorf builds a typed error.
func Errorf(code, message string) error { return &Error{Code: code, Message: message} }

// RendererForKind maps a surface kind to the console renderer id.
func RendererForKind(kind string) string {
	switch kind {
	case KindTerminal:
		return "xterm"
	case KindWeb:
		return "iframe"
	case KindScreen:
		return "screen"
	case KindDocument:
		return "document"
	case KindModel:
		return "model3d"
	case KindLink:
		return "link"
	default:
		return "custom"
	}
}

// KindAllowed reports whether kind is in the built-in vocabulary.
func KindAllowed(kind string) bool {
	for _, k := range Kinds {
		if k == kind {
			return true
		}
	}
	return false
}

// CapabilityAllowed reports whether cap is in the built-in vocabulary.
func CapabilityAllowed(cap string) bool {
	for _, c := range Capabilities {
		if c == cap {
			return true
		}
	}
	return false
}

// DefaultCapabilities returns the baseline capability set for a kind.
func DefaultCapabilities(kind string) []string {
	switch kind {
	case KindTerminal:
		return []string{CapView, CapControl, CapResize, CapReattach}
	case KindWeb:
		return []string{CapView, CapControl, CapWebSocket, CapDownload}
	case KindScreen:
		return []string{CapView, CapControl, CapKeyboard, CapPointer, CapTouch}
	case KindDocument, KindModel:
		return []string{CapView, CapDownload}
	case KindLink:
		return nil
	default:
		return []string{CapView}
	}
}
