package onedev

import (
	"fmt"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestHistoryPinnedToHead(t *testing.T) {
	head := strings.Repeat("a", 40)
	server := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != "GET" {
			t.Error(r.Method)
		}
		switch strings.TrimPrefix(r.URL.Path, "/~api/") {
		case "projects/1":
			fmt.Fprint(w, `{"id":1,"path":"org/catalog"}`)
		case "repositories/1/default-branch":
			fmt.Fprint(w, "main")
		case "repositories/1/branches/main":
			fmt.Fprintf(w, `{"refName":"refs/heads/main","commitHash":"%s"}`, head)
		case "repositories/1/commits":
			q := r.URL.Query()
			if q.Get("query") != "until commit("+head+")" || len(q["field"]) != 4 {
				t.Error("unbounded history")
			}
			hash := head
			if q.Get("count") == "2" {
				hash = strings.Repeat("b", 40)
			}
			fmt.Fprintf(w, `[{"hash":"%s","commitDate":"2025-03-02","subject":"fix: time zone","body":"test-credential","fileChanges":[{"oldPath":"old.go"},{"newPath":"new.go"}]}]`, hash)
		default:
			t.Error("unexpected route")
		}
	}))
	defer server.Close()
	api, err := NewProjects(server.URL, "test-credential")
	if err != nil {
		t.Fatal(err)
	}
	api.client.Transport = server.Client().Transport
	branch, rows, err := api.History(t.Context(), 1, "org/catalog", 1)
	if err != nil || branch != "main" || len(rows) != 1 || rows[0].Hash != head || rows[0].Body != "[redacted]" || len(rows[0].Files) != 2 {
		t.Fatal(branch, rows, err)
	}
	for _, n := range []int{0, 2, 11} {
		if _, _, e := api.History(t.Context(), 1, "org/catalog", n); e == nil {
			t.Error("bad count or branch mismatch", n)
		}
	}
	if _, _, e := api.History(t.Context(), 1, "org/other", 1); e == nil {
		t.Fatal("accepted alternate project")
	}
}
