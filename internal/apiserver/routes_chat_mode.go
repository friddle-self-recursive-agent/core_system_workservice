package apiserver

import (
	"context"
	"crypto/rand"
	"encoding/json"
	"fmt"
	"mime"
	"net/http"
	"net/url"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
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
		if gap.Type == schemelib.RequireTypeAuth && gap.Action == scheme.GapActionInputSecret && ok && name != "" {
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
	mux.HandleFunc("GET /v1/chat/modes/design", func(w http.ResponseWriter, r *http.Request) {
		route, err := d.o.chat.ResolveMode(r.Context(), "", r.URL.Query().Get("scope"))
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
			return
		}
		writeChatModeDesign(w, r, d, route)
	})

	mux.HandleFunc("GET /v1/sessions/{sessionId}/chat-mode", func(w http.ResponseWriter, r *http.Request) {
		sessionID := r.PathValue("sessionId")
		route, err := resolveSessionChatMode(d, r, sessionID, "")
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
			return
		}
		if r.URL.Query().Get("view") == "design" {
			writeChatModeDesign(w, r, d, route)
			return
		}
		var choices []pendingChatSecret
		var logins []map[string]any
		if d.runs != nil && route.Gate("", sessionchat.CapabilityCredentialInput) && route.AllowsTool("", sessionchat.ToolCredentialInput) {
			for _, run := range d.runs.State().Runs {
				if run.SessionID == sessionID && canWriteChatSecrets(d, r, run) {
					choices = append(choices, chatSecretChoices(run)...)
					link, choice := cliChallenge(d.o.cliLogin, run)
					if choice != nil {
						choices = append(choices, *choice)
					}
					if link != "" || choice != nil {
						logins = append(logins, map[string]any{"run": run.Run, "url": link, "apiKey": choice != nil})
					}
				}
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{"chatMode": route, "inputSecrets": choices, "codexLogins": logins})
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
		if !ok || run.Status != workflow.RunSuspended || (run.Guided == nil && run.SuspendWhy != workflow.SuspendAgentCLI) {
			writeJSON(w, http.StatusConflict, map[string]any{"error": "该会话的运行当前没有待录入凭据"})
			return
		}
		route, err := resolveSessionChatMode(d, r, sid, run.Owner)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
			return
		}
		if !route.Gate("", sessionchat.CapabilityCredentialInput) || !route.AllowsTool("", sessionchat.ToolCredentialInput) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "当前 chat 模式未启用凭据输入"})
			return
		}
		if !canWriteChatSecrets(d, r, run) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "没有该运行作用域的写权限"})
			return
		}
		if _, choice := cliChallenge(d.o.cliLogin, run); choice != nil && req.SecretRef == choice.SecretRef {
			if !submitCLIKey(r.Context(), d.o.cliLogin, d.o.secrets, run, req.Value) {
				writeJSON(w, http.StatusBadGateway, map[string]any{"error": "Codex 授权未确认，请检查登录状态"})
				return
			}
			writeJSON(w, http.StatusOK, map[string]bool{"set": true, "authenticated": true})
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

// CLILoginFace never hands an API key to an arbitrary node or provider.
type CLILoginFace interface {
	LoginChallenge(workflow.RunRecord) (string, bool)
	LoginWithKey(context.Context, workflow.RunRecord, string) error
}

func WithCLILogin(f CLILoginFace) Option { return func(o *options) { o.cliLogin = f } }

func cliChallenge(f CLILoginFace, run workflow.RunRecord) (string, *pendingChatSecret) {
	if f == nil || run.Status != workflow.RunSuspended || run.SuspendWhy != workflow.SuspendAgentCLI {
		return "", nil
	}
	raw, canKey := f.LoginChallenge(run)
	u, err := url.Parse(raw)
	if err != nil || u.Scheme != "https" || u.User != nil || u.Port() != "" ||
		(u.Hostname() != "auth.openai.com" && u.Hostname() != "chatgpt.com") {
		raw = ""
	}
	if !canKey {
		return raw, nil
	}
	return raw, &pendingChatSecret{Run: run.Run, Name: "Codex API key", SecretRef: fmt.Sprintf("secret:codex-login-%d", run.Run)}
}

func submitCLIKey(ctx context.Context, f CLILoginFace, store SecretFace, run workflow.RunRecord, value string) bool {
	reader, ok := store.(interface{ Secret(string) (string, error) })
	if !ok || len(value) > 4096 || strings.ContainsAny(value, "\r\n\x00") {
		return false
	}
	// Stage under an unpredictable key unrelated to the caller's public ref.
	// Remove it even if login fails. The CLI receives the key over stdin only.
	var id [16]byte
	if _, err := rand.Read(id[:]); err != nil {
		return false
	}
	name := fmt.Sprintf("codex-input-%x", id)
	if store.Set(name, value) != nil {
		return false
	}
	key, err := reader.Secret(name)
	if store.Delete(name) != nil || err != nil || key == "" {
		return false
	}
	return f.LoginWithKey(ctx, run, key) == nil
}
