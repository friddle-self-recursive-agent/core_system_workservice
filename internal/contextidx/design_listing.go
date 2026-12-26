package contextidx

import (
	"regexp"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// DesignDescription holds the metadata displayed outside the document body.
type DesignDescription struct {
	StorageSystem                                                            string
	Title, Summary, Scope, System, SystemGroup, DocType, ParentRef, DocScope string
	Environments                                                             []string
	DeclaredSystemGroup                                                      string
	Tags                                                                     []Tag
}

var designInlineLink = regexp.MustCompile(`!?\[([^\]]+)\]\([^\n)]*\)`)

// DescribeDesignDoc reads display metadata and tags authored in the document.
func DescribeDesignDoc(path string, content []byte) DesignDescription {
	var desc DesignDescription
	root, container, body, hasMetadata := splitFront(content)
	if hasMetadata {
		meta := mapGet(root, "metadata")
		desc.Title = scalarIn(meta, root, "title")
		desc.Scope = scalarIn(meta, root, "scope")
		desc.System = scalarIn(meta, root, "system")
		desc.SystemGroup = scalarIn(meta, root, "system_group")
		desc.DeclaredSystemGroup = desc.SystemGroup
		desc.DocType = scalarIn(meta, root, "docType")
		desc.ParentRef = scalarIn(meta, root, "parentRef")
		desc.DocScope = scalarIn(meta, root, "docScope")
		if desc.DocScope == "" {
			desc.DocScope = scalarIn(meta, root, "documentScope")
		}
		desc.Environments = scalarListIn(meta, root)
		for _, key := range []string{"description", "summary", "digest"} {
			if summary := scalarIn(meta, root, key); summary != "" {
				desc.Summary = summary
				break
			}
		}
		desc.Tags = objectTags(schemelib.KindDoc, root, container)
	} else {
		body = content
	}
	if area, rest, ok := strings.Cut(path, "/"); ok {
		owner, _, nested := strings.Cut(rest, "/")
		if nested && area == "systems" && desc.System == "" {
			desc.System = owner
		}
		if nested && (area == "system_groups" || area == "system_group") && desc.SystemGroup == "" {
			desc.SystemGroup = owner
		}
	}
	if desc.System != "" {
		desc.SystemGroup = "" // Membership comes from ServiceDesc.
	}
	if desc.Title == "" {
		desc.Title = firstHeading(body)
	}
	if desc.Title == "" {
		desc.Title = designTitleFromPath(path)
	}
	if desc.Summary == "" {
		desc.Summary = firstDesignParagraph(string(body))
	}
	desc.Title = designListText(desc.Title, 100)
	desc.Summary = designListText(desc.Summary, 180)
	return desc
}

func firstDesignParagraph(body string) string {
	var lines []string
	fence := ""
	for _, line := range strings.Split(body, "\n") {
		text := strings.TrimSpace(line)
		if fence != "" {
			if strings.HasPrefix(text, fence) {
				fence = ""
			}
			continue
		}
		if strings.HasPrefix(text, "```") || strings.HasPrefix(text, "~~~") {
			fence = text[:3]
		}
		if text == "" || fence != "" || strings.ContainsAny(text[:1], "#|-*<") || strings.HasPrefix(text, "![") {
			if len(lines) > 0 {
				break
			}
			continue
		}
		lines = append(lines, strings.TrimSpace(strings.TrimLeft(text, ">")))
		if len(lines) == 3 {
			break
		}
	}
	return strings.Join(lines, " ")
}

func designListText(text string, limit int) string {
	text = designInlineLink.ReplaceAllString(text, "$1")
	text = strings.NewReplacer("`", "", "**", "", "__", "").Replace(text)
	words := []rune(strings.Join(strings.Fields(text), " "))
	if len(words) > limit {
		return strings.TrimSpace(string(words[:limit])) + "…"
	}
	return string(words)
}

// DesignBody omits a leading YAML metadata block, leaving standalone YAML and Markdown intact.
func DesignBody(content []byte) []byte {
	if strings.HasPrefix(string(content), "---") {
		if _, _, body, ok := splitFront(content); ok {
			return body
		}
	}
	return content
}

func scalarListIn(c1, c2 *yaml.Node) []string {
	var out []string
	seen := map[string]bool{}
	add := func(v string) {
		v = strings.ToLower(strings.TrimSpace(v))
		if v != "" && !seen[v] {
			seen[v] = true
			out = append(out, v)
		}
	}
	for _, c := range []*yaml.Node{c1, c2} {
		for _, key := range []string{"environment", "environments"} {
			n := mapGet(c, key)
			if n == nil {
				continue
			}
			switch n.Kind {
			case yaml.ScalarNode:
				for _, part := range strings.Split(n.Value, ",") {
					add(part)
				}
			case yaml.SequenceNode:
				for _, item := range n.Content {
					if item != nil && item.Kind == yaml.ScalarNode {
						add(item.Value)
					}
				}
			}
		}
	}
	return out
}
