package main

import (
	"context"
	"errors"
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

var chatSystemName = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

// Return a small declaration projection, not raw YAML, grants or Provider
// configuration. A selected scope can restrict each object independently.
func (t *coredChatTools) systemRead(ctx context.Context, name string) (string, error) {
	name = strings.TrimSpace(name)
	unavailable := errors.New("目标系统未登记或不在本次可读范围内")
	if !chatSystemName.MatchString(name) || !repository.DocumentAllowed(ctx, name, "read") {
		return "", unavailable
	}
	allowed := sessionchat.SearchGrants(ctx)
	canRead := func(ref string) bool { return allowed == nil || allowed[ref] }
	ref := schemelib.KindServiceDesc + "/" + name + "/" + name
	if !canRead(ref) {
		return "", unavailable
	}
	services, err := t.objects.List(ctx, schemelib.KindServiceDesc, name)
	if err != nil {
		return "", unavailable
	}
	var result map[string]any
	for _, obj := range services {
		if obj == nil || obj.Kind != schemelib.KindServiceDesc || obj.Name != name || obj.Scope != name {
			continue
		}
		var d struct {
			Spec struct {
				Parent        string
				Domains, Docs []string
				Instances     []struct{ Name string }
			}
		}
		if yaml.Unmarshal(obj.Content, &d) != nil {
			return "", unavailable
		}
		var instances, docs, domains []string
		for _, v := range d.Spec.Instances {
			instances = append(instances, chatText(v.Name))
		}
		for _, v := range d.Spec.Domains {
			domains = append(domains, chatText(v))
		}
		for _, v := range d.Spec.Docs {
			if canRead(v) {
				docs = append(docs, chatText(v))
			}
		}
		result = map[string]any{"ref": ref, "revision": obj.ResourceVersion, "parent": chatText(d.Spec.Parent), "domains": domains, "instances": instances, "docs": docs[:min(len(docs), 16)]}
		break
	}
	if result == nil {
		return "", unavailable
	}
	schemes, err := t.objects.List(ctx, schemelib.KindSystemScheme, name)
	if err != nil {
		return "", errors.New("无法核对系统方案")
	}
	rows := []map[string]any{}
	for _, obj := range schemes {
		if obj == nil || obj.Kind != schemelib.KindSystemScheme || obj.Scope != name {
			continue
		}
		key := obj.Kind + "/" + name + "/" + obj.Name
		if !canRead(key) {
			continue
		}
		var d struct {
			Spec struct {
				Approval struct{ Mode string }
				Source   struct {
					Repository string
					Provider   string `yaml:"providerRef"`
					Project    int64  `yaml:"projectId"`
				}
				Environments []struct{ Name string }
				Workflows    map[string]string
			}
		}
		if yaml.Unmarshal(obj.Content, &d) != nil {
			result["incomplete"] = true
			continue
		}
		var envs []string
		for _, e := range d.Spec.Environments {
			envs = append(envs, chatText(e.Name))
		}
		stages := map[string]string{}
		for stage, w := range d.Spec.Workflows {
			if chatSystemName.MatchString(stage) && strings.HasPrefix(w, "Workflow/") {
				stages[stage] = chatText(w)
			}
		}
		src := d.Spec.Source
		row := map[string]any{"ref": key, "revision": obj.ResourceVersion, "approval": chatText(d.Spec.Approval.Mode), "environments": envs, "planWorkflows": stages}
		if !strings.ContainsAny(src.Repository, "@:?\\#") {
			row["repository"] = chatText(src.Repository)
		}
		if src.Project > 0 {
			row["projectId"] = src.Project
		}
		if strings.HasPrefix(src.Provider, "Provider/") {
			row["providerRef"] = chatText(src.Provider)
		}
		rows = append(rows, row)
	}
	result["declarationsOnly"] = true
	return chatRows("schemes", rows, result), nil
}
