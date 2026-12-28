package apiserver

import (
	"bytes"
	"compress/gzip"
	"encoding/json"
	"fmt"
	"net/http"
	"strconv"
	"strings"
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
	wantGzip := acceptsGzip(r)
	key, cacheable := l.conceptsCacheKey()
	if cacheable {
		l.conceptsMu.Lock()
		if l.conceptsKey == key && l.conceptsBody != nil && time.Now().Before(l.conceptsUntil) {
			body, gz := l.conceptsBody, l.conceptsGzip
			l.conceptsMu.Unlock()
			if wantGzip && len(gz) == 0 {
				gz = gzipBytes(body)
				l.conceptsMu.Lock()
				if l.conceptsKey == key && len(l.conceptsGzip) == 0 {
					l.conceptsGzip = gz
				}
				l.conceptsMu.Unlock()
			}
			writeConceptJSON(w, body, gz, wantGzip)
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
	var gz []byte
	if wantGzip {
		gz = gzipBytes(body)
	}
	if cacheable {
		l.conceptsMu.Lock()
		l.conceptsKey = key
		l.conceptsBody = body
		l.conceptsGzip = gz
		l.conceptsUntil = time.Now().Add(time.Second)
		l.conceptsMu.Unlock()
	}
	writeConceptJSON(w, body, gz, wantGzip)
}

// acceptsGzip reports whether the client accepts a gzip transfer encoding.
func acceptsGzip(r *http.Request) bool {
	for _, part := range strings.Split(r.Header.Get("Accept-Encoding"), ",") {
		fields := strings.Split(part, ";")
		if !strings.EqualFold(strings.TrimSpace(fields[0]), "gzip") {
			continue
		}
		q := 1.0
		for _, p := range fields[1:] {
			k, v, ok := strings.Cut(strings.TrimSpace(p), "=")
			if ok && strings.EqualFold(strings.TrimSpace(k), "q") {
				if f, err := strconv.ParseFloat(strings.TrimSpace(v), 64); err == nil {
					q = f
				}
			}
		}
		return q > 0
	}
	return false
}

func gzipBytes(body []byte) []byte {
	var buf bytes.Buffer
	zw := gzip.NewWriter(&buf)
	_, _ = zw.Write(body)
	_ = zw.Close()
	return buf.Bytes()
}

func writeConceptJSON(w http.ResponseWriter, body, gz []byte, wantGzip bool) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.Header().Add("Vary", "Accept-Encoding")
	if wantGzip && len(gz) > 0 {
		w.Header().Set("Content-Encoding", "gzip")
		w.Header().Set("Content-Length", strconv.Itoa(len(gz)))
		w.WriteHeader(http.StatusOK)
		_, _ = w.Write(gz)
		return
	}
	w.Header().Set("Content-Length", strconv.Itoa(len(body)))
	w.WriteHeader(http.StatusOK)
	_, _ = w.Write(body)
}
