package setup

import (
	"bytes"
	"embed"
	"fmt"
	"io"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

//go:embed builtins/*.yaml
var workflowTemplates embed.FS

// BuiltinWorkflowSpecs contains editable declarations, never instance secrets
// or a request to install connectors. The installer shares the bug report spec.
func BuiltinWorkflowSpecs() (map[string]map[string]any, error) {
	out := map[string]map[string]any{}
	entries, err := workflowTemplates.ReadDir("builtins")
	if err != nil {
		return nil, err
	}
	for _, entry := range entries {
		raw, err := workflowTemplates.ReadFile("builtins/" + entry.Name())
		if err != nil {
			return nil, err
		}
		var spec map[string]any
		if err = decodeWorkflowTemplate(raw, &spec); err != nil {
			return nil, err
		}
		if len(spec) == 0 {
			return nil, fmt.Errorf("%s: empty workflow", entry.Name())
		}
		out[strings.TrimSuffix(entry.Name(), ".yaml")] = spec
	}
	var doc schemelib.SpecDocument[map[string]any]
	// The installer bundle also contains NodeExecuteOps and WorkService.
	// Only the first document is the workflow used by the seeder.
	if err = yaml.Unmarshal(bugReportTemplate, &doc); err != nil {
		return nil, err
	}
	if len(doc.Spec) == 0 {
		return nil, fmt.Errorf("cored-bug-report: empty workflow")
	}
	out["cored-bug-report"] = doc.Spec
	return out, nil
}

func decodeWorkflowTemplate(raw []byte, dst any) error {
	dec := yaml.NewDecoder(bytes.NewReader(raw))
	if err := dec.Decode(dst); err != nil {
		return err
	}
	if dec.Decode(new(any)) != io.EOF {
		return fmt.Errorf("expected exactly one workflow template")
	}
	return nil
}
