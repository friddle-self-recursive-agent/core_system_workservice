package sessionchat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os"
	"path/filepath"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

const queuedTurnTimeout = 10 * time.Minute

// queuedTurn is an accepted user message waiting for the current reply to finish.
// The request context is kept values-only so permission-scoped reads continue to
// run as the caller, without tying the queued work to the original HTTP lease.
type queuedTurn struct {
	Text      string
	Options   TurnOptions
	RequestID string
	Files     []Attachment
	Ctx       context.Context
}

type queuedTurnKey struct{}

type turnCanceler struct {
	cancel context.CancelFunc
}

func (c *turnCanceler) stop() {
	if c != nil && c.cancel != nil {
		c.cancel()
	}
}

// queuedResponse captures the result of a turn executed from the queue without
// exposing a second HTTP response to the client.
type queuedResponse struct {
	header http.Header
	code   int
	body   bytes.Buffer
}

func (w *queuedResponse) Header() http.Header { return w.header }
func (w *queuedResponse) WriteHeader(code int) {
	if w.code == 0 {
		w.code = code
	}
}
func (w *queuedResponse) Write(b []byte) (int, error) {
	if w.code == 0 {
		w.code = http.StatusOK
	}
	return w.body.Write(b)
}

// queueBusyTurn accepts a message while the current turn is still running.
// Accepted messages are processed strictly in order by endTurn/runQueuedTurn.
func (s *Service) queueBusyTurn(w http.ResponseWriter, r *http.Request, text string, opts TurnOptions) bool {
	if r.Context().Value(queuedTurnKey{}) != nil {
		return false
	}
	s.mu.Lock()
	sess := s.sessionForRequest(r)
	if sess == nil || !sess.turning || waitingForAnswer(sess) {
		s.mu.Unlock()
		return false
	}
	if opts.RequestID != "" {
		for _, item := range sess.queue {
			if item.RequestID == opts.RequestID {
				depth, seq := len(sess.queue), sess.Seq
				s.mu.Unlock()
				writeJSON(w, http.StatusAccepted, map[string]any{
					"ok": true, "accepted": true, "queued": true, "seq": seq,
					"requestId": opts.RequestID, "queueDepth": depth,
				})
				return true
			}
		}
	}
	if opts.RequestID == "" {
		opts.RequestID = fmt.Sprintf("queue-%d", s.now().UnixNano())
	}
	sess.queue = append(sess.queue, queuedTurn{
		Text: text, Options: opts, RequestID: opts.RequestID,
		Ctx: context.WithoutCancel(r.Context()),
	})
	depth, seq := len(sess.queue), sess.Seq
	s.mu.Unlock()
	writeJSON(w, http.StatusAccepted, map[string]any{
		"ok": true, "accepted": true, "queued": true, "seq": seq,
		"requestId": opts.RequestID, "queueDepth": depth,
	})
	return true
}

// endTurn releases the current turn and starts the next queued message, if any.
func (s *Service) endTurn(sess *Session) {
	s.mu.Lock()
	sess.turnCancel = nil
	sess.currentTool = ""
	sess.toolSince = 0
	if len(sess.queue) == 0 {
		sess.turning = false
		s.mu.Unlock()
		return
	}
	item := sess.queue[0]
	sess.queue = sess.queue[1:]
	base := item.Ctx
	if base == nil {
		base = context.Background()
	}
	ctx, cancel := context.WithTimeout(base, queuedTurnTimeout)
	handle := &turnCanceler{cancel: cancel}
	sess.turnCancel = handle
	s.mu.Unlock()
	go s.runQueuedTurn(sess, item, ctx, handle)
}

func (s *Service) runQueuedTurn(sess *Session, item queuedTurn, ctx context.Context, handle *turnCanceler) {
	defer handle.cancel()
	defer func() {
		if rec := recover(); rec != nil {
			log.Printf("sessionchat: queued turn panic: %v", rec)
		}
	}()
	if len(item.Files) > 0 {
		defer s.endTurn(sess)
		req, err := http.NewRequestWithContext(context.WithValue(ctx, queuedTurnKey{}, sess), http.MethodPost, "/v1/chat/sessions/"+sess.ID+"/messages", nil)
		if err == nil {
			req.SetPathValue("id", sess.ID)
			rec := &queuedResponse{header: make(http.Header)}
			s.finishFileTurn(ctx, req, sess, item.Text, item.Options, nil, item.Files, item.RequestID, rec)
		}
		return
	}
	payload, _ := json.Marshal(struct {
		TurnOptions
		Text string `json:"text"`
	}{TurnOptions: item.Options, Text: item.Text})
	ctx = context.WithValue(ctx, queuedTurnKey{}, sess)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, "/v1/chat/sessions/"+sess.ID+"/messages", bytes.NewReader(payload))
	if err != nil {
		return
	}
	req.Header.Set("Content-Type", "application/json")
	req.SetPathValue("id", sess.ID)
	rec := &queuedResponse{header: make(http.Header)}
	s.handleMessage(rec, req)
	if rec.code >= 400 && ctx.Err() == nil {
		var body struct {
			Error string `json:"error"`
		}
		_ = json.Unmarshal(rec.body.Bytes(), &body)
		msg := body.Error
		if msg == "" {
			msg = "排队消息处理失败"
		}
		s.mu.Lock()
		if sess.turning {
			s.appendEvent(sess, schemelib.ChatEventTypeNoticeError, map[string]any{"message": msg})
			s.save(sess)
		}
		s.mu.Unlock()
	}
}

// queuedTurnViews exposes pending messages to the client transcript/state.
func queuedTurnViews(sess *Session) []map[string]any {
	if len(sess.queue) == 0 {
		return nil
	}
	out := make([]map[string]any, 0, len(sess.queue))
	for _, item := range sess.queue {
		out = append(out, map[string]any{"requestId": item.RequestID, "text": item.Text})
	}
	return out
}

// stopTurn cancels the running turn and discards queued messages.
func (s *Service) stopTurn(w http.ResponseWriter, r *http.Request) {
	s.mu.Lock()
	sess := s.sessionForRequest(r)
	if sess == nil {
		s.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "会话不存在"})
		return
	}
	running := sess.turning
	queued := len(sess.queue)
	var paths []string
	for _, item := range sess.queue {
		for _, file := range item.Files {
			paths = append(paths, filepath.Join(s.attachmentDir(sess.ID), file.ID))
		}
	}
	sess.queue = nil
	handle := sess.turnCancel
	s.mu.Unlock()
	for _, path := range paths {
		_ = os.Remove(path)
	}
	handle.stop()
	writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sessionId": sess.ID, "stopped": running, "cancelledQueued": queued})
}

// storedActiveMode returns the persisted or last decided canonical mode.
func storedActiveMode(sess *Session) string {
	if sess == nil {
		return ""
	}
	if name := canonicalMode(sess.Mode); name != "" {
		return name
	}
	if sess.ModeDecision != nil {
		return canonicalMode(sess.ModeDecision.Mode)
	}
	return ""
}

// sessionActiveMode selects the canonical mode for this session: an explicit
// user/system selection first, then the last decision, then route defaults.
func sessionActiveMode(stored string, decision *ModeDecision, route ModeRoute) string {
	for _, candidate := range []string{canonicalMode(stored), canonicalMode(func() string {
		if decision != nil {
			return decision.Mode
		}
		return ""
	}())} {
		if candidate != "" {
			if _, ok := route.Active(candidate); ok {
				return candidate
			}
		}
	}
	if fixed := canonicalMode(route.Fixed); fixed != "" {
		return fixed
	}
	if _, ok := route.Active(ModeChat); ok {
		return ModeChat
	}
	for _, mode := range route.Modes {
		if mode.Enabled {
			return canonicalMode(mode.Name)
		}
	}
	return ""
}

// switchMode lets the user accept a mode-switch card. Mode change is explicit:
// a model request alone never switches the session.
func (s *Service) switchMode(w http.ResponseWriter, r *http.Request) {
	var req struct {
		Mode   string `json:"mode"`
		Reason string `json:"reason,omitempty"`
		Ref    string `json:"ref,omitempty"`
	}
	if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 16<<10)).Decode(&req); err != nil {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON"})
		return
	}
	next := canonicalMode(req.Mode)
	if next == "" {
		writeJSON(w, http.StatusBadRequest, map[string]any{"error": "未知对话模式"})
		return
	}
	var doc map[string]string
	if next == ModeChatEdit && strings.TrimSpace(req.Ref) != "" {
		if repo, path, ok := parseDesignDocRef(req.Ref); ok {
			doc = map[string]string{"repo": repo, "path": path, "ref": docrepo.ObjectKey(repo, path)}
		}
	}
	s.mu.Lock()
	sess := s.sessionForRequest(r)
	if sess == nil {
		s.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "会话不存在"})
		return
	}
	// A turn in flight must not have its mode changed underneath it.
	if sess.turning {
		s.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": "请等当前回复完成后再切换模式"})
		return
	}
	scope, ref := sess.Scope, sess.ChatSchemeRef
	prev := sessionActiveModeStored(sess)
	s.mu.Unlock()
	route, _, err := s.resolveChat(r.Context(), scope, ref)
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
		return
	}
	chosen, ok := route.Active(next)
	if !ok {
		writeJSON(w, http.StatusForbidden, map[string]any{"error": "当前方案未启用该模式"})
		return
	}
	title := chosen.Title
	if title == "" {
		title = next
	}
	s.mu.Lock()
	sess = s.sessionForRequest(r)
	if sess == nil {
		s.mu.Unlock()
		writeJSON(w, http.StatusNotFound, map[string]any{"error": "会话不存在"})
		return
	}
	if sess.turning {
		s.mu.Unlock()
		writeJSON(w, http.StatusConflict, map[string]any{"error": "请等当前回复完成后再切换模式"})
		return
	}
	sess.Mode = next
	sess.ModeDecision = &ModeDecision{Mode: next, Source: "user-switch"}
	if doc != nil {
		if ref := doc["ref"]; ref != "" && sess.EditorRef != ref {
			sess.EditorRef, sess.EditorBase = ref, ""
		}
	}
	switchEvent := map[string]any{"mode": next, "from": prev, "title": title, "reason": strings.TrimSpace(req.Reason)}
	if doc != nil {
		switchEvent["doc"] = doc
	}
	s.appendEvent(sess, schemelib.ChatEventTypeAssistantObject, map[string]any{
		"modeSwitch": switchEvent,
		"content":    []map[string]any{{schemelib.ChatBlockFieldType: schemelib.ChatBlockTypeText, schemelib.ChatBlockFieldText: "已切换到「" + title + "」模式。"}},
		"model":      "core-mode-channel", "provider": "intake",
	})
	s.save(sess)
	seq := sess.Seq
	s.mu.Unlock()
	out := map[string]any{"ok": true, "mode": next, "title": title, "from": prev, "seq": seq}
	if doc != nil {
		out["doc"] = doc
	}
	writeJSON(w, http.StatusOK, out)
}

func sessionActiveModeStored(sess *Session) string {
	if sess == nil {
		return ""
	}
	if name := canonicalMode(sess.Mode); name != "" {
		return name
	}
	if sess.ModeDecision != nil {
		return canonicalMode(sess.ModeDecision.Mode)
	}
	return ""
}
