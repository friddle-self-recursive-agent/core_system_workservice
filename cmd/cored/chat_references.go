package main

import (
	"context"
	"net/url"
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

var jevReferenceTopic = regexp.MustCompile(`(?i)\b(?:jev|system\s*one)\b`)

func jevReferenceReply(objects sessionchat.ObjectGetter, docs interface {
	Read(repo, path string) (*docrepo.Doc, error)
}) func(context.Context, string) string {
	return func(ctx context.Context, text string) string {
		if !jevReferenceTopic.MatchString(text) || !containsReferenceRequest(text) {
			return ""
		}
		connector, err := objects.Get(ctx, schemelib.KindConnectorOps, "global", "connectops-aliyun-systemone")
		if err != nil || connector == nil {
			return ""
		}
		var metadata struct {
			Spec struct {
				DesignRef string `yaml:"designRef"`
			} `yaml:"spec"`
		}
		if yaml.Unmarshal(connector.Content, &metadata) != nil || metadata.Spec.DesignRef == "" {
			return ""
		}
		doc, err := docs.Read("core", metadata.Spec.DesignRef)
		if err != nil || doc == nil || doc.Bytes == 0 {
			return ""
		}
		links := []string{"- [JEV 设计文档](#/designdoc/core/" + url.PathEscape(doc.Path) + ")"}
		if obj, err := objects.Get(ctx, schemelib.KindWorkflow, "global", "core-system-developer-loop"); err == nil && obj != nil {
			links = append(links, "- [核心主 Workflow](#/wf/core-system-developer-loop)")
		}
		if obj, err := objects.Get(ctx, schemelib.KindScheme, "builtin", "default"); err == nil && obj != nil {
			links = append(links, "- [运行时 Scheme](#/doc/Scheme/builtin/default)")
		}
		return strings.Join(links, "\n")
	}
}

func containsReferenceRequest(text string) bool {
	return strings.Contains(text, "链接") || strings.Contains(text, "地址") ||
		strings.Contains(text, "在哪") || strings.Contains(text, "哪里")
}
