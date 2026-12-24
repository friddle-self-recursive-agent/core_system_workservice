package main

import (
	"bytes"
	"testing"
)

func TestCheckWorkflowOffline(t *testing.T) {
	const root = "../../internal/workflowcontract"
	var out, errors bytes.Buffer
	for _, name := range []string{"feedback", "delivery", "nodes"} {
		code := run([]string{"--server", "", "workflow", "check", root, root + "/examples/nodes.yaml", root + "/examples/" + name + ".yaml"}, &out, &errors)
		if (code == 0) != (name != "nodes") {
			t.Fatal(name, code, errors.String())
		}
	}
}
