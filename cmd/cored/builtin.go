package main

import (
	"context"
	"errors"
	"fmt"
	"net/url"
	"os"
	"os/exec"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docalign"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/nodeexecute"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/setup"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// Initial writes deliberately run before event dispatch, scheduling and indexing.
// Existing objects win, even on a partially populated installation.
func (boot *coredStartup) seedBuiltins(ctx context.Context) error {
	db, ok := boot.stores.repo.(*repository.SQLiteRepo)
	if !ok {
		return nil
	}
	sch := boot.scheme
	setup.RegisterGuideDocument(sch)
	initial := setup.DefaultScheme()
	if boot.flags != nil && boot.flags.SchemePath != nil {
		raw, err := os.ReadFile(*boot.flags.SchemePath)
		if err == nil {
			initial = raw
		} else if !errors.Is(err, os.ErrNotExist) {
			return err
		}
	}
	scope, root := sch.RootObjectKey()
	if scope == "builtin" && root == "default" {
		if err := seedObject(ctx, db, schemelib.KindScheme, scope, root, initial); err != nil {
			return err
		}
	}
	save := func(kind, name string, spec any) error {
		if _, err := sch.Lookup(kind); err != nil {
			return nil
		}
		meta := map[string]any{"scope": "global", "name": name}
		if kind == schemelib.KindWorkflow {
			meta["labels"] = map[string]string{"core/origin": "builtin"}
		}
		raw, err := yaml.Marshal(map[string]any{schemelib.EnvelopeFieldApiVersion: "core/v1", schemelib.EnvelopeFieldKind: kind, schemelib.EnvelopeFieldMetadata: meta, schemelib.EnvelopeFieldSpec: spec})
		if err != nil {
			return err
		}
		return seedObject(ctx, db, kind, "global", name, raw)
	}
	// A remote screenshot bridge is opt-in. Keep its address in the service
	// environment, never in the catalog. Docker's local probe is not applicable.
	if spec, ok := remoteBrowserSpec(os.Getenv("CHROME_DRIVERLESS_BASE_URL")); ok {
		if err := save(schemelib.KindConnectorOps, "chrome-driverless-ops", spec); err != nil {
			return err
		}
	}
	for _, kind := range []string{schemelib.KindMemoryScheme, schemelib.KindRuleScheme, schemelib.KindWorkScheme, schemelib.KindChatScheme, schemelib.KindSessionScheme, schemelib.KindChatModeScheme, schemelib.KindAgentWorkScheme} {
		spec := sessionpolicy.DefaultSpec(kind)
		if err := save(kind, "default", spec); err != nil {
			return err
		}
		if kind == schemelib.KindMemoryScheme {
			if err := save(kind, sessionpolicy.GraphitiName, sessionpolicy.DefaultSpec("MemorySchemeGraphiti")); err != nil {
				return err
			}
			if err := save(kind, "full", sessionpolicy.DefaultSpecFull()); err != nil {
				return err
			}
		}
	}
	for _, name := range []string{docalign.Name, sessionpolicy.WorkflowRunPolicy, sessionpolicy.SyncFlowPolicy} {
		if err := save(schemelib.KindRuleScheme, name, sessionpolicy.DefaultSpec(name)); err != nil {
			return err
		}
	}
	guide := new(setup.ProjectGuide).Design()
	for name, body := range map[string]string{"project-guide": guide.Document, "project-guide-rules": guide.Rules} {
		if err := save(schemelib.KindGuideDocument, name, schemelib.GuideDocumentSpec{Markdown: body}); err != nil {
			return err
		}
	}
	if _, err := sch.Lookup(schemelib.KindScheme); err == nil && scope == "builtin" {
		if err := seedObject(ctx, db, schemelib.KindScheme, "builtin", "project-guide", []byte(guide.Scheme)); err != nil {
			return err
		}
	}
	if _, err := sch.Lookup(schemelib.KindWorkflow); err == nil {
		specs, err := setup.BuiltinWorkflowSpecs()
		if err != nil {
			return err
		}
		if sch.WorkflowInstalled(nodeexecute.DesignLoop, true) {
			for name, ops := range map[string][]string{nodeexecute.DesignLoop: {"reconcile", "simulate"}, "issue-rules": {"simulate"}} {
				if err := save(schemelib.KindNodeExecuteOps, name, schemelib.NodeExecuteOpsSpec{Name: name, Implementation: schemelib.NodeExecuteOpsSpecImplementation{Type: "builtin"}, Ops: ops}); err != nil {
					return err
				}
			}
		}
		// Preserve built-in engine definitions that have no separately authored template.
		for _, name := range []string{"install-task", "builtin-devops-core", "runtime-artifact-cleanup"} {
			if name == "runtime-artifact-cleanup" && sch.FactoryWorkflowCatalog() && !slices.Contains(sch.BuiltinWorkflows(), name) {
				continue
			}
			wf := workflow.Builtin(name)
			specs[name] = map[string]any{schemelib.WorkflowFieldEnabled: name == "install-task" || (!sch.FactoryWorkflowCatalog() && !workflow.BuiltinDefaultDisabled(name)), schemelib.WorkflowFieldPhases: wf.Phases, schemelib.WorkflowFieldTransitions: wf.Transitions}
		}
		rows, err := db.List(ctx, schemelib.KindWorkflow, "")
		if err != nil {
			return err
		}
		existing := map[string]bool{}
		for _, o := range rows {
			if o.Scope != "global" {
				existing[o.Name] = true
			}
		}
		for name, spec := range specs {
			if !sch.WorkflowInstalled(name, true) {
				continue
			}
			if existing[name] {
				if _, err := db.Get(ctx, schemelib.KindWorkflow, "global", name); errors.Is(err, repository.ErrNotFound) {
					continue
				} else if err != nil {
					return err
				}
			}
			spec[schemelib.WorkflowFieldImmutableNodes] = false
			spec[schemelib.WorkflowFieldUndeletable] = true
			spec[schemelib.WorkflowFieldDesignRef] = "cored-builtin/workflows/" + name + "-design.md"
			if name == "cored-bug-report" {
				var events []string
				for _, ev := range []string{"FioRuntimeFault", schemelib.EventTypeBugReport} {
					if _, err := sch.LookupEventType(ev); err == nil {
						events = append(events, ev)
					}
				}
				spec[schemelib.WorkflowFieldTriggers] = map[string]any{"events": map[string]any{"types": events}}
			}
			if err := save(schemelib.KindWorkflow, name, spec); err != nil {
				return err
			}
		}
	}
	if _, err := sch.Lookup(schemelib.KindChatMode); err != nil {
		return nil
	}
	modes, err := db.List(ctx, schemelib.KindChatMode, "global")
	if err != nil {
		return err
	}
	installed := map[string]string{}
	for _, o := range modes {
		var m sessionchat.Mode
		if err := repository.DecodeObjectSpec(o.Content, &m); err != nil {
			return err
		}
		installed[m.Name] = o.Name
	}
	route, err := (sessionchat.ModeAdapter{}).Resolve(ctx, "global")
	if err != nil {
		return err
	}
	titles := map[string]string{
		sessionchat.ModeChat:              "对话",
		sessionchat.ModeChatEdit:          "文档编辑",
		sessionchat.ModeChatInstallSystem: "安装组件",
		sessionchat.ModeChatSystemControl: "系统状态",
	}
	for _, m := range route.Modes {
		name := "chat-mode-" + m.Name
		if key := installed[m.Name]; key != "" {
			name = key
		}
		if title := titles[m.Name]; title != "" {
			m.Title = title
		}
		m.Route = "prompt"
		switch m.Name {
		case sessionchat.ModeChat:
			m.Workflows = []string{sessionchat.SimpleTaskWorkflow, sessionchat.BugReportWorkflow}
			m.Prompt += "排查故障时按服务核对采集、诊断、变更和复验回执，注明运行编号和来源。仅用变更后的错误样本判断复发，区分迁移验证与业务复测。缺少证据时说明缺口，未指定时区时标明北京时间。"
		case sessionchat.ModeChatEdit:
			if sch.WorkflowInstalled("main-codex-development", true) {
				m.Workflows = append(m.Workflows, schemelib.KindWorkflow+"/global/main-codex-development")
			}
		case sessionchat.ModeChatInstallSystem:
			// Installation is also available in normal chat; this preset only
			// changes the console layout and guidance.
		case sessionchat.ModeChatSystemControl:
			// System status is shown as clickable cards in the console.
		}
		if err := save(schemelib.KindChatMode, name, m); err != nil {
			return err
		}
	}
	return nil
}

func seedObject(ctx context.Context, db *repository.SQLiteRepo, kind, scope, name string, raw []byte) error {
	ref := strings.Join([]string{kind, scope, name}, "/")
	if err := db.SeedBuiltin(ref, raw); err != nil {
		return err
	}
	if _, err := db.Get(ctx, kind, scope, name); err == nil {
		return nil
	} else if !errors.Is(err, repository.ErrNotFound) {
		return err
	}
	base, err := db.Builtin(ref, 1)
	if err != nil {
		return err
	}
	_, _, err = db.Write(ctx, &repository.Object{Kind: kind, Scope: scope, Name: name, Content: []byte(base.Content)}, "cored:initialize", ref)
	if err != nil && !errors.Is(err, repository.ErrAlreadyExists) {
		return fmt.Errorf("initialize %s: %w", ref, err)
	}
	return nil
}

func remoteBrowserSpec(endpoint string) (map[string]any, bool) {
	u, err := url.Parse(strings.TrimSpace(endpoint))
	if err != nil || (u.Scheme != "http" && u.Scheme != "https") || u.Hostname() == "" || u.User != nil || u.RawQuery != "" || u.Fragment != "" {
		return nil, false
	}
	binary, err := exec.LookPath("chrome-driverless-ops")
	if err != nil {
		return nil, false
	}
	return map[string]any{
		"mode": "cli", "workservice": "chrome-driverless", "repo": "github.com/friddle/chrome-driverless",
		"ops":    []string{"screenshot"},
		"config": map[string]any{"binary": binary, "env": map[string]string{"CHROME_DRIVERLESS_BASE_URL": "env:CHROME_DRIVERLESS_BASE_URL"}},
	}, true
}
