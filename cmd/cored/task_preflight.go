package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"net/url"
	"regexp"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionchat"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"gopkg.in/yaml.v3"
)

// Only the installed workflow can designate the dry-run command. Never execute a
// command supplied in chat, or use a real run ID to simulate the requested job.
type taskCheck func(context.Context, string, string, string, string) (string, string, error)

var instanceKey = regexp.MustCompile("^(?:提交任务|执行任务) +ServiceInstance/([a-zA-Z0-9_-][a-zA-Z0-9_.-]*)/([a-zA-Z0-9_-][a-zA-Z0-9_.-]*)$")
var taskDigest = regexp.MustCompile("^[a-f0-9]{64}$")

func instanceOf(body string) []string {
	line, _, _ := strings.Cut(body, "\n")
	return instanceKey.FindStringSubmatch(strings.TrimSpace(line))
}

func projectCheck(b *nodeExecuteBridge, docs *docrepo.Set) taskCheck {
	return projectCheckWithProof(b, docs, nil)
}

func projectCheckWithProof(b *nodeExecuteBridge, docs *docrepo.Set, proof *currentSource) taskCheck {
	return func(ctx context.Context, wf, scope, sid, text string) (string, string, error) {
		help := ""
		fail := func(msg string) (string, string, error) { return "", "", errors.New(msg + help) }
		if b == nil || b.repo == nil || b.runner == nil {
			return fail("工作流预检器不可用")
		}
		obj, err := b.repo.Get(ctx, "Workflow", "global", wf)
		if err != nil || obj == nil {
			return fail("未找到工作流声明 " + wf)
		}
		decl := scheme.SpecOfYAMLDoc(obj.Content)
		if ref, _ := decl["designRef"].(string); ref != "" {
			if repo, path, ok := strings.Cut(ref, "/"); ok && repo != "" && path != "" {
				help = "\n[工作流设计与映射排查](#/designdoc/" + url.PathEscape(repo) + "/" + url.PathEscape(path) + ")"
			}
		}
		view := (workflow.DocsSpecs{Lookup: func(string) ([]byte, bool) { return obj.Content, true }}).ResolveSpec(wf)
		if len(view.Nodes) == 0 || view.BindingError != "" || decl["enabled"] == false {
			return fail("工作流不可用 " + wf)
		}
		var entry *workflow.NodeView
		for i := range view.Nodes {
			n := &view.Nodes[i]
			if n.Params["preflightOp"] == "preflight" {
				if n.Unit != "nodeExecute" || entry != nil {
					return fail("预检入口必须唯一且为 NodeExecuteOps")
				}
				entry = n
			}
		}
		if entry == nil {
			return fail("工作流未声明只读 preflight 命令 " + wf)
		}
		spec, found, err := readNodeExecuteOps(ctx, b.repo, entry.NodeExecute)
		if err != nil || !found || !spec.HasOp("preflight") || !spec.HasOp(entry.Op) {
			return fail("预检或正式操作未注册 " + entry.NodeExecute)
		}
		body := workflow.RedactSecrets(strings.TrimSpace(text))
		if body != strings.TrimSpace(text) {
			return fail("请移除任务正文中的敏感信息，改用受管凭据引用")
		}
		trigger := map[string]any{"source": sessionchat.ChatTaskSource, "type": sessionchat.ChatTaskEventType, "involved": sessionchat.ChatTaskInvolved(sid), "note": chatTaskPayload(body), "dedupKey": sessionchat.ChatTaskDedupKey(sid, body)}
		params := map[string]any{"workflow": wf, "step": "preflight", "dryRun": true, "run": 0, "trigger": trigger}
		if key := instanceOf(body); key != nil {
			if scope != "" && scope != "global" && scope != key[1] {
				return fail("目标与会话作用域不同，请在目标系统会话预检")
			}
			if !repository.DocumentAllowed(ctx, key[1], "read") || !repository.DocumentAllowed(ctx, key[1], "call") {
				return fail("缺少系统作用域的读取或调用权限")
			}
			if view.ApprovalMode != "" && view.ApprovalMode != "human" {
				return fail("系统交付缺少人工确认策略")
			}
			if err := bindService(ctx, b.repo, docs, params, key); err != nil {
				return fail(err.Error())
			}
		}
		data, err := json.Marshal(params)
		if err != nil {
			return fail("预检输入编码失败")
		}
		node := *entry
		node.Op = "preflight"
		ctx, cancel := context.WithTimeout(ctx, 45*time.Second)
		defer cancel()
		res := b.execute(ctx, workflow.RunRecord{Workflow: wf, WorkflowScope: "global"}, node, data)
		if !res.OK {
			return fail("只读命令执行失败，请核对凭据、授权与执行器 " + entry.NodeExecute)
		}
		var reply struct{ Decision, Stamp, Summary, Reason, Base, Repo, Branch string }
		if json.Unmarshal(res.Output, &reply) != nil {
			return fail("预检回执不可读")
		}
		if reply.Decision != "ready" || !taskDigest.MatchString(reply.Stamp) {
			return fail(fmt.Sprintf("%s / preflight · %s。请核对系统实例、四份设计文档、codeRefs、项目及交付策略。可输入 `预检任务 ServiceInstance/<scope>/<name>`，换行写需求。", wf, workflow.RedactSecrets(reply.Reason)))
		}
		if proof != nil {
			service, _ := params["service"].(map[string]any)
			proof.Docs, _ = service["docs"].(map[string]string)
			proof.Repo, proof.Base, proof.Branch = reply.Repo, reply.Base, reply.Branch
		}
		return reply.Stamp, fmt.Sprintf("%s / preflight · %s · %s", wf, workflow.RedactSecrets(reply.Summary), reply.Stamp[:12]), nil
	}
}

// The planner has no document or shell access. Include reviewed Markdown only,
// never front matter, credentials or a capability to read arbitrary paths.
func designExcerpt(body string) (string, bool) {
	const budget = 2670
	body = workflow.RedactSecrets(strings.TrimSpace(body))
	if len(body) <= budget {
		return body, false
	}
	return strings.ToValidUTF8(body[:budget], ""), true
}

func bindService(ctx context.Context, repo repository.Repository, docs *docrepo.Set, params map[string]any, key []string) error {
	if docs == nil {
		return errors.New("未注册系统设计仓")
	}
	scope, name := key[1], key[2]
	inst, err := repo.Get(ctx, "ServiceInstance", scope, name)
	if err != nil || inst == nil {
		return errors.New("ServiceInstance 未登记")
	}
	sys, err := repo.Get(ctx, "ServiceDesc", scope, scope)
	if err != nil || sys == nil {
		return errors.New("ServiceDesc 未登记")
	}
	decl := scheme.SpecOfYAMLDoc(sys.Content)
	refs, err := instanceDocs(inst.Content)
	if err != nil {
		return err
	}
	paths := map[string]any{"Goal": decl["goalRef"], "Desc": decl["descRef"], "ImplDoc": refs["impl"], "VerifyDoc": refs["verify"]}
	versions := map[string]string{}
	readings := map[string]any{}
	var code []map[string]string
	for _, typ := range []string{"Goal", "Desc", "ImplDoc", "VerifyDoc"} {
		ref, _ := paths[typ].(string)
		store, path, ok := strings.Cut(ref, "/")
		if !ok {
			return fmt.Errorf("%s 引用缺失", typ)
		}
		doc, err := docs.Read(store, path)
		if err != nil || doc == nil {
			return fmt.Errorf("%s 不可读", typ)
		}
		sections := strings.SplitN(string(doc.Content), "---", 3)
		var head struct {
			Type            string `yaml:"docType"`
			Scope, Instance string
			Metadata        struct {
				Code []map[string]string `yaml:"codeRefs"`
			}
		}
		if len(sections) != 3 || yaml.Unmarshal([]byte(sections[1]), &head) != nil || head.Type != typ || strings.TrimPrefix(head.Scope, "systems/") != scope || ((typ == "ImplDoc" || typ == "VerifyDoc") && head.Instance != name) || strings.TrimSpace(sections[2]) == "" {
			return fmt.Errorf("%s 类型、归属或正文错误", typ)
		}
		versions[ref] = doc.Sha
		body, clipped := designExcerpt(sections[2])
		readings[typ] = map[string]any{"ref": ref, "body": body, "truncated": clipped}
		if typ == "ImplDoc" {
			code = head.Metadata.Code
		}
	}
	if len(code) == 0 {
		return errors.New("ImplDoc 缺 metadata.codeRefs")
	}
	params["service"] = map[string]any{"ref": "ServiceInstance/" + scope + "/" + name, "instanceVersion": inst.ResourceVersion, "systemVersion": sys.ResourceVersion, "docs": versions, "codeRefs": code, "readings": readings}
	return nil
}

// ServiceInstance publishes metadata under fields in the object store. Other
// repositories retain spec. Never select a target from conflicting declarations.
func instanceDocs(raw []byte) (map[string]string, error) {
	type binding struct{ Docs map[string]string }
	var doc struct{ Spec, Fields binding }
	if yaml.Unmarshal(raw, &doc) != nil {
		return nil, errors.New("实例文档声明不可读")
	}
	out := map[string]string{}
	for _, group := range []binding{doc.Spec, doc.Fields} {
		for _, key := range []string{"impl", "verify"} {
			v := strings.TrimSpace(group.Docs[key])
			if v == "" {
				continue
			}
			if prev := out[key]; prev != "" && prev != v {
				return nil, fmt.Errorf("实例 spec 与 fields 的 %s 引用冲突", key)
			}
			out[key] = v
		}
	}
	return out, nil
}
