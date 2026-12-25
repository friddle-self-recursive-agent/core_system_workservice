package main

import (
	"context"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sysref"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// workCapability is the resolved connection surface of a Provider pinned to
// this run. It carries endpoint facts only; secrets and credential sources
// stay in the control plane, and the worker still authorises each connector.
type workCapability struct {
	Provider     string         `json:"provider"`
	Roles        []string       `json:"roles"`
	Kind         string         `json:"kind,omitempty"`
	Connector    string         `json:"connector,omitempty"`
	Endpoint     string         `json:"endpoint,omitempty"`
	BaseURL      string         `json:"baseUrl,omitempty"`
	DefaultModel string         `json:"defaultModel,omitempty"`
	Config       map[string]any `json:"config,omitempty"`
}

type objectGetter interface {
	Get(context.Context, string, string, string) (*repository.Object, error)
}

// workCapabilities lists what each pinned Provider offers a worker, so the
// worker can find endpoints by role instead of hard-coding provider names.
func workCapabilities(ctx context.Context, src objectGetter, versions map[string]int64) []workCapability {
	out := []workCapability{}
	if src == nil {
		return out
	}
	for ref := range versions {
		if !strings.HasPrefix(ref, schemelib.KindProvider+"/") {
			continue
		}
		parts := strings.Split(ref, "/")
		if len(parts) != 3 {
			continue
		}
		obj, err := src.Get(ctx, parts[0], parts[1], parts[2])
		if err != nil || obj == nil {
			continue
		}
		var doc struct {
			Spec struct {
				Kind      string         `yaml:"kind"`
				Endpoint  string         `yaml:"endpoint"`
				Connector string         `yaml:"connector"`
				Config    map[string]any `yaml:"config"`
			} `yaml:"spec"`
		}
		if yaml.Unmarshal(obj.Content, &doc) != nil {
			continue
		}
		c := workCapability{Provider: ref, Kind: doc.Spec.Kind, Connector: doc.Spec.Connector, Endpoint: doc.Spec.Endpoint, Roles: []string{}}
		c.BaseURL, _ = doc.Spec.Config["baseUrl"].(string)
		c.DefaultModel, _ = doc.Spec.Config["defaultModel"].(string)
		for key, value := range doc.Spec.Config {
			if sysref.Protected(key) {
				continue
			}
			switch value.(type) {
			case string, int, float64, bool:
				if c.Config == nil {
					c.Config = map[string]any{}
				}
				c.Config[key] = value
			}
		}
		if c.Kind == "machine" || strings.HasPrefix(c.Endpoint, "ssh://") {
			c.Roles = append(c.Roles, "machine")
		}
		if c.DefaultModel != "" {
			c.Roles = append(c.Roles, "model")
		}
		if c.BaseURL != "" && c.Kind != "machine" && c.DefaultModel == "" {
			c.Roles = append(c.Roles, "http")
		}
		out = append(out, c)
	}
	sort.Slice(out, func(i, j int) bool { return out[i].Provider < out[j].Provider })
	return out
}
