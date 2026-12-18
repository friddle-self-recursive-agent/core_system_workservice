package apiserver

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
)

func TestKOLObservationBoundary(t *testing.T) {
	const valid = `{"at":"2026-12-18T00:00:00Z","status":{"completed":{"all":3,"days30":3,"days7":2}}}`
	for _, tc := range []struct {
		desc        string
		auth, admin bool
		payload     string
		want        int
	}{
		{"untrusted headers", false, true, valid, 401}, {"no role", true, false, valid, 403},
		{"allowed", true, true, valid, 200}, {"private data", true, true, strings.Replace(valid, `"all"`, `"email":"private","all"`, 1), 503},
		{"bad bounds", true, true, strings.Replace(valid, `"days7":2`, `"days7":99`, 1), 503},
		{"not a summary", true, true, `{}`, 503},
	} {
		t.Run(tc.desc, func(t *testing.T) {
			svc := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
				if tc.want == 401 || tc.want == 403 {
					t.Error("denied request forwarded")
				}
				if r.Header.Get("Authorization") != "Bearer service-key" || r.Header.Get("Cookie") != "" || r.URL.RawQuery != "" {
					t.Error("unexpected upstream request")
				}
				w.Write([]byte(tc.payload))
			}))
			defer svc.Close()
			r := httptest.NewRequest("GET", "/?query=private", nil)
			r.Header.Set("Cookie", "secret=test")
			if tc.auth {
				r = withSubjectSource(r, SubjectSourceSession)
			}
			if tc.admin {
				r.Header.Set(SubjectHeader, `{"roles":["role/global/admin"],"user":"operator"}`)
			}
			w := httptest.NewRecorder()
			serveKOL(permission.NewLoadedSystem(), svc.Client(), svc.URL, "service-key").ServeHTTP(w, r)
			if w.Code != tc.want || strings.Contains(w.Body.String(), "private") || (w.Code == 200 && !strings.Contains(w.Body.String(), `"days7":2`)) {
				t.Fatalf("response %d %s", w.Code, w.Body.String())
			}
		})
	}
}
