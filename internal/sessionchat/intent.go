package sessionchat

import (
	"context"
	"encoding/json"
	"fmt"
	"io/fs"
	"regexp"
	"slices"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docrepo"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// parseDesignDocRef validates DesignDoc/<repo>/<path> and returns repo/path.
func parseDesignDocRef(raw string) (repo, path string, ok bool) {
	rest, found := strings.CutPrefix(strings.TrimSpace(raw), "DesignDoc/")
	if !found {
		return "", "", false
	}
	repo, path, found = strings.Cut(rest, "/")
	if !found || repo == "" || strings.ContainsAny(repo, "/\\\r\n") || docrepo.ValidateDocPath(path) != nil {
		return "", "", false
	}
	return repo, path, true
}

// 一次用户发言独立选模式。追问续行保留当时的模式，下一次用户发言重新从 talk 开始。
// route 是本轮允许的全集，不能让模型把自己的选择变成会话固定模式。
type turnIntent struct {
	receipted                  bool
	noDispatch                 bool
	attachment, attachmentTask bool
	systemChecked              bool
	documents                  map[string]map[string]string
	route                      ModeRoute
	current                    Mode
	document                   map[string]string
	related                    []relatedDraft
	workflow                   string
	run                        int64
	runWorkflow                string
	proposal                   map[string]any
}

func newTurnIntent(route ModeRoute, decision *ModeDecision) *turnIntent {
	mode := activeMode(route, decision)
	if mode.Name == "" {
		return nil
	}
	return &turnIntent{route: route, current: mode}
}

const intentGuidance = `
本轮从对话开始，以当前用户的请求为准。普通讨论和查证直接答复。需要改变界面预设时单独调用 switch_chat_mode，按返回的模式继续，可再次切换。切到 chat-edit 时如目标文档明确，请在同一个 switch_chat_mode 调用里带上目标设计文档 ref（DesignDoc/<repo>/<path>）；文档编辑界面会打开该文档。撰写或修改文档用 chat-edit，准备执行工作流用 task。用户要求查证或统计后生成文档或报告时，先完成查证，再用 present_document 交付一份完整正文，不在聊天里重复粘贴。资料不足时说明缺口，不编造统计结果。讨论某个功能不等于要求执行。用户要打开已有文档时，先用 context_find 检索再用 open_document 选择命中项。修改已有文档时先检索，使用 ref 指定主文档，同批其他文档放在 related。文档正文齐备才调用 present_document，不能声称已保存。propose_workflow 只建议命令，不能启动运行。只使用当前实际提供的工具，不能声称未发生的操作已完成。`

const documentSchema = `{"type":"function","function":{"name":"present_document","description":"将完整 Markdown 草稿交给文档编辑器，等待用户校验和确认，不写入。仅在用户请求出稿且有正文时单独调用。","parameters":{"type":"object","additionalProperties":false,"required":["title","content"],"properties":{"docType":{"type":"string","description":"用户明确指定的设计文档类型，如 Rule。未指定时省略","maxLength":64},"title":{"type":"string","maxLength":160},"content":{"type":"string","description":"完整正文，不加外层代码围栏"},"ref":{"type":"string","description":"改写已有文档时填写本轮 context_find 命中的 DesignDoc/<repo>/<path>。新建文档省略"},"baseSha":{"type":"string","description":"原文的 Git 版本，已知时提供","pattern":"^[a-fA-F0-9]{7,64}$"},"related":{"type":"array","description":"同批改写的其他同仓文档，每项提供独立的完整正文。只在已填写主文档 ref 时使用","maxItems":19,"items":{"type":"object","additionalProperties":false,"required":["ref","content"],"properties":{"ref":{"type":"string"},"content":{"type":"string","description":"完整正文，不加外层代码围栏"},"baseSha":{"type":"string","description":"原文的 Git 版本，已知时提供","pattern":"^[a-fA-F0-9]{7,64}$"}}}}}}}}`
const workflowSchema = `{"type":"function","function":{"name":"propose_workflow","description":"用户希望运行某个已知名称的工作流，向用户展示待确认的运行命令，绝不执行。","parameters":{"type":"object","additionalProperties":false,"required":["workflow"],"properties":{"workflow":{"type":"string"}}}}}`

var workflowToken = regexp.MustCompile(`^[a-zA-Z0-9][a-zA-Z0-9_.-]{0,127}$`)

func (i *turnIntent) available() []string {
	var names []string
	if i.route.Fixed == "" {
		for _, m := range i.route.Modes {
			if m.Enabled && m.Name != i.current.Name {
				names = append(names, m.Name)
			}
		}
	}
	return names
}

func (i *turnIntent) canDraft() bool { return i.route.allowsDocumentEdit() || i.route.anyActive() }

func (i *turnIntent) canPropose() bool { return i.route.AllowsTask() }

func (i *turnIntent) offer() []json.RawMessage {
	var schemas []json.RawMessage
	if names := i.available(); len(names) > 0 {
		raw, _ := json.Marshal(names)
		schemas = append(schemas, json.RawMessage(fmt.Sprintf(`{"type":"function","function":{"name":"switch_chat_mode","description":"根据当前用户意图切换界面预设，不修改对象或派发任务。切到 chat-edit 时如果目标设计文档已明确，同时传 ref（DesignDoc/<repo>/<path>），文档编辑界面将打开该文档。","parameters":{"type":"object","additionalProperties":false,"required":["mode"],"properties":{"mode":{"type":"string","enum":%s},"ref":{"type":"string","description":"可选。切到 chat-edit 时的目标设计文档完整引用 DesignDoc/<repo>/<path>"},"reason":{"type":"string","description":"可选。切换原因"}}}}}`, raw)))
	}
	if len(i.documents) > 0 {
		refs := make([]string, 0, len(i.documents))
		for ref := range i.documents {
			refs = append(refs, ref)
		}
		slices.Sort(refs)
		raw, _ := json.Marshal(refs)
		schemas = append(schemas, json.RawMessage(fmt.Sprintf(`{"type":"function","function":{"name":"open_document","description":"仅在用户要求查看文档且能明确定位时选择检索到的原文。只读，不生成新稿。","parameters":{"type":"object","additionalProperties":false,"required":["ref"],"properties":{"ref":{"type":"string","enum":%s}}}}}`, raw)))
	}
	if i.canDraft() {
		schemas = append(schemas, json.RawMessage(documentSchema))
	}
	if i.canPropose() {
		schemas = append(schemas, json.RawMessage(workflowSchema))
	}
	return schemas
}

// 只接受独立、完整的函数调用，正文、引用、并发工具参数都不能产生结果卡片。
func intentCall(choice completionChoice, round int) (chatToolCallRequest, bool) {
	var raw chatToolCall
	switch {
	case choice.Message.FunctionCall != nil && len(choice.Message.ToolCalls) == 0:
		if json.Unmarshal(*choice.Message.FunctionCall, &raw.Function) != nil {
			return chatToolCallRequest{}, false
		}
	case choice.Message.FunctionCall == nil && len(choice.Message.ToolCalls) == 1:
		if json.Unmarshal(choice.Message.ToolCalls[0], &raw) != nil || raw.Type != "" && raw.Type != "function" {
			return chatToolCallRequest{}, false
		}
	default:
		return chatToolCallRequest{}, false
	}
	switch choice.FinishReason {
	case "", "stop", "tool_calls", "function_call":
	default:
		return chatToolCallRequest{}, false
	}
	if raw.ID == "" {
		raw.ID = fmt.Sprintf("intent-%d", round)
	}
	name := raw.Function.Name
	return chatToolCallRequest{ID: raw.ID, Name: name, WireName: name, Arguments: raw.Function.Arguments}, name == "switch_chat_mode" || name == "present_document" || name == "propose_workflow" || name == "open_document"
}

// changeIntent records a mode-switch request as an ask card. The active mode
// only changes after the user clicks the card in the console.
func (s *Service) changeIntent(ctx context.Context, sess *Session, turn, round int, i *turnIntent, call chatToolCallRequest, model string) (string, error) {
	var args struct{ Mode, Reason, Ref string }
	if json.Unmarshal([]byte(call.Arguments), &args) != nil || i.route.Fixed != "" {
		return "", errUnexecutedCall
	}
	target := canonicalMode(args.Mode)
	if target == "" || target == i.current.Name {
		return "", errUnexecutedCall
	}
	next, ok := i.route.Active(target)
	if !ok {
		return "", errUnexecutedCall
	}
	var doc map[string]any
	if target == ModeChatEdit && strings.TrimSpace(args.Ref) != "" {
		if repo, path, valid := parseDesignDocRef(args.Ref); valid {
			doc = map[string]any{"repo": repo, "path": path, "ref": docrepo.ObjectKey(repo, path)}
		}
	}
	sources, err := s.turnSources(ctx, i.route)
	if err != nil {
		return "", err
	}
	refs := make([]WorkflowSource, 0, len(sources))
	for _, source := range sources {
		refs = append(refs, WorkflowSource{Ref: source.Ref, Revision: source.Revision})
	}
	id := fmt.Sprintf("mode-%s-%d-%d", sess.ID, turn, round)
	argMap := map[string]string{"mode": next.Name}
	if doc != nil {
		argMap["ref"] = doc["ref"].(string)
	}
	argument, _ := json.Marshal(argMap)
	notice := fmt.Sprintf("已向用户展示「%s」模式切换卡片；用户点击后才会切换。当前仍为 %s 模式，请继续按当前模式回答，不要重复请求切换。", next.Title, i.current.Name)
	if doc != nil {
		notice = fmt.Sprintf("已向用户展示「%s」模式切换卡片（目标文档 %s）；用户点击后才会打开文档编辑界面。当前仍为 %s 模式，请继续按当前模式回答，不要重复请求切换。", next.Title, doc["ref"], i.current.Name)
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	i.proposal = map[string]any{"mode": next.Name, "title": next.Title, "from": i.current.Name, "reason": strings.TrimSpace(args.Reason), "model": model}
	if doc != nil {
		i.proposal["doc"] = doc
	}
	s.appendEvent(sess, schemelib.ChatEventTypeToolCall, map[string]any{"channel": "intent", "name": call.Name, "turn": turn, "callId": id, "arguments": string(argument)})
	s.appendEvent(sess, schemelib.ChatEventTypeToolResult, map[string]any{"channel": "intent", "name": call.Name, "turn": turn, "callId": id, "from": i.current.Name, "sources": refs, "content": string(argument), "modeProposal": i.proposal})
	s.save(sess)
	return notice, nil
}

type relatedDraft struct {
	Ref     string `json:"ref"`
	BaseSha string `json:"baseSha,omitempty"`
	Content string `json:"content"`
}

var draftRevision = regexp.MustCompile(`^[a-fA-F0-9]{7,64}$`)

// 只接受本轮命中的同仓文件。无落点的新稿仍由用户选择仓库和路径。
func (i *turnIntent) validDraftTargets(ref, sha string, related []relatedDraft) bool {
	if ref == "" {
		return sha == "" && len(related) == 0
	}
	main := i.documents[ref]
	if main == nil || len(related) > 19 || sha != "" && !draftRevision.MatchString(sha) {
		return false
	}
	seen := map[string]bool{ref: true}
	for _, file := range related {
		if seen[file.Ref] || i.documents[file.Ref]["repo"] != main["repo"] || strings.TrimSpace(file.Content) == "" ||
			file.BaseSha != "" && !draftRevision.MatchString(file.BaseSha) {
			return false
		}
		seen[file.Ref] = true
	}
	return true
}

func (i *turnIntent) present(call chatToolCallRequest) (string, error) {
	var args struct {
		Title, Content, Workflow, Ref, DocType, BaseSha string
		Related                                         []relatedDraft
	}
	if len(call.Arguments) > 1<<20 || json.Unmarshal([]byte(call.Arguments), &args) != nil {
		return "", errUnexecutedCall
	}
	switch call.Name {
	case "open_document":
		if i.documents[args.Ref] == nil {
			return "", errUnexecutedCall
		}
		i.document, i.related = i.documents[args.Ref], nil
		return "已找到对应文档。", nil
	case "present_document":
		title := strings.TrimSpace(args.Title)
		if !i.canDraft() || title == "" || len([]rune(title)) > 160 || strings.TrimSpace(args.Content) == "" ||
			!i.validDraftTargets(args.Ref, args.BaseSha, args.Related) {
			return "", errUnexecutedCall
		}
		// 作用域来自本轮会话，后续切换意图不改绑会话。
		scope := i.route.Scope
		if scope == "" {
			scope = "global"
		}
		i.document = map[string]string{"title": title, "content": args.Content, "kind": schemelib.KindDoc, "scope": scope}
		i.related = args.Related
		if args.Ref != "" {
			i.document["ref"] = args.Ref
			if args.BaseSha != "" {
				i.document["baseSha"] = args.BaseSha
			}
		}
		if typ := strings.TrimSpace(args.DocType); typ != "" && len(typ) <= 64 {
			i.document["docType"] = typ
		}
		return "文档草稿已生成，可以编辑并校验。", nil
	case "propose_workflow":
		if !i.canPropose() || !workflowToken.MatchString(args.Workflow) {
			return "", errUnexecutedCall
		}
		i.workflow = args.Workflow
		return "请核对工作流名称，发送运行命令后才会启动。", nil
	}
	return "", errUnexecutedCall
}

// 选择范围只取本轮可读索引的实际命中。正文由客户端经当前账号的文档读面加载。
func (i *turnIntent) observeDocuments(result string) {
	var rows struct {
		Hits []struct{ Kind, Scope, Name, Title string }
	}
	if json.Unmarshal([]byte(result), &rows) != nil {
		return
	}
	if i.documents == nil {
		i.documents = make(map[string]map[string]string)
	}
	for _, hit := range rows.Hits {
		repo, found := strings.CutPrefix(hit.Scope, contextidx.DesignDocScope(""))
		if !found || repo == "" || strings.Contains(repo, "/") || hit.Kind != schemelib.KindDoc || !fs.ValidPath(hit.Name) || !strings.HasSuffix(hit.Name, ".md") {
			continue
		}
		title := strings.TrimSpace(hit.Title)
		if title == "" {
			title = hit.Name
		}
		i.documents[contextidx.DesignDocKind+"/"+repo+"/"+hit.Name] = map[string]string{"repo": repo, "path": hit.Name, "title": title}
	}
}

// 运行编号只来自服务端的真实查询结果。多条候选保持列表，不猜用户想看哪次运行。
func (i *turnIntent) observeRun(result string) {
	i.run, i.runWorkflow = 0, ""
	var receipt struct {
		Runs []struct {
			Run      int64
			Workflow string
		}
	}
	if json.Unmarshal([]byte(result), &receipt) == nil && len(receipt.Runs) == 1 {
		i.run, i.runWorkflow = receipt.Runs[0].Run, receipt.Runs[0].Workflow
	}
}

func (i *turnIntent) attach(assistant map[string]any) {
	if i == nil {
		return
	}
	if len(i.related) > 0 {
		doc := map[string]any{"related": i.related}
		for k, v := range i.document {
			doc[k] = v
		}
		assistant["documentPreview"] = doc
	} else if i.document != nil {
		assistant["documentPreview"] = i.document
	}
	if i.proposal != nil {
		assistant["modeProposal"] = i.proposal
	}
	if i.workflow != "" {
		assistant["proposedWorkflow"] = i.workflow
	} else if i.document == nil && i.run > 0 && i.runWorkflow != "" {
		assistant["workflow"], assistant["run"] = i.runWorkflow, i.run
	}
}
