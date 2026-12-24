// Package sysref interprets declared dependencies. It never scans prose,
// secret material, historical snapshots or status messages for live links.
package sysref

import (
	"bytes"
	"fmt"
	"regexp"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

var reference = regexp.MustCompile(`^[A-Z][A-Za-z0-9_-]*/[a-z0-9_.-]+(?:/[a-z0-9_.-]+){1,2}$`)
var segment = regexp.MustCompile(`^[a-z0-9][a-z0-9_.-]*$`)
var sensitive = regexp.MustCompile(`(?i)password|passwd|token|privatekey|credential|secret|authorization|^auth$|apikey|api_key|bearer|cookie`)

func Protected(k string) bool { return sensitive.MatchString(k) }
func Valid(s string) bool     { return reference.MatchString(s) }
func Historical(k string) bool {
	switch k {
	case schemelib.KindTask, schemelib.KindDeliveryLease, schemelib.KindChangePlan, schemelib.KindDocumentDiff, "BugDoc", schemelib.KindProposal, schemelib.KindSessionLog, "PlanDoc", "Report", "Judge", schemelib.KindWorkflowPlan, "DriftReport", "Event", schemelib.KindUser, schemelib.KindRole, "Secret", "AgentAuthReq":
		return true
	}
	return false
}

type Link struct {
	To    string `json:"to"`
	Field string `json:"field"`
	Level string `json:"level,omitempty"`
}

func Fields(raw []byte) (map[string]any, error) {
	var v map[string]any
	front := bytes.ReplaceAll(raw, []byte("\r\n"), []byte("\n"))
	if bytes.HasPrefix(front, []byte("---\n")) {
		if h, _, ok := bytes.Cut(front[4:], []byte("\n---\n")); ok {
			front = h
		}
	}
	dec := yaml.NewDecoder(bytes.NewReader(front))
	if err := dec.Decode(&v); err != nil {
		return nil, err
	}
	if s, ok := v[schemelib.EnvelopeFieldSpec].(map[string]any); ok {
		return s, nil
	}
	if v["docType"] != nil {
		return map[string]any{}, nil
	}
	if bytes.HasPrefix(bytes.TrimSpace(raw), []byte("---")) {
		var b map[string]any
		_, rest, ok := bytes.Cut(raw[3:], []byte("\n---\n"))
		if ok && yaml.Unmarshal(rest, &b) == nil {
			if s, ok := b[schemelib.EnvelopeFieldSpec].(map[string]any); ok {
				return s, nil
			}
		}
	}
	return v, nil
}
func Links(kind, scope string, spec map[string]any) []Link {
	if Historical(kind) {
		return nil
	}
	var out []Link
	var visit func(any, string, string, string)
	visit = func(value any, path, field, level string) {
		switch x := value.(type) {
		case map[string]any:
			if l, ok := x["level"].(string); ok && (l == "must" || l == "optional" || l == "disable") {
				level = l
			}
			if level == "disable" {
				return
			}
			for k, v := range x {
				if Protected(k) || k == "status" || k == "metadata" || k == "history" || k == "examples" || k == "prompt" || k == "description" || k == "content" || k == "evidence" || k == "source" && kind == schemelib.KindSystemScheme {
					continue
				}
				if kind == schemelib.KindScheme && (k == "kinds" || k == "docTypes" || k == "eventTypes") {
					continue
				}
				visit(v, strings.TrimPrefix(path+"."+k, "."), k, level)
			}
		case []any:
			for i, v := range x {
				visit(v, fmt.Sprintf("%s[%d]", path, i), field, level)
			}
		case string:
			ref := strings.TrimSpace(x)
			if strings.HasPrefix(ref, "System/") && strings.Count(ref, "/") == 1 {
				n := strings.TrimPrefix(ref, "System/")
				ref = "ServiceDesc/" + n + "/" + n
			}
			if segment.MatchString(ref) {
				switch strings.ToLower(field) {
				case "provider", "providerref", "providerrefs", "chatprovider", "proxyprovider", "machineprovider":
					ref = "Provider/global/" + ref
				case "capability", "capabilityref", "capabilityrefs", "capabilities":
					ref = "Capability/global/" + ref
				case "schemeref":
					if kind == schemelib.KindServiceDesc {
						ref = "SystemScheme/" + scope + "/" + ref
					}
				case "system", "systemref":
					ref = "ServiceDesc/" + ref + "/" + ref
				case "name":
					if strings.HasPrefix(path, "defaultWorkflows[") {
						ref = "Workflow/" + scope + "/" + ref
					}
				}
			}
			if Valid(ref) {
				out = append(out, Link{ref, path, level})
			}
		}
	}
	visit(spec, "", "", "")
	sort.Slice(out, func(i, j int) bool { return out[i].Field < out[j].Field })
	return out
}
