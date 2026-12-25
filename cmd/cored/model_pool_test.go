package main

import (
	"bytes"
	"context"
	"path/filepath"
	"strings"
	"testing"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

type accountRepo struct {
	repository.Repository
	fixture workFixture
}

func (r accountRepo) Get(ctx context.Context, k, s, n string) (*repository.Object, error) {
	return r.fixture.Get(ctx, k, s, n)
}

const (
	poolRef    = "Pool/global/accounts"
	ruleRef    = "Selector/global/ready"
	accountOne = "Provider/global/model-one"
	accountTwo = "Provider/global/model-two"
)

func accountFixture() (workFixture, workflow.NodeView) {
	f := workFixture{
		"Agent/global/worker":     "{runtime: dsh, defaultProvider: Provider/global/model-one, providers: [Provider/global/model-two], selections: [{purpose: model, pool: Pool/global/accounts, selector: Selector/global/ready}], remote: {provider: machine}}",
		poolRef:                   "{type: provider, fallback: empty, members: [{ref: Provider/global/model-one, labels: {state: paused}}, {ref: Provider/global/model-two, labels: {state: active}}]}",
		ruleRef:                   "{target: provider, filter: {healthyOnly: true, matchLabels: {state: active}}, strategy: roundRobin}",
		"ConnectorOps/global/dsh": "{mode: cli, ops: [dsh-exec], config: {agentAuthScheme: bearer, chrootImage: worker, binary: /bin/false}}",
		accountOne:                "{connector: ConnectorOps/global/dsh, trustLevel: external, auth: {scheme: bearer, secret: {source: 'secret:one'}}, config: {baseUrl: 'https://model.example/v1', defaultModel: flash, system_group: dev}}",
	}
	f[accountTwo] = strings.Replace(f[accountOne], "secret:one", "secret:two", 1)
	return f, workflow.NodeView{Unit: "agent", AgentRef: "Agent/global/worker", AgentWorkRef: "WorkScheme/global/default"}
}
func TestModelAccountDispatch(t *testing.T) {
	f, n := accountFixture()
	ctx := t.Context()
	if err := providerhealth.Current.Record(accountTwo, 1, "model-confirmed"); err != nil {
		t.Fatal(err)
	}
	e, err := resolveWorker(ctx, f, "sample", &n)
	if err != nil {
		t.Fatal(err)
	}
	for _, ref := range []string{poolRef, ruleRef, accountOne, accountTwo} {
		if e.Versions[ref] != 1 {
			t.Fatal("not pinned", ref)
		}
	}
	// The paused account has no key in this store. Only the selected key can resolve.
	r := connectorAgentRuntime{repo: accountRepo{fixture: f}, ops: &opsRunBridge{secrets: fakeResolver{vals: map[string]string{"secret:two": "second-fixture"}}}}
	for _, route := range []modelRoute{{}, {}, {resume: accountTwo}} {
		p, conf, private, files, err := r.prepareRuntime(ctx, n, route)
		if err != nil || p.ref != accountTwo || p.sessionRequest("", "").Model != "flash" || conf.Spec.Remote.Provider != "machine" || !bytes.Contains(private, []byte("second-fixture")) || len(files) != 0 {
			t.Fatalf("routing failed: %v ref=%s", err, p.ref)
		}
	}
	if _, _, _, _, err := r.prepareRuntime(ctx, n, modelRoute{resume: accountOne}); err == nil {
		t.Fatal("resumed with a different account")
	}
	if p, err := r.provider(ctx, n, "bearer", modelRoute{probe: accountOne}); err != nil || p.ref != accountOne {
		t.Fatal("probe redirected", err)
	}
	for _, ref := range []string{poolRef, ruleRef, accountOne, accountTwo, n.AgentRef} {
		n.SchemeVersions[ref]++
		if _, _, _, _, err := r.prepareRuntime(ctx, n, modelRoute{}); err == nil {
			t.Fatal("accepted stale revision", ref)
		}
		n.SchemeVersions[ref]--
	}
}
func TestModelPoolHealthAndRotation(t *testing.T) {
	f, n := accountFixture()
	f[poolRef] = strings.Replace(f[poolRef], "paused", "active", 1)
	pool := fixtureModelPool(t, f)
	var err error
	var reg providerhealth.Registry
	var rotation modelRotation
	if _, err = pool.pick(modelRoute{}, &reg, &modelRotation{}); err == nil {
		t.Fatal("unchecked pool admitted")
	}
	for _, ref := range []string{accountOne, accountTwo} {
		if err = reg.Record(ref, 1, "model-confirmed"); err != nil {
			t.Fatal(err)
		}
	}
	for i, want := range []string{accountOne, accountTwo, accountOne, accountTwo} {
		p, err := pool.pick(modelRoute{}, &reg, &rotation)
		if err != nil || p.ref != want {
			t.Fatalf("run %d: %s, %v", i, p.ref, err)
		}
	}
	if err = reg.Record(accountOne, 1, "quota-exhausted"); err != nil {
		t.Fatal(err)
	}
	if p, err := pool.pick(modelRoute{}, &reg, &rotation); err != nil || p.ref != accountTwo {
		t.Fatal("exhausted account selected", err)
	}
	if err = reg.Record(accountTwo, 1, "authorization-required"); err != nil {
		t.Fatal(err)
	}
	if _, err = pool.pick(modelRoute{}, &reg, &rotation); err == nil {
		t.Fatal("empty pool fell back to default")
	}
	if err = reg.Record(accountOne, 1, "model-confirmed"); err != nil {
		t.Fatal(err)
	}
	if p, err := pool.pick(modelRoute{}, &reg, &rotation); err != nil || p.ref != accountOne {
		t.Fatal("healthy account did not return", err)
	}
	if _, err = resolveWorker(t.Context(), f, "sample", &n); err != nil {
		t.Fatal(err)
	}
}
func TestModelPoolRejectsInvalidBinding(t *testing.T) {
	for _, tc := range []struct{ key, old, new string }{
		{poolRef, "global/model-two", "global/unapproved"}, {poolRef, "global/model-two", "other/model-two"},
		{poolRef, "type: provider", "type: agent"}, {ruleRef, "target: provider", "target: agent"},
		{ruleRef, "healthyOnly: true", "healthyOnly: false"}, {ruleRef, "roundRobin", "random"},
		{ruleRef, "state: active", "state: [active]"}, {ruleRef, "matchLabels", "misspelled"},
		{accountTwo, "model.example", "other.example"}, {accountTwo, "external", "trusted"},
		{accountTwo, "defaultModel: flash", "defaultModel: other"}, {accountTwo, "system_group: dev", "system_group: other"},
		{accountTwo, "ConnectorOps/global/dsh", "ConnectorOps/global/other"}, {accountTwo, "config: {", "config: {credentialFiles: {kubeconfig: 'secret:other'}, "},
		{accountTwo, "secret:two", "env:other"}, {"Agent/global/worker", "Selector/global/ready", "Selector/global/missing"},
	} {
		f, n := accountFixture()
		f[tc.key] = strings.Replace(f[tc.key], tc.old, tc.new, 1)
		if _, err := resolveWorker(t.Context(), f, "sample", &n); err == nil {
			t.Fatal("invalid binding accepted", tc)
		}
	}
}

func TestModelPoolSharedAcrossRestrictedExecutors(t *testing.T) {
	f, n := accountFixture()
	f["Agent/global/worker"] = strings.ReplaceAll(f["Agent/global/worker"], "Provider/global/model-", "Provider/global/local-")
	for _, suffix := range []string{"one", "two"} {
		f["Provider/global/local-"+suffix] = strings.Replace(f["Provider/global/model-"+suffix], "ConnectorOps/global/dsh", "ConnectorOps/global/restricted", 1)
	}
	f["ConnectorOps/global/restricted"] = f["ConnectorOps/global/dsh"]
	ctx := t.Context()
	e, err := resolveWorker(ctx, f, "sample", &n)
	if err != nil || e.Versions[accountTwo] != 1 || e.Versions["Provider/global/local-two"] != 1 {
		t.Fatalf("bindings: %v", err)
	}
	if err = providerhealth.Current.Record(accountTwo, 1, "model-confirmed"); err != nil {
		t.Fatal(err)
	}
	r := connectorAgentRuntime{repo: accountRepo{fixture: f}, ops: &opsRunBridge{secrets: fakeResolver{vals: map[string]string{"secret:two": "isolated"}}}}
	p, _, _, _, err := r.prepareRuntime(ctx, n, modelRoute{})
	if err != nil || p.ref != accountTwo || p.Spec.Connector != "ConnectorOps/global/restricted" || p.machine != "machine" {
		t.Fatalf("restricted route changed %v", err)
	}
	if err = providerhealth.Current.Record("Provider/global/local-two", 1, "manual-broken"); err != nil {
		t.Fatal(err)
	}
	if _, _, _, _, err = r.prepareRuntime(ctx, n, modelRoute{}); err == nil {
		t.Fatal("ignored local provider status")
	}
	if err = providerhealth.Current.Record("Provider/global/local-two", 1, "manual-ok"); err != nil {
		t.Fatal(err)
	}
	f["Provider/global/local-two"] = strings.Replace(f["Provider/global/local-two"], "secret:two", "secret:another", 1)
	if _, _, _, _, err = r.prepareRuntime(ctx, n, modelRoute{}); err == nil {
		t.Fatal("unauthorized secret")
	}
}

func TestModelPoolConcurrentRotation(t *testing.T) {
	f, _ := accountFixture()
	f[poolRef] = strings.Replace(f[poolRef], "paused", "active", 1)
	var cfg agentStartup
	obj, _ := f.Get(t.Context(), "Agent", "global", "worker")
	if err := repository.DecodeObjectSpec(obj.Content, &cfg); err != nil {
		t.Fatal(err)
	}
	p, err := cfg.ModelSelections.modelPool(t.Context(), f, cfg.Provider)
	if err != nil {
		t.Fatal(err)
	}
	var health providerhealth.Registry
	var rotation modelRotation
	for _, ref := range []string{accountOne, accountTwo} {
		if err = health.Record(ref, 1, "model-confirmed"); err != nil {
			t.Fatal(err)
		}
	}
	results := make(chan string, 60)
	for i := 0; i < 60; i++ {
		go func() {
			v, err := p.pick(modelRoute{}, &health, &rotation)
			if err != nil {
				t.Error(err)
			}
			results <- v.ref
		}()
	}
	counts := map[string]int{}
	for i := 0; i < 60; i++ {
		counts[<-results]++
	}
	if counts[accountOne] != 30 || counts[accountTwo] != 30 {
		t.Fatal(counts)
	}
}

func TestModelPoolStatusClassification(t *testing.T) {
	for summary, want := range map[string]string{
		"OpenCode: You've hit your weekly limit":   "quota-exhausted",
		"model proxy HTTP 429: insufficient_quota": "quota-exhausted",
		"model proxy HTTP 429":                     "rate-limited",
		"model proxy HTTP 503":                     "model-gateway",
		"DSH max-tokens":                           "output-limit",
		"DSH context_length_exceeded":              "context-limit",
		"DSH context window exceeded":              "context-limit",
		"DSH: output token limit exceeded":         "output-limit",
		"DSH: 单次输出超限":                              "output-limit",
		"DSH: 账户额度已耗尽":                             "quota-exhausted",
		"untrusted 429 quota":                      "",
		"go test failed":                           "",
	} {
		if got := modelFailureReason("", summary); got != want {
			t.Fatal(summary, got)
		}
	}
}

// 池内调用只刷新共享账号的观察。本地绑定的观察停在入池前的最后一次记录，不得把已恢复的
// 共享账号长期挡在池外；同一个账号以更新的观察为准。
func TestModelPoolLocalBindingObservation(t *testing.T) {
	now := time.Now()
	older := providerhealth.Observation{Status: "ok", Reason: "model-confirmed", CheckedAt: now.Add(-time.Hour)}
	for _, tc := range []struct {
		name    string
		local   providerhealth.Observation
		shared  providerhealth.Observation
		exclude bool
	}{
		{"未检查", providerhealth.Observation{Status: "broken", Reason: "unchecked"}, older, false},
		{"观察已过期", providerhealth.Observation{Status: "broken", Reason: "expired", CheckedAt: now.Add(-providerhealth.TTL - time.Hour)}, older, false},
		{"入池前的旧失败", providerhealth.Observation{Status: "broken", Reason: "rate-limited", CheckedAt: now.Add(-providerhealth.TTL - time.Hour)}, older, false},
		{"仍然新鲜的失败", providerhealth.Observation{Status: "broken", Reason: "rate-limited", CheckedAt: now.Add(-time.Minute)}, older, true},
		{"共享账号其后确认可用", providerhealth.Observation{Status: "broken", Reason: "rate-limited", CheckedAt: now.Add(-time.Hour)},
			providerhealth.Observation{Status: "ok", Reason: "model-confirmed", CheckedAt: now.Add(-time.Minute)}, false},
		{"共享观察尚未记录", providerhealth.Observation{Status: "broken", Reason: "rate-limited", CheckedAt: now.Add(-time.Hour)},
			providerhealth.Observation{Status: "broken", Reason: "unchecked"}, true},
		{"手动标记不被共享观察覆盖", providerhealth.Observation{Status: "broken", Reason: "manual-broken", CheckedAt: now.Add(-3 * providerhealth.TTL)},
			providerhealth.Observation{Status: "ok", Reason: "model-confirmed", CheckedAt: now}, true},
		{"健康", providerhealth.Observation{Status: "ok", Reason: "manual-ok", CheckedAt: now.Add(-time.Hour)}, older, false},
	} {
		if got := localBindingExcludes(tc.local, tc.shared, now); got != tc.exclude {
			t.Errorf("%s: exclude=%v", tc.name, got)
		}
	}
}

func TestColdStartModelPoolBeforeHTTP(t *testing.T) {
	root := t.TempDir()
	var previous, fresh providerhealth.Registry
	if err := previous.Open(filepath.Join(root, "provider-health")); err != nil {
		t.Fatal(err)
	}
	if err := previous.Record(accountTwo, 1, "call-succeeded"); err != nil {
		t.Fatal(err)
	}
	f, _ := accountFixture()
	pool := fixtureModelPool(t, f)
	pick := func() (agentCLIProvider, error) {
		return pool.pick(modelRoute{}, &fresh, &modelRotation{})
	}
	if _, err := pick(); err == nil {
		t.Fatal("empty registry admitted unchecked account")
	}
	dir := filepath.Join(root, "questions")
	boot := coredStartup{flags: &coredFlags{QuestionsDir: &dir}}
	if err := boot.openProviderHealth(&fresh); err != nil {
		t.Fatal(err)
	}
	if got, err := pick(); err != nil || got.ref != accountTwo || boot.http.questionsDir != dir {
		t.Fatalf("first dispatch before HTTP: got %q, error %v", got.ref, err)
	}
	if err := fresh.Record(accountTwo, 1, "manual-broken"); err != nil {
		t.Fatal(err)
	}
	if _, err := pick(); err == nil {
		t.Fatal("persisted success overrode newer failure")
	}
}

func fixtureModelPool(t *testing.T, f workFixture) *modelAccountPool {
	t.Helper()
	var agent agentStartup
	obj, err := f.Get(t.Context(), "Agent", "global", "worker")
	if err != nil {
		t.Fatal(err)
	}
	if err = repository.DecodeObjectSpec(obj.Content, &agent); err != nil {
		t.Fatal(err)
	}
	pool, err := agent.ModelSelections.modelPool(t.Context(), f, agent.Provider)
	if err != nil {
		t.Fatal(err)
	}
	return pool
}
