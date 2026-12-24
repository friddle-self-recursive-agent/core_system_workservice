package main

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"slices"
	"testing"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/schemedecl"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

func deploymentRegistry(raw []byte) (*scheme.Scheme, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var root map[string]any
	if err := dec.Decode(&root); err != nil {
		return nil, err
	}
	if dec.Decode(new(any)) != io.EOF || root["kind"] != schemelib.KindScheme {
		return nil, fmt.Errorf("expected exactly one Scheme document")
	}
	s, err := scheme.Load(raw)
	if err != nil {
		return nil, err
	}
	s.EnableDocuments()
	s.EnableLifecycle()
	sessionpolicy.Register(s)
	setup.RegisterGuideDocument(s)
	return s, nil
}

func checkDeploymentRegistry(s, base *scheme.Scheme) error {
	if s.APIVersion != base.APIVersion || s.Spec.Version != base.Spec.Version {
		return fmt.Errorf("incompatible Scheme API or spec version")
	}
	for _, want := range base.ListKinds() {
		got, err := s.Lookup(want.Name)
		if err != nil {
			return err
		}
		for _, part := range []struct {
			name      string
			want, got map[string]any
		}{{"spec", want.Spec, got.Spec}, {"fields", want.Fields, got.Fields}, {"status", want.Status, got.Status}} {
			if err := schemedecl.Compatible(want.Name+"."+part.name, schemedecl.Parse(part.want), schemedecl.Parse(part.got)); err != nil {
				return err
			}
		}
	}
	return nil
}

func TestDeploymentScheme(t *testing.T) {
	base, err := deploymentRegistry(setup.DefaultScheme())
	if err != nil {
		t.Fatal(err)
	}
	path := os.Getenv("CORE_SYSTEM_SCHEME")
	if path == "" {
		path = "../../internal/setup/default_scheme.yaml"
	}
	raw, err := os.ReadFile(path)
	if err != nil {
		t.Fatal(err)
	}
	s, err := deploymentRegistry(raw)
	if err != nil {
		t.Fatal(err)
	}
	if err = checkDeploymentRegistry(s, base); err != nil {
		t.Fatal(err)
	}
	// Seed a private, throwaway database, never an installed instance.
	db, err := repository.OpenSQLite(filepath.Join(t.TempDir(), "docs.db"), s, nil, "")
	if err != nil {
		t.Fatal(err)
	}
	defer db.Close()
	boot := &coredStartup{flags: &coredFlags{SchemePath: &path}, scheme: s, stores: &coredStores{repo: db}}
	if err = boot.seedBuiltins(t.Context()); err != nil {
		t.Fatal(err)
	}
	rows, err := db.BuiltinHistory("")
	if err != nil || len(rows) == 0 {
		t.Fatalf("empty builtin catalog: %v", err)
	}
	policies := sessionpolicy.Kinds()
	for _, row := range rows {
		k, _, _, err := sessionpolicy.Split(row.Ref)
		if err != nil {
			t.Fatal(err)
		}
		kind, err := s.Lookup(k)
		if err != nil {
			t.Fatal(err)
		}
		rev, err := db.Builtin(row.Ref, row.Rev)
		if err != nil {
			t.Fatal(err)
		}
		body := []byte(rev.Content)
		var doc struct{ Kind string }
		if err = yaml.Unmarshal(body, &doc); err != nil || doc.Kind != k {
			t.Fatalf("%s: invalid builtin document: %v", row.Ref, err)
		}
		if err = scheme.ValidateDoc(kind, body); err != nil {
			t.Errorf("%s: %v", row.Ref, err)
		}
		if k == schemelib.KindWorkflow {
			if err = workflow.ValidateDecl(body, s); err != nil {
				t.Errorf("%s: %v", row.Ref, err)
			}
		}
		if slices.Contains(policies, k) {
			if err = sessionpolicy.Validator(db, k)(body); err != nil {
				t.Errorf("%s: %v", row.Ref, err)
			}
		}
	}
	templates, err := setup.BuiltinWorkflowSpecs()
	if err != nil {
		t.Fatal(err)
	}
	wf, err := s.Lookup(schemelib.KindWorkflow)
	if err != nil {
		t.Fatal(err)
	}
	for name, spec := range templates {
		raw, err := yaml.Marshal(map[string]any{"kind": wf.Name, "metadata": map[string]string{"name": name, "scope": "global"}, "spec": spec})
		if err != nil {
			t.Fatal(err)
		}
		if err = scheme.ValidateDoc(wf, raw); err != nil {
			t.Errorf("%s: %v", name, err)
		}
		if err = workflow.ValidateDecl(raw, s); err != nil {
			t.Errorf("%s: %v", name, err)
		}
	}
	// External proxy objects are validated against their own checkout by make proxy-check.
	n := 0
	for _, pattern := range []string{"internal/setup/cored-bug-report.yaml", "internal/modelprovider/builtin/*.yaml", "connectors/providers/*.yaml", "connectors/agentcli/objects/*.yaml"} {
		files, err := filepath.Glob(filepath.Join("../..", pattern))
		if err != nil || len(files) == 0 {
			t.Fatalf("missing %s: %v", pattern, err)
		}
		for _, file := range files {
			content, err := os.ReadFile(file)
			if err != nil {
				t.Fatal(err)
			}
			dec := yaml.NewDecoder(bytes.NewReader(content))
			for i := 0; ; i++ {
				var obj struct {
					Kind      string
					Spec      yaml.Node
					Channel   string
					Interface struct{ Ops []struct{ Op string } }
				}
				err := dec.Decode(&obj)
				if err == io.EOF && i > 0 {
					break
				}
				if err != nil {
					t.Fatalf("%s: %v", file, err)
				}
				kind, err := s.Lookup(obj.Kind)
				if err != nil {
					t.Fatalf("%s: %v", file, err)
				}
				if obj.Kind == schemelib.KindConnectorScheme {
					// ConnectorScheme describes its interface at the document root.
					if obj.Channel != "interface" || len(obj.Interface.Ops) == 0 {
						t.Fatalf("%s: missing connector interface", file)
					}
					for _, op := range obj.Interface.Ops {
						if op.Op == "" {
							t.Fatalf("%s: unnamed connector op", file)
						}
					}
				} else if obj.Spec.Kind != yaml.MappingNode {
					t.Fatalf("%s: missing spec", file)
				}
				if err = scheme.ValidateSpec(kind, &obj.Spec); err != nil {
					t.Errorf("%s: %v", file, err)
				}
				n++
			}
		}
	}
	t.Logf("%s: %d active kinds, %d seeded objects, %d workflow templates, %d installer and connector documents", path, len(s.ListKinds()), len(rows), len(templates), n)
}

func TestDeploymentSchemeDrift(t *testing.T) {
	raw := setup.DefaultScheme()
	base, err := deploymentRegistry(raw)
	if err != nil {
		t.Fatal(err)
	}
	next, err := deploymentRegistry(raw)
	if err != nil {
		t.Fatal(err)
	}
	k, err := next.Lookup(schemelib.KindWorkflow)
	if err != nil {
		t.Fatal(err)
	}
	// Workflow fields are projected into a per-lookup copy.
	for i := range next.Spec.Kinds {
		if next.Spec.Kinds[i].Name == k.Name {
			fields := next.Spec.Kinds[i].Spec
			fields["extension"] = "?string"
			if err = checkDeploymentRegistry(next, base); err != nil {
				t.Fatal(err)
			}
			fields[schemelib.WorkflowFieldEnabled] = "?string"
			if err = checkDeploymentRegistry(next, base); err == nil {
				t.Fatal("accepted incompatible Workflow.enabled")
			}
			return
		}
	}
	t.Fatal("missing Workflow")
}
