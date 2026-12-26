package lifecycle

import (
	"bytes"
	"errors"
	"fmt"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sysref"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// planRename prepares a single current-state migration. Historical plans,
// events, runs and document revisions retain their original identity. The
// repository transaction rechecks every version and every destination.
func (g *Graph) planRename(p *Plan, old, next string) error {
	if !slug.MatchString(next) || next == "builtin" || next == "global" || next == old {
		return errors.New("需要不同且有效的新系统名")
	}
	sys, ok := g.bySystem[old]
	if !ok || sys.Source != schemelib.KindServiceDesc || sys.Scope != old {
		return errors.New("只能更名独立登记且身份与作用域一致的系统")
	}
	if _, exists := g.bySystem[next]; exists {
		p.Blockers = append(p.Blockers, "新系统名已登记")
	}
	if sys.State == "syncing" || sys.State == "depending" || sys.State == "waiting" {
		p.Blockers = append(p.Blockers, "系统仍有在途同步或协助，请先完成或停用")
	}
	for _, entry := range g.activePlans([]string{old}) {
		switch entry.Phase {
		case schemelib.ChangePhaseCompleted, schemelib.ChangePhaseDocumentsSynced,
			schemelib.ChangePhasePublished, schemelib.ChangePhaseFailed, schemelib.ChangePhaseSuperseded:
		default:
			p.Blockers = append(p.Blockers, "系统仍有在途变更计划 "+entry.Receipt)
		}
	}
	if len(g.Warnings) > 0 {
		p.Blockers = append(p.Blockers, "对象声明解析不完整，无法安全更名")
	}
	p.Replacement = next
	p.Event = schemelib.EventTypeSystemChannel
	p.Target = schemelib.KindServiceDesc + "/" + old + "/" + old
	// A system's state is derived from ChangePlan receipts, not ServiceDesc.
	// Carry the current state into the new identity without altering old
	// receipts. This is essential for terminal delete tombstones.
	p.Loop = &SystemLoop{System: next, From: sys.State, State: sys.State,
		Sequence: sys.Sequence + 1, Mode: "auto", Level: 1, Reason: "system rename from " + old}
	keys := make([]string, 0, len(g.objects))
	for id := range g.objects {
		keys = append(keys, id)
	}
	sort.Strings(keys)
	targets := map[string]string{}
	root := false
	for _, id := range keys {
		o := g.objects[id]
		if o == nil || sysref.Historical(o.Kind) {
			continue
		}
		if refs, err := sysref.StaleRenameDeclarations(o.Content, old); err == nil {
			for _, ref := range refs {
				if strings.HasPrefix(ref, "DesignDoc/") {
					p.Blockers = append(p.Blockers, id+" 引用旧设计仓路径 "+ref+"，需先迁移设计文档")
				}
			}
		} else {
			p.Blockers = append(p.Blockers, id+" 声明无法解析，不能核查更名引用")
		}
		move := o.Scope == old || strings.HasPrefix(o.Scope, old+"/")
		if move && bytes.Contains(o.Content, []byte("secret:document/")) {
			p.Blockers = append(p.Blockers, id+" 含按旧作用域加密的文档秘密引用，需先处理")
		}
		to := *o
		if move {
			to.Scope = next + strings.TrimPrefix(o.Scope, old)
		}
		if o.Kind == schemelib.KindServiceDesc && o.Scope == old && o.Name == old {
			to.Name = next
			root = true
		}
		if o.Kind == schemelib.KindScope && o.Name == old && (o.Scope == "builtin" || o.Scope == "global") {
			to.Name = next
		}
		if o.Kind == schemelib.KindDoc && g.managed[id] == old {
			_, body, fenced := bytes.Cut(o.Content, []byte("\n---\n"))
			if !fenced || Hash(string(body)) != text(g.specs[id][schemelib.DocFieldBodyDigest]) {
				p.Blockers = append(p.Blockers, id+" 的受管同步页正文已被修改，请先处理内容差异")
			}
			p.rename = append(p.rename, repository.RenameChange{From: *o})
			p.Changes = append(p.Changes, "移除旧同步页 "+id+"（保留历史，更名后重新生成）")
			p.Impact = append(p.Impact, id)
			continue
		}
		content, changed, err := rewriteRenameContent(o.Content, old, next, to.Scope, to.Name, move || to.Name != o.Name)
		if err != nil {
			p.Blockers = append(p.Blockers, id+" 声明无法改写: "+err.Error())
			continue
		}
		if !move && to.Name == o.Name && !changed {
			continue
		}
		to.Content = content
		newID := ID(&to)
		if prev := targets[newID]; prev != "" && prev != id {
			p.Blockers = append(p.Blockers, "两个来源映射到同一目标 "+newID)
		}
		targets[newID] = id
		if oldObj := g.objects[newID]; oldObj != nil && newID != id {
			p.Blockers = append(p.Blockers, "目标对象已存在 "+newID)
		}
		p.rename = append(p.rename, repository.RenameChange{From: *o, To: &to})
		if newID == id {
			p.Changes = append(p.Changes, "更新引用 "+id)
		} else {
			p.Changes = append(p.Changes, "迁移 "+id+" → "+newID)
		}
		p.Impact = append(p.Impact, id)
	}
	if !root {
		return errors.New("未找到原系统声明")
	}
	p.Impact = unique(p.Impact)
	// Bind the preview digest to complete source and proposed target content,
	// including same-key references outside the system manifest.
	p.RenameDigest = Hash(p.rename)
	if sys.State == "delete" {
		p.Warnings = append(p.Warnings, "旧受管同步页移出现行对象并保留历史；系统保持已删除终态，更名后不会自动恢复或重新同步概览页")
	} else {
		p.Warnings = append(p.Warnings, "旧受管同步页移出现行对象并保留历史；可用新系统名重新同步概览页")
	}
	return nil
}

// rewriteRenameContent edits only structured identity and declared reference
// scalars. Markdown bodies, descriptions, prompts, status and secret values
// remain byte-for-byte as authored.
func rewriteRenameContent(raw []byte, old, next, scope, name string, identity bool) ([]byte, bool, error) {
	header, body, markdown := raw, []byte(nil), false
	if bytes.HasPrefix(raw, []byte("---\n")) {
		if h, rest, ok := bytes.Cut(raw[4:], []byte("\n---\n")); ok {
			header, body, markdown = h, rest, true
		}
	}
	var doc yaml.Node
	if err := yaml.Unmarshal(header, &doc); err != nil || len(doc.Content) == 0 || doc.Content[0].Kind != yaml.MappingNode {
		return nil, false, errors.New("YAML 头部不可解析")
	}
	root := doc.Content[0]
	changed := false
	metadata := renameMapValue(root, "metadata")
	if identity {
		if !markdown && metadata == nil {
			metadata = &yaml.Node{Kind: yaml.MappingNode, Tag: "!!map"}
			root.Content = append(root.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: "metadata"}, metadata)
		}
		if markdown {
			changed = renameSetScalar(root, "scope", scope) || changed
			changed = renameSetScalar(root, "name", name) || changed
		} else {
			changed = renameSetScalar(metadata, "scope", scope) || changed
			changed = renameSetScalar(metadata, "name", name) || changed
		}
	}
	if metadata != nil {
		if refs := renameMapValue(metadata, "refs"); refs != nil {
			changed = rewriteRenameNode(refs, "metadata.refs", "refs", old, next) || changed
		}
		if system := renameMapValue(metadata, "system"); system != nil && system.Kind == yaml.ScalarNode && system.Value == old {
			system.Value = next
			changed = true
		}
	}
	if markdown {
		changed = rewriteRenameNode(root, "frontmatter", "frontmatter", old, next) || changed
	}
	if spec := renameMapValue(root, schemelib.EnvelopeFieldSpec); spec != nil {
		changed = rewriteRenameNode(spec, "spec", "spec", old, next) || changed
	}
	if !changed {
		return raw, false, nil
	}
	out, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, false, err
	}
	if markdown {
		out = append([]byte("---\n"), out...)
		out = append(out, []byte("---\n")...)
		out = append(out, body...)
	}
	return out, true, nil
}

func renameMapValue(node *yaml.Node, key string) *yaml.Node {
	if node == nil || node.Kind != yaml.MappingNode {
		return nil
	}
	for i := 0; i+1 < len(node.Content); i += 2 {
		if node.Content[i].Value == key {
			return node.Content[i+1]
		}
	}
	return nil
}

func renameSetScalar(node *yaml.Node, key, value string) bool {
	if old := renameMapValue(node, key); old != nil {
		if old.Kind == yaml.ScalarNode && old.Value != value {
			old.Value, old.Tag = value, "!!str"
			return true
		}
		return false
	}
	node.Content = append(node.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key},
		&yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: value})
	return true
}

func rewriteRenameNode(node *yaml.Node, path, field, old, next string) bool {
	if node == nil || sysref.Protected(field) {
		return false
	}
	switch node.Kind {
	case yaml.MappingNode:
		changed := false
		for i := 0; i+1 < len(node.Content); i += 2 {
			key := node.Content[i].Value
			switch key {
			case "status", "history", "description", "content", "prompt", "examples", "evidence", "title", "source":
				continue
			}
			if rewriteRenameNode(node.Content[i+1], path+"."+key, key, old, next) {
				changed = true
			}
		}
		return changed
	case yaml.SequenceNode:
		changed := false
		for _, child := range node.Content {
			if rewriteRenameNode(child, path+"[]", field, old, next) {
				changed = true
			}
		}
		return changed
	case yaml.ScalarNode:
		if node.Tag != "!!str" && node.Tag != "" {
			return false
		}
		value := node.Value
		if strings.HasPrefix(value, "DesignDoc/") {
			return false // external design-repository authority is never rewritten here
		}
		if value == "system://"+old || strings.HasPrefix(value, "system://"+old+"/") {
			node.Value = "system://" + next + strings.TrimPrefix(value, "system://"+old)
			return true
		}
		if value == "System/"+old {
			node.Value = "System/" + next
			return true
		}
		if value == "Scope/global/"+old || value == "Scope/builtin/"+old {
			node.Value = strings.TrimSuffix(value, old) + next
			return true
		}
		parts := strings.Split(value, "/")
		if sysref.Valid(value) && len(parts) >= 3 && parts[1] == old {
			parts[1] = next
			if parts[0] == schemelib.KindServiceDesc && parts[2] == old {
				parts[2] = next
			}
			node.Value = strings.Join(parts, "/")
			return true
		}
		key := strings.ToLower(field)
		if value == old && (key == "system" || key == "systemref" || key == "scope" || key == "scoperef" || key == "ownersystem" || key == "targetsystem" || key == "workflowscope" || key == "parent" || key == "name" && strings.Contains(path, ".scopes[].name")) {
			node.Value = next
			return true
		}
		if strings.HasPrefix(value, old+"/") && (strings.HasSuffix(key, "ref") || strings.HasSuffix(key, "refs") || key == "docs") {
			node.Value = next + strings.TrimPrefix(value, old)
			return true
		}
		// Design paths can be prefixed by a repository name. Only a declared
		// reference field and an exact systems/<system>/ segment are rewritten.
		if strings.HasSuffix(key, "ref") || strings.HasSuffix(key, "refs") || key == "docs" {
			path := "systems/" + old + "/"
			if strings.HasPrefix(value, path) {
				node.Value = "systems/" + next + "/" + strings.TrimPrefix(value, path)
				return true
			}
			if i := strings.Index(value, "/"+path); i >= 0 && !strings.Contains(value[:i], "/") {
				node.Value = value[:i] + "/systems/" + next + "/" + strings.TrimPrefix(value[i+1:], path)
				return true
			}
		}
	}
	return false
}

func (p Plan) RenameSummary() string {
	return fmt.Sprintf("%d 个现行对象需要迁移或改写", len(p.rename))
}
