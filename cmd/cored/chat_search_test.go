package main

import (
	"context"
	"encoding/json"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/secretstore"
)

func setSearchEndpoints(t *testing.T, brave, bing string) {
	t.Helper()
	oldBrave, oldBing := braveSearchURL, bingSearchURL
	braveSearchURL, bingSearchURL = brave, bing
	t.Cleanup(func() { braveSearchURL, bingSearchURL = oldBrave, oldBing })
}

func clearBraveEnv(t *testing.T) {
	t.Helper()
	t.Setenv("BRAVE_SEARCH_API_KEY", "")
	t.Setenv("BRAVE_API_KEY", "")
}

func TestWebSearchBrave(t *testing.T) {
	clearBraveEnv(t)
	var gotPath, gotQuery, gotToken, gotAccept string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotPath = r.URL.Path
		gotQuery = r.URL.Query().Get("q")
		gotToken = r.Header.Get("X-Subscription-Token")
		gotAccept = r.Header.Get("Accept")
		w.Header().Set("Content-Type", "application/json")
		_, _ = w.Write([]byte(`{"web":{"results":[{"title":"示例 <b>标题</b>","url":"https://example.test/a","description":"示例 摘要","age":"2026-12-26"}]}}`))
	}))
	defer srv.Close()
	t.Setenv("BRAVE_SEARCH_API_KEY", "brave-test-key")
	setSearchEndpoints(t, srv.URL, srv.URL+"/bing")

	tools := &coredChatTools{}
	out, err := tools.webSearch(context.Background(), map[string]any{"q": "北京 天气", "count": float64(3)})
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Provider string         `json:"provider"`
		Count    int            `json:"count"`
		Results  []webSearchHit `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("invalid JSON %q: %v", out, err)
	}
	if gotPath != "/" || gotQuery != "北京 天气" || gotToken != "brave-test-key" || gotAccept != "application/json" {
		t.Fatalf("brave request path=%q q=%q token=%q accept=%q", gotPath, gotQuery, gotToken, gotAccept)
	}
	if res.Provider != "brave" || res.Count != 1 || len(res.Results) != 1 || res.Results[0].Title != "示例 标题" || res.Results[0].URL != "https://example.test/a" {
		t.Fatalf("brave result = %+v", res)
	}
}

func TestWebSearchBraveUsesSecretStore(t *testing.T) {
	clearBraveEnv(t)
	var gotToken string
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		gotToken = r.Header.Get("X-Subscription-Token")
		_, _ = w.Write([]byte(`{"web":{"results":[]}}`))
	}))
	defer srv.Close()
	setSearchEndpoints(t, srv.URL, srv.URL+"/bing")
	store, err := secretstore.OpenSQLite("")
	if err != nil {
		t.Fatal(err)
	}
	defer store.Close()
	if err := store.Set("brave-search-api-key", "secret-brave-key"); err != nil {
		t.Fatal(err)
	}
	tools := &coredChatTools{secrets: store}
	out, err := tools.webSearch(context.Background(), map[string]any{"q": "test"})
	if err != nil || !strings.Contains(out, `"provider":"brave"`) || gotToken != "secret-brave-key" {
		t.Fatalf("secret search failed: out=%s err=%v token=%q", out, err, gotToken)
	}
}

func TestWebSearchBingFreeFallback(t *testing.T) {
	clearBraveEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.URL.Query().Get("q") != "快乐 搜索" {
			t.Errorf("query=%q", r.URL.Query().Get("q"))
		}
		w.Header().Set("Content-Type", "text/html")
		_, _ = w.Write([]byte(`<ol id="b_results"><li class="b_algo"><h2><a href="https://example.test/bing">免费结果</a></h2><p>来自 Bing 的摘要</p></li></ol>`))
	}))
	defer srv.Close()
	setSearchEndpoints(t, srv.URL, srv.URL+"/bing")

	tools := &coredChatTools{}
	out, err := tools.webSearch(context.Background(), map[string]any{"q": "快乐 搜索"})
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		Provider     string         `json:"provider"`
		FreeFallback bool           `json:"freeFallback"`
		Results      []webSearchHit `json:"results"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("invalid JSON %q: %v", out, err)
	}
	if res.Provider != "bing" || !res.FreeFallback || len(res.Results) != 1 || res.Results[0].Title != "免费结果" || res.Results[0].URL != "https://example.test/bing" {
		t.Fatalf("fallback result = %+v", res)
	}
}

func TestWebSearchNeedsKeyWhenUnavailable(t *testing.T) {
	clearBraveEnv(t)
	srv := httptest.NewServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		http.Error(w, "upstream blocked", http.StatusBadGateway)
	}))
	defer srv.Close()
	setSearchEndpoints(t, srv.URL, srv.URL+"/bing")

	tools := &coredChatTools{}
	out, err := tools.webSearch(context.Background(), map[string]any{"q": "test"})
	if err != nil {
		t.Fatal(err)
	}
	var res struct {
		NeedsKey bool   `json:"needsKey"`
		Error    string `json:"error"`
		Hint     string `json:"hint"`
	}
	if err := json.Unmarshal([]byte(out), &res); err != nil {
		t.Fatalf("invalid JSON %q: %v", out, err)
	}
	if !res.NeedsKey || !strings.Contains(res.Hint, "brave-search-api-key") || !strings.Contains(res.Hint, "BRAVE_SEARCH_API_KEY") {
		t.Fatalf("needsKey response = %s", out)
	}
}

func TestWebSearchMissingQuery(t *testing.T) {
	tools := &coredChatTools{}
	out, err := tools.webSearch(context.Background(), map[string]any{})
	if err != nil || !strings.Contains(out, `"error"`) {
		t.Fatalf("missing query: %s %v", out, err)
	}
}

func TestWebSearchRegisteredWithoutWorkspace(t *testing.T) {
	tools := &coredChatTools{}
	if !tools.Supports("web.search") {
		t.Fatal("web.search should be available even without workspace")
	}
	if !sessionchat.IsReadTool("web.search") {
		t.Fatal("web.search should be declared in the chat tool catalog")
	}
}
