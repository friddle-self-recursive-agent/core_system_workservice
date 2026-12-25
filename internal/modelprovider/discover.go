package modelprovider

import (
	"context"
	"encoding/json"
	"io"
	"net/http"
	"net/url"
	"os"
	"regexp"
	"slices"
	"strings"
	"time"
)

// A model list confirms catalogue access only. It does not prove inference or a positive balance.
type Discovery struct {
	Reason string   `json:"reason"`
	Models []string `json:"models,omitempty"`
	Quota  string   `json:"quota"`
}

func Result(reason string) Discovery {
	d := Discovery{Reason: reason, Quota: "unknown"}
	if reason == "quota-exhausted" {
		d.Quota = "exhausted"
	}
	return d
}

var modelName = regexp.MustCompile(`^[A-Za-z0-9][A-Za-z0-9._:/-]{0,119}$`)
var sensitive = regexp.MustCompile(`(?i)(?:^|[._:/-])(?:gh[pousr]_|github_pat_|AKIA|LTAI|sk-|AIza|bearer[._:/-]|token[._:/-]|secret[._:/-]|api[_-]?key[._:/-]|password[._:/-]|authorization[._:/-])[A-Za-z0-9_./:-]{8,}`)

// Apply the same restrictions to CLI receipts, HTTP bodies and declared choices.
func Choices(ids []string, secret string) []string {
	var out []string
	seen := map[string]bool{}
	for _, id := range ids {
		if !modelName.MatchString(id) || sensitive.MatchString(id) || seen[id] || secret != "" && strings.Contains(id, secret) {
			continue
		}
		seen[id] = true
		out = append(out, id)
		if len(out) == 500 {
			break
		}
	}
	return out
}

func Failure(status int, code string) string {
	switch status {
	case 401, 403:
		return "authorization-required"
	case 402:
		return "quota-exhausted"
	}
	switch strings.ToLower(code) {
	case "insufficient_quota", "quota_exhausted", "insufficient_balance", "billing_hard_limit_reached", "usage_limit_reached":
		return "quota-exhausted"
	case "context_length_exceeded", "context_window_exceeded":
		return "context-limit"
	case "max-tokens", "max_output_tokens", "output_limit_exceeded":
		return "output-limit"
	}
	switch {
	case status == 429:
		return "rate-limited"
	case status >= 500:
		return "model-gateway"
	case status == 404 || status == 405:
		return "unsupported"
	}
	return "model-invalid-response"
}

// Discover uses the Provider's own HTTPS endpoint and credential as one binding.
// A caller cannot override paths, follow redirects or submit inference requests.
func Discover(ctx context.Context, client *http.Client, base, key string) Discovery {
	base = strings.TrimRight(strings.TrimSpace(base), "/")
	u, err := url.Parse(base)
	if err != nil || u.Scheme != "https" || u.Hostname() == "" || u.User != nil || u.ForceQuery || u.RawQuery != "" || u.Fragment != "" {
		return Result("invalid-endpoint")
	}
	if strings.TrimSpace(key) == "" {
		return Result("missing-credential")
	}
	google := base == "https://generativelanguage.googleapis.com/v1beta/openai"
	if google {
		base = "https://generativelanguage.googleapis.com/v1beta"
	}
	req, err := http.NewRequestWithContext(ctx, http.MethodGet, base+"/models", nil)
	if err != nil {
		return Result("invalid-endpoint")
	}
	if google {
		req.Header.Set("x-goog-api-key", key)
	} else {
		req.Header.Set("Authorization", "Bearer "+key)
	}
	c := http.Client{Timeout: 15 * time.Second}
	if client != nil {
		c = *client
	}
	c.CheckRedirect = func(*http.Request, []*http.Request) error { return http.ErrUseLastResponse }
	resp, err := c.Do(req)
	if err != nil {
		if ctx.Err() != nil || os.IsTimeout(err) {
			return Result("model-timeout")
		}
		return Result("model-gateway")
	}
	defer resp.Body.Close()
	raw, err := io.ReadAll(io.LimitReader(resp.Body, (1<<20)+1))
	var data struct {
		Data   []struct{ ID string }
		Models []struct {
			Name                       string
			SupportedGenerationMethods []string
		}
		Error *struct{ Code, Type string }
	}
	valid := err == nil && len(raw) <= 1<<20 && json.Unmarshal(raw, &data) == nil
	if resp.StatusCode != 200 || !valid || data.Error != nil {
		var code string
		if valid && data.Error != nil {
			code = data.Error.Code
			if code == "" {
				code = data.Error.Type
			}
		}
		return Result(Failure(resp.StatusCode, code))
	}
	var ids []string
	if google {
		for _, m := range data.Models {
			if slices.Contains(m.SupportedGenerationMethods, "generateContent") {
				ids = append(ids, strings.TrimPrefix(m.Name, "models/"))
			}
		}
	} else {
		for _, m := range data.Data {
			ids = append(ids, m.ID)
		}
	}
	d := Result("catalogue-ready")
	d.Models = Choices(ids, key)
	if len(d.Models) == 0 {
		return Result("no-models")
	}
	return d
}
