package schemelib

import (
	"gopkg.in/yaml.v3"
	"testing"
)

func TestDeclarationAndReadShapes(t *testing.T) {
	var task TaskSchemeSpec
	if err := yaml.Unmarshal([]byte("steps: [{rollback: {policy: ask, docRef: doc}}]\nonFailure: {rollbackPolicy: by-step}"), &task); err != nil || len(task.Steps) != 1 || task.Steps[0].Rollback == nil || task.Steps[0].Rollback.DocRef != "doc" || task.OnFailure == nil || task.OnFailure.RollbackPolicy != "by-step" {
		t.Fatalf("%+v %v", task, err)
	}
	var obj DocTypeSpec
	if err := yaml.Unmarshal([]byte("appliesTo: {kinds: [Agent]}"), &obj); err != nil || len(obj.AppliesTo.Kinds) != 1 {
		t.Fatalf("%+v %v", obj, err)
	}
	var row DocTypeRegistrationSpec
	if err := yaml.Unmarshal([]byte("appliesTo: service\nexportDefault: false"), &row); err != nil || row.AppliesTo != "service" || row.ExportDefault == nil || *row.ExportDefault {
		t.Fatalf("%+v %v", row, err)
	}
}
