package docimport

import (
	"context"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
	"testing"
)

type inventoryReader struct{ Documents }

func (inventoryReader) Get(context.Context, string, string, string) (*repository.Object, error) {
	return nil, repository.ErrNotFound
}
func TestGeneratedInventory(t *testing.T) {
	s := Service{Documents: inventoryReader{}}
	sch, err := scheme.Load(setup.DefaultScheme())
	if err != nil {
		t.Fatal(err)
	}
	k, err := sch.Lookup(schemelib.KindProvider)
	if err != nil {
		t.Fatal(err)
	}
	for _, upstreams := range [][]string{{"host1"}, {"host1", "host2"}} {
		objects, _, err := s.inventoryObjects(t.Context(), "global", []inventorySource{{document: "doc", records: []record{
			{Kind: "machine", Name: "host1", Endpoint: "ssh://one.example.test"},
			{Kind: "machine", Name: "host2", Endpoint: "ssh://two.example.test"},
			{Kind: "kubernetes", Name: "cluster", Upstream: upstreams},
		}}})
		if err != nil || len(objects) != 3 {
			t.Fatalf("got %d objects %v", len(objects), err)
		}
		var seen int
		for _, o := range objects {
			if err := scheme.ValidateDoc(k, o.Content); err != nil {
				t.Fatal(err)
			}
			var doc struct{ Spec schemelib.ProviderSpec }
			if err := yaml.Unmarshal(o.Content, &doc); err != nil {
				t.Fatal(err)
			}
			if doc.Spec.Type == "machine" {
				continue
			}
			if len(doc.Spec.Remote) != len(upstreams) || doc.Spec.Remote[0].Provider == "" {
				t.Fatal(doc.Spec.Remote)
			}
			seen++
		}
		if seen != 1 {
			t.Fatal("missing cluster")
		}
	}
}
