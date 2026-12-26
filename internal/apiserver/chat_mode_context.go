package apiserver

import (
	"context"
	"crypto/sha256"
	"encoding/json"
	"fmt"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docstatus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workcontext"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

func WithSessionLibrary(lib *workcontext.Library) Option {
	return func(o *options) { o.sessionLibrary = lib }
}

func chatModeObjectRef(ref, kind string) (string, string, string, bool) {
	owner, ok := strings.CutPrefix(ref, kind+"/")
	i := strings.LastIndexByte(owner, '/')
	if !ok || i < 1 || i == len(owner)-1 || strings.ContainsAny(owner, " \t\n") {
		return "", "", "", false
	}
	return kind, owner[:i], owner[i+1:], true
}

func (d *deps) chatModeDesign(ref string) (sessionchat.WorkflowSource, error) {
	return d.readModeDesign(ref, 48<<10)
}
func (d *deps) readModeDesign(ref string, limit int) (sessionchat.WorkflowSource, error) {
	word, ok := strings.CutPrefix(ref, "DesignDoc/")
	repo, path, hasPath := strings.Cut(word, "/")
	if !ok || !hasPath || repo == "" || path == "" || strings.ContainsAny(ref, "#?\\") {
		return sessionchat.WorkflowSource{}, fmt.Errorf("设计引用须为 DesignDoc/<仓库>/<路径>，收到 %q", ref)
	}
	docs := bundledDesignDocs{DesignDocs: d.o.designDocs}
	doc, err := docs.Read(repo, path)
	if err != nil {
		return sessionchat.WorkflowSource{}, fmt.Errorf("无法读取 %s: %w", ref, err)
	}
	sidecar := ""
	if side, serr := docs.ReadSidecar(repo, path+".metadatainfo"); serr == nil && side != nil {
		sidecar = side.ContentStr
	}
	desc := contextidx.DescribeRepoDesignDoc(repo, path, catalogDocBytes(doc))
	snap := docstatus.SnapshotOf(desc.DocType, sidecar, doc.Sha, false, "", "")
	text := doc.ContentStr
	if snap.ReferenceOnly || snap.DocScope == "devops" {
		text = "【参考资料·仅参考，不是需求或验收依据】\n" + text
	}
	return limitedModeSource(ref, doc.Sha, text, limit)
}

func modeSource(ref, rev, text string) (sessionchat.WorkflowSource, error) {
	return limitedModeSource(ref, rev, text, 48<<10)
}
func limitedModeSource(ref, rev, text string, limit int) (sessionchat.WorkflowSource, error) {
	if strings.TrimSpace(text) == "" || len(text) > limit {
		return sessionchat.WorkflowSource{}, fmt.Errorf("%s 的正文为空或超过 %d KiB", ref, limit>>10)
	}
	return sessionchat.WorkflowSource{Ref: ref, Revision: rev, Text: workflow.RedactSecrets(text)}, nil
}

func (d *deps) chatModeObjectSource(ctx context.Context, ref, kind string) (sessionchat.WorkflowSource, error) {
	return d.readModeObject(ctx, ref, kind, 48<<10)
}
func (d *deps) readModeObject(ctx context.Context, ref, kind string, limit int) (sessionchat.WorkflowSource, error) {
	_, scope, name, ok := chatModeObjectRef(ref, kind)
	if !ok || d.objects == nil || (repository.ScopedRuntimeObject(kind, scope) && !repository.DocumentAllowed(ctx, scope, "read")) {
		return sessionchat.WorkflowSource{}, fmt.Errorf("无权读取或无法识别 %q", ref)
	}
	obj, err := d.objects.Get(ctx, kind, scope, name)
	if err != nil {
		// Some global workflows are loaded by the engine and have no editable object row.
		if kind == schemelib.KindWorkflow && scope == "global" && d.sch != nil {
			base := name
			if alias := d.sch.WorkflowAliases()[name]; alias != "" {
				base = alias
			}
			if spec := workflow.Builtin(base); spec != nil && d.sch.WorkflowInstalled(base, true) {
				data, _ := json.Marshal(map[string]any{"name": name, "definition": base, schemelib.EnvelopeFieldSpec: spec})
				return modeSource(ref, fmt.Sprintf("%x", sha256.Sum256(data)), string(data))
			}
		}
		return sessionchat.WorkflowSource{}, fmt.Errorf("无法读取 %s: %w", ref, err)
	}
	return limitedModeSource(ref, fmt.Sprintf("%x", sha256.Sum256(obj.Content)), string(obj.Content), limit)
}

func (d *deps) chatModeSources(ctx context.Context, mode sessionchat.Mode) ([]sessionchat.WorkflowSource, error) {
	declaration, err := json.Marshal(mode)
	if err != nil {
		return nil, err
	}
	ref := mode.Ref
	if ref == "" {
		ref = "builtin/ChatMode/" + mode.Name
	}
	sources := []sessionchat.WorkflowSource{{Ref: ref, Revision: fmt.Sprintf("%x", sha256.Sum256(declaration)),
		Text: "当前模式的提示词、工具和允许引用的 Workflow 以此配置为准。\n" + string(declaration)}}
	seen := map[string]bool{}
	remaining := 32 << 20
	appendSource := func(ref, kind string) error {
		if seen[ref] {
			return nil
		}
		seen[ref] = true
		limit := 48 << 10
		if kind == schemelib.KindDoc && ref != mode.DesignRef {
			for _, part := range mode.Template.Parts {
				for _, slot := range part.Slots {
					if slot.Ref == ref && slot.View != "full" {
						limit = remaining
					}
				}
			}
		}
		read := func(ref string) (sessionchat.WorkflowSource, error) { return d.readModeDesign(ref, limit) }
		if !strings.HasPrefix(ref, "DesignDoc/") && kind != "" {
			read = func(ref string) (sessionchat.WorkflowSource, error) { return d.readModeObject(ctx, ref, kind, limit) }
		}
		source, err := read(ref)
		if err == nil {
			remaining -= len(source.Text)
			if remaining < 0 {
				return fmt.Errorf("对话引用原文合计超过 32 MiB")
			}
			sources = append(sources, source)
		}
		return err
	}
	if err := appendSource(mode.DesignRef, ""); err != nil {
		return nil, err
	}
	for _, refs := range []struct {
		kind string
		list []string
	}{{"Rule", mode.RefRules}, {schemelib.KindDoc, mode.RefDocs}, {schemelib.KindWorkflow, mode.Workflows}} {
		for _, ref := range refs.list {
			if refs.kind == schemelib.KindWorkflow && !strings.HasPrefix(ref, "Workflow/") {
				return nil, fmt.Errorf("workflows 须引用 Workflow 对象，收到 %q", ref)
			}
			if err := appendSource(ref, refs.kind); err != nil {
				return nil, err
			}
		}
	}
	if err := applyChatTemplate(d.o.sessionLibrary, mode, sources); err != nil {
		return nil, err
	}
	var size int
	for _, source := range sources {
		size += len(source.Text)
	}
	if size > 128<<10 {
		return nil, fmt.Errorf("%s 的模式资料合计超过 128 KiB", ref)
	}
	return sources, nil
}

func (d *deps) validateChatMode(raw []byte) error {
	var object struct {
		Metadata struct{ Name, Scope string }
		Spec     sessionchat.Mode
	}
	if err := yaml.Unmarshal(raw, &object); err != nil {
		return err
	}
	mode := object.Spec
	if len(mode.RefRules) == 0 || len(mode.RefDocs) == 0 {
		return fmt.Errorf("ChatMode 需要至少一条 refRules 和一条 refDocs")
	}
	if strings.TrimSpace(mode.Prompt) == "" {
		return fmt.Errorf("ChatMode 的 prompt 不能为空")
	}
	allowed := []string{sessionchat.ToolContextFind, sessionchat.ToolWorkflowAuthoring, sessionchat.ToolTaskSubmit,
		sessionchat.ToolDocumentEdit, sessionchat.ToolCredentialInput}
	for _, tool := range mode.Tools {
		if !slices.Contains(allowed, tool) && !sessionchat.IsReadTool(tool) {
			return fmt.Errorf("ChatMode 工具未接线: %q", tool)
		}
	}
	if mode.DesignRef == "" {
		return fmt.Errorf("ChatMode 的 designRef 不能为空")
	}
	source, err := d.chatModeDesign(mode.DesignRef)
	if err != nil {
		return err
	}
	for _, item := range []struct {
		kind string
		refs []string
	}{{schemelib.KindWorkflow, mode.Workflows}, {"Rule", mode.RefRules}, {schemelib.KindDoc, mode.RefDocs}} {
		for _, ref := range item.refs {
			if item.kind != schemelib.KindWorkflow && strings.HasPrefix(ref, "DesignDoc/") {
				if _, err := d.chatModeDesign(ref); err != nil {
					return err
				}
				continue
			}
			if _, err := d.chatModeObjectSource(context.Background(), ref, item.kind); err != nil {
				return err
			}
		}
	}
	modes, err := d.objects.List(context.Background(), schemelib.KindChatMode, "")
	if err != nil {
		return err
	}
	for _, existing := range modes {
		if existing.Name == object.Metadata.Name && existing.Scope == object.Metadata.Scope {
			continue
		}
		var spec sessionchat.Mode
		if repository.DecodeObjectSpec(existing.Content, &spec) != nil {
			continue
		}
		if strings.TrimSpace(spec.DesignRef) == "" && existing.Scope == "global" {
			spec.DesignRef = "DesignDoc/cored-builtin/chat-modes/" + spec.Name + ".md"
		}
		if spec.Name == mode.Name && existing.Scope == object.Metadata.Scope {
			return fmt.Errorf("当前作用域已经声明了 %s 模式", mode.Name)
		}
		if spec.DesignRef == source.Ref {
			return fmt.Errorf("设计文档 %s 已由 ChatMode/%s/%s 使用", source.Ref, existing.Scope, existing.Name)
		}
	}
	return nil
}

// The mode definition, its instructions and workflows are kept intact.
// All policy documents are authorized by chatModeSources before projection.
func applyChatTemplate(lib *workcontext.Library, m sessionchat.Mode, sources []sessionchat.WorkflowSource) error {
	if len(m.Template.Parts) == 0 && m.Template.Budget == 0 {
		return nil
	}
	docs := map[string]workcontext.Source{}
	for _, s := range sources {
		if slices.Contains(m.RefDocs, s.Ref) || slices.Contains(m.RefRules, s.Ref) {
			docs[s.Ref] = workcontext.Source{Body: s.Text, RawHash: workcontext.Hash(s.Text), Revision: s.Revision}
		}
	}
	for _, part := range m.Template.Parts {
		for _, slot := range part.Slots {
			if slot.Ref == m.DesignRef {
				return fmt.Errorf("不能压缩模式指令 %s", slot.Ref)
			}
		}
	}
	pack, err := lib.Assemble(m.Template, m.Name, "", m.RefDocs, m.RefRules, docs)
	if err != nil {
		return err
	}
	for i := range sources {
		if text, ok := pack.References[sources[i].Ref]; ok {
			sources[i].Text = text
		}
	}
	return nil
}
