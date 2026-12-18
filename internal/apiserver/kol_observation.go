package apiserver

import (
	"encoding/json"
	"io"
	"net/http"
	"os"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
)

const kolSystem = "sybran-kol-contract"
const kolEndpoint = "http://sybran-kol-fio.service.svc.cluster.local/v1/observation"

type kolCounts struct {
	All   int64 `json:"all"`
	Month int64 `json:"days30"`
	Week  int64 `json:"days7"`
}
type kolSnapshot struct {
	At     time.Time            `json:"at"`
	Status map[string]kolCounts `json:"status"`
}

func (s kolSnapshot) valid() bool {
	if s.At.IsZero() || s.Status == nil {
		return false
	}
	for status, v := range s.Status {
		switch status {
		case "draft", "pending_kol_sign", "pending_finance_approval", "completed", "rejected", "voided", "other":
		default:
			return false
		}
		if v.Week < 0 || v.Week > v.Month || v.Month > v.All {
			return false
		}
	}
	return true
}

// The destination and credentials never come from a page ref or a browser.
// Only the explicit aggregate schema is allowed across the system boundary.
func kolObservation(perm *permission.System) http.Handler {
	client := &http.Client{Timeout: 5 * time.Second, CheckRedirect: func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }}
	return serveKOL(perm, client, kolEndpoint, os.Getenv("FIO_KOL_TOKEN"))
}

func serveKOL(perm *permission.System, client *http.Client, endpoint, token string) http.Handler {
	return http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		w.Header().Set("Cache-Control", "private, no-store")
		if !authenticatedSubject(r) {
			writeJSON(w, 401, map[string]string{"error": "请先登录"})
			return
		}
		subject := *subjectFrom(r, nil)
		if perm == nil || perm.Check(subject, "bussinses", "read", permission.ByRole) != nil ||
			perm.Check(subject, "systems/"+kolSystem+"/observation", "read", permission.ByRole) != nil {
			writeJSON(w, 403, map[string]string{"error": "没有 KOL 合同观测权限"})
			return
		}
		unavailable := func() { writeJSON(w, 503, map[string]string{"error": "合同汇总暂不可用"}) }
		req, err := http.NewRequestWithContext(r.Context(), "GET", endpoint, nil)
		if err != nil || token == "" {
			unavailable()
			return
		}
		req.Header.Set("Authorization", "Bearer "+token)
		res, err := client.Do(req)
		if err != nil {
			unavailable()
			return
		}
		defer res.Body.Close()
		if res.StatusCode != http.StatusOK {
			unavailable()
			return
		}
		var data kolSnapshot
		dec := json.NewDecoder(io.LimitReader(res.Body, 8192))
		dec.DisallowUnknownFields()
		if dec.Decode(&data) != nil || !data.valid() || dec.Decode(new(any)) != io.EOF {
			unavailable()
			return
		}
		writeJSON(w, 200, data)
	})
}
