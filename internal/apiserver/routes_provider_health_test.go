package apiserver

import (
	"context"
	"encoding/json"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/providerhealth"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"net/http"
	"net/http/httptest"
	"strings"
	"testing"
	"time"
)

type probeObjects struct{ *providerMemory }

func (o probeObjects) List(_ context.Context, k, s string) (out []*repository.Object, err error) {
	for _, v := range o.rows {
		if v.Kind == k && v.Scope == s {
			out = append(out, v)
		}
	}
	return
}
func TestProviderHealthRoute(t *testing.T) {
	store := &providerhealth.Registry{}
	dir := t.TempDir()
	if e := store.Open(dir); e != nil {
		t.Fatal(e)
	}
	repo := probeObjects{&providerMemory{rows: map[string]*repository.Object{}}}
	add := func(k, n, s string) {
		repo.rows[n] = &repository.Object{Kind: k, Scope: "global", Name: n, ResourceVersion: 1, Content: []byte("spec: " + s)}
	}
	add("Provider", "p", "{connector: sample}")
	add("Agent", "a", "{defaultProvider: Provider/global/p}")
	add("ConnectorOps", "sample", "{config: {healthProbeOp: echo, healthProbeProtocol: agent-echo-v1}, ops: [echo]}")
	reason := "model-gateway"
	calls := 0
	started, finish := make(chan struct{}, 1), make(chan struct{}, 1)
	d := &deps{objects: repo, applier: repo, o: &options{perm: permission.NewLoadedSystem(), health: store, probeContext: context.Background(), providerProbe: func(_ context.Context, ref string, rv int64, a, c, op string) string {
		if ref != "Provider/global/p" || a != "Agent/global/a" || c != "sample" || op != "echo" || rv != 1 {
			t.Fatal("wrong binding")
		}
		calls++
		started <- struct{}{}
		<-finish
		return reason
	}}}
	mux := http.NewServeMux()
	registerProviderHealth(d, mux)
	add("Provider", "other", "{connector: different}")
	add("Provider", "q", "{connector: ConnectorOps/global/sample}")
	r := httptest.NewRequest("GET", "/v1/connector-providers/sample", nil)
	r.Header.Set(SubjectHeader, `{"user":"t","roles":["global/admin"]}`)
	w := httptest.NewRecorder()
	mux.ServeHTTP(w, withSubjectSource(r, SubjectSourceSession))
	if w.Code != 200 || strings.TrimSpace(w.Body.String()) != `{"providers":["p","q"]}` || calls != 0 {
		t.Fatal(w.Code, w.Body.String())
	}
	post := func(body string, auth bool, code int) {
		r := httptest.NewRequest("POST", "/v1/provider-health/global/p", strings.NewReader(body))
		r.Header.Set("Content-Type", "application/json")
		r.Header.Set(SubjectHeader, `{"user":"t","roles":["global/admin"]}`)
		if auth {
			r = withSubjectSource(r, SubjectSourceSession)
		}
		w := httptest.NewRecorder()
		mux.ServeHTTP(w, r)
		if w.Code != code {
			t.Fatalf("want %d got %d %s", code, w.Code, w.Body.String())
		}
	}
	const probe = `{"action":"test","revision":1,"agent":"Agent/global/a","agentRevision":1}`
	post(probe, false, 401)
	post(`{"action":"ok","revision":1,"prompt":"untrusted"}`, true, 400)
	post(`{"action":"ok","revision":2}`, true, 409)
	post(`{"action":"broken","revision":1}`, true, 200)
	post(`{"action":"ok","revision":1}`, true, 200)
	if calls != 0 || store.Read("Provider/global/p", 1).Reason != "manual-ok" {
		t.Fatal("bad manual record")
	}
	runProbe := func() {
		t.Helper()
		post(probe, true, 202)
		select {
		case <-started:
		case <-time.After(2 * time.Second):
			t.Fatal("probe did not start")
		}
		get := func() providerStatus {
			r := httptest.NewRequest("GET", "/v1/provider-health/global/p", nil)
			r.Header.Set(SubjectHeader, `{"user":"t","roles":["global/admin"]}`)
			w := httptest.NewRecorder()
			mux.ServeHTTP(w, withSubjectSource(r, SubjectSourceSession))
			var status providerStatus
			if w.Code != 200 || json.Unmarshal(w.Body.Bytes(), &status) != nil {
				t.Fatal("read failed")
			}
			return status
		}
		job := get().Probe
		if job == nil || job.ID == "" || job.Agent != "Agent/global/a" {
			t.Fatal("missing progress")
		}
		post(probe, true, 409)
		post(`{"action":"ok","revision":1}`, true, 409)
		finish <- struct{}{}
		for limit := time.Now().Add(2 * time.Second); time.Now().Before(limit); {
			status := get()
			if status.Probe == nil && status.Observation.TestID == job.ID {
				return
			}
			time.Sleep(time.Millisecond)
		}
		t.Fatal("missing async receipt")
	}
	runProbe()
	if store.Read("Provider/global/p", 1).Reason != "model-gateway" {
		t.Fatal("false positive")
	}
	reason = "model-confirmed"
	runProbe()
	if e := store.Open(dir); e != nil {
		t.Fatal(e)
	}
	state := store.Read("Provider/global/p", 1)
	if state.Status != "ok" || state.Agent != "Agent/global/a" || state.Reason != reason || calls != 2 {
		t.Fatal(state)
	}
	add("ConnectorOps", "sample", "{ops: [echo]}")
	post(probe, true, 422)
	if calls != 2 || store.Read("Provider/global/p", 1) != state {
		t.Fatal("unsupported operation changed state")
	}
}

func TestProbeModelPoolOnlyExplicitMembers(t *testing.T) {
	repo := probeObjects{&providerMemory{rows: map[string]*repository.Object{}}}
	repo.rows["accounts"] = &repository.Object{Kind: "Pool", Scope: "global", Name: "accounts", Content: []byte("spec: {type: provider, members: [{ref: Provider/global/second}, {ref: Provider/global/foreign}]}")}
	d := &deps{objects: repo}
	a := map[string]any{"providers": []any{"Provider/global/second", "Provider/global/unused"}, "selections": []any{map[string]any{"purpose": "model", "pool": "Pool/global/accounts"}}}
	for _, k := range []string{"second", "unused", "foreign"} {
		if d.modelProbeMember(t.Context(), a, "Provider/global/"+k) != (k == "second") {
			t.Fatal(k)
		}
	}
}
