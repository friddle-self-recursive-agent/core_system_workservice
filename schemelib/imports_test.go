package schemelib

import (
	"reflect"
	"strings"
	"testing"

	"gopkg.in/yaml.v3"
)

// Every consumer decodes the same English key, including the older aliases.
func TestImportRefs(t *testing.T) {
	want := []string{"MemoryScheme/global/full", "RuleScheme/global/default"}
	for _, v := range []any{
		&SchemeSpec{}, &WorkflowSpec{}, &SessionSchemeSpec{}, &ChatModeSchemeSpec{},
		&ChatSchemeSpec{}, &AgentWorkSchemeSpec{}, &WorkSchemeSpec{},
		&SessionPlan[any, any]{}, &WorkflowPhaseSpec{}, &AgentStartupSpec{}, &ImportRefsSpec{},
	} {
		if err := yaml.Unmarshal([]byte("imports: [MemoryScheme/global/full, RuleScheme/global/default]"), v); err != nil {
			t.Fatalf("%T: %v", v, err)
		}
		dst := reflect.ValueOf(v).Elem()
		field, ok := dst.Type().FieldByName("Imports")
		if !ok || strings.Split(field.Tag.Get("json"), ",")[0] != SchemeFieldImports || !reflect.DeepEqual(dst.FieldByIndex(field.Index).Interface(), want) {
			t.Errorf("%T: inconsistent imports field", v)
		}
	}
}
