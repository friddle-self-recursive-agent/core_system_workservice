package apiserver

import (
	"encoding/json"
	"mime"
	"net/http"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

func sessionRun(runs []workflow.RunRecord, sessionID string, number int64) (workflow.RunRecord, bool) {
	if sessionID == "" {
		return workflow.RunRecord{}, false
	}
	var newest workflow.RunRecord
	for _, run := range runs {
		if run.SessionID != sessionID || (number > 0 && number != run.Run) {
			continue
		}
		if run.Run > newest.Run {
			newest = run
		}
	}
	return newest, newest.Run > 0
}

func resolveSessionChatMode(d *deps, r *http.Request, sessionID string, runScope string) (sessionchat.ModeRoute, error) {
	if runScope == "" && d.runs != nil {
		if run, ok := sessionRun(d.runs.State().Runs, sessionID, 0); ok {
			runScope = run.Owner
		}
	}
	return d.o.chat.ResolveMode(r.Context(), sessionID, runScope)
}

type pendingChatSecret struct {
	Run       int64  `json:"run"`
	Name      string `json:"name"`
	SecretRef string `json:"secretRef"`
}

func chatSecretChoices(run workflow.RunRecord) []pendingChatSecret {
	if run.Status != workflow.RunSuspended || run.Guided == nil {
		return nil
	}
	var choices []pendingChatSecret
	for _, gap := range run.Guided.Gaps {
		name, ok := strings.CutPrefix(gap.SecretRef, "secret:")
		if gap.Type == "auth" && gap.Action == scheme.GapActionInputSecret && ok && name != "" {
			label := gap.Name
			if label == "" {
				label = name
			}
			choices = append(choices, pendingChatSecret{Run: run.Run, Name: label, SecretRef: gap.SecretRef})
		}
	}
	return choices
}

func canWriteChatSecrets(d *deps, r *http.Request, run workflow.RunRecord) bool {
	if d.applier == nil || d.o.secrets == nil || d.o.perm == nil || !authenticatedSubject(r) {
		return false
	}
	scope := run.Owner
	if scope == "" {
		scope = "global"
	}
	return d.o.perm.Check(*subjectFrom(r, nil), scope, "write", permission.ByRole) == nil
}

func registerSessionChatModeRoutes(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/sessions/{sessionId}/chat-mode", func(w http.ResponseWriter, r *http.Request) {
		sessionID := r.PathValue("sessionId")
		route, err := resolveSessionChatMode(d, r, sessionID, "")
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
			return
		}
		var choices []pendingChatSecret
		if d.runs != nil && route.Gate("", sessionchat.CapabilityCredentialInput) {
			for _, run := range d.runs.State().Runs {
				if run.SessionID == sessionID && canWriteChatSecrets(d, r, run) {
					choices = append(choices, chatSecretChoices(run)...)
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"chatMode": route, "inputSecrets": choices})
	})

	mux.HandleFunc("POST /v1/sessions/{sessionId}/input-secret", func(w http.ResponseWriter, r *http.Request) {
		if d.applier == nil || d.o.secrets == nil || d.runs == nil || d.o.perm == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "会话凭据输入服务未开启"})
			return
		}
		if !authenticatedSubject(r) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "请先登录再提交凭据"})
			return
		}
		contentType, _, err := mime.ParseMediaType(r.Header.Get("Content-Type"))
		if err != nil || contentType != "application/json" {
			writeJSON(w, http.StatusUnsupportedMediaType, map[string]any{"error": "凭据请求须使用 application/json"})
			return
		}
		var req struct {
			Run       int64  `json:"run"`
			SecretRef string `json:"secretRef"`
			Value     string `json:"value"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil ||
			req.Run <= 0 || strings.TrimSpace(req.Value) == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "运行、凭据引用和凭据值必填"})
			return
		}
		sid := r.PathValue("sessionId")
		run, ok := sessionRun(d.runs.State().Runs, sid, req.Run)
		if !ok || run.Status != workflow.RunSuspended || run.Guided == nil {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "该会话的运行当前没有待录入凭据"})
			return
		}
		route, err := resolveSessionChatMode(d, r, sid, run.Owner)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
			return
		}
		if !route.Gate("", sessionchat.CapabilityCredentialInput) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "当前 chat 模式未启用凭据输入"})
			return
		}
		if !canWriteChatSecrets(d, r, run) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "没有该运行作用域的写权限"})
			return
		}
		for _, choice := range chatSecretChoices(run) {
			if choice.SecretRef != req.SecretRef {
				continue
			}
			name := strings.TrimPrefix(choice.SecretRef, "secret:")
			if err := d.o.secrets.Set(name, req.Value); err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]any{"error": "凭据写入失败"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]any{"set": true})
			return
		}
		writeJSON(w, http.StatusConflict, map[string]any{"error": "该运行没有等待这项凭据"})
	})
}
