package schemedecl

import (
	"reflect"
	"testing"
)

func TestOptionalInlineKey(t *testing.T) {
	a := ParseString("[]{op: !string, rollback?: {docRef?: ref, policy: never|auto}, http|tcp: string}")
	b := ParseString("[]{op: !string, rollback: ?{docRef: ?ref, policy: never|auto}}")
	if !reflect.DeepEqual(a, b) || a.Elem.Fields["rollback"].Fields["docRef"].Type != "ref" {
		t.Fatalf("optional keys dropped or changed: %+v", a.Elem.Fields)
	}
}
