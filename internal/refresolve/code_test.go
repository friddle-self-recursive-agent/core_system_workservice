package refresolve

import (
	"context"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"testing"
	"time"
)

type refDocs map[string]string

func (d refDocs) Get(_ context.Context, k, scope, name string) (*repository.Object, error) {
	raw, ok := d[k+"/"+scope+"/"+name]
	if !ok {
		return nil, repository.ErrNotFound
	}
	return &repository.Object{Content: []byte(raw)}, nil
}
func TestGeneratedCodeReference(t *testing.T) {
	key := schemelib.KindRef + "/global/site"
	docs := refDocs{key: "spec: {resolve: {system: developer-system, type: code, params: {providerRef: Provider/global/internal, project: org/site}}}",
		"Provider/global/internal": "spec: {connector: connectops-onedev, remote: [{provider: host}], config: {webBaseUrl: 'https://code.example.test', baseUrl: 'https://api.example.test'}}"}
	got, err := NewCodeRefs(docs).URL(t.Context(), key)
	if err != nil || got != "https://code.example.test/org/site" {
		t.Fatalf("%q %v", got, err)
	}
	for _, raw := range []string{"spec: {}", "spec: {resolve: {system: developer-system, type: code, params: {providerRef: Provider/global/internal, project: [a,b]}}}"} {
		docs[key] = raw
		if _, err := NewCodeRefs(docs).URL(t.Context(), key); err == nil {
			t.Errorf("accepted %s", raw)
		}
	}
}

type cachedRef struct{ calls int }

func (*cachedRef) CanResolve(string, string) bool { return true }
func (c *cachedRef) Resolve(context.Context, Spec, int) (*Resolution, error) {
	c.calls++
	return &Resolution{At: time.Now(), CacheTTL: time.Minute, Value: "demo"}, nil
}
func TestEngineInitializesCache(t *testing.T) {
	r := new(cachedRef)
	e := Engine{Resolvers: []Resolver{r}}
	for range 2 {
		out, err := e.Resolve(t.Context(), Spec{System: "test"})
		if err != nil || out.Value != "demo" {
			t.Fatalf("%v %v", out, err)
		}
	}
	if r.calls != 1 {
		t.Fatalf("expected cache hit, %d calls", r.calls)
	}
}
