package main

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"net/http"
	"net/http/httptest"
	"os"
	"path/filepath"
	"strings"
	"sync"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

func TestModelPoolCheckDue(t *testing.T) {
	now := time.Now()
	for _, tc := range []struct {
		name string
		obs  providerhealth.Observation
		due  bool
	}{
		{"未检查", providerhealth.Observation{Status: "broken", Reason: "unchecked"}, true},
		{"手动标记的异常保持", providerhealth.Observation{Status: "broken", Reason: "manual-broken", CheckedAt: now.Add(-48 * time.Hour)}, false},
		{"健康且新鲜", providerhealth.Observation{Status: "ok", Reason: "call-succeeded", CheckedAt: now.Add(-time.Hour)}, false},
		{"健康但陈旧", providerhealth.Observation{Status: "ok", Reason: "call-succeeded", CheckedAt: now.Add(-modelPoolRefreshAfter - time.Minute)}, true},
		{"异常未到冷却", providerhealth.Observation{Status: "broken", Reason: "rate-limited", CheckedAt: now.Add(-29 * time.Minute)}, false},
		{"异常已到冷却", providerhealth.Observation{Status: "broken", Reason: "quota-exhausted", CheckedAt: now.Add(-30 * time.Minute)}, true},
		{"观察已过期", providerhealth.Observation{Status: "broken", Reason: "expired", CheckedAt: now.Add(-25 * time.Hour)}, true},
	} {
		if got := modelPoolCheckDue(tc.obs, now, 30*time.Minute); got != tc.due {
			t.Errorf("%s: due=%v", tc.name, got)
		}
	}
}

func TestModelPoolUnhealthyAfter(t *testing.T) {
	for _, tc := range []struct {
		raw  any
		want time.Duration
	}{
		{nil, modelPoolDefaultUnhealthyAfter},
		{"30m", 30 * time.Minute},
		{int(90), 90 * time.Second},
		{"bad", modelPoolDefaultUnhealthyAfter},
		{"-5m", modelPoolDefaultUnhealthyAfter},
	} {
		var policy *schemelib.PoolSpecHealthPolicy
		if tc.raw != nil {
			policy = &schemelib.PoolSpecHealthPolicy{UnhealthyAfter: tc.raw}
		}
		if got := modelPoolUnhealthyAfter(policy); got != tc.want {
			t.Errorf("unhealthyAfter=%#v: %v, want %v", tc.raw, got, tc.want)
		}
	}
}

func TestModelPoolProbe(t *testing.T) {
	var mu sync.Mutex
	var auth []string
	var bodies []map[string]any
	status, code := http.StatusOK, ""
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		mu.Lock()
		auth = append(auth, r.Header.Get("Authorization"))
		bodies = append(bodies, body)
		mu.Unlock()
		w.WriteHeader(status)
		if code != "" {
			_, _ = w.Write([]byte(`{"error":{"code":"` + code + `"}}`))
		}
	}))
	t.Cleanup(srv.Close)
	base := srv.URL + "/v1"
	for _, tc := range []struct {
		status int
		code   string
		want   string
	}{
		{http.StatusOK, "", "model-confirmed"},
		{http.StatusTooManyRequests, "", "rate-limited"},
		{http.StatusUnauthorized, "", "authorization-required"},
		{http.StatusPaymentRequired, "", "quota-exhausted"},
		{http.StatusBadRequest, "insufficient_quota", "quota-exhausted"},
		{http.StatusServiceUnavailable, "", "model-gateway"},
		{http.StatusFound, "", "model-invalid-response"}, // 不跟随重定向
	} {
		status, code = tc.status, tc.code
		if got := modelPoolProbe(t.Context(), srv.Client(), base, "flash", "fixture-key"); got != tc.want {
			t.Errorf("status=%d code=%q: %s, want %s", tc.status, tc.code, got, tc.want)
		}
	}
	mu.Lock()
	request, bearer := bodies[0], auth[0]
	mu.Unlock()
	if bearer != "Bearer fixture-key" || request["model"] != "flash" || request["max_tokens"] != float64(1) || request["stream"] != false {
		t.Fatalf("最小推理请求形态不符: auth=%q body=%v", bearer, request)
	}
	for _, bad := range []struct{ base, key string }{
		{"http://model.example/v1", "fixture-key"},
		{"https://user:pass@model.example/v1", "fixture-key"},
		{base + "?x=1", "fixture-key"},
		{base, " "},
	} {
		want := "invalid-endpoint"
		if bad.key == " " && bad.base == base {
			want = "missing-credential"
		}
		if got := modelPoolProbe(t.Context(), srv.Client(), bad.base, "flash", bad.key); got != want {
			t.Errorf("base=%q key=%q: %s, want %s", bad.base, bad.key, got, want)
		}
	}
}

type poolHealthRepo struct {
	repository.Repository
	rows map[string]*repository.Object
}

func (r poolHealthRepo) Get(_ context.Context, kind, scope, name string) (*repository.Object, error) {
	o := r.rows[kind+"/"+scope+"/"+name]
	if o == nil {
		return nil, repository.ErrNotFound
	}
	return o, nil
}

func (r poolHealthRepo) List(_ context.Context, kind, scope string) ([]*repository.Object, error) {
	var out []*repository.Object
	for _, o := range r.rows {
		if o.Kind == kind && o.Scope == scope {
			out = append(out, o)
		}
	}
	return out, nil
}

// writePoolObservation 落一条带时间戳的历史观察（额度用尽后入池前的最后一次记录）。
func writePoolObservation(t *testing.T, dir, ref string, at time.Time, status, reason string) {
	t.Helper()
	raw, _ := json.Marshal(providerhealth.Observation{Status: status, Reason: reason, CheckedAt: at, Revision: 1})
	name := fmt.Sprintf("%x.json", sha256.Sum256([]byte(ref)))
	if err := os.WriteFile(filepath.Join(dir, name), raw, 0o600); err != nil {
		t.Fatal(err)
	}
}

func TestModelPoolHealthRound(t *testing.T) {
	var reg providerhealth.Registry
	dir := t.TempDir()
	if err := reg.Open(dir); err != nil {
		t.Fatal(err)
	}
	old := time.Now().Add(-providerhealth.TTL - time.Hour)
	writePoolObservation(t, dir, "Provider/global/two", old, "broken", "rate-limited")
	writePoolObservation(t, dir, "Provider/global/stale", old, "ok", "call-succeeded")
	for ref, reason := range map[string]string{"Provider/global/manual": "manual-broken", "Provider/global/one": "call-succeeded"} {
		if err := reg.Record(ref, 1, reason); err != nil {
			t.Fatal(err)
		}
	}

	var mu sync.Mutex
	hits := map[string]int{}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		mu.Lock()
		hits[r.Header.Get("Authorization")]++
		mu.Unlock()
		// 复查期间真实调用先回了失败回执，较新的观察必须保留。
		if r.Header.Get("Authorization") == "Bearer k-race" {
			_ = reg.Record("Provider/global/race", 1, "call-failed")
		}
		_, _ = w.Write([]byte(`{"choices":[]}`))
	}))
	t.Cleanup(srv.Close)

	account := "{connector: ConnectorOps/global/dsh, trustLevel: external, auth: {scheme: bearer, secret: {source: 'secret:%s'}}, config: {baseUrl: '%s', defaultModel: flash, system_group: dev}}"
	names := []string{"one", "two", "manual", "off", "stale", "race", "new"}
	rows := map[string]*repository.Object{}
	add := func(kind, name, spec string) {
		rows[kind+"/global/"+name] = &repository.Object{Kind: kind, Scope: "global", Name: name, ResourceVersion: 1,
			Content: []byte(fmt.Sprintf("kind: %s\nmetadata: {scope: global, name: %s}\nspec: %s\n", kind, name, spec))}
	}
	var members []string
	for _, n := range names {
		members = append(members, "{ref: Provider/global/"+n+"}")
	}
	add("Pool", "accounts", "{type: provider, healthPolicy: {unhealthyAfter: 30m}, members: ["+strings.Join(members, ", ")+"]}")
	add("Pool", "shared", "{type: provider, members: [{ref: Provider/global/new}]}")
	add("Pool", "agents", "{type: agent, members: [{ref: Provider/global/new}]}")
	for _, n := range names {
		spec := fmt.Sprintf(account, n, srv.URL+"/v1")
		if n == "off" {
			spec = strings.Replace(spec, "connector:", "enabled: false, connector:", 1)
		}
		add("Provider", n, spec)
	}
	keys := map[string]string{}
	for _, n := range names {
		keys["secret:"+n] = "k-" + n
	}
	var lines []string
	c := &modelPoolChecker{repo: poolHealthRepo{rows: rows}, secrets: fakeResolver{vals: keys}, health: &reg, client: srv.Client(),
		logf: func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }}

	got := c.round(t.Context(), time.Now())
	// 到期：two（入池前的旧失败）、stale（读取为过期的陈旧健康观察）、race 与 new（未检查；
	// new 被两个池共享只查一次）。不到期：one（新鲜健康）、manual（手动标记）、off（已禁用）。
	// 回池：two、stale、new；race 被更新的失败回执压住。
	if got.members != len(names) || got.checked != 4 || got.recovered != 3 {
		t.Fatalf("round=%+v，期望 members=7 checked=4 recovered=3", got)
	}
	mu.Lock()
	defer mu.Unlock()
	for key, want := range map[string]int{"Bearer k-two": 1, "Bearer k-stale": 1, "Bearer k-race": 1, "Bearer k-new": 1, "Bearer k-one": 0, "Bearer k-manual": 0, "Bearer k-off": 0} {
		if hits[key] != want {
			t.Errorf("%s 请求数=%d，期望 %d", key, hits[key], want)
		}
	}
	for ref, want := range map[string]providerhealth.Observation{
		"Provider/global/one":    {Status: "ok", Reason: "call-succeeded"},
		"Provider/global/two":    {Status: "ok", Reason: "model-confirmed"},
		"Provider/global/stale":  {Status: "ok", Reason: "model-confirmed"},
		"Provider/global/new":    {Status: "ok", Reason: "model-confirmed"},
		"Provider/global/manual": {Status: "broken", Reason: "manual-broken"},
		"Provider/global/race":   {Status: "broken", Reason: "call-failed"},
		"Provider/global/off":    {Status: "broken", Reason: "unchecked"},
	} {
		if obs := reg.Read(ref, 1); obs.Status != want.Status || obs.Reason != want.Reason {
			t.Errorf("%s = %s(%s)，期望 %s(%s)", ref, obs.Status, obs.Reason, want.Status, want.Reason)
		}
	}
	if obs := reg.Read("Provider/global/one", 1); time.Since(obs.CheckedAt) > time.Minute {
		t.Error("未到期的健康成员不应被改写")
	}
	if len(lines) != 4 {
		t.Errorf("逐成员留痕 %d 行，期望 4", len(lines))
	}
}
