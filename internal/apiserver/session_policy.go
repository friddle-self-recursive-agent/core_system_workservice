package apiserver

import (
	"net/http"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func registerSessionPolicies(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/session-policy", func(w http.ResponseWriter, r *http.Request) {
		q := r.URL.Query()
		scope := strings.TrimSpace(q.Get("scope"))
		if scope == "" {
			scope = "global"
		}
		ref := q.Get("ref")
		if ref != "" && !sessionpolicy.IsChat(ref) && !sessionpolicy.IsWork(ref) && !strings.HasPrefix(ref, schemelib.KindSessionScheme+"/") {
			writeJSON(w, 400, map[string]string{"error": "需要 SessionScheme、ChatModeScheme 或 AgentWorkScheme"})
			return
		}
		resolved, err := sessionpolicy.Resolve(r.Context(), d.objects, scope, ref, q["import"])
		if err != nil {
			writeJSON(w, 422, map[string]string{"error": err.Error()})
			return
		}
		defaults := map[string]any{
			"MemorySchemeFull":     sessionpolicy.DefaultSpecFull(),
			"MemorySchemeGraphiti": sessionpolicy.DefaultSpec("MemorySchemeGraphiti"),
		}
		for _, k := range sessionpolicy.Kinds() {
			defaults[k] = sessionpolicy.DefaultSpec(k)
		}
		w.Header().Set("Cache-Control", "private, no-store")
		writeJSON(w, 200, map[string]any{"effective": resolved, "defaults": defaults, "scope": scope})
	})
}
