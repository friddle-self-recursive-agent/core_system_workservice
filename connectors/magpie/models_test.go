package magpie

import (
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
)

func TestModelListUsesOnlyGatewayBinding(t *testing.T) {
	t.Setenv("TEST_MAGPIE_GATEWAY", "test-gateway")
	t.Setenv("TEST_MAGPIE_WEB", "test-web")
	calls := 0
	s := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		calls++
		if r.Method != "GET" || r.URL.Path != "/v1/models" || r.Header.Get("Authorization") != "Bearer test-gateway" || r.Header.Get("Cookie") != "" {
			t.Error("invalid gateway request")
		}
		_, _ = w.Write([]byte(`{"data":[{"id":"gateway-model"},{"id":"test-gateway"}]}`))
	}))
	defer s.Close()
	for _, base := range []string{s.URL, s.URL + "/v1/"} {
		c := New(Config{BaseURL: base, TokenEnv: "TEST_MAGPIE_GATEWAY", WebKeyEnv: "TEST_MAGPIE_WEB"})
		c.hc = s.Client()
		if _, err := c.Invoke(t.Context(), "model-list", []byte(`{"address":"other"}`)); err == nil {
			t.Fatal("address accepted")
		}
		raw, err := c.Invoke(t.Context(), "model-list", nil)
		if err != nil || !strings.Contains(string(raw), "gateway-model") || strings.Contains(string(raw), "test-gateway") {
			t.Fatal(string(raw), err)
		}
	}
	if calls != 2 {
		t.Fatal(calls)
	}
}
