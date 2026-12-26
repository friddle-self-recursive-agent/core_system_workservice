package apiserver

import (
	"bytes"
	"encoding/json"
	"fmt"
	"net/http"
	"time"

	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
)

func (l *systemLifecycle) conceptsCacheKey() (string, bool) {
	objects, ok := l.objects.(interface{ DocVersion() uint64 })
	if !ok {
		return "", false
	}
	docsRev := ""
	if l.o != nil && l.o.designDocs != nil {
		r, ok := l.o.designDocs.(interface{ Revision() string })
		if !ok {
			return "", false
		}
		docsRev = r.Revision()
		if docsRev == "" {
			return "", false
		}
	}
	return fmt.Sprintf("%d|%s|%p", objects.DocVersion(), docsRev, l.sch), true
}

// serveConcepts renders the dependency graph once per committed document state
// and design-repository revision, then reuses the encoded bytes briefly for
// concurrent page loads and refreshes. Queue-rejection hints can change with
// run state independent of the document store, hence the short TTL.
func (l *systemLifecycle) serveConcepts(w http.ResponseWriter, r *http.Request) {
	key, cacheable := l.conceptsCacheKey()
	if cacheable {
		l.conceptsMu.Lock()
		if l.conceptsKey == key && l.conceptsBody != nil && time.Now().Before(l.conceptsUntil) {
			body := l.conceptsBody
			l.conceptsMu.Unlock()
			writeConceptJSON(w, body)
			return
		}
		l.conceptsMu.Unlock()
	}
	g, err := l.graph(l.context(r))
	if err != nil {
		writeJSON(w, http.StatusServiceUnavailable, lc.Map{"error": "无法读取依赖关系"})
		return
	}
	l.projectQueueRejections(g)
	var buf bytes.Buffer
	enc := json.NewEncoder(&buf)
	enc.SetEscapeHTML(false)
	if err := enc.Encode(g); err != nil {
		writeJSON(w, http.StatusInternalServerError, lc.Map{"error": "无法序列化依赖关系"})
		return
	}
	body := append([]byte(nil), buf.Bytes()...)
	if cacheable {
		l.conceptsMu.Lock()
		l.conceptsKey = key
		l.conceptsBody = body
		l.conceptsUntil = time.Now().Add(time.Second)
		l.conceptsMu.Unlock()
	}
	writeConceptJSON(w, body)
}

func writeConceptJSON(w http.ResponseWriter, body []byte) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
