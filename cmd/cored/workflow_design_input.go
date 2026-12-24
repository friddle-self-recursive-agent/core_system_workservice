package main

import (
	"fmt"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// workflowDesignInput resolves the event's designated design document before dispatch.
func workflowDesignInput(sch *scheme.Scheme, docs *docrepo.Set, run workflow.RunRecord) (string, error) {
	ref, ok := strings.CutPrefix(run.Involved, "DesignDoc/")
	repo, path, split := strings.Cut(ref, "/")
	if !ok || !split || (!strings.HasPrefix(path, "workflow-design/") && path != "concepts/workflow.md") {
		return "", nil
	}
	if docs == nil || !slices.Contains(docs.Names(), repo) {
		return "", fmt.Errorf("Workflow 设计仓 %s 未接入", repo)
	}
	revision, pinned := strings.CutPrefix(run.DedupKey, "apply:"+run.Involved+":")
	var doc *docrepo.Doc
	var err error
	if pinned && revision != "" {
		doc, err = docs.ReadVersion(repo, path, revision)
	} else {
		doc, err = docs.Read(repo, path)
	}
	if err != nil {
		return "", fmt.Errorf("无法读取 Workflow 设计正本 %s: %w", run.Involved, err)
	}
	content := workflow.RedactSecrets(doc.ContentStr)
	if strings.TrimSpace(content) == "" || len(content) > 48<<10 {
		return "", fmt.Errorf("Workflow 设计正本 %s 为空或超过读取上限", run.Involved)
	}
	kind, err := sch.Lookup(schemelib.KindWorkflow)
	if err != nil {
		return "", err
	}
	spec, err := yaml.Marshal(kind.Spec)
	if err != nil {
		return "", err
	}
	return fmt.Sprintf("Workflow 创建规则\n%s\n当前实例 Scheme/Workflow\n%s\n设计正文 %s @ %s\n%s",
		workflow.AuthoringRules, spec, run.Involved, doc.Sha, content), nil
}

type workflowDesignReader func(workflow.RunRecord) (string, error)

// A child may carry a new dispatch key while retaining the original involved document.
func workflowDesignParent(run workflow.RunRecord, lookup func(int64) (workflow.RunRecord, bool)) workflow.RunRecord {
	if !strings.HasPrefix(run.Involved, "DesignDoc/") {
		return run
	}
	prefix := "apply:" + run.Involved + ":"
	parentID := run.ParentRun
	for depth := 0; depth < 32 && parentID > 0 && !strings.HasPrefix(run.DedupKey, prefix); depth++ {
		parent, ok := lookup(parentID)
		if !ok || parent.Involved != run.Involved {
			break
		}
		if strings.HasPrefix(parent.DedupKey, prefix) {
			run.DedupKey = parent.DedupKey
		}
		parentID = parent.ParentRun
	}
	return run
}
