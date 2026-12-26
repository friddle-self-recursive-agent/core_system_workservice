package sessionchat

import (
	"archive/zip"
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"mime/multipart"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"
)

func makeDocx(t *testing.T, body string) []byte {
	t.Helper()
	var buf bytes.Buffer
	zw := zip.NewWriter(&buf)
	w, err := zw.Create("word/document.xml")
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(w, `<?xml version="1.0" encoding="UTF-8"?><w:document xmlns:w="http://schemas.openxmlformats.org/wordprocessingml/2006/main"><w:body><w:p><w:r><w:t>`+body+`</w:t></w:r></w:p></w:body></w:document>`)
	if err := zw.Close(); err != nil {
		t.Fatal(err)
	}
	return buf.Bytes()
}

func TestAttachmentTextExtraction(t *testing.T) {
	dir := t.TempDir()
	longText := strings.Repeat("x", 6000) + "TAIL-SENTINEL"
	textPath := filepath.Join(dir, "long.txt")
	if err := os.WriteFile(textPath, []byte(longText), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := attachmentText(textPath, Attachment{Name: "long.txt", MIME: "text/plain", Preview: "text"}, attachmentTextPerFile); !ok || !strings.Contains(got, "TAIL-SENTINEL") {
		t.Fatalf("long text was not read fully: ok=%v len=%d", ok, len(got))
	}
	docxPath := filepath.Join(dir, "report.docx")
	if err := os.WriteFile(docxPath, makeDocx(t, "DOCX-SENTINEL"), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := attachmentText(docxPath, Attachment{Name: "report.docx", Preview: "office"}, attachmentTextPerFile); !ok || !strings.Contains(got, "DOCX-SENTINEL") {
		t.Fatalf("docx text extraction failed: ok=%v got=%q", ok, got)
	}
	pdfPath := filepath.Join(dir, "brief.pdf")
	pdf := "%PDF-1.4\n1 0 obj\n<< /Length 60 >>\nstream\nBT (PDF-SENTINEL) Tj ET\nendstream\nendobj\n%%EOF\n"
	if err := os.WriteFile(pdfPath, []byte(pdf), 0o600); err != nil {
		t.Fatal(err)
	}
	if got, ok := attachmentText(pdfPath, Attachment{Name: "brief.pdf", MIME: "application/pdf", Preview: "pdf"}, attachmentTextPerFile); !ok || !strings.Contains(got, "PDF-SENTINEL") {
		t.Fatalf("pdf text extraction failed: ok=%v got=%q", ok, got)
	}
}

func multipartFileBody(t *testing.T, text, requestID, name, content string) (string, *bytes.Buffer) {
	t.Helper()
	var body bytes.Buffer
	form := multipart.NewWriter(&body)
	_ = form.WriteField("text", text)
	_ = form.WriteField("requestId", requestID)
	part, err := form.CreateFormFile("files", name)
	if err != nil {
		t.Fatal(err)
	}
	_, _ = io.WriteString(part, content)
	if err := form.Close(); err != nil {
		t.Fatal(err)
	}
	return form.FormDataContentType(), &body
}

func TestQueuedFileMessageWaitsForCurrentTurn(t *testing.T) {
	entered := make(chan struct{}, 4)
	release := make(chan struct{})
	var mu sync.Mutex
	var prompts []string
	s := New(t.TempDir(), fakeObjects{content: fmt.Sprintf(providerYAML, "http://unused")}, fakeSecrets{val: "fixture"})
	s.postChatHook = func(ctx context.Context, cfg resolvedCfg, payload map[string]any) (string, error) {
		msgs, ok := payload["messages"].([]map[string]any)
		if !ok {
			return "标题", nil
		}
		prompt, _ := msgs[1]["content"].(string)
		mu.Lock()
		prompts = append(prompts, prompt)
		mu.Unlock()
		entered <- struct{}{}
		select {
		case <-release:
		case <-ctx.Done():
			return "", ctx.Err()
		}
		return "答复", nil
	}
	mux := http.NewServeMux()
	s.Register(mux)
	sid := createSession(t, s, "{}")["sessionId"].(string)
	path := "/v1/chat/sessions/" + sid + "/messages"

	rec := httptest.NewRecorder()
	req := httptest.NewRequest(http.MethodPost, path+"?async=1", strings.NewReader(`{"text":"第一","requestId":"t1"}`))
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted {
		t.Fatalf("first message: %d %s", rec.Code, rec.Body.String())
	}
	select {
	case <-entered:
	case <-time.After(2 * time.Second):
		t.Fatal("first turn did not start")
	}
	typ, body := multipartFileBody(t, "看附件", "file-q1", "notes.txt", "FILE-BODY-SENTINEL")
	rec = httptest.NewRecorder()
	req = httptest.NewRequest(http.MethodPost, path, body)
	req.Header.Set("Content-Type", typ)
	mux.ServeHTTP(rec, req)
	if rec.Code != http.StatusAccepted || !strings.Contains(rec.Body.String(), `"queued":true`) {
		t.Fatalf("upload during turn was not queued: %d %s", rec.Code, rec.Body.String())
	}
	state := httptest.NewRecorder()
	mux.ServeHTTP(state, httptest.NewRequest(http.MethodGet, "/v1/chat/sessions/"+sid+"/state", nil))
	if !strings.Contains(state.Body.String(), `"queueDepth":1`) || !strings.Contains(state.Body.String(), `"running":true`) {
		t.Fatalf("state did not report queue: %s", state.Body.String())
	}
	close(release)
	deadline := time.Now().Add(4 * time.Second)
	for time.Now().Before(deadline) {
		mu.Lock()
		n := len(prompts)
		mu.Unlock()
		if n == 2 {
			break
		}
		time.Sleep(10 * time.Millisecond)
	}
	mu.Lock()
	defer mu.Unlock()
	if len(prompts) != 2 || !strings.Contains(prompts[1], "FILE-BODY-SENTINEL") || !strings.Contains(prompts[1], "看附件") {
		t.Fatalf("queued attachment content missing: %d %q", len(prompts), prompts)
	}
	tr := httptest.NewRecorder()
	mux.ServeHTTP(tr, httptest.NewRequest(http.MethodGet, "/v1/chat/sessions/"+sid, nil))
	var out struct {
		Events []Event `json:"events"`
	}
	_ = json.Unmarshal(tr.Body.Bytes(), &out)
	assistants := 0
	for _, ev := range out.Events {
		if ev.Type == "assistant/message" {
			assistants++
		}
	}
	if assistants != 2 {
		t.Fatalf("expected two completed replies, got %d", assistants)
	}
}
