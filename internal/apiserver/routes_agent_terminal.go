package apiserver

import (
	"context"
	"io"
	"log"
	"net/http"
	"strconv"
	"strings"
	"time"

	"github.com/coder/websocket"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type AgentTerminal func(context.Context, workflow.RawSessionRef, int, int, io.ReadWriter) error

func WithAgentTerminal(open AgentTerminal) Option {
	return func(o *options) { o.agentTerminal = open }
}

func registerAgentTerminal(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/agent-terminal/{run}/{name}", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "no-store")
		sub := subjectFrom(r, nil)
		if !authenticatedSubject(r) || restartAdminAllowed(d, sub) != nil {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "需要系统写权限才能打开 Agent 终端"})
			return
		}
		runID, err := strconv.ParseInt(r.PathValue("run"), 10, 64)
		var ref workflow.RawSessionRef
		if err == nil && runID > 0 && d.o.agentTerminal != nil {
			if run, ok := findRunForTrace(d.runs, d.o.runStore, runID); ok {
				for _, session := range run.RawSessions {
					if session.DocKind == schemelib.KindSessionLog && session.DocScope == "global" && session.DocName == r.PathValue("name") {
						ref = session
						break
					}
				}
			}
		}
		if ref.Resume == nil {
			writeJSON(w, http.StatusNotFound, map[string]string{"error": "该会话没有可续接的原生记录"})
			return
		}
		if !strings.EqualFold(r.Header.Get("Upgrade"), "websocket") {
			writeJSON(w, http.StatusOK, map[string]string{"connector": ref.Resume.Connector})
			return
		}
		// Same-origin verification is performed by websocket.Accept.
		ws, err := websocket.Accept(w, r, nil)
		if err != nil {
			return
		}
		ws.SetReadLimit(64 << 10)
		defer ws.CloseNow()
		ctx, cancel := context.WithTimeout(r.Context(), 31*time.Minute)
		defer cancel()
		stream := websocket.NetConn(ctx, ws, websocket.MessageBinary)
		cols, _ := strconv.Atoi(r.URL.Query().Get("cols"))
		rows, _ := strconv.Atoi(r.URL.Query().Get("rows"))
		log.Printf("agent terminal resume subject=%q run=%d session=%q", sub.ID(), runID, ref.SessionID)
		if err := d.o.agentTerminal(ctx, ref, cols, rows, stream); err != nil {
			log.Printf("agent terminal ended run=%d session=%q: %v", runID, ref.SessionID, err)
			_ = ws.Close(websocket.StatusInternalError, "Agent terminal unavailable")
			return
		}
		_ = ws.Close(websocket.StatusNormalClosure, "Agent terminal closed")
	})
}
