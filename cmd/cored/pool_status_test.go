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

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/poolstatus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// probeTLSClient / probeBase 供探针形态用例复用。
type probeServer struct {
	mu      sync.Mutex
	auth    []string
	custom  map[string][]string
	bodies  []map[string]any
	status  int
	code    string
	handler func(http.ResponseWriter, *http.Request)
}

func newProbeServer(t *testing.T, mutate func(*probeServer)) (*httptest.Server, *probeServer) {
	t.Helper()
	s := &probeServer{status: http.StatusOK, custom: map[string][]string{}}
	if mutate != nil {
		mutate(s)
	}
	srv := httptest.NewTLSServer(http.HandlerFunc(func(w http.ResponseWriter, r *http.Request) {
		if r.Method != http.MethodPost || r.URL.Path != "/v1/chat/completions" {
			http.Error(w, "not found", http.StatusNotFound)
			return
		}
		var body map[string]any
		_ = json.NewDecoder(r.Body).Decode(&body)
		s.mu.Lock()
		s.auth = append(s.auth, r.Header.Get("Authorization"))
		s.custom["x-opencode-session"] = append(s.custom["x-opencode-session"], r.Header.Get("x-opencode-session"))
		s.custom["x-under-test"] = append(s.custom["x-under-test"], r.Header.Get("x-under-test"))
		s.bodies = append(s.bodies, body)
		s.mu.Unlock()
		w.WriteHeader(s.status)
		if s.code != "" {
			_, _ = w.Write([]byte(`{"error":{"code":"` + s.code + `"}}`))
		}
		if s.handler != nil {
			s.handler(w, r)
		}
	}))
	t.Cleanup(srv.Close)
	return srv, s
}

func TestModelPoolProbe(t *testing.T) {
	srv, s := newProbeServer(t, nil)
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
		s.mu.Lock()
		s.status, s.code = tc.status, tc.code
		s.mu.Unlock()
		if got := modelPoolProbe(t.Context(), srv.Client(), base, "flash", "fixture-key", nil); got != tc.want {
			t.Errorf("status=%d code=%q: %s, want %s", tc.status, tc.code, got, tc.want)
		}
	}
	s.mu.Lock()
	request, bearer, session := s.bodies[0], s.auth[0], s.custom["x-opencode-session"][0]
	s.mu.Unlock()
	if bearer != "Bearer fixture-key" || request["model"] != "flash" || request["max_tokens"] != float64(1) || request["stream"] != false {
		t.Fatalf("最小推理请求形态不符: auth=%q body=%v", bearer, request)
	}
	if session != "" {
		t.Fatalf("未声明 probeHeaders 时不应携带业务请求头: %q", session)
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
		if got := modelPoolProbe(t.Context(), srv.Client(), bad.base, "flash", bad.key, nil); got != want {
			t.Errorf("base=%q key=%q: %s, want %s", bad.base, bad.key, got, want)
		}
	}
}

// 声明的业务请求头随探针发送；平台决定的认证与内容类型不可被声明覆盖。
func TestModelPoolProbeSendsDeclaredHeaders(t *testing.T) {
	srv, s := newProbeServer(t, nil)
	headers, err := modelProbeHeaders(map[string]string{"x-opencode-session": "cored-status-check", "x-under-test": "kept"})
	if err != nil {
		t.Fatal(err)
	}
	headers.Set("Authorization", "Bearer evil")
	headers.Set("Content-Type", "text/plain")
	got := modelPoolProbe(t.Context(), srv.Client(), srv.URL+"/v1", "flash", "fixture-key", headers)
	if got != "model-confirmed" {
		t.Fatalf("probe=%s", got)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	if s.custom["x-opencode-session"][0] != "cored-status-check" || s.custom["x-under-test"][0] != "kept" {
		t.Fatalf("声明头未按声明发送: %v", s.custom)
	}
	if s.auth[0] != "Bearer fixture-key" {
		t.Fatalf("认证头被声明覆盖: %q", s.auth[0])
	}
}

func TestModelProbeHeaders(t *testing.T) {
	if headers, err := modelProbeHeaders(map[string]string{"x-opencode-session": "cored-status-check"}); err != nil || headers.Get("X-Opencode-Session") != "cored-status-check" {
		t.Fatalf("合法声明: %v %v", headers, err)
	}
	for name, declared := range map[string]map[string]string{
		"保留认证头":     {"Authorization": "x"},
		"保留内容类型":    {"content-type": "x"},
		"保留连接控制":    {"Connection": "close"},
		"凭据引用形态":    {"x-session": "secret:session-id"},
		"名称非法":      {"x session": "v"},
		"名称非 ASCII": {"会话": "v"},
		"值含换行":      {"x-session": "a\nb"},
		"值过长":       {"x-session": strings.Repeat("x", modelProbeHeaderSize+1)},
	} {
		if _, err := modelProbeHeaders(declared); err == nil {
			t.Errorf("%s: 应拒绝 %v", name, declared)
		}
	}
	many := map[string]string{}
	for i := 0; i <= modelProbeHeaderMax; i++ {
		many[fmt.Sprintf("x-h-%d", i)] = "v"
	}
	if _, err := modelProbeHeaders(many); err == nil {
		t.Error("超过条数上限应拒绝")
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

// 巡检轮是通用的：遍历全局 Pool，成员类型的复查实现认领后才复查；Agent 池成员无实现即跳过。
func TestPoolStatusRound(t *testing.T) {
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
	add("Pool", "agents", "{type: agent, members: [{ref: Agent/global/dummy}]}")
	add("Agent", "dummy", "{runtime: dsh, defaultProvider: Provider/global/one}")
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
	probes := &poolstatus.Registry{}
	probes.Register(schemelib.KindProvider, modelAccountProbe{secrets: fakeResolver{vals: keys}, client: srv.Client(),
		logf: func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }})
	c := &poolStatusChecker{repo: poolHealthRepo{rows: rows}, health: &reg, probes: probes,
		logf: func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }}

	got := c.round(t.Context(), time.Now())
	// 到期：two（入池前的旧失败）、stale（读取为过期的陈旧健康观察）、race 与 new（未检查；
	// new 被两个池共享只查一次）。不到期：one（新鲜健康）、manual（手动标记）、off（已禁用）、
	// dummy（Agent 池成员，无注册实现）。回池：two、stale、new；race 被更新的失败回执压住。
	if got.members != 8 || got.checked != 4 || got.recovered != 3 || got.skipped != 4 {
		t.Fatalf("round=%+v，期望 members=8 checked=4 recovered=3 skipped=4", got)
	}
	mu.Lock()
	for key, want := range map[string]int{"Bearer k-two": 1, "Bearer k-stale": 1, "Bearer k-race": 1, "Bearer k-new": 1, "Bearer k-one": 0, "Bearer k-manual": 0, "Bearer k-off": 0} {
		if hits[key] != want {
			t.Errorf("%s 请求数=%d，期望 %d", key, hits[key], want)
		}
	}
	mu.Unlock()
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
	// 逐成员留痕（two/stale/race/new）各一条；汇总行由巡检循环打出，不在 round 内。
	if len(lines) != 4 {
		t.Errorf("留痕 %d 行，期望 4", len(lines))
	}
}

// 模型账号形态的成员才被认领；machine 等其他 Provider 形态不认领，观察不动。
func TestPoolStatusUnclaimedProviderShapes(t *testing.T) {
	var reg providerhealth.Registry
	if err := reg.Open(t.TempDir()); err != nil {
		t.Fatal(err)
	}
	srv, _ := newProbeServer(t, nil)
	rows := map[string]*repository.Object{}
	add := func(kind, name, spec string) {
		rows[kind+"/global/"+name] = &repository.Object{Kind: kind, Scope: "global", Name: name, ResourceVersion: 1,
			Content: []byte(fmt.Sprintf("kind: %s\nmetadata: {scope: global, name: %s}\nspec: %s\n", kind, name, spec))}
	}
	add("Pool", "mixed", "{type: provider, members: [{ref: Provider/global/machine-a}, {ref: Provider/global/cli-a}]}")
	add("Provider", "machine-a", "{kind: machine, endpoint: 'ssh://host', auth: {scheme: bearer, secret: {source: 'secret:k'}}, config: {}}")
	add("Provider", "cli-a", "{connector: ConnectorOps/global/dsh, trustLevel: external, auth: {scheme: bearer, secret: {source: 'secret:k'}}, config: {baseUrl: '"+srv.URL+"/v1', defaultModel: flash, system_group: dev}}")
	var lines []string
	probes := &poolstatus.Registry{}
	probes.Register(schemelib.KindProvider, modelAccountProbe{secrets: fakeResolver{vals: map[string]string{"secret:k": "kk"}}, client: srv.Client(),
		logf: func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }})
	c := &poolStatusChecker{repo: poolHealthRepo{rows: rows}, health: &reg, probes: probes,
		logf: func(f string, a ...any) { lines = append(lines, fmt.Sprintf(f, a...)) }}
	got := c.round(t.Context(), time.Now())
	if got.members != 2 || got.checked != 1 || got.skipped != 1 {
		t.Fatalf("round=%+v，期望 members=2 checked=1 skipped=1（machine 形态不认领）", got)
	}
}
