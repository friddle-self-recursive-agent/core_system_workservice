package sessionchat

import (
	"fmt"
	"net/http"
	"time"
)

// Stream the revision only. The existing authenticated transcript endpoint
// remains the sole source for projected messages and cursor reconciliation.
func (s *Service) transcriptChanges(w http.ResponseWriter, r *http.Request) {
	// Bound the lifetime of each authorization decision. EventSource reconnects
	// with a fresh request and receives the current revision, including missed writes.
	expiry := time.NewTimer(55 * time.Second)
	defer expiry.Stop()
	heartbeat := time.NewTicker(12 * time.Second)
	defer heartbeat.Stop()
	ctrl := http.NewResponseController(w)
	last := -1
	for {
		s.mu.Lock()
		sess := s.sessionForRequest(r)
		if sess == nil {
			s.mu.Unlock()
			if last < 0 {
				http.NotFound(w, r)
			}
			return
		}
		if sess.changed == nil {
			sess.changed = make(chan struct{})
		}
		seq, changed := sess.Seq, sess.changed
		s.mu.Unlock()
		if last < 0 {
			w.Header().Set("Content-Type", "text/event-stream")
			w.Header().Set("Cache-Control", "no-store")
			w.Header().Set("X-Accel-Buffering", "no")
		}
		if seq != last {
			if _, err := fmt.Fprintf(w, "data: %d\n\n", seq); err != nil || ctrl.Flush() != nil {
				return
			}
			last = seq
		}
		select {
		case <-r.Context().Done():
			return
		case <-expiry.C:
			return
		case <-heartbeat.C:
			if _, err := fmt.Fprint(w, ": keepalive\n\n"); err != nil || ctrl.Flush() != nil {
				return
			}
		case <-changed:
		}
	}
}
