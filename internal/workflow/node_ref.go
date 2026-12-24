package workflow

import (
	"bytes"
	"fmt"
	"io"
	"maps"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// NodeLookup reads one authorized, revision-pinned Workflow at admission.
// Runtime uses only the expanded snapshot and never dereferences a moving head.
type NodeLookup = func(scope, name string, revision int64) ([]byte, error)

func ExpandNodeRefs(raw []byte, scope, name string, lookup NodeLookup) ([]byte, error) {
	if !bytes.Contains(raw, []byte(schemelib.WorkflowPhaseFieldNodeRef)) {
		return raw, nil
	}
	var doc map[string]any
	decoder := yaml.NewDecoder(bytes.NewReader(raw))
	if err := decoder.Decode(&doc); err != nil {
		return nil, err
	}
	spec, _ := doc[schemelib.EnvelopeFieldSpec].(map[string]any)
	// Strict contracts have their own typed node catalog. They must pass
	// the contract compiler, never the inline-phase reference resolver.
	if _, strict := spec[schemelib.StrictWorkflowFieldContract]; strict {
		return raw, nil
	}
	phases, _ := spec[schemelib.WorkflowFieldPhases].([]any)
	changed := false
	for i, v := range phases {
		item, _ := v.(map[string]any)
		if _, ok := item[schemelib.WorkflowPhaseFieldNodeRef]; !ok {
			continue
		}
		if !changed && decoder.Decode(new(any)) != io.EOF {
			return nil, fmt.Errorf("nodeRef requires a single Workflow document")
		}
		node, err := expandNode(item, spec, scope, name, lookup)
		if err != nil {
			return nil, fmt.Errorf("phases[%d]: %w", i, err)
		}
		phases[i] = node
		changed = true
	}
	if !changed {
		return raw, nil
	}
	return yaml.Marshal(doc)
}

func expandNode(item, spec map[string]any, scope, name string, lookup NodeLookup) (map[string]any, error) {
	for k := range item {
		switch k {
		case schemelib.WorkflowPhaseFieldNodeRef, schemelib.WorkflowPhaseFieldNodeRevision, schemelib.WorkflowPhaseFieldName, schemelib.WorkflowPhaseFieldPhase:
		default:
			return nil, fmt.Errorf("nodeRef cannot override %s", k)
		}
	}
	ref, _ := item[schemelib.WorkflowPhaseFieldNodeRef].(string)
	loc, part, ok := strings.Cut(ref, "#")
	key := strings.Split(loc, "/")
	rev, _ := item[schemelib.WorkflowPhaseFieldNodeRevision].(int)
	if !ok || part == "" || strings.ContainsAny(part, "/#") || len(key) != 3 || key[0] != schemelib.KindWorkflow || key[1] == "" || (key[1] != scope && key[1] != "global") || key[2] == "" || key[1] == scope && key[2] == name || rev <= 0 || lookup == nil {
		return nil, fmt.Errorf("expected Workflow/<current scope or global>/<name>#<node> and positive nodeRevision")
	}
	raw, err := lookup(key[1], key[2], int64(rev))
	if err != nil {
		return nil, err
	}
	var src schemelib.SpecDocument[map[string]any]
	if err := yaml.Unmarshal(raw, &src); err != nil {
		return nil, err
	}
	design, _ := src.Spec[schemelib.WorkflowFieldDesignRef].(string)
	if strings.TrimSpace(design) == "" {
		return nil, fmt.Errorf("source workflow requires designRef")
	}
	rows, _ := src.Spec[schemelib.WorkflowFieldPhases].([]any)
	var node map[string]any
	for _, v := range rows {
		row, _ := v.(map[string]any)
		if row[schemelib.WorkflowPhaseFieldName] == part {
			if node != nil {
				return nil, fmt.Errorf("ambiguous nodeRef")
			}
			node = maps.Clone(row)
		}
	}
	unit, _ := node[schemelib.WorkflowPhaseFieldUnit].(string)
	if unit == "" || node[schemelib.WorkflowPhaseFieldNodeRef] != nil {
		return nil, fmt.Errorf("nodeRef requires a materialized execution node")
	}
	from, _ := node[schemelib.WorkflowPhaseFieldPhase].(string)
	if from == "" {
		from = part
	}
	for _, k := range []string{schemelib.WorkflowPhaseFieldName, schemelib.WorkflowPhaseFieldPhase} {
		if v, ok := item[k]; ok {
			s, _ := v.(string)
			if strings.TrimSpace(s) == "" {
				return nil, fmt.Errorf("invalid node %s", k)
			}
			node[k] = s
		}
	}
	to, _ := node[schemelib.WorkflowPhaseFieldPhase].(string)
	if to == "" {
		to, _ = node[schemelib.WorkflowPhaseFieldName].(string)
	}
	exits := func(s map[string]any, phase string) map[string]bool {
		set := map[string]bool{}
		rows, _ := s[schemelib.WorkflowFieldTransitions].([]any)
		for _, v := range rows {
			row, _ := v.(map[string]any)
			if on, _ := row[schemelib.WorkflowSpecTransitionsItemFieldOn].(string); row[schemelib.WorkflowSpecTransitionsItemFieldFrom] == phase && on != "" {
				set[on] = true
			}
		}
		return set
	}
	want := exits(src.Spec, from)
	if len(want) == 0 || !maps.Equal(want, exits(spec, to)) {
		return nil, fmt.Errorf("node %s must explicitly route every source outcome and no undeclared outcomes", part)
	}
	node[schemelib.WorkflowPhaseFieldOriginNodeRef] = ref
	node[schemelib.WorkflowPhaseFieldOriginNodeRevision] = rev
	node[schemelib.WorkflowPhaseFieldOriginDesignRef] = design
	return node, nil
}
