package apiserver

import (
	"context"
	"encoding/json"
	"strings"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	mi "github.com/friddle-self-recursive-agent/core_system_workservice/internal/proxyconnector"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

type providerMemory struct {
	ObjectSource
	Applier
	rows map[string]*repository.Object
}

func (m *providerMemory) Get(_ context.Context, _, _, name string) (*repository.Object, error) {
	if v := m.rows[name]; v != nil {
		return v, nil
	}
	return nil, repository.ErrNotFound
}
func (m *providerMemory) Apply(_ context.Context, o *repository.Object, _ apply.Options) (*apply.Result, error) {
	o.ResourceVersion++
	m.rows[o.Name] = o
	return &apply.Result{RV: o.ResourceVersion}, nil
}
func TestMihomoProviderChain(t *testing.T) {
	m := &providerMemory{rows: map[string]*repository.Object{}}
	d := &deps{objects: m, applier: m}
	src := mi.Source{Name: "local", Mode: "cli", Bind: "127.0.0.1", Port: 17890, SecretRef: "secret:private"}
	verified := func(_ context.Context, s mi.Source, raw string, publish func(mi.Result) error) (mi.Result, error) {
		if len(m.rows) != 1 || raw != "sensitive" {
			t.Fatal("unexpected publication order")
		}
		r := mi.Result{Endpoint: s.Endpoint(), Count: 7}
		return r, publish(r)
	}
	if _, err := ensureProvider(context.Background(), d, src, "sensitive", nil, apply.Options{}, verified); err != nil {
		t.Fatal(err)
	}
	parent, child := m.rows["local"], m.rows["local-http"]
	if x, err := readSource(parent); err != nil || x.SecretRef != src.SecretRef || x.Mode != "cli" {
		t.Fatal("refresh source")
	}
	agent := &repository.Object{Kind: "Agent", Name: "dev", Scope: "global", Content: []byte("spec: {proxyProvider: Provider/global/local-http}")}
	rows := providerViews([]*repository.Object{child, parent}, []*repository.Object{agent})
	if !rows[0].Managed || rows[1].Count != 7 || rows[1].Parents[0] != "local" || rows[1].Consumers[0] != "dev" || rows[1].Endpoint != src.Endpoint() {
		t.Fatalf("%+v", rows)
	}
	raw, _ := json.Marshal(rows)
	if strings.Contains(string(raw), "private") || strings.Contains(string(parent.Content)+string(child.Content), "sensitive") {
		t.Fatal("leak")
	}
	m.rows["local-http"] = providerObject("local-http", 2, schemelib.ProviderSpec{Type: "proxy", Endpoint: "http://example.com"})
	if _, err := ensureProvider(context.Background(), d, src, "sensitive", parent, apply.Options{}, verified); err == nil {
		t.Fatal("unrelated provider overwritten")
	}
}
