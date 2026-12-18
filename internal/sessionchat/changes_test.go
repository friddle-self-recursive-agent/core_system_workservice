package sessionchat

import (
	"bufio"
	"net/http"
	"net/http/httptest"
	"testing"
	"time"
)

func TestTranscriptChanges(t *testing.T) {
	s := New("", nil, nil)
	mux := http.NewServeMux()
	s.Register(mux)
	a := &Session{ID: "a", Seq: 4}
	s.sessions()["a"] = a
	s.sessions()["b"] = &Session{ID: "b", Creator: "someone-else"}
	server := httptest.NewServer(mux)
	defer server.Close()
	client := &http.Client{Timeout: 3 * time.Second}
	connect := func(id string, status int) *http.Response {
		t.Helper()
		res, err := client.Get(server.URL + "/v1/chat/sessions/" + id + "/changes")
		if err != nil {
			t.Fatal(err)
		}
		if res.StatusCode != status {
			res.Body.Close()
			t.Fatalf("status %d want %d", res.StatusCode, status)
		}
		return res
	}
	for _, id := range []string{"missing", "b"} {
		connect(id, 404).Body.Close()
	}
	read := func(r *bufio.Reader, want string) {
		t.Helper()
		data, err := r.ReadString('\n')
		end, err2 := r.ReadString('\n')
		if err != nil || err2 != nil || data != "data: "+want+"\n" || end != "\n" {
			t.Fatalf("revision %q: %q, errors %v %v", want, data, err, err2)
		}
	}
	var readers []*bufio.Reader
	for i := 0; i < 2; i++ {
		resp := connect("a", 200)
		defer resp.Body.Close()
		if resp.Header.Get("Content-Type") != "text/event-stream" || resp.Header.Get("Cache-Control") != "no-store" {
			t.Fatal("stream headers")
		}
		reader := bufio.NewReader(resp.Body)
		read(reader, "4")
		readers = append(readers, reader)
	}
	s.mu.Lock()
	s.appendEvent(s.all["b"], "user/message", nil)
	s.appendEvent(a, "assistant/message", map[string]any{"text": "private text"})
	s.mu.Unlock()
	for _, r := range readers {
		read(r, "5")
	}
	// A missed update is visible on reconnect even without a new write.
	retry := connect("a", 200)
	defer retry.Body.Close()
	read(bufio.NewReader(retry.Body), "5")
}
