// Package surfacebridge implements the Surface Bridge Protocol (SBP v1) and the
// data plane between the console, cored's Surface Bridge and execution-host
// Host Bridges.
//
// One protocol, two transports: reverse mode runs SBP frames over a WebSocket
// initiated by the host; pull mode runs the same frames over the stdio of a
// Host Bridge process started through the existing ConnectorOps channel.
// The Bridge never interprets page/terminal content: it multiplexes channels
// and enforces ticket/control decisions made by internal/surfaces.
package surfacebridge

import (
	"context"
	"encoding/binary"
	"encoding/json"
	"errors"
	"fmt"
	"io"
	"net/http"
	"sync"

	"github.com/coder/websocket"
)

// Protocol version advertised in hello.
const Protocol = "surface-bridge/1"

// Frame types.
const (
	FrameHello    byte = 1
	FrameHelloAck byte = 2
	FrameControl  byte = 3
	FrameData     byte = 4
	FrameEnd      byte = 5
	FramePing     byte = 6
	FramePong     byte = 7
	MaxFrameBytes      = 1 << 20
	frameHeader        = 8
)

// Frame is one SBP frame. StreamID is 0 for connection/surface-level control.
type Frame struct {
	Type     byte
	Flags    byte
	StreamID uint16
	Payload  []byte
}

// AdapterInfo describes a capability declared and loaded by a Host Bridge.
type AdapterInfo struct {
	Kind         string   `json:"kind"`
	Adapter      string   `json:"adapter"`
	Profiles     []string `json:"profiles"`
	Capabilities []string `json:"capabilities,omitempty"`
	Persistent   bool     `json:"persistent,omitempty"`
	Targets      []string `json:"targets,omitempty"`
}

// HostInfo identifies the execution host behind a Host Bridge connection.
type HostInfo struct {
	HostID    string `json:"hostId,omitempty"`
	Connector string `json:"connector"`
	Provider  string `json:"provider,omitempty"`
	Revision  int64  `json:"revision,omitempty"`
}

// Limits are per-connection bounds advertised in hello.
type Limits struct {
	MaxSurfaces   int `json:"maxSurfaces"`
	MaxStreams    int `json:"maxStreams"`
	MaxFrameBytes int `json:"maxFrameBytes"`
}

// Hello is the first frame sent by a Host Bridge.
type Hello struct {
	Type     string        `json:"type"`
	Protocol string        `json:"protocol"`
	Host     HostInfo      `json:"host"`
	Adapters []AdapterInfo `json:"adapters"`
	Limits   Limits        `json:"limits"`
}

// HelloAck is sent by the Surface Bridge after accepting a host hello.
type HelloAck struct {
	Type          string `json:"type"`
	Protocol      string `json:"protocol"`
	HostID        string `json:"hostId"`
	HeartbeatMs   int    `json:"heartbeatMs"`
	MaxFrameBytes int    `json:"maxFrameBytes"`
	MaxStreams    int    `json:"maxStreams"`
}

// InputEvent is a semantic input event for screen-like surfaces (reserved;
// terminal input travels as raw DATA bytes).
type InputEvent struct {
	Type      string   `json:"type"`
	X         float64  `json:"x,omitempty"`
	Y         float64  `json:"y,omitempty"`
	Button    int      `json:"button,omitempty"`
	Buttons   int      `json:"buttons,omitempty"`
	Action    string   `json:"action,omitempty"`
	Code      string   `json:"code,omitempty"`
	Key       string   `json:"key,omitempty"`
	Modifiers []string `json:"modifiers,omitempty"`
	Text      string   `json:"text,omitempty"`
	DX        float64  `json:"dx,omitempty"`
	DY        float64  `json:"dy,omitempty"`
	Points    []any    `json:"points,omitempty"`
}

// ControlMessage carries every JSON control message. Only fields relevant to
// Type are populated; unknown fields are ignored.
type ControlMessage struct {
	Type         string              `json:"type"`
	Protocol     string              `json:"protocol,omitempty"`
	Host         *HostInfo           `json:"host,omitempty"`
	Adapters     []AdapterInfo       `json:"adapters,omitempty"`
	Limits       *Limits             `json:"limits,omitempty"`
	HostID       string              `json:"hostId,omitempty"`
	HeartbeatMs  int                 `json:"heartbeatMs,omitempty"`
	SurfaceID    string              `json:"surfaceId,omitempty"`
	Kind         string              `json:"kind,omitempty"`
	Adapter      string              `json:"adapter,omitempty"`
	Request      json.RawMessage     `json:"request,omitempty"`
	Meta         map[string]any      `json:"meta,omitempty"`
	Capabilities []string            `json:"capabilities,omitempty"`
	Stream       uint16              `json:"streamId,omitempty"`
	Profile      string              `json:"profile,omitempty"`
	Options      json.RawMessage     `json:"options,omitempty"`
	Method       string              `json:"method,omitempty"`
	Path         string              `json:"path,omitempty"`
	Headers      map[string][]string `json:"headers,omitempty"`
	Status       int                 `json:"status,omitempty"`
	Cols         int                 `json:"cols,omitempty"`
	Rows         int                 `json:"rows,omitempty"`
	Events       []InputEvent        `json:"events,omitempty"`
	Credit       int                 `json:"credit,omitempty"`
	Code         string              `json:"code,omitempty"`
	Message      string              `json:"message,omitempty"`
	Result       json.RawMessage     `json:"result,omitempty"`
	Name         string              `json:"name,omitempty"`
	Data         json.RawMessage     `json:"data,omitempty"`
}

// EncodeFrame serializes one frame (8-byte big-endian header + payload).
func EncodeFrame(f Frame) ([]byte, error) {
	if len(f.Payload) > MaxFrameBytes {
		return nil, fmt.Errorf("SBP frame too large: %d", len(f.Payload))
	}
	out := make([]byte, frameHeader+len(f.Payload))
	out[0] = f.Type
	out[1] = f.Flags
	binary.BigEndian.PutUint16(out[2:4], f.StreamID)
	binary.BigEndian.PutUint32(out[4:8], uint32(len(f.Payload)))
	copy(out[frameHeader:], f.Payload)
	return out, nil
}

// DecodeFrame reads exactly one frame from r.
func DecodeFrame(r io.Reader) (Frame, error) {
	var head [frameHeader]byte
	if _, err := io.ReadFull(r, head[:]); err != nil {
		return Frame{}, err
	}
	f := Frame{Type: head[0], Flags: head[1], StreamID: binary.BigEndian.Uint16(head[2:4])}
	n := binary.BigEndian.Uint32(head[4:8])
	if n > MaxFrameBytes {
		return Frame{}, fmt.Errorf("SBP frame exceeds limit: %d", n)
	}
	if n > 0 {
		f.Payload = make([]byte, n)
		if _, err := io.ReadFull(r, f.Payload); err != nil {
			return Frame{}, err
		}
	}
	return f, nil
}

func controlFrame(streamID uint16, msg ControlMessage) (Frame, error) {
	raw, err := json.Marshal(msg)
	if err != nil {
		return Frame{}, err
	}
	return Frame{Type: FrameControl, StreamID: streamID, Payload: raw}, nil
}

func dataFrame(streamID uint16, payload []byte) Frame {
	return Frame{Type: FrameData, StreamID: streamID, Payload: payload}
}

func endFrame(streamID uint16, code, message string) Frame {
	raw, _ := json.Marshal(map[string]string{"code": code, "message": message})
	return Frame{Type: FrameEnd, StreamID: streamID, Payload: raw}
}

func jsonFrame(typ byte, v any) (Frame, error) {
	raw, err := json.Marshal(v)
	if err != nil {
		return Frame{}, err
	}
	return Frame{Type: typ, Payload: raw}, nil
}

func parseControl(payload []byte) (ControlMessage, error) {
	var msg ControlMessage
	if err := json.Unmarshal(payload, &msg); err != nil {
		return ControlMessage{}, err
	}
	if msg.Type == "" {
		return ControlMessage{}, errors.New("control message missing type")
	}
	return msg, nil
}

// FrameConn is a bidirectional frame transport.
type FrameConn interface {
	ReadFrame() (Frame, error)
	WriteFrame(Frame) error
	Close() error
}

// StdioFrameConn runs SBP frames over a pair of streams (pull mode).
type StdioFrameConn struct {
	r  io.Reader
	w  io.Writer
	c  io.Closer
	mu sync.Mutex
}

// NewStdioFrameConn wraps stdin/stdout-like streams. c may be nil.
func NewStdioFrameConn(r io.Reader, w io.Writer, c io.Closer) *StdioFrameConn {
	return &StdioFrameConn{r: r, w: w, c: c}
}

func (s *StdioFrameConn) ReadFrame() (Frame, error) { return DecodeFrame(s.r) }

func (s *StdioFrameConn) WriteFrame(f Frame) error {
	raw, err := EncodeFrame(f)
	if err != nil {
		return err
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	_, err = s.w.Write(raw)
	return err
}

func (s *StdioFrameConn) Close() error {
	if s.c != nil {
		return s.c.Close()
	}
	return nil
}

// WSFrameConn sends one SBP frame per binary WebSocket message.
type WSFrameConn struct {
	ws *websocket.Conn
	mu sync.Mutex
}

// NewWSFrameConn wraps an accepted/connected WebSocket.
func NewWSFrameConn(ws *websocket.Conn) *WSFrameConn {
	if ws != nil {
		ws.SetReadLimit(MaxFrameBytes + frameHeader)
	}
	return &WSFrameConn{ws: ws}
}

func (w *WSFrameConn) ReadFrame() (Frame, error) {
	typ, raw, err := w.ws.Read(context.Background())
	if err != nil {
		return Frame{}, err
	}
	if typ != websocket.MessageBinary {
		return Frame{}, errors.New("SBP requires binary websocket frames")
	}
	return decodeFrameBytes(raw)
}

func (w *WSFrameConn) WriteFrame(f Frame) error {
	raw, err := EncodeFrame(f)
	if err != nil {
		return err
	}
	w.mu.Lock()
	defer w.mu.Unlock()
	return w.ws.Write(context.Background(), websocket.MessageBinary, raw)
}

func (w *WSFrameConn) Close() error { return w.ws.Close(websocket.StatusNormalClosure, "closed") }

func decodeFrameBytes(raw []byte) (Frame, error) {
	if len(raw) < frameHeader {
		return Frame{}, errors.New("SBP frame too short")
	}
	payloadLen := binary.BigEndian.Uint32(raw[4:8])
	if int(payloadLen) != len(raw)-frameHeader || payloadLen > MaxFrameBytes {
		return Frame{}, errors.New("SBP frame length mismatch")
	}
	f := Frame{Type: raw[0], Flags: raw[1], StreamID: binary.BigEndian.Uint16(raw[2:4])}
	if payloadLen > 0 {
		f.Payload = append([]byte(nil), raw[frameHeader:]...)
	}
	return f, nil
}

// HeaderList converts http.Header into a JSON-friendly map.
func HeaderList(h http.Header) map[string][]string {
	if h == nil {
		return nil
	}
	out := make(map[string][]string, len(h))
	for k, vs := range h {
		out[k] = append([]string(nil), vs...)
	}
	return out
}

// HeaderFromList builds an http.Header from a control message map.
func HeaderFromList(in map[string][]string) http.Header {
	out := make(http.Header, len(in))
	for k, vs := range in {
		for _, v := range vs {
			out.Add(k, v)
		}
	}
	return out
}

func mustJSON(v any) json.RawMessage {
	raw, _ := json.Marshal(v)
	return raw
}
