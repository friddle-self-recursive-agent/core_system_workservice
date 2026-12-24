// Command schemegen generates the typed Go API for builtin scheme declarations.
// It deliberately does not import internal/scheme or any generated package.
package main

import (
	"bytes"
	"crypto/sha256"
	"encoding/json"
	"flag"
	"fmt"
	"go/format"
	"go/token"
	"io"
	"maps"
	"os"
	"path/filepath"
	"reflect"
	"regexp"
	"slices"
	"strings"
	"unicode"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/schemedecl"
	"github.com/friddle-self-recursive-agent/core_system_workservice/scheme_define"
	"gopkg.in/yaml.v3"
)

type kind struct {
	Builtin              bool   `yaml:"builtin" json:"-"`
	Projection           bool   `yaml:"-"`
	Name                 string `yaml:"kind"`
	Storage, Adapter     string
	WireName             string `yaml:"-"`
	Spec, Fields, Status map[string]any
}

func load(path string) ([]kind, error) {
	data, err := os.ReadFile(path)
	if err != nil {
		return nil, err
	}
	var doc struct {
		Kind string
		Spec struct{ Kinds []kind }
	}
	d := yaml.NewDecoder(bytes.NewReader(data))
	if err = d.Decode(&doc); err != nil {
		return nil, fmt.Errorf("%s: %w", path, err)
	}
	if d.Decode(new(any)) != io.EOF || doc.Kind != "Scheme" || len(doc.Spec.Kinds) == 0 {
		return nil, fmt.Errorf("%s: expected one Scheme with spec.kinds", path)
	}
	for _, k := range doc.Spec.Kinds {
		if !token.IsExported(k.Name) || !token.IsIdentifier(k.Name) || k.Storage == "" {
			return nil, fmt.Errorf("%s: invalid kind or storage for %q", path, k.Name)
		}
	}
	return doc.Spec.Kinds, nil
}

var fieldName = regexp.MustCompile(`^[A-Za-z][A-Za-z0-9_-]*$`)
var typeName = regexp.MustCompile(`^[A-Z][A-Za-z0-9_]*$`)

func ident(key string) string {
	var name strings.Builder
	for _, part := range strings.FieldsFunc(key, func(r rune) bool { return r == '-' || r == '_' }) {
		chars := []rune(part)
		chars[0] = unicode.ToUpper(chars[0])
		name.WriteString(string(chars))
	}
	return strings.NewReplacer("TtlMinutes", "TTLMinutes", "LlmSnapshots", "LLMSnapshots", "CliRef", "CLIRef").Replace(name.String())
}

type generator struct {
	bytes.Buffer
	names map[string]bool
}

func (g *generator) printf(f string, args ...any) { fmt.Fprintf(&g.Buffer, f, args...) }
func (g *generator) reserve(name string) error {
	if !token.IsIdentifier(name) || !token.IsExported(name) || g.names[name] {
		return fmt.Errorf("invalid or duplicate Go name %q", name)
	}
	g.names[name] = true
	return nil
}

// Keep open declarations and unions lossless. A missing optional bool or
// integer is distinguishable from an explicitly supplied false or zero.
func (g *generator) fieldType(name string, d schemedecl.Field, optional bool) (string, error) {
	ptr := ""
	if optional {
		ptr = "*"
	}
	switch d.Type {
	case schemedecl.TypeBool, schemedecl.TypeInt:
		return ptr + d.Type, nil
	case schemedecl.TypeNumber:
		return ptr + "float64", nil
	case schemedecl.TypeString, schemedecl.TypeText, schemedecl.TypeRef, schemedecl.TypeTimestamp:
		return "string", nil
	case schemedecl.TypeMap:
		return "map[string]any", nil
	case schemedecl.TypeList:
		if d.Elem == nil {
			return "[]any", nil
		}
		elem, err := g.fieldType(name+"Item", *d.Elem, false)
		return "[]" + elem, err
	case schemedecl.TypeObject:
		if len(d.Fields) == 0 {
			return "map[string]any", nil
		}
		return ptr + name, g.structure(name, d.Fields, true)
	}
	if len(d.Enum) > 0 {
		if d.HasWildcard {
			return "string", nil
		}
		return g.enumeration(enumName(name), d.Enum)
	}
	return "any", nil
}

func (g *generator) structure(name string, fields map[string]schemedecl.Field, nested bool) error {
	if err := g.reserve(name); err != nil {
		return err
	}
	var body, reader strings.Builder
	used := map[string]bool{}
	params := ""
	switch name {
	case "WorkflowSpec":
		// Use the same declaration for lossless YAML nodes in the engine and JSON in clients.
		params = "[Node any]"
	case "ChangePlanStatus":
		params = "[Stage any]"
	case "RuleSchemeSpec":
		params = "[DocValidation any]"
	case "SessionPlan":
		params = "[Template, Stage any]"
	}
	for _, key := range slices.Sorted(maps.Keys(fields)) {
		d := fields[key]
		id := ident(key)
		if used[id] || !fieldName.MatchString(key) {
			return fmt.Errorf("%s: invalid or conflicting field %q", name, key)
		}
		used[id] = true
		var typ string
		var err error
		switch {
		case name == "WorkflowSpec" && key == "requires":
			typ = "[]ServiceDescSpecRequiresItem"
		case name == "WorkflowPhaseSpec" && key == "unit":
			typ = "NodeUnit"
		case name == "WorkflowPhaseSpec" && key == "dispatch":
			typ = "NodeDispatch"
		default:
			typ, err = g.fieldType(name+id, d, !d.Required && name != "MemorySchemeSpec" && name != "MemoryModeSpec")
		}
		if err != nil {
			return err
		}
		opt := ",omitempty"
		if d.Required {
			opt = ""
		}
		jsonOpt, yamlOpt := opt, opt
		// Preserve the wire shapes of persisted documents and their runtime readers.
		switch name {
		case "WorkflowSpec":
			if key == "phases" {
				typ = "[]Node"
			}
			if key == "contract" {
				typ = "Node"
			}
		case "WorkflowSpecServices":
			// Older services can be structured bindings as well as references.
			if key == "involved" {
				typ = "[]any"
			}
		case "WorkflowSpecBrakes", "WorkflowSpecCircuitBreaker":
			if key == "cooldown" {
				typ = "string"
			}
			if key == "maxMutationsPerTick" {
				typ = "*int"
			}
		case "WorkflowSpecOnFailed":
			if key == "backoff" {
				typ = "string"
			}
			if key == "maxAttempts" {
				typ = "*int"
			}
		case "WorkflowSpecOnFailedEscalate", "WorkflowSpecOnEscalate":
			if key == "to" || key == "notify" {
				typ = "string"
			}
		case "WorkflowSpecTransitionsItem":
			if key == "from" || key == "to" {
				typ = "string"
			}
			if key == "bind" {
				typ = "map[string]string"
			}
		case "ProviderSpec":
			if key == "remote" {
				typ = "ProviderRemoteRefs"
			}
		case "SessionLogSpec":
			if key == "raw" {
				typ = "*string"
			}
			if key == "sessionId" {
				id = "SessionID"
			}
			if key == "run" {
				typ = "int64"
				yamlOpt = ""
			}
			if key == "workflow" || key == "node" || key == "phase" || key == "status" || key == "capturedAt" || key == "format" {
				yamlOpt = ""
			}
		case "SessionLogSpecRefs":
			if key == "run" {
				typ = "int64"
			}
		case "SessionLogSpecRefsIssue", "SessionLogSpecRefsCommitsItem":
			switch key {
			case "url":
				id = "URL"
			case "number":
				typ = "int64"
			case "sha":
				id = "SHA"
				yamlOpt = ""
			}
		case "SessionLogSpecRefsDocsItem":
			if key == "kind" || key == "name" {
				yamlOpt = ""
			}
		case "SkillFrontmatterSpec":
			switch key {
			case "providerRv":
				typ = "int64"
			case "stale":
				typ = "bool"
			}
		case "ScopeSpec":
			// Scopes historically omit false and expose Workbench as a value.
			if key == "workbench" {
				typ = "bool"
			}
		case "MemorySchemeSpec", "MemoryModeSpec":
			if key == "type" {
				typ = "string"
			}
			if key == "sources" {
				jsonOpt, yamlOpt = "", ""
			}
		case "RuleSchemeSpec":
			switch key {
			case "type":
				typ = "string"
			case "docValidate":
				typ = "*DocValidation"
			case "refRules", "requiredInputs", "requiredOutputs", "deniedTools":
				yamlOpt = ""
			}
		case "ChangePlanStatus":
			if key == "stages" {
				typ = "[]Stage"
			}
		case "StrictWorkflowSpecTransitionsItem":
			if key == "bind" {
				typ = "map[string]string"
			}
		case "SessionPlan":
			yamlOpt = ""
			jsonOpt = ",omitempty"
			switch key {
			case "contextTemplate":
				id, typ = "Template", "Template"
			case "stages":
				typ, jsonOpt = "map[string]Stage", ""
			case "imports":
				jsonOpt = ""
			case "enabled":
				yamlOpt = ",omitempty"
			case "type":
				typ = "string"
			}
		}
		// Legacy requires accepts only scalar strings, without YAML coercions.
		if name == "ServiceDescSpecRequiresItem" {
			if typ != "string" && len(d.Enum) == 0 {
				return fmt.Errorf("%s.%s: expected a string or enum", name, key)
			}
			value := "get(" + name + "Field" + id + ")"
			if typ != "string" {
				value = typ + "(" + value + ")"
			}
			fmt.Fprintf(&reader, "%s: %s,\n", id, value)
		}
		fmt.Fprintf(&body, "%s %s `json:%q yaml:%q`\n", id, typ, key+jsonOpt, key+yamlOpt)
	}
	if name == "WorkflowSpec" {
		if err := g.reserve("WorkflowSpecOf"); err != nil {
			return err
		}
		g.printf("type WorkflowSpec = WorkflowSpecOf[any]\n\n")
		name = "WorkflowSpecOf"
	}
	g.printf("type %s%s struct {\n%s}\n\n", name, params, body.String())
	if reader.Len() > 0 {
		g.printf("func ReadRequirement(get func(string) string) %s { return %s{\n%s} }\n\n", name, name, reader.String())
	}
	if nested {
		g.printf("const (\n")
		for _, key := range slices.Sorted(maps.Keys(fields)) {
			field := name + "Field" + ident(key)
			if err := g.reserve(field); err != nil {
				return err
			}
			g.printf("%s = %q\n", field, key)
		}
		g.printf(")\n\n")
	}
	return nil
}

func (g *generator) emit(k kind) error {
	if !typeName.MatchString(k.Name) {
		return fmt.Errorf("invalid scheme name %q", k.Name)
	}
	if !k.Projection {
		if err := g.reserve("Kind" + k.Name); err != nil {
			return err
		}
		wire := k.WireName
		if wire == "" {
			wire = k.Name
		}
		g.printf("const Kind%s = %q\n", k.Name, wire)
		if k.Adapter != "" {
			g.printf("const %sAdapter = %q\n", k.Name, k.Adapter)
		}
	}
	for _, part := range []struct {
		suffix string
		fields map[string]any
	}{{"Spec", k.Spec}, {"Fields", k.Fields}, {"Status", k.Status}} {
		if len(part.fields) == 0 {
			continue
		}
		prefix := k.Name
		if part.suffix != "Spec" {
			prefix += part.suffix
		}
		g.printf("const (\n")
		for _, key := range slices.Sorted(maps.Keys(part.fields)) {
			name := prefix + "Field" + ident(key)
			if err := g.reserve(name); err != nil {
				return err
			}
			g.printf("%s = %q\n", name, key)
		}
		g.printf(")\n\n")
		if err := g.structure(k.Name+part.suffix, schemedecl.Parse(part.fields).Fields, false); err != nil {
			return err
		}
	}
	return nil
}

func generate(group string, kinds []kind) ([]byte, error) {
	// Only the root catalog mixes product kinds and application extensions.
	if group == "builtin" {
		kinds = slices.DeleteFunc(slices.Clone(kinds), func(k kind) bool { return !k.Builtin })
		if len(kinds) == 0 {
			return nil, fmt.Errorf("empty builtin catalog")
		}
	}
	g := generator{names: map[string]bool{}}
	// Changes such as narrowing an enum can leave the Go type unchanged.
	normalized, err := json.Marshal(kinds)
	if err != nil {
		return nil, err
	}
	g.printf("// Code generated by make scheme. DO NOT EDIT.\n// Declarations SHA-256: %x\n\npackage schemelib\n\n", sha256.Sum256(normalized))
	plan := map[string]any{}
	for _, k := range kinds {
		if err := g.emit(k); err != nil {
			return nil, err
		}
		switch k.Name {
		case "SessionScheme", "ChatModeScheme", "AgentWorkScheme":
			for key, v := range k.Spec {
				if prev, ok := plan[key]; ok && key != "type" && !reflect.DeepEqual(prev, v) {
					return nil, fmt.Errorf("incompatible session declarations for %s", key)
				}
				plan[key] = v
			}
		}
	}
	if group != "views" {
		g.printf("func %sKinds() []string { return []string{", ident(group))
		for _, k := range kinds {
			g.printf("Kind%s,", k.Name)
		}
		g.printf("} }\n\n")
	}
	if group == "session" {
		if err := g.structure("SessionPlan", schemedecl.Parse(plan).Fields, false); err != nil {
			return nil, err
		}
	}
	return format.Source(g.Bytes())
}

// Render every input before touching the checkout. Deployment only compares
// bytes, so a stale generated file cannot be silently repaired and released.
func outputs() (map[string][]byte, error) {
	overlays, err := schemedef.LoadOverlays()
	if err != nil {
		return nil, err
	}
	groups := map[string]string{
		"builtin":   "internal/setup/default_scheme.yaml",
		"session":   "scheme_define/session.yaml",
		"lifecycle": "scheme_define/lifecycle.yaml",
		"guide":     "internal/setup/project_guide.yaml",
		"strict":    "internal/workflowcontract/schemes/*.yaml",
	}
	data, err := os.ReadFile("scheme_define/views.yaml")
	if err != nil {
		return nil, err
	}
	var views map[string]map[string]any
	dec := yaml.NewDecoder(bytes.NewReader(data))
	if err = dec.Decode(&views); err != nil {
		return nil, err
	}
	if len(views) == 0 || dec.Decode(new(any)) != io.EOF {
		return nil, fmt.Errorf("expected one non-empty set of views")
	}
	var models []kind
	for _, name := range slices.Sorted(maps.Keys(views)) {
		models = append(models, kind{Name: name, Spec: views[name], Projection: true})
	}
	src, err := generate("views", models)
	if err != nil {
		return nil, err
	}
	configDef, err := os.ReadFile("scheme_define/config.yaml")
	if err != nil {
		return nil, err
	}
	configPath, config, err := renderTool(configDef)
	if err != nil {
		return nil, fmt.Errorf("connector configuration: %w", err)
	}
	if filepath.ToSlash(configPath) != "schemelib/config_scheme_gen.go" {
		return nil, fmt.Errorf("built-in configuration must use package schemelib")
	}
	out := map[string][]byte{"schemelib/views_gen.go": src, filepath.ToSlash(configPath): config}
	runtime, err := runtimeTypes(groups["builtin"])
	if err != nil {
		return nil, err
	}
	out["schemelib/runtime_gen.go"] = runtime
	for _, group := range slices.Sorted(maps.Keys(groups)) {
		paths, err := filepath.Glob(groups[group])
		if err != nil || len(paths) == 0 {
			return nil, fmt.Errorf("missing scheme definitions: %s", groups[group])
		}
		var kinds []kind
		for _, path := range paths {
			ks, err := load(path)
			if err != nil {
				return nil, err
			}
			for _, k := range ks {
				if group == "builtin" || group == "lifecycle" {
					for _, extra := range []schemedef.Fields{overlays.Documents, overlays.Lifecycle, overlays.Compatibility} {
						if m := extra[k.Name]; m != nil {
							if k.Spec == nil {
								k.Spec = map[string]any{}
							}
							for key, v := range m {
								if _, ok := k.Spec[key]; ok {
									return nil, fmt.Errorf("duplicate overlay %s.%s", k.Name, key)
								}
								k.Spec[key] = v
							}
							delete(extra, k.Name)
						}
					}
				}
				if group == "guide" && k.Name == "Scheme" {
					k.WireName, k.Name = k.Name, "GuideScheme"
				}
				if group == "strict" && k.Name == "Workflow" {
					k.WireName, k.Name = k.Name, "StrictWorkflow"
				}
				kinds = append(kinds, k)
			}
		}
		if group == "builtin" {
			requires := map[string]any{}
			for _, k := range kinds {
				if k.Name == "Workflow" || k.Name == "ServiceDesc" {
					const requiresField = "requires"
					requires[k.Name] = k.Spec[requiresField]
				}
			}
			if requires["ServiceDesc"] == nil || !reflect.DeepEqual(requires["Workflow"], requires["ServiceDesc"]) {
				return nil, fmt.Errorf("Workflow and ServiceDesc must share requires")
			}
		}
		data, err := generate(group, kinds)
		if err != nil {
			return nil, fmt.Errorf("%s: %w", group, err)
		}
		out["schemelib/"+group+"_gen.go"] = data
	}
	if len(overlays.Documents)+len(overlays.Lifecycle)+len(overlays.Compatibility) != 0 {
		return nil, fmt.Errorf("overlay for unregistered kind: %+v", overlays)
	}
	return out, nil
}

func run(check bool) error {
	out, err := outputs()
	if err != nil {
		return err
	}
	files, err := filepath.Glob("schemelib/*_gen.go")
	if err != nil {
		return err
	}
	for _, path := range files {
		if _, ok := out[filepath.ToSlash(path)]; !ok {
			return fmt.Errorf("obsolete generated file %s", path)
		}
	}
	if !check {
		if err = os.MkdirAll("schemelib", 0755); err != nil {
			return err
		}
	}
	for _, path := range slices.Sorted(maps.Keys(out)) {
		old, err := os.ReadFile(path)
		if err == nil && bytes.Equal(old, out[path]) {
			continue
		}
		if check {
			return fmt.Errorf("%s is stale or missing; run make scheme", path)
		}
		if err = os.WriteFile(path, out[path], 0644); err != nil {
			return err
		}
	}
	return nil
}

func main() {
	check := flag.Bool("check", false, "regenerate in memory and reject drift")
	tool := flag.String("tool", "", "generate the configuration library for this tool repository")
	flag.Parse()
	var err error
	if *tool != "" {
		err = runTool(*tool, *check)
	} else {
		err = run(*check)
	}
	if err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
