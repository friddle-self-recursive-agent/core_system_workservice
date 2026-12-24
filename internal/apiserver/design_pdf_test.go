package apiserver

import (
	"bytes"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
)

func TestDesignPDFLayout(t *testing.T) {
	doc := &docrepo.Doc{Repo: "example", Path: "docs/name.md", ContentStr: "---\ntitle: Example\ninternal: metadata-not-body\n---\n# 标题\n\n| Item | Value |\n| --- | --- |\n| 中文 | 42 |\n\n<script>alert(1)</script>\n\n```txt\nlong\n```\n"}
	result, err := designPDFHTML(doc, "标题")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{"default-src 'none'", "<table>", "中文", "<pre>", "<title>标题</title>"} {
		if !strings.Contains(result, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Count(result, "<h1>") != 1 || strings.Contains(result, "<script>") || strings.Contains(result, "metadata-not-body") {
		t.Error("unsafe or duplicated document content")
	}
}

func TestDesignPDFUsesReaderStyles(t *testing.T) {
	dir := t.TempDir()
	t.Setenv("CORED_WEB_DIST", dir)
	for name, content := range map[string]string{
		"version.json":               `{"assets":{"readerStyles":["console.12345678.css","design-reader.AABBCCDD.css"]}}`,
		"console.12345678.css":       ".cc-app { --text: black; }",
		"design-reader.AABBCCDD.css": ".design-doc-prose { color: var(--text); }",
		"design-reader.00000000.css": ".obsolete {}",
	} {
		if err := os.WriteFile(filepath.Join(dir, name), []byte(content), 0600); err != nil {
			t.Fatal(err)
		}
	}
	doc := &docrepo.Doc{Repo: "example", Path: "docs/name.md", ContentStr: "# **Title**\n\n# Section\n"}
	result, err := designPDFHTML(doc, "Title")
	if err != nil {
		t.Fatal(err)
	}
	for _, want := range []string{".cc-app { --text: black; }\n.design-doc-prose", `class="view-inner workspace-page design-doc-reader"`, `class="run-config-document design-doc-prose markdown-body"`, "<code>example/docs/name.md</code>", "<h1>Title</h1>", "<h2>Section</h2>"} {
		if !strings.Contains(result, want) {
			t.Errorf("missing %s", want)
		}
	}
	if strings.Contains(result, ".obsolete") || strings.Count(result, "Title") != 2 {
		t.Error("stale stylesheet or duplicate heading")
	}
}

func TestDesignPDFReadAndVersion(t *testing.T) {
	root := designDocRepo(t, map[string]string{"docs/a.md": "# First page\n\nInitial document\n"})
	ds, err := docrepo.NewSet("docs=" + root)
	if err != nil {
		t.Fatal(err)
	}
	mux := http.NewServeMux()
	registerDesignDocRoutes(mux, ds, nil, nil, nil, nil, nil)
	fetch := func(path string) *httptest.ResponseRecorder {
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, httptest.NewRequest("GET", "/v1/design-docs/docs/"+path, nil))
		return w
	}
	if r := fetch("docs%2Fa.md"); r.Code != 200 || !strings.Contains(r.Body.String(), "Initial document") {
		t.Fatal("missing document")
	}
	if r := fetch("docs%2Fother.md?format=pdf"); r.Code != 404 {
		t.Fatalf("missing document status %d", r.Code)
	}
	if r := fetch("docs%2Fa.md?format=pdf&sha=stale"); r.Code != 409 {
		t.Fatalf("version check %d", r.Code)
	}
	if os.Getenv("CORE_SYSTEM_CHROME") != "" || os.Getenv("CORE_SYSTEM_PDF_CHROME_PORT") != "" {
		r := fetch("docs%2Fa.md?format=pdf")
		if r.Code != 200 || !bytes.HasPrefix(r.Body.Bytes(), []byte("%PDF-")) || r.Header().Get("Content-Type") != "application/pdf" || !strings.Contains(r.Header().Get("Content-Disposition"), "a.pdf") {
			t.Fatalf("export status %d %v", r.Code, r.Header())
		}
	}
}
