// Command schemeprep stages an instance Scheme with newer builtin declarations.
// Its input is read-only. Deployment never invokes migrations implicitly.
package main

import (
	"bytes"
	"flag"
	"fmt"
	"io"
	"maps"
	"os"
	"reflect"
	"slices"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/schemedecl"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type object = map[string]any

// Add optional fields and widen enums. An inline declaration may only be
// replaced if the builtin declaration also covers every existing field.
func extend(path string, dst, src object) error {
	for _, key := range slices.Sorted(maps.Keys(src)) {
		name := path + "." + key
		value, found := dst[key]
		want := schemedecl.Parse(src[key])
		if !found {
			if want.Required {
				return fmt.Errorf("%s: new mandatory field requires migration", name)
			}
			dst[key] = src[key]
			continue
		}
		left, lok := value.(object)
		right, rok := src[key].(object)
		if lok && rok {
			if err := extend(name, left, right); err != nil {
				return err
			}
			continue
		}
		existing := schemedecl.Parse(value)
		if err := schemedecl.Compatible(name, want, existing); err != nil {
			if schemedecl.Compatible(name, existing, want) != nil {
				return err
			}
			dst[key] = src[key]
		}
	}
	return nil
}

func read(raw []byte) (object, error) {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	var doc object
	if err := dec.Decode(&doc); err != nil {
		return nil, err
	}
	if dec.Decode(new(any)) != io.EOF || doc[schemelib.EnvelopeFieldKind] != schemelib.KindScheme {
		return nil, fmt.Errorf("expected one Scheme document")
	}
	if _, err := scheme.Load(raw); err != nil {
		return nil, err
	}
	return doc, nil
}

func declarations(doc object) (object, []any, error) {
	spec, _ := doc[schemelib.EnvelopeFieldSpec].(object)
	kinds, _ := spec[schemelib.SchemeFieldKinds].([]any)
	if len(kinds) == 0 {
		return nil, nil, fmt.Errorf("missing spec.kinds")
	}
	for _, entry := range kinds {
		if _, ok := entry.(object); !ok {
			return nil, nil, fmt.Errorf("invalid kind declaration")
		}
	}
	return spec, kinds, nil
}

func prepare(raw []byte) ([]byte, error) {
	doc, err := read(raw)
	if err != nil {
		return nil, err
	}
	builtin, err := read(setup.DefaultScheme())
	if err != nil {
		return nil, err
	}
	dst, kinds, err := declarations(doc)
	if err != nil {
		return nil, err
	}
	src, required, err := declarations(builtin)
	if err != nil {
		return nil, err
	}
	if doc[schemelib.EnvelopeFieldApiVersion] != builtin[schemelib.EnvelopeFieldApiVersion] || dst[schemelib.SchemeFieldVersion] != src[schemelib.SchemeFieldVersion] {
		return nil, fmt.Errorf("incompatible Scheme API or spec version")
	}
	byName := map[string]object{}
	for _, entry := range kinds {
		k := entry.(object)
		byName[fmt.Sprint(k[schemelib.EnvelopeFieldKind])] = k
	}
	for _, entry := range required {
		k := entry.(object)
		name := fmt.Sprint(k[schemelib.EnvelopeFieldKind])
		current := byName[name]
		if current == nil {
			kinds = append(kinds, k)
			continue
		}
		for _, part := range []string{"spec", "fields", "status"} {
			fields, ok := k[part].(object)
			if !ok {
				continue
			}
			if _, found := current[part]; !found {
				current[part] = object{}
			}
			target, ok := current[part].(object)
			if !ok {
				return nil, fmt.Errorf("%s.%s: expected a mapping", name, part)
			}
			if err := extend(name+"."+part, target, fields); err != nil {
				return nil, err
			}
		}
	}
	dst[schemelib.SchemeFieldKinds] = kinds
	// Templates can refer to newly declared events and document types. Keep
	// existing instance routes and policies, never copy dispatch or runtime.
	for _, reg := range []struct{ key, id string }{{schemelib.SchemeFieldEventTypes, "type"}, {schemelib.SchemeFieldDocTypes, "name"}} {
		existing, _ := dst[reg.key].([]any)
		defaults, _ := src[reg.key].([]any)
		seen := map[string]bool{}
		for _, v := range existing {
			entry, _ := v.(object)
			seen[fmt.Sprint(entry[reg.id])] = true
		}
		for _, v := range defaults {
			entry, _ := v.(object)
			if !seen[fmt.Sprint(entry[reg.id])] {
				existing = append(existing, v)
			}
		}
		dst[reg.key] = existing
	}
	out, err := yaml.Marshal(doc)
	if err != nil {
		return nil, err
	}
	check, err := read(out)
	if err != nil {
		return nil, err
	}
	if !reflect.DeepEqual(doc, check) {
		return nil, fmt.Errorf("YAML values changed on round trip")
	}
	return out, nil
}

func run(in, out string) error {
	if in == "" || out == "" {
		return fmt.Errorf("specify SCHEME and a new OUT path")
	}
	raw, err := os.ReadFile(in)
	if err != nil {
		return err
	}
	data, err := prepare(raw)
	if err != nil {
		return err
	}
	f, err := os.OpenFile(out, os.O_CREATE|os.O_EXCL|os.O_WRONLY, 0600)
	if err != nil {
		return err
	}
	_, err = f.Write(data)
	if e := f.Close(); err == nil {
		err = e
	}
	if err != nil {
		_ = os.Remove(out)
	}
	return err
}

func main() {
	in := flag.String("in", "", "current Scheme file")
	out := flag.String("out", "", "new Scheme file")
	flag.Parse()
	if err := run(*in, *out); err != nil {
		fmt.Fprintln(os.Stderr, err)
		os.Exit(1)
	}
}
