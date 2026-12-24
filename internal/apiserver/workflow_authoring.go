package apiserver

import (
	"context"
	"crypto/sha256"
	"fmt"
	"net/http"
	"slices"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apply"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

func WithWorkflowAuthoring() Option {
	return func(o *options) { o.workflowAuthoring = true }
}

func (d *deps) workflowAuthoringService() *sessionchat.WorkflowAuthoring {
	var applyLock sync.Mutex
	return &sessionchat.WorkflowAuthoring{
		Sources: d.workflowAuthoringSources,
		Save: func(r *http.Request, id string, mode sessionchat.Mode, draft sessionchat.WorkflowDraft, commit bool) error {
			if commit {
				applyLock.Lock()
				defer applyLock.Unlock()
			}
			return d.saveAuthoredWorkflow(r, id, mode, draft, commit)
		},
	}
}

func (d *deps) workflowAuthoringSources(r *http.Request, mode sessionchat.Mode, ref string) ([]sessionchat.WorkflowSource, error) {
	kind, err := d.sch.Lookup(schemelib.KindWorkflow)
	if err != nil {
		return nil, err
	}
	restricted, err := lifecycle.SharedWorkflowsOnly(r.Context(), d.objects)
	if err != nil {
		return nil, err
	}
	schema, err := yaml.Marshal(map[string]any{schemelib.RuleSchemeFieldSharedWorkflowsOnly: restricted, schemelib.EnvelopeFieldSpec: kind.Spec, "rules": kind.Rules, "eventTypes": d.sch.EventTypeNames()})
	if err != nil {
		return nil, err
	}
	sources := []sessionchat.WorkflowSource{{Ref: "Scheme/Workflow",
		Revision: fmt.Sprintf("%x", sha256.Sum256(schema)), Text: string(schema)}}
	modeSources, err := d.chatModeSources(r.Context(), mode)
	if err != nil {
		return nil, err
	}
	sources = append(sources, modeSources...)
	docs := bundledDesignDocs{DesignDocs: d.o.designDocs}
	files, err := docs.List()
	if err != nil {
		return nil, fmt.Errorf("读取设计文档目录失败: %w", err)
	}

	concept := docrepo.File{Repo: builtinDesignRepo, Path: "concepts/workflow.md"}
	for _, f := range files {
		if f.Path == concept.Path && f.Repo != builtinDesignRepo {
			concept = f
			break
		}
	}
	refs := []docrepo.File{concept}
	if ref != "" {
		repo, path := parseDesignRefWord(strings.TrimPrefix(ref, "DesignDoc/"), files)
		found := slices.IndexFunc(files, func(f docrepo.File) bool { return f.Repo == repo && f.Path == path })
		if found < 0 && strings.HasPrefix(ref, "workflow-design/") {
			for _, f := range files {
				if path == f.Path {
					if found >= 0 {
						return nil, fmt.Errorf("设计文档 %s 有多个来源，请带仓库名", path)
					}
					repo, found = f.Repo, 0
				}
			}
		}
		if found < 0 {
			return nil, fmt.Errorf("找不到指定的设计文档 %s", ref)
		}
		refs = append(refs, docrepo.File{Repo: repo, Path: path})
	}
	for _, f := range refs {
		doc, err := docs.Read(f.Repo, f.Path)
		if err != nil {
			return nil, fmt.Errorf("无法读取 %s/%s: %w", f.Repo, f.Path, err)
		}
		content := workflow.RedactSecrets(doc.ContentStr)
		if len(content) > 48<<10 || strings.TrimSpace(content) == "" {
			return nil, fmt.Errorf("设计文档 %s/%s 为空或超过读取上限", f.Repo, f.Path)
		}
		sources = append(sources, sessionchat.WorkflowSource{Ref: f.Repo + "/" + f.Path, Revision: doc.Sha, Text: content})
	}
	return sources, nil
}

func (d *deps) saveAuthoredWorkflow(r *http.Request, id string, mode sessionchat.Mode, draft sessionchat.WorkflowDraft, commit bool) error {
	ctx := r.Context()
	if d.applier == nil || d.objects == nil {
		return fmt.Errorf("当前实例的 Workflow 写入服务未启用")
	}
	if draft.DesignRef == "" {
		return fmt.Errorf("请提供此工作流的设计文档引用，例如 DesignDoc/<仓库>/workflow-design/<名称>.md")
	}
	if commit {
		current, err := d.workflowAuthoringSources(r, mode, draft.DesignRef)
		if err != nil || len(draft.Sources) != len(current)+1 ||
			!slices.EqualFunc(draft.Sources[1:], current, func(a, b sessionchat.WorkflowSource) bool {
				return a.Ref == b.Ref && a.Revision == b.Revision
			}) {
			return fmt.Errorf("Scheme 或设计文档已更新，请先重新生成草稿并确认")
		}
	}
	obj, err := d.authoredWorkflowObject(ctx, id, mode, draft)
	if err != nil {
		return err
	}
	registry, err := d.authoredWorkflowRegistry(ctx, draft)
	if err != nil {
		return err
	}

	sub := subjectFrom(r, nil)
	opts := apply.Options{FieldManager: "console:workflow-authoring", Subject: sub, ReasonRef: "chat:" + id, DryRun: true}
	check := func(object *repository.Object) error {
		_, err := d.applier.Apply(ctx, object, opts)
		return err
	}
	if err := check(obj); err != nil {
		return err
	}
	if registry != nil {
		if err := check(registry); err != nil {
			return fmt.Errorf("登记预检失败: %w", err)
		}
	}
	if !commit {
		return nil
	}
	opts.DryRun = false
	if _, err := d.applier.Apply(ctx, obj, opts); err != nil {
		return err
	}
	if registry != nil {
		if _, err := d.applier.Apply(ctx, registry, opts); err != nil {
			return fmt.Errorf("对象已保存，登记失败。可确认同一份草稿以重试登记: %w", err)
		}
	}
	installed, _ := d.sch.InstalledWorkflows()
	visible := d.sch.WorkflowInstalled(draft.Name, false) || installed[draft.Name]
	child := d.sch.WorkflowInstalled(draft.Name, true) && !visible
	if (draft.Placement == "standalone" && !visible) || (draft.Placement == "child" && !child) {
		return fmt.Errorf("对象已保存，当前运行的 Scheme 尚未确认登记。请核对登记并重试")
	}
	return nil
}

const authoringSessionLabel = "core/workflow-authoring-session"

func (d *deps) authoredWorkflowObject(ctx context.Context, id string, mode sessionchat.Mode, draft sessionchat.WorkflowDraft) (*repository.Object, error) {
	var doc yaml.Node
	if err := yaml.Unmarshal([]byte(draft.YAML), &doc); err != nil || len(doc.Content) != 1 {
		return nil, fmt.Errorf("Workflow YAML 无法解析")
	}
	if err := workflow.ValidateDecl([]byte(draft.YAML), d.sch); err != nil {
		return nil, err
	}
	allowed := make(map[string]bool, len(mode.Workflows))
	for _, ref := range mode.Workflows {
		_, _, name, valid := chatModeObjectRef(ref, schemelib.KindWorkflow)
		if valid {
			allowed[name] = true
		}
	}
	for _, name := range workflow.DeclaredWorkflowRefs([]byte(draft.YAML)) {
		if !allowed[name] {
			return nil, fmt.Errorf("当前 ChatMode 未允许引用流程 %q", name)
		}
	}
	var intent struct {
		Spec struct {
			Phases   []yaml.Node
			Triggers struct {
				Events struct{ Types []string }
				Timer  struct {
					Enabled  bool
					Interval string
				}
			}
			EntryPoints []struct {
				Events []string `yaml:"events"`
			} `yaml:"entryPoints"`
		}
	}
	if doc.Content[0].Decode(&intent) != nil || len(intent.Spec.Phases) == 0 {
		return nil, fmt.Errorf("Workflow 至少需要一个明确的运行阶段")
	}
	if timer := intent.Spec.Triggers.Timer; timer.Enabled {
		if interval, err := time.ParseDuration(timer.Interval); err != nil || interval <= 0 {
			return nil, fmt.Errorf("已启用的定时器需要有效的 triggers.timer.interval")
		}
	}
	if draft.Placement == "child" && (intent.Spec.Triggers.Timer.Enabled ||
		len(intent.Spec.Triggers.Events.Types) != 0 || len(intent.Spec.EntryPoints) != 0) {
		return nil, fmt.Errorf("仅供父流程调用的 Workflow 应由父流程指定入口，关闭自己的定时和事件订阅")
	}

	metadata := tunableMappingChild(doc.Content[0], "metadata")
	labels, err := tunableEnsureMapping(metadata, "labels")
	if err != nil {
		return nil, err
	}
	setAuthoringField(labels, authoringSessionLabel, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: id})
	body, err := yaml.Marshal(&doc)
	if err != nil {
		return nil, err
	}
	obj := &repository.Object{Kind: schemelib.KindWorkflow, Scope: draft.Scope, Name: draft.Name, Content: body}
	all, err := d.objects.List(ctx, schemelib.KindWorkflow, "")
	if err != nil {
		return nil, err
	}
	for _, existing := range all {
		if existing == nil || existing.Name != draft.Name {
			continue
		}
		var current struct {
			Metadata struct{ Labels map[string]string }
		}
		if existing.Scope != draft.Scope || yaml.Unmarshal(existing.Content, &current) != nil ||
			current.Metadata.Labels[authoringSessionLabel] != id {
			return nil, fmt.Errorf("已存在名为 %s 的 Workflow，请为新工作流换一个名称", draft.Name)
		}
		// The retry can finish registry publication without overwriting a saved definition.
		if !matchesPublishedWorkflow(existing.Content, obj.Content) {
			return nil, fmt.Errorf("该会话已保存此定义，请通过工作流配置编辑已保存的版本")
		}
		return existing, nil
	}
	return obj, nil
}

func matchesPublishedWorkflow(a, b []byte) bool {
	normalize := func(content []byte) string {
		var doc map[string]any
		if yaml.Unmarshal(content, &doc) != nil {
			return ""
		}
		if meta, _ := doc[schemelib.EnvelopeFieldMetadata].(map[string]any); meta != nil {
			delete(meta, "resourceVersion")
		}
		data, _ := yaml.Marshal(doc)
		return string(data)
	}
	return normalize(a) == normalize(b)
}

func (d *deps) authoredWorkflowRegistry(ctx context.Context, draft sessionchat.WorkflowDraft) (*repository.Object, error) {
	installed, restricted := d.sch.InstalledWorkflows()
	internal := d.sch.InternalWorkflows()
	field := "installed"
	if draft.Placement == "child" {
		field = "internal"
		if installed[draft.Name] {
			return nil, fmt.Errorf("该名称已用于独立运行的 Workflow")
		}
		if internal[draft.Name] {
			return nil, nil
		}
	} else {
		if internal[draft.Name] {
			return nil, fmt.Errorf("该名称已登记为仅供父流程调用")
		}
		if !restricted || installed[draft.Name] {
			return nil, nil
		}
	}
	obj, err := rootSchemeForUserPortal(ctx, d)
	if err != nil {
		return nil, err
	}
	var doc yaml.Node
	if yaml.Unmarshal(obj.Content, &doc) != nil || len(doc.Content) != 1 {
		return nil, fmt.Errorf("根 Scheme 无法解析")
	}
	spec, err := tunableEnsureMapping(doc.Content[0], "spec")
	if err != nil {
		return nil, err
	}
	if ref := tunableMappingChild(spec, schemelib.SchemeFieldDesignRef); ref == nil || strings.TrimSpace(ref.Value) == "" {
		setAuthoringField(spec, schemelib.SchemeFieldDesignRef, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str",
			Value: builtinDesignRepo + "/" + builtinSchemeDesignPath})
	}
	m := spec
	for _, key := range []string{schemelib.SchemeFieldRuntime, "workflows"} {
		m, err = tunableEnsureMapping(m, key)
		if err != nil {
			return nil, err
		}
	}
	list := tunableMappingChild(m, field)
	if list == nil {
		list = &yaml.Node{Kind: yaml.SequenceNode, Tag: "!!seq"}
		setAuthoringField(m, field, list)
	}
	if list.Kind != yaml.SequenceNode {
		return nil, fmt.Errorf("根 Scheme 的工作流清单不是数组")
	}
	for _, item := range list.Content {
		if item.Value == draft.Name {
			return nil, nil
		}
	}
	list.Content = append(list.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: draft.Name})
	obj.Content, err = yaml.Marshal(&doc)
	return obj, err
}

func setAuthoringField(m *yaml.Node, key string, value *yaml.Node) {
	if !tunableSetMappingValue(m, key, value) {
		m.Content = append(m.Content, &yaml.Node{Kind: yaml.ScalarNode, Tag: "!!str", Value: key}, value)
	}
}
