package apiserver

import (
	"errors"
	"net/http"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// The catalog is limited to server-seeded keys. Object versions and writes use
// the existing object API, including editor permissions and design checks.
func registerBuiltinVersions(d *deps, mux *http.ServeMux) {
	mux.HandleFunc("GET /v1/builtins", func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		db, ok := d.objects.(*repository.SQLiteRepo)
		if !ok {
			writeJSON(w, 503, map[string]string{"error": "内置版本需要文档数据库"})
			return
		}
		q := r.URL.Query()
		ref := q.Get("ref")
		if ref == "" {
			items, err := db.BuiltinHistory("")
			if err != nil {
				writeObjErr(w, err)
				return
			}
			writeJSON(w, 200, map[string]any{"items": items})
			return
		}
		path, doc := strings.CutPrefix(ref, "DesignDoc/"+builtinDesignRepo+"/")
		if doc && !managedBuiltin(d.o.designDocs, path) {
			http.NotFound(w, r)
			return
		}
		rev := int64(1)
		if q.Has("rev") {
			n, err := strconv.ParseInt(q.Get("rev"), 10, 64)
			if err != nil || n < 1 || !doc {
				http.NotFound(w, r)
				return
			}
			rev = n
		}
		v, err := db.Builtin(ref, rev)
		if errors.Is(err, repository.ErrNotFound) {
			http.NotFound(w, r)
			return
		}
		if err != nil {
			writeObjErr(w, err)
			return
		}
		if q.Has("rev") {
			writeJSON(w, 200, v)
			return
		}
		out := map[string]any{"initial": v}
		if doc {
			history, err := db.BuiltinHistory(ref)
			if err != nil {
				writeObjErr(w, err)
				return
			}
			out["history"] = history
		}
		writeJSON(w, 200, out)
	})
}

func isBuiltinWorkflow(objects ObjectSource, name string) bool {
	db, ok := objects.(*repository.SQLiteRepo)
	return ok && db.IsBuiltin(schemelib.KindWorkflow, "global", name)
}
