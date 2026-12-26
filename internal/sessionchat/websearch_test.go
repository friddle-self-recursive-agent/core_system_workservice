package sessionchat

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"strings"
	"testing"
)

type captureRoundTripper struct {
	payload  map[string]any
	response string
}

func (c *captureRoundTripper) RoundTrip(r *http.Request) (*http.Response, error) {
	body, _ := io.ReadAll(r.Body)
	_ = json.Unmarshal(body, &c.payload)
	return &http.Response{
		StatusCode: http.StatusOK,
		Header:     http.Header{"Content-Type": []string{"application/json"}},
		Body:       io.NopCloser(strings.NewReader(c.response)),
	}, nil
}

type allToolRunner struct{}

func (allToolRunner) Supports(string) bool { return true }
func (allToolRunner) Run(context.Context, string, string) (string, error) {
	return `{}`, nil
}

func toolPayloadTypes(t *testing.T, payload map[string]any) (serverTypes []string, functionNames []string) {
	t.Helper()
	rawTools, _ := payload["tools"].([]any)
	for _, item := range rawTools {
		obj, ok := item.(map[string]any)
		if !ok {
			continue
		}
		if typ, _ := obj["type"].(string); typ != "" && typ != "function" {
			serverTypes = append(serverTypes, typ)
		}
		if fn, ok := obj["function"].(map[string]any); ok {
			if name, _ := fn["name"].(string); name != "" {
				functionNames = append(functionNames, name)
			}
		}
	}
	return serverTypes, functionNames
}

func TestNativeWebSearchKind(t *testing.T) {
	cases := []struct {
		baseURL string
		model   string
		want    string
	}{
		{"https://api.deepseek.com/v1", "deepseek-flash", "deepseek"},
		{"https://api.deepseek.com/v1", "deepseek-v4-pro", ""},
		{"https://open.bigmodel.cn/api/paas/v4", "glm-5.2", "glm"},
		{"https://open.bigmodel.cn/api/paas/v4", "other-model", ""},
		{"https://magpie.tools.yicoson.cn/v1", "deepseek-v4.1-flash", ""},
		{"http://127.0.0.1:8080/v1", "deepseek-flash", ""},
	}
	for _, tc := range cases {
		if got := nativeWebSearchKind(resolvedCfg{BaseURL: tc.baseURL, Model: tc.model}); got != tc.want {
			t.Errorf("nativeWebSearchKind(%s,%s)=%q want %q", tc.baseURL, tc.model, got, tc.want)
		}
	}
}

func TestNativeWebSearchDeclaredAndCitationsRendered(t *testing.T) {
	transport := &captureRoundTripper{response: `{"choices":[{"finish_reason":"stop","message":{"content":"北京今天晴。","annotations":[{"type":"url_citation","url_citation":{"url":"https://example.com/weather","title":"天气"}},{"type":"url_citation","url_citation":{"url":"https://example.com/weather","title":"重复"}}]}}]}`}
	s := New("", nil, nil)
	s.Client = &http.Client{Transport: transport}
	s.ChatTools = allToolRunner{}
	reply, err := s.completeTurnOnce(context.Background(),
		resolvedCfg{BaseURL: "https://api.deepseek.com/v1", Model: "deepseek-flash", APIKey: "test"},
		"", "北京天气", nil, []string{ToolContextFind, ToolWebSearch}, &Session{ID: "s-web-native"}, 1, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	serverTypes, functionNames := toolPayloadTypes(t, transport.payload)
	if len(serverTypes) != 1 || serverTypes[0] != "deepseek_web_search" {
		t.Fatalf("server tools = %v", serverTypes)
	}
	for _, name := range functionNames {
		if name == "web_search" {
			t.Fatalf("client web_search should be filtered when native search is on: %v", functionNames)
		}
	}
	if !strings.Contains(reply, "北京今天晴。") || strings.Count(reply, "https://example.com/weather") != 1 {
		t.Fatalf("reply/citations = %q", reply)
	}
}

func TestGLMNativeWebSearchDeclared(t *testing.T) {
	transport := &captureRoundTripper{response: `{"choices":[{"finish_reason":"stop","message":{"content":"回答"}}]}`}
	s := New("", nil, nil)
	s.Client = &http.Client{Transport: transport}
	s.ChatTools = allToolRunner{}
	if _, err := s.completeTurnOnce(context.Background(),
		resolvedCfg{BaseURL: "https://open.bigmodel.cn/api/paas/v4", Model: "glm-5.2", APIKey: "test"},
		"", "问", nil, []string{ToolWebSearch}, &Session{ID: "s-web-glm"}, 1, nil, ""); err != nil {
		t.Fatal(err)
	}
	serverTypes, functionNames := toolPayloadTypes(t, transport.payload)
	if len(serverTypes) != 1 || serverTypes[0] != "web_search" {
		t.Fatalf("server tools = %v", serverTypes)
	}
	for _, name := range functionNames {
		if name == "web_search" {
			t.Fatalf("client web_search should be filtered for GLM native search: %v", functionNames)
		}
	}
}

func TestProxyProviderKeepsClientWebSearchTool(t *testing.T) {
	transport := &captureRoundTripper{response: `{"choices":[{"finish_reason":"stop","message":{"content":"回答"}}]}`}
	s := New("", nil, nil)
	s.Client = &http.Client{Transport: transport}
	s.ChatTools = allToolRunner{}
	if _, err := s.completeTurnOnce(context.Background(),
		resolvedCfg{BaseURL: "https://magpie.tools.yicoson.cn/v1", Model: "deepseek-v4.1-flash", APIKey: "test"},
		"", "问", nil, []string{ToolContextFind, ToolWebSearch}, &Session{ID: "s-web-proxy"}, 1, nil, ""); err != nil {
		t.Fatal(err)
	}
	serverTypes, functionNames := toolPayloadTypes(t, transport.payload)
	if len(serverTypes) != 0 {
		t.Fatalf("unexpected server tools for proxy provider: %v", serverTypes)
	}
	found := false
	for _, name := range functionNames {
		if name == "web_search" {
			found = true
		}
	}
	if !found {
		t.Fatalf("client web_search missing: %v", functionNames)
	}
}
