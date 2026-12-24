package apiserver

import (
	"net/http"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
)

// A read-only role must also protect operations that historically checked
// login alone. Resolve the current role union after session/cert projection.
// Subjects with additional grants still go through each handler's scope checks.
func withReadOnlyRoles(perm *permission.System, next http.Handler) http.Handler {
	if perm == nil {
		return next
	}
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if authenticatedSubject(r) && !readerRequest(r) && readOnlySubject(perm, *subjectFrom(r, nil)) {
			writeJSON(w, http.StatusForbidden, map[string]string{"error": "当前角色仅允许读取数据"})
			return
		}
		next.ServeHTTP(w, r)
	})
}

func readOnlySubject(perm *permission.System, sub permission.Subject) bool {
	roles := perm.ResolvedRoles(sub)
	// Unresolved role references must not unlock writes during a reload.
	// Keep the existing policy for accounts without role assignments.
	if len(roles) == 0 {
		return len(sub.Roles) != 0
	}
	for _, role := range roles {
		for _, p := range role.Permissions {
			for _, action := range p.Actions {
				if action != "read" {
					return false
				}
			}
		}
	}
	return true
}

func readerRequest(r *http.Request) bool {
	switch r.Method {
	case http.MethodGet, http.MethodHead, http.MethodOptions:
		return true
	case http.MethodPost:
		// Session lifecycle and self-service endpoints check the account
		// themselves. The authorization lookup does not issue a grant.
		switch r.URL.Path {
		case "/v1/users/login", "/v1/users/logout", "/v1/auth/logout",
			"/v1/users/password", "/v1/users/token-rotate", "/v1/authorizations/check":
			return true
		}
	case http.MethodPut:
		return r.URL.Path == "/v1/users/notify-prefs"
	}
	return false
}
