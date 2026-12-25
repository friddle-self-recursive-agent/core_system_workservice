package main

import (
	"errors"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

type descProposal struct {
	Ref, Feature, Description, Reason string
	CodeRefs                          []struct{ Path, Symbol string }
	Metadata                          struct{ Tags []string }
}

var (
	invalidDesc = errors.New("invalid feature proposal")
	codePath    = regexp.MustCompile(`^[\pL\pN_@+.-]+(/[\pL\pN_@+.-]+)*$`)
	codeSymbol  = regexp.MustCompile(`^[\pL\pN_.$:]+$`)
	topicTag    = regexp.MustCompile(`^topic:[\pL\pN_.-]{1,48}$`)
)

func yamlField(n *yaml.Node, key string, kind yaml.Kind) (*yaml.Node, error) {
	if n == nil || n.Kind != yaml.MappingNode {
		return nil, invalidDesc
	}
	for i := 0; i < len(n.Content); i += 2 {
		if n.Content[i].Value == key {
			v := n.Content[i+1]
			if v.Kind != kind {
				return nil, invalidDesc
			}
			return v, nil
		}
	}
	if kind == yaml.ScalarNode {
		return nil, invalidDesc
	}
	v := &yaml.Node{Kind: kind}
	n.Content = append(n.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: key}, v)
	return v, nil
}

// A worker may propose documentation of the files it reports touching. A code
// ref is a local locator for the reviewer, never a URL or a new read grant.
func (r *connectorAgentRuntime) proposeDesc(run workflow.RunRecord, p *workcontext.Pack, issue descProposal, files []string) error {
	src, ok := p.Sources[issue.Ref]
	repo, name, valid := strings.Cut(strings.TrimPrefix(issue.Ref, "DesignDoc/"), "/")
	system := run.WorkScope()
	if !ok || !valid || !strings.HasPrefix(issue.Ref, "DesignDoc/") || !run.HasReviewedInputs() ||
		run.ReviewedInputs().Documents[issue.Ref] != src.RawHash || system == "" ||
		!strings.HasPrefix(name, "systems/"+system+"/docs/") || docrepo.ValidateDocPath(name) != nil ||
		src.Revision == "" || r.workDocs == nil || r.workDocs.Load() == nil || r.drafts == nil ||
		len(issue.CodeRefs) == 0 || len(issue.CodeRefs) > 12 || len(issue.Metadata.Tags) == 0 || len(issue.Metadata.Tags) > 12 ||
		len(issue.Feature) > 160 || len(issue.Description) > 2048 || len(issue.Reason) > 1024 {
		return invalidDesc
	}
	for _, v := range []string{issue.Feature, issue.Description, issue.Reason} {
		if strings.TrimSpace(v) == "" || strings.ContainsAny(v, "\x00\r\n<>") || workflow.RedactSecrets(v) != v {
			return invalidDesc
		}
	}
	doc, err := (*r.workDocs.Load()).Read(repo, name)
	if err != nil || doc == nil || doc.Sha != src.Revision || workcontext.Hash(doc.ContentStr) != src.RawHash || doc.ContentStr != src.Body {
		return errors.New("stale or redacted feature source")
	}
	text := strings.ReplaceAll(src.Body, "\r\n", "\n")
	header, body, ok := strings.Cut(strings.TrimPrefix(text, "---\n"), "\n---\n")
	if !strings.HasPrefix(text, "---\n") || !ok {
		return invalidDesc
	}
	var parsed yaml.Node
	if yaml.Unmarshal([]byte(header), &parsed) != nil || len(parsed.Content) != 1 {
		return invalidDesc
	}
	root := parsed.Content[0]
	typ, err := yamlField(root, "docType", yaml.ScalarNode)
	if err != nil || typ.Value != "Desc" {
		return invalidDesc
	}
	meta, err := yamlField(root, schemelib.CatalogFieldMetadata, yaml.MappingNode)
	if err != nil {
		return err
	}
	tags, err := yamlField(meta, "tags", yaml.SequenceNode)
	if err != nil {
		return err
	}
	for _, tag := range issue.Metadata.Tags {
		if !topicTag.MatchString(tag) || workflow.RedactSecrets(tag) != tag {
			return invalidDesc
		}
		if !slices.ContainsFunc(tags.Content, func(v *yaml.Node) bool { return v.Value == tag }) {
			tags.Content = append(tags.Content, &yaml.Node{Kind: yaml.ScalarNode, Value: tag})
		}
	}
	refs, err := yamlField(meta, "refs", yaml.SequenceNode)
	if err != nil {
		return err
	}
	var anchors []string
	for _, loc := range issue.CodeRefs {
		f := loc.Path
		if !fs.ValidPath(f) || !codePath.MatchString(f) || len(f) > 320 || !slices.Contains(files, f) ||
			len(loc.Symbol) > 120 || !codeSymbol.MatchString(loc.Symbol) || workflow.RedactSecrets(f) != f || workflow.RedactSecrets(loc.Symbol) != loc.Symbol {
			return invalidDesc
		}
		if run.Delivery != nil && !slices.ContainsFunc(run.Delivery.Unit.WritePaths, func(dir string) bool {
			return dir == "." || f == dir || strings.HasPrefix(f, strings.TrimSuffix(dir, "/")+"/")
		}) {
			return invalidDesc
		}
		locator := f + "#" + loc.Symbol
		id := "code:" + system + "/" + locator
		if !slices.Contains(anchors, "`"+locator+"`") {
			anchors = append(anchors, "`"+locator+"`")
		}
		if slices.ContainsFunc(refs.Content, func(n *yaml.Node) bool {
			var ref schemelib.FrontmatterRefSpec
			return n.Decode(&ref) == nil && ref.Id == id
		}) {
			continue
		}
		v := &yaml.Node{}
		if v.Encode(schemelib.FrontmatterRefSpec{Type: "code", Id: id, Summary: issue.Feature}) != nil {
			return invalidDesc
		}
		refs.Content = append(refs.Content, v)
	}
	raw, err := yaml.Marshal(&parsed)
	if err != nil {
		return err
	}
	section := "## " + issue.Feature + "\n\n" + issue.Description + "\n\n代码入口 " + strings.Join(anchors, "、") + "\n"
	if strings.Contains(body, section) {
		return errors.New("feature already described")
	}
	next := "---\n" + string(raw) + "---\n" + strings.TrimRight(body, "\n") + "\n\n" + section
	return r.stageContextProposal(run, repo, name, doc, next, issue.Reason)
}
