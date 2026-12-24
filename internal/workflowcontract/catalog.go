package workflowcontract

import (
	"bytes"
	"fmt"
	"io"
	"os"
	"path/filepath"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type registration struct {
	schema  scheme.Kind
	adapter NodeAdapter
}

type Catalog struct {
	root  string
	types map[string]registration
	nodes map[string]definition
}

type definition struct {
	action  Action
	Inputs  map[string]string
	Outputs map[string]map[string]string
}

type object struct {
	Version  string `yaml:"apiVersion"`
	Kind     string
	Metadata struct{ Scope, Name string }
	Spec     yaml.Node
}

func (c *Catalog) hasDoc(path string) bool {
	if !filepath.IsLocal(path) || !strings.HasPrefix(path, "docs/") {
		return false
	}
	info, err := os.Stat(filepath.Join(c.root, path))
	return err == nil && info.Mode().IsRegular()
}

func Load(root string, implementations Registry) (*Catalog, error) {
	c := &Catalog{root, map[string]registration{}, map[string]definition{}}
	files, err := filepath.Glob(filepath.Join(root, "schemes", "*.yaml"))
	if err != nil {
		return nil, err
	}
	units := map[string]bool{}
	for _, file := range files {
		s, err := scheme.LoadFile(file)
		if err != nil {
			return nil, err
		}
		for _, k := range s.Spec.Kinds {
			if _, exists := c.types[k.Name]; exists || !c.hasDoc(k.DesignRef) {
				return nil, fmt.Errorf("duplicate type or missing document: %s", k.Name)
			}
			reg := registration{schema: k}
			if k.Name != schemelib.KindStrictWorkflow && k.Name != schemelib.KindHandoff {
				unit, _ := k.Extra["unit"].(string)
				key, _ := k.Extra["adapter"].(string)
				reg.adapter = implementations[key]
				if unit == "" || units[unit] || !strings.HasPrefix(key, unit+"/") || reg.adapter == nil {
					return nil, fmt.Errorf("missing or ambiguous adapter: %s %s", unit, key)
				}
				units[unit] = true
			}
			c.types[k.Name] = reg
		}
	}
	for _, k := range []string{schemelib.KindStrictWorkflow, schemelib.KindHandoff} {
		if _, ok := c.types[k]; !ok {
			return nil, fmt.Errorf("missing %s", k)
		}
	}
	return c, nil
}

func (c *Catalog) validate(o object) (registration, error) {
	reg, ok := c.types[o.Kind]
	if !ok || o.Version != "core/v1" || o.Metadata.Name == "" || o.Metadata.Scope == "" || o.Spec.Kind != yaml.MappingNode {
		return reg, fmt.Errorf("invalid object %s", o.Kind)
	}
	if err := scheme.ValidateSpec(reg.schema, &o.Spec); err != nil {
		return reg, err
	}
	for i := 0; i < len(o.Spec.Content); i += 2 {
		key := o.Spec.Content[i].Value
		if _, ok := reg.schema.Spec[key]; !ok {
			return reg, fmt.Errorf("undeclared field %s.%s", o.Kind, key)
		}
	}
	return reg, nil
}

func (c *Catalog) AddNodes(raw []byte) error {
	d := yaml.NewDecoder(bytes.NewReader(raw))
	d.KnownFields(true)
	for {
		var o object
		if err := d.Decode(&o); err == io.EOF {
			return nil
		} else if err != nil {
			return err
		}
		reg, err := c.validate(o)
		if err != nil {
			return err
		}
		if reg.adapter == nil {
			return fmt.Errorf("%s is not a node", o.Kind)
		}
		id := o.Kind + "/" + o.Metadata.Scope + "/" + o.Metadata.Name
		if _, ok := c.nodes[id]; ok {
			return fmt.Errorf("duplicate node %s", id)
		}
		var n definition
		if err := o.Spec.Decode(&n); err != nil {
			return err
		}
		n.action, err = reg.adapter.Compile(o.Spec)
		if err != nil {
			return fmt.Errorf("%s: %w", id, err)
		}
		if n.action.Control == Task && (n.action.Decode == nil || len(n.Outputs) == 0) {
			return fmt.Errorf("%s has no completion contract", id)
		}
		if n.action.Control != Task && len(n.Outputs) > 0 {
			return fmt.Errorf("control point has outputs")
		}
		if n.action.Control == Start && len(n.Inputs) != 0 {
			return fmt.Errorf("start has inputs")
		}
		if n.action.Control == Start {
			n.Outputs = map[string]map[string]string{"advance": {}}
		}
		if !portsValid(n.Inputs) {
			return fmt.Errorf("bad inputs in %s", id)
		}
		for on, ports := range n.Outputs {
			if on == "" || !portsValid(ports) {
				return fmt.Errorf("bad outputs in %s", id)
			}
		}
		c.nodes[id] = n
	}
}

func portsValid(ports map[string]string) bool {
	for k, t := range ports {
		name, v, _ := strings.Cut(t, "@")
		if k == "" || name == "" || v == "" {
			return false
		}
	}
	return true
}
