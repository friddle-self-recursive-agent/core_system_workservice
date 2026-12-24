package schemedecl

import (
	"fmt"
	"maps"
	"slices"
)

// Compatible checks whether a runtime declaration accepts the builtin contract.
// An instance may add fields, enum values and kinds, and change runtime values.
// It must still understand the fields and values compiled into the service.
func Compatible(path string, want, got Field) error {
	if want.Type != got.Type || want.Required != got.Required || (want.Elem == nil) != (got.Elem == nil) {
		return fmt.Errorf("%s: incompatible type or required marker", path)
	}
	if !got.HasWildcard {
		if want.HasWildcard || len(want.Enum) == 0 && len(got.Enum) > 0 {
			return fmt.Errorf("%s: narrowed values", path)
		}
		for _, v := range want.Enum {
			if !slices.Contains(got.Enum, v) {
				return fmt.Errorf("%s: missing enum value %q", path, v)
			}
		}
	}
	if want.Elem != nil {
		return Compatible(path+"[]", *want.Elem, *got.Elem)
	}
	for _, key := range slices.Sorted(maps.Keys(want.Fields)) {
		child, ok := got.Fields[key]
		if !ok {
			return fmt.Errorf("%s.%s: missing field", path, key)
		}
		if err := Compatible(path+"."+key, want.Fields[key], child); err != nil {
			return err
		}
	}
	for _, key := range slices.Sorted(maps.Keys(got.Fields)) {
		if _, ok := want.Fields[key]; !ok && got.Fields[key].Required {
			return fmt.Errorf("%s.%s: new mandatory field", path, key)
		}
	}
	return nil
}
