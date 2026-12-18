// Package sessionchat —— core 侧内置会话（issue #236）。
//
// 现象：console 的会话屏与首页对话框都走宿主注入的 window.__CC.chatFaces（dsh agent runtime）。
// 独立部署（cored 自己出 /console）时该面缺席 —— 首页发不出去、#/chat 永远空列表、也没法
// 「对话开始后跳会话详情」。用户裁决：核心要自带最小会话能力。
//
// 本包只做最小闭环，零编造：
//
//	POST   /v1/chat/sessions                     建档（id=sc-<ts>-<rand>）
//	GET    /v1/chat/sessions                     清单（id/title/updatedAt/lastMessage）
//	GET    /v1/chat/sessions/{id}                转录（dsh 事件形态——前端同一套 mapTranscript）
//	GET    /v1/chat/sessions/{id}/state          状态
//	POST   /v1/chat/sessions/{id}/messages       发一条 → 调 Provider 的 /chat/completions → 追加两事件
//
// 存储：<ops>/chat/<id>.json（进程重启可读回；按天花板裁剪，只留最近 200 条事件）。
// 依赖：Provider 对象（openai-default）的 baseUrl/model + 秘密库里的 key；任一缺席=503 显式
// 「模型账号未配置」，不静默假装回复。
package sessionchat

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"io"
	"math/rand"
	"net/http"
	"os"
	"path/filepath"
	"slices"
	"sort"
	"strconv"
	"strings"
	"sync"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/agentquestions"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/brand"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/contextidx"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/docimport"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/intake"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/pagination"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/sessionpolicy"
	"gopkg.in/yaml.v3"
)

// maxEvents 单会话事件上限（超出丢最旧——内存与转录体积可控）。
const maxEvents = 200

// Event dsh 会话事件形态（前端 chat-nodes.mapTranscript 直读：seq/type/time/data）。
type Event struct {
	Seq  int            `json:"seq"`
	Type string         `json:"type"`
	Time int64          `json:"time"`
	Data map[string]any `json:"data,omitempty"`
}

// Target 会话绑定的目标对象（#232：会话与文档对象脱钩——绑定 Kind+scope+name）。
// Name 允许为空=已绑模板（创建意图），定稿时再落具体对象名；Scope 缺省 global。
type Target struct {
	Kind  string `json:"kind"`
	Scope string `json:"scope,omitempty"`
	Name  string `json:"name,omitempty"`
	Label string `json:"label,omitempty"`
}

// Knowledge 会话的知识内核（2026-12-04 用户令：devops 工作台首页=Chat+能干啥，
// chat 走 devops-core-agent 的 scheme 调用，注入 devops scope 默认的文档与规则）。
//
// 只注入**声明里点名的**锚（Agent.spec.globalRuleRefs / docsPolicy / refs / eventScopes）——
// 不做全文注入、不猜内容：Text 是给模型的一段紧凑前言，锚列表给页面展示与追溯。
type Knowledge struct {
	Agent     string   `json:"agent"`
	Scope     string   `json:"scope"`
	Rules     []string `json:"rules,omitempty"`
	Docs      []string `json:"docs,omitempty"`
	Workflows []string `json:"workflows,omitempty"`
	Events    []string `json:"events,omitempty"`
	Text      string   `json:"text,omitempty"`
	Error     string   `json:"error,omitempty"` // 声明缺席/解析失败=显式原因（不静默降级成无知识）
}

// QuestionAnswerItem 一条问题的答案（与 dsh ask_user_question 答案批同形态）。
// selected=选项 label 列表；custom=自定义补充（二者可并存）。
type QuestionAnswerItem struct {
	ID       string   `json:"id"`
	Selected []string `json:"selected,omitempty"`
	Custom   string   `json:"custom,omitempty"`
}

// questionIdsOf 转录中该 callId 仍未销账的询问题号集合（纯函数，node/Go 直测）。
// 与前端 pendingQuestionsFromTranscript 同判据：tool/call 开窗，tool/result 答案批或
// 失败结果销账；user-question-reply 属同一 call 也销账（迟答回执）。
// nil=无此等待询问（缺席/已闭环/被拒）；map=仍在等待的题号集合。
func questionIdsOf(events []Event, callID string) map[string]bool {
	ids, _ := openQuestionsOf(events, callID)
	return ids
}

func openQuestionsOf(events []Event, callID string) (map[string]bool, []agentquestions.Question) {
	if callID == "" {
		return nil, nil
	}
	ids := map[string]bool{}
	var qs []agentquestions.Question
	open := false
	for _, ev := range events {
		d := ev.Data
		if ev.Type == "tool/call" && StringOf(d["name"]) == "ask_user_question" && StringOf(d["callId"]) == callID {
			args := decodeArguments(d["arguments"])
			ids = map[string]bool{}
			qs = nil
			for _, q := range questionListOf(args) {
				if id := StringOf(q["id"]); id != "" {
					ids[id] = true
					item := agentquestions.Question{
						ID:          id,
						Question:    StringOf(q["question"]),
						Header:      StringOf(q["header"]),
						Detail:      StringOf(q["detail"]),
						MultiSelect: q["multiSelect"] == true || q["multi_select"] == true,
					}
					if opts, ok := q["options"].([]any); ok {
						for _, raw := range opts {
							if om, ok := raw.(map[string]any); ok {
								item.Options = append(item.Options, agentquestions.QuestionOption{
									Label:       StringOf(om["label"]),
									Description: StringOf(om["description"]),
								})
							}
						}
					}
					qs = append(qs, item)
				}
			}
			open = len(ids) > 0
			continue
		}
		if !open {
			continue
		}
		if ev.Type == "tool/result" && StringOf(d["callId"]) == callID {
			open = false // 结果一旦到达（含超时 pending），该 call 不再经本入口作答。
		}
		if ev.Type == "user/message" {
			src, _ := d["source"].(map[string]any)
			if StringOf(src["kind"]) == "user-question-reply" && StringOf(src["callId"]) == callID {
				open = false
			}
		}
	}
	if !open || len(ids) == 0 {
		return nil, nil
	}
	return ids, qs
}

func StringOf(v any) string {
	s, _ := v.(string)
	return s
}

func decodeArguments(v any) map[string]any {
	switch x := v.(type) {
	case map[string]any:
		return x
	case string:
		var m map[string]any
		if json.Unmarshal([]byte(x), &m) == nil {
			return m
		}
	}
	return nil
}

func questionListOf(args map[string]any) []map[string]any {
	raw, _ := args["questions"].([]any)
	out := make([]map[string]any, 0, len(raw))
	for _, item := range raw {
		if q, ok := item.(map[string]any); ok {
			out = append(out, q)
		}
	}
	return out
}

// Session 一个会话（id/title/时间/事件序列/目标对象/知识内核）。
type Session struct {
	ChatSchemeRef string         `json:"chatSchemeRef,omitempty"`
	AgentRef      string         `json:"agentRef,omitempty"`
	AgentProvider string         `json:"agentProvider,omitempty"`
	Creator       string         `json:"creator,omitempty"`
	DocumentScope string         `json:"documentScope,omitempty"`
	DocumentDraft *documentDraft `json:"documentDraft,omitempty"`
	ID            string         `json:"id"`
	Title         string         `json:"title"`
	CreatedAt     int64          `json:"createdAt"`
	UpdatedAt     int64          `json:"updatedAt"`
	Seq           int            `json:"seq"`
	Events        []Event        `json:"events"`
	Target        *Target        `json:"target,omitempty"`    // #232 目标对象（nil=自由会话）
	Agent         string         `json:"agent,omitempty"`     // 绑定 Agent 名（空=普通会话）
	Scope         string         `json:"scope,omitempty"`     // 知识内核 scope（如 devops）
	Knowledge     *Knowledge     `json:"knowledge,omitempty"` // 注入口径（nil=未注入）
	// #419 预装配形态（prefilledFirstMessage 目标预填 + ContextPack 候选——随会话持久化）。
	Prefill     *SessionPrefill       `json:"prefill,omitempty"`
	Attachments map[string]Attachment `json:"attachments,omitempty"`
	// #423 会话内对象草稿指针（确认形态据此入库——nil=无草稿；随会话持久化）。
	Draft        *SessionDraft           `json:"draft,omitempty"`
	Review       *SessionReview          `json:"review,omitempty"`
	ModeDecision *ModeDecision           `json:"modeDecision,omitempty"`
	Workflow     *workflowAuthoringState `json:"workflowAuthoring,omitempty"`
	reviewing    bool
	turning      bool
}

// ObjectGetter 文档对象读面（repository.ObjectSource 满足）。
type ObjectGetter interface {
	Get(ctx context.Context, kind, scope, name string) (*repository.Object, error)
}

// SecretGetter 秘密取值面（secretstore.Store.Secret 满足；值只进内存，永不出 HTTP）。
type SecretGetter interface {
	Secret(name string) (string, error)
}

// Service 内置会话服务。
type Service struct {
	DefaultAgentRef func(context.Context) string
	Schemes         bool
	Index           *contextidx.Index
	DocumentImport  *docimport.Service
	DocumentStaging string

	mu       sync.Mutex
	Dir      string
	Objects  ObjectGetter
	Secrets  SecretGetter
	Lister   ObjectLister // #419 workflows 清单读面（nil=Objects 能力断言兜底；仍缺=清单段显式缺席）
	Provider string       // Provider 对象名（缺省 openai-default）
	Client   *http.Client
	now      func() time.Time
	all      map[string]*Session // id → 会话（惰性初始化）

	// ModeScopeOwner resolves the system owning the chat mode template.
	ModeScopeOwner func(scope string) string
	// ReferenceReply resolves supported read-only questions against deployed documents.
	ReferenceReply func(ctx context.Context, text string) string
	JudgeMode      func(ctx context.Context, modes []string, text string) (ModeDecision, error)

	// postChatHook 测试缝：非 nil 时替代真实 HTTP 补全（生产路径零影响）。
	postChatHook func(ctx context.Context, cfg resolvedCfg, payload map[string]any) (string, error)

	// ChatWorkflows 点名触发 workflow 面（R17——chat 直触发通路；nil=通道缺席）。
	ChatWorkflows ChatWorkflowRunner

	// Intake 对话录入引擎（#423 会话确认→对象入库通路——nil=提交通道缺席，纯聊天照旧）。
	Intake            *intake.Engine
	WorkflowAuthoring *WorkflowAuthoring
	ModeSources       func(context.Context, Mode) ([]WorkflowSource, error)

	// ChatTasks ChatTaskSubmitted 发布面（#451 default-task v2 chat M2 直达——nil=通道
	// 关断，任务句式回执诚实形态不派单；装配=eventpub.Publisher.PublishAs 桥）。
	ChatTasks ChatTaskPublisher
	// BugReports BugReport 事件发布面（2026-12-17「chat 可以触发提交 bug」——nil=通道
	// 关断；装配=eventpub.Publisher.PublishAs 桥，dispatch=workflows/cored-bug-report）。
	BugReports    BugReportPublisher
	AttachmentOps []AttachmentPreviewOps
	previewSlots  chan struct{}
}

// New 构建会话服务（dir 为空=纯内存，重启即丢）。
func New(dir string, objects ObjectGetter, secrets SecretGetter) *Service {
	s := &Service{Dir: dir, Objects: objects, Secrets: secrets, Provider: "openai-default",
		Client: &http.Client{Timeout: 120 * time.Second}, now: time.Now, previewSlots: make(chan struct{}, 2)}
	s.load()
	return s
}

/* ---------------------------------------------------------------- 存储 */

func (s *Service) pathOf(id string) string {
	if s.Dir == "" {
		return ""
	}
	return filepath.Join(s.Dir, id+".json")
}

func (s *Service) load() {
	if s.Dir == "" {
		return
	}
	ents, err := os.ReadDir(s.Dir)
	if err != nil {
		return
	}
	for _, e := range ents {
		if e.IsDir() || !strings.HasSuffix(e.Name(), ".json") {
			continue
		}
		buf, err := os.ReadFile(filepath.Join(s.Dir, e.Name()))
		if err != nil {
			continue
		}
		var sess Session
		if err := json.Unmarshal(buf, &sess); err != nil || sess.ID == "" {
			continue
		}
		s.sessions()[sess.ID] = &sess
	}
}

// sessions 惰性初始化映射（New 早于 load 时也安全）。
func (s *Service) sessions() map[string]*Session {
	if s.all == nil {
		s.all = map[string]*Session{}
	}
	return s.all
}

func (s *Service) save(sess *Session) {
	_ = s.persist(sess)
}

func (s *Service) persist(sess *Session) error {
	p := s.pathOf(sess.ID)
	if p == "" {
		return nil
	}
	if err := os.MkdirAll(filepath.Dir(p), 0o755); err != nil {
		return err
	}
	buf, err := json.Marshal(sess)
	if err != nil {
		return err
	}
	tmp := p + ".tmp"
	if err := os.WriteFile(tmp, buf, 0o600); err != nil {
		return err
	}
	return os.Rename(tmp, p)
}

/* ---------------------------------------------------------------- HTTP */

// Register 挂载 /v1/chat/* 路由。
func (s *Service) Register(mux *http.ServeMux) {
	s.registerAttachments(mux)
	mux.HandleFunc("POST /v1/chat/sessions/{id}/review", s.reviewSession)
	mux.HandleFunc("POST /v1/chat/sessions", func(w http.ResponseWriter, r *http.Request) {
		/* 可选体 {agent, scope, prefilledFirstMessage, preassemble}：给了 agent 就走
		 * 「scheme 调用」——按 Agent 声明注入知识内核。空体/无 agent=普通会话（行为与
		 * 历史一致，零破坏）。#419：prefilledFirstMessage=目标预填（引导句式草稿），
		 * preassemble=true 时预装配 ContextPack 候选（workflows 清单摘要 + contract/
		 * R-UX-16 refs + #415 词表）——「新建工作流」直接跳对话且备好目标与上下文。 */
		var req struct {
			Agent                 string `json:"agent"`
			AgentRef              string `json:"agentRef"`
			ChatSchemeRef         string `json:"chatSchemeRef"`
			Scope                 string `json:"scope"`
			PrefilledFirstMessage string `json:"prefilledFirstMessage"`
			Preassemble           bool   `json:"preassemble"`
			WorkflowCreation      bool   `json:"workflowCreation"`
		}
		_ = json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req)
		sess := &Session{ID: s.newID(), Creator: repository.DocumentActor(r.Context()), CreatedAt: s.now().UnixMilli(), UpdatedAt: s.now().UnixMilli(), Scope: strings.TrimSpace(req.Scope)}
		sess.ChatSchemeRef = strings.TrimSpace(req.ChatSchemeRef)
		_, policy, policyErr := s.resolveChat(r.Context(), sess.Scope, sess.ChatSchemeRef)
		if s.Schemes && policyErr != nil {
			writeJSON(w, 422, map[string]string{"error": policyErr.Error()})
			return
		}
		if req.AgentRef == "" && req.Agent == "" && req.ChatSchemeRef == "" && !req.WorkflowCreation && !req.Preassemble && s.DefaultAgentRef != nil {
			req.AgentRef = s.DefaultAgentRef(r.Context())
		}
		if req.AgentRef != "" {
			kind, scope, name, err := sessionpolicy.Split(req.AgentRef)
			if err != nil || kind != "Agent" || scope != "global" && scope != sess.Scope || req.Agent != "" && req.Agent != name {
				writeJSON(w, 400, map[string]string{"error": "无效的 Agent 引用"})
				return
			}
			var agent struct {
				DefaultProvider string `yaml:"defaultProvider"`
				ChatProvider    string `yaml:"chatProvider"`
			}
			if _, err = sessionpolicy.Read(r.Context(), s.Objects, req.AgentRef, &agent); err != nil {
				writeJSON(w, 422, map[string]string{"error": err.Error()})
				return
			}
			req.Agent = name
			sess.AgentRef = req.AgentRef
			sess.AgentProvider = strings.TrimPrefix(agent.DefaultProvider, "Provider/global/")
			if agent.ChatProvider != "" {
				sess.AgentProvider = strings.TrimPrefix(agent.ChatProvider, "Provider/global/")
			} else if sess.AgentProvider != "" {
				// CLI providers are workflow executors. A core chat needs an HTTP language model.
				var p struct {
					Connector string `yaml:"connector"`
					Kind      string `yaml:"kind"`
				}
				if _, err := sessionpolicy.Read(r.Context(), s.Objects, "Provider/global/"+sess.AgentProvider, &p); err == nil && p.Connector != "" && p.Kind != "llm" {
					sess.AgentProvider = s.Provider
				}
			}
			if strings.Contains(sess.AgentProvider, "/") {
				writeJSON(w, 422, map[string]string{"error": "需要全局 Provider"})
				return
			}
		}
		if req.WorkflowCreation {
			if s.WorkflowAuthoring == nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "当前实例的 Workflow 创建服务未启用"})
				return
			}
			sess.Workflow = &workflowAuthoringState{}
			sess.Target = &Target{Kind: "Workflow", Scope: sess.Scope}
			s.appendEvent(sess, "assistant/message", map[string]any{
				"content": []map[string]any{{"type": "text", "text": "描述工作流的名称、触发条件、要执行的步骤和验收结果。已有设计可带上文档路径。"}},
				"channel": "workflow-authoring",
			})
		}
		if a := strings.TrimSpace(req.Agent); a != "" {
			sess.Agent = a
			agentScope := "global"
			if sess.AgentRef != "" {
				_, agentScope, _, _ = sessionpolicy.Split(sess.AgentRef)
			}
			sess.Knowledge = s.composeAgentKnowledge(r.Context(), a, sess.Scope, agentScope)
		}
		// #419 预装配（无预填无开关=零翻转——既有创建行为不变）。
		sess.Prefill = s.prefillFor(r.Context(), req.PrefilledFirstMessage, req.Preassemble)
		s.mu.Lock()
		s.sessions()[sess.ID] = sess
		s.save(sess)
		s.mu.Unlock()
		out := map[string]any{
			"ok": true, "sessionId": sess.ID, "id": sess.ID,
			"agentRef": sess.AgentRef, "agent": sess.Agent, "scope": sess.Scope, "knowledge": sess.Knowledge, "policy": policy, "agentProvider": sess.AgentProvider,
		}
		if sess.Prefill != nil {
			out["prefill"] = sess.Prefill
			out["contextPack"] = sess.Prefill.ContextPack
		}
		writeJSON(w, http.StatusOK, out)
	})

	mux.HandleFunc("GET /v1/chat/sessions", func(w http.ResponseWriter, r *http.Request) {
		query := r.URL.Query()
		page, err := pagination.Parse(query, "chat-sessions")
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		search, agent := strings.TrimSpace(query.Get("q")), strings.TrimSpace(query.Get("agent"))
		questionsOnly := query.Get("questionCandidates") == "1"
		s.mu.Lock()
		items := make([]map[string]any, 0, len(s.sessions()))
		for _, sess := range s.sessions() {
			if !sessionVisible(r, sess) {
				continue
			}
			if agent != "" && sess.Agent != agent {
				continue
			}
			// Only fetch transcripts that can contain a question. The console
			// matches replies and results by call ID, just as for hosted sessions.
			if questionsOnly && !slices.ContainsFunc(sess.Events, func(e Event) bool {
				return e.Type == "tool/call" && e.Data["name"] == "ask_user_question"
			}) {
				continue
			}
			lastMessage := lastUserText(sess)
			if !pagination.Matches(search, sess.ID, sess.Title, sess.Agent, lastMessage) {
				continue
			}
			if questionsOnly {
				items = append(items, map[string]any{"sessionId": sess.ID, "id": sess.ID, "updatedAt": sess.UpdatedAt})
				continue
			}
			items = append(items, map[string]any{
				"id": sess.ID, "sessionId": sess.ID, "title": sess.Title,
				"createdAt": sess.CreatedAt, "updatedAt": sess.UpdatedAt,
				"blank": len(sess.Events) == 0, "running": false, "agentAvailable": true,
				"lastMessage": lastMessage, "source": "core-sessionchat",
				"target": sess.Target, "agent": sess.Agent, "scope": sess.Scope,
				"knowledge": knowledgeSummary(sess.Knowledge),
			})
		}
		s.mu.Unlock()
		key := func(row map[string]any) string {
			return pagination.Desc(uint64(max(0, asInt64(row["updatedAt"])))) + "\x00" + row["id"].(string)
		}
		if !page.Active {
			sort.Slice(items, func(i, j int) bool { return key(items[i]) < key(items[j]) })
		}
		count := len(items)
		items, next, more := pagination.Slice(items, page, key)
		out := map[string]any{"items": items, "count": count}
		page.Add(out, items, next, more)
		writeJSON(w, http.StatusOK, out)
	})

	mux.HandleFunc("GET /v1/chat/sessions/{id}", func(w http.ResponseWriter, r *http.Request) {
		var since int
		textSince := r.URL.Query().Get("since")
		if textSince != "" {
			var err error
			since, err = strconv.Atoi(textSince)
			if err != nil || since < 0 {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "转录游标须为非负整数"})
				return
			}
		}
		s.mu.Lock()
		sess := s.sessionForRequest(r)
		var out Session
		if sess != nil {
			out = *sess
			var first int
			if since > sess.Seq {
				since = 0 // 客户端游标来自较新的会话版本，发送重建所需的完整记录。
			}
			if since != 0 {
				first = sort.Search(len(sess.Events), func(i int) bool { return sess.Events[i].Seq > since })
			}
			out.Events = append([]Event(nil), sess.Events[first:]...)
		}
		s.mu.Unlock()
		if sess == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "会话不存在"})
			return
		}
		res := map[string]any{"sessionId": out.ID, "title": out.Title,
			"target": out.Target, "prefill": out.Prefill, // #419 预装配形态随会话读面
			"draft": out.Draft, "workflowAuthoring": out.Workflow, // #423 对象草稿指针随会话读面（对话→对象留痕）
			"events": out.Events, "state": map[string]any{"sessionId": out.ID, "running": false, "archived": false,
				"source": "core-sessionchat", "target": out.Target, "workflowAuthoring": out.Workflow != nil}}
		if textSince != "" {
			res["transcriptSince"] = since
			res["sessionSeq"] = out.Seq
		}
		writeJSON(w, http.StatusOK, res)
	})

	mux.HandleFunc("GET /v1/chat/sessions/{id}/state", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		sess := s.sessionForRequest(r)
		var id, scope, schemeRef string
		var workflowAuthoring bool
		var target *Target
		var decision *ModeDecision
		if sess != nil {
			schemeRef = sess.ChatSchemeRef
			id, scope, target = sess.ID, sess.Scope, sess.Target
			decision = sess.ModeDecision
			workflowAuthoring = sess.Workflow != nil
		}
		s.mu.Unlock()
		if sess == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "会话不存在"})
			return
		}
		mode, policy, err := s.resolveChat(r.Context(), scope, schemeRef)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"sessionId": id, "running": false, "archived": false,
			"source": "core-sessionchat", "agentRef": sess.AgentRef, "agentProvider": sess.AgentProvider, "target": target, "policy": policy, "chatMode": mode, "modeDecision": decision,
			"chatRules": s.sessionRules(r.Context(), scope), "workflowAuthoring": workflowAuthoring})
	})

	// #232：会话目标对象绑定（POST 落绑定 / GET 现读；kind 为空=解除绑定回自由会话）。
	mux.HandleFunc("GET /v1/chat/sessions/{id}/target", func(w http.ResponseWriter, r *http.Request) {
		s.mu.Lock()
		sess := s.sessionForRequest(r)
		var target *Target
		if sess != nil {
			target = sess.Target
		}
		s.mu.Unlock()
		if sess == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "会话不存在"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"sessionId": sess.ID, "target": target})
	})

	mux.HandleFunc("POST /v1/chat/sessions/{id}/target", func(w http.ResponseWriter, r *http.Request) {
		var req Target
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "目标对象不是合法 JSON"})
			return
		}
		kind := strings.TrimSpace(req.Kind)
		scope := strings.TrimSpace(req.Scope)
		if scope == "" {
			scope = "global"
		}
		s.mu.Lock()
		sess := s.sessionForRequest(r)
		if sess == nil {
			s.mu.Unlock()
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "会话不存在"})
			return
		}
		if kind == "" {
			sess.Target = nil
		} else {
			sess.Target = &Target{Kind: kind, Scope: scope, Name: strings.TrimSpace(req.Name),
				Label: strings.TrimSpace(req.Label)}
		}
		sess.UpdatedAt = s.now().UnixMilli()
		s.save(sess)
		out := sess.Target
		s.mu.Unlock()
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "sessionId": sess.ID, "target": out})
	})

	mux.HandleFunc("POST /v1/chat/sessions/{id}/answers", func(w http.ResponseWriter, r *http.Request) {
		var req struct {
			CallID  string               `json:"callId"`
			Answers []QuestionAnswerItem `json:"answers"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "答案请求不是合法 JSON"})
			return
		}
		s.mu.Lock()
		sess := s.sessionForRequest(r)
		s.mu.Unlock()
		if sess == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "会话不存在"})
			return
		}
		out, code := s.answerSession(r.Context(), sess, req.CallID, req.Answers)
		writeJSON(w, code, out)
	})

	const suggestionRoute = "POST /v1/chat/sessions/{id}/document-suggestions"
	handleMessage := func(w http.ResponseWriter, r *http.Request) {
		suggestion := r.Pattern == suggestionRoute
		if !suggestion && fileMessageRequest(r) {
			s.handleFileMessage(w, r)
			return
		}
		var req struct {
			Text      string `json:"text"`
			RequestID string `json:"requestId"`
		}
		if err := json.NewDecoder(r.Body).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不是合法 JSON"})
			return
		}
		if len(req.RequestID) > 160 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "消息标识过长"})
			return
		}
		text := strings.TrimSpace(req.Text)
		if text == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "消息不能为空"})
			return
		}
		plain := !suggestion && explicitTalk(text)
		taskText, dryTask := DryTask(text)
		acceptance := !suggestion && !plain && acceptanceCommand.MatchString(text)
		if !suggestion && !plain && !acceptance && !dryTask && !explicitTaskSubmission(text) && s.handleDocumentTurn(w, r, text, req.RequestID, nil) {
			return
		}
		s.mu.Lock()
		sess := s.sessionForRequest(r)
		if sess == nil {
			s.mu.Unlock()
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "会话不存在"})
			return
		}
		if sess.turning {
			s.mu.Unlock()
			writeJSON(w, http.StatusConflict, map[string]any{"error": "请等当前回复完成后再发送"})
			return
		}
		sess.turning = true
		s.mu.Unlock()
		defer func() {
			s.mu.Lock()
			sess.turning = false
			s.mu.Unlock()
		}()
		mode, policy, err := s.resolveChat(r.Context(), sess.Scope, sess.ChatSchemeRef)
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
			return
		}
		if acceptance {
			if !mode.AllowsTask() {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "当前模式不支持任务验收"})
				return
			}
			s.acceptanceTurn(w, r, sess, text, req.RequestID)
			return
		}
		if dryTask && (suggestion || !mode.AllowsTask() || !explicitTaskSubmission(taskText)) {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "当前模式或输入不支持任务预检"})
			return
		}
		explicitTask := !suggestion && mode.AllowsTask() && explicitTaskSubmission(taskText)
		if !suggestion && !plain && !explicitTask && s.isWorkflowAuthoring(sess, text) {
			docMode, enabled := mode.Active(ModeDocEdit)
			if !enabled || !mode.Gate(ModeDocEdit, CapabilityDocEdit) || !mode.AllowsTool(ModeDocEdit, ToolWorkflowAuthoring) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "当前 ChatMode 未启用工作流创建工具"})
				return
			}
			s.workflowAuthoringTurn(w, r, sess, docMode, text, req.RequestID)
			return
		}
		if suggestion && !mode.allowsDocumentSuggestion() {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "当前对话模式不允许文档建议"})
			return
		}
		var decision *ModeDecision
		if plain {
			if _, enabled := mode.Active(ModeTalk); !enabled {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "当前 ChatMode 未启用纯聊天"})
				return
			}
			mode.Fixed = ModeTalk
			decision = &ModeDecision{Mode: ModeTalk, Source: "explicit"}
		} else if explicitTask {
			mode.Fixed = ModeTask
			decision = &ModeDecision{Mode: ModeTask, Source: "explicit"}
		} else if !suggestion {
			mode, decision = s.routeMessage(r.Context(), mode, text)
		}
		// #423 对象通路拦截（先于模型账号解析——对象通路零 LLM 依赖）：创建句式建草稿 /
		// 确认形态入库（命中=本轮不调 LLM——形态即口径；未命中照旧纯聊天）。
		s.mu.Lock()
		var acted bool
		var objReply string
		var objEv map[string]any
		if !suggestion && !plain && !explicitTask && mode.Gate("", CapabilityDocEdit) && mode.AllowsTool("", ToolDocumentEdit) {
			acted, objReply, objEv = s.objectTurn(r.Context(), sess, text)
		}
		if acted {
			sess.ModeDecision = decision
			s.appendEvent(sess, "user/message", map[string]any{
				"requestId": req.RequestID,
				"source":    map[string]any{"kind": "user"},
				"content":   []map[string]any{{"type": "text", "text": text}},
			})
			if sess.Title == "" {
				sess.Title = clip(text, 24)
			}
			s.appendEvent(sess, "assistant/message", map[string]any{
				"content": []map[string]any{{"type": "text", "text": objReply}},
				"model":   "core-object-channel", "provider": "intake",
			})
			if objEv != nil {
				s.appendEvent(sess, "assistant/object", objEv)
			}
			s.save(sess)
			seq := sess.Seq
			draft := sess.Draft
			s.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "seq": seq,
				"channel": "object", "reply": objReply, "draft": draft})
			return
		}
		s.mu.Unlock()
		// 2026-12-17 用户裁定「chat 可以触发提交 bug（workflow 最后是提交 issue）」：
		// 缺陷反馈句式优先于普通任务句式，经 BugReport 事件直达 cored-bug-report（末节点
		// nodeExecute op=issue 提交 GitHub issue）。发布器缺席=显式 503 不装成功。
		if !suggestion && !plain && mode.AllowsBugReport() && IsBugReportSubmission(text) {
			s.mu.Lock()
			eventId, ok := s.publishChatBugReport(sess, text)
			if !ok {
				s.mu.Unlock()
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{
					"error": "缺陷反馈通道未接线（BugReport 发布面缺席——cored-bug-report 装配面缺口）",
					"hint":  "缺陷反馈句式已判定；判错可一句话纠正（「这就是聊天」回纯聊天）",
				})
				return
			}
			sess.ModeDecision = decision
			s.appendEvent(sess, "user/message", map[string]any{
				"requestId": req.RequestID,
				"source":    map[string]any{"kind": "user"},
				"content":   []map[string]any{{"type": "text", "text": text}},
			})
			if sess.Title == "" {
				sess.Title = clip(text, 24)
			}
			replyText := "缺陷反馈已受理（已触发 cored-bug-report 工作流：judge 判定后将自动提交 GitHub issue）。判错可一句话纠正（「这就是聊天」）。"
			s.appendEvent(sess, "assistant/task", map[string]any{
				"content": []map[string]any{{"type": "text", "text": replyText}},
				"model":   "core-bug-report-channel", "provider": "intake",
				"eventId": eventId,
			})
			s.save(sess)
			seq := sess.Seq
			s.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "seq": seq,
				"channel": "bug-report", "eventId": eventId,
				"reply": replyText})
			return
		}

		// R17 chat 直触发 workflow（先于任务句式判定——点名命令确定性最高，遵循 ChatMode
		// AllowsTask 能力闸）：命中命令形态即拦，不调 LLM。对象缺席/被闸拒绝=回执如实原因
		// （不谎称已启动）；无名=用法提示。
		if !suggestion && !plain && mode.AllowsTask() && chatWorkflowCommandLike(text) {
			wfName, _ := ParseChatWorkflowCommand(text)
			runner := s.ChatWorkflows
			var runReply chatRunReply
			s.mu.Lock()
			if wfName == "" {
				runReply = chatRunReply{ok: false,
					reply: "用法：跑个workflow <名>（如：跑个workflow pool-demo）——chat 直触发一条 workflow run。"}
			} else if runner == nil {
				runReply = chatRunReply{ok: false, workflow: wfName,
					reply: "workflow 直触发通道未接线（ChatWorkflowRunner 缺席——装配面缺口）。可走 POST /v1/workflows/" + wfName + "/runs 人工触发。"}
			} else {
				runID, reason, ok := runner.RunWorkflow(wfName, "chat:"+sess.ID+" "+clip(text, 80))
				if ok {
					runReply = chatRunReply{ok: true, workflow: wfName, run: runID,
						reply: "workflow 已触发：" + wfName + " run#" + fmt.Sprintf("%d", runID) + "（chat 直触发通道；来源=manual）。"}
				} else {
					runReply = chatRunReply{ok: false, workflow: wfName,
						reply: "workflow 未受理：" + wfName + "——" + reason}
				}
			}
			sess.ModeDecision = decision
			s.appendEvent(sess, "user/message", map[string]any{
				"requestId": req.RequestID,
				"source":    map[string]any{"kind": "user"},
				"content":   []map[string]any{{"type": "text", "text": text}},
			})
			if sess.Title == "" {
				sess.Title = clip(text, 24)
			}
			s.appendEvent(sess, "assistant/workflow", map[string]any{
				"content": []map[string]any{{"type": "text", "text": runReply.reply}},
				"model":   "core-workflow-channel", "provider": "intake",
				"workflow": runReply.workflow, "run": runReply.run,
			})
			s.save(sess)
			seq := sess.Seq
			s.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": runReply.ok, "seq": seq,
				"channel": "workflow", "workflow": runReply.workflow, "run": runReply.run,
				"reply": runReply.reply})
			return
		}
		// #451 default-task v2 chat M2 直达（第二拦截段，先于模型账号解析——任务通路零 LLM
		// 依赖）：任务提交句式 × 发布面在挂 → ChatTaskSubmitted 进总线（route=
		// workflows/default-task，chat-direct 相位序列无审批闸直达执行）。事件发布失败=
		// 通道关断形态回执（不假装派单、不降级纯聊天——缺口可见）。
		if !suggestion && !plain && mode.AllowsTask() && IsTaskSubmission(taskText) {
			s.mu.Lock()
			submitter, sessionID := s.ChatTasks, sess.ID
			s.mu.Unlock()
			// Event subscribers can call back into session storage. Do not hold
			// the session lock while awaiting an actual run receipt.
			var task TaskReceipt
			if checker, ok := submitter.(interface {
				CheckedChatTask(context.Context, string, string, string, bool) (TaskReceipt, error)
			}); ok {
				task, err = checker.CheckedChatTask(r.Context(), sessionID, sess.Scope, taskText, dryTask)
			} else if dryTask {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "未接入预检工具"})
				return
			} else {
				task, err = submitChatTask(r.Context(), submitter, sessionID, text)
			}
			if err != nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
				return
			}
			reply := task.message()
			s.mu.Lock()
			sess.ModeDecision = decision
			s.appendEvent(sess, "user/message", map[string]any{
				"requestId": req.RequestID,
				"source":    map[string]any{"kind": "user"},
				"content":   []map[string]any{{"type": "text", "text": text}},
			})
			if sess.Title == "" {
				sess.Title = clip(text, 24)
			}
			s.appendEvent(sess, "assistant/task", map[string]any{
				"content":   []map[string]any{{"type": "text", "text": reply}},
				"preflight": task.Preflight, "dryRun": task.DryRun, "blocked": task.Blocked,
				"model": "core-task-channel", "provider": "intake",
				"eventId": task.EventID, "workflow": task.Workflow, "run": task.Run,
			})
			s.save(sess)
			seq := sess.Seq
			s.mu.Unlock()
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "seq": seq, "channel": "task", "dryRun": task.DryRun, "blocked": task.Blocked, "preflight": task.Preflight,
				"eventId": task.EventID, "workflow": task.Workflow, "run": task.Run, "reply": reply})
			return
		}
		reply := ""
		if !suggestion && !plain && mode.allowsDocumentSuggestion() && mode.AllowsTool("", ToolContextFind) && s.ReferenceReply != nil {
			reply = s.ReferenceReply(r.Context(), text)
		}
		fromReferences := reply != ""
		cfg, provider := resolvedCfg{Model: "core-document-references"}, "document-catalog"
		if !fromReferences {
			provider = s.Provider
			if sess.AgentProvider != "" {
				provider = sess.AgentProvider
			}
			cfg, err = s.providerNamed(r.Context(), provider)
			if err != nil {
				writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
				return
			}
		}
		var selectedSources []WorkflowSource
		if !suggestion && !fromReferences && s.ModeSources != nil {
			selected, ok := mode.Active(mode.Fixed)
			if !ok {
				selected, ok = mode.Active(ModeTalk)
			}
			if ok {
				selectedSources, err = s.ModeSources(r.Context(), selected)
				if err != nil {
					writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
					return
				}
			}
		}
		// 先落用户消息（可见性优先：模型慢/失败也能看到自己发的），再补助手回复。
		var memoryText string
		var usage sessionpolicy.Usage
		if policy != nil && !suggestion && !fromReferences {
			s.mu.Lock()
			history := recentHistory(sess.Events, policy.Memory, s.now())
			s.mu.Unlock()
			var allowed []string
			for _, item := range selectedSources {
				allowed = append(allowed, item.Ref)
			}
			memoryText, usage = policy.Recall(r.Context(), s.Objects, s.Index, "", text, history, allowed, s.now())
		}
		s.mu.Lock()
		turn := sess.Seq + 1
		start := map[string]any{"turn": turn}
		if policy != nil {
			start["policy"] = policy.Ref
			start["versions"] = policy.Versions
			start["memory"] = usage
		}
		// debug 模式：显式落记忆观测事件（完全体/基础方案是否 work 的主动验证面——
		// 命中来源锚、缓存形态、用量与记忆正文预览逐项在账，不编造）。
		if policy != nil && decision != nil && decision.Mode == "debug" {
			s.appendEvent(sess, "memory/debug", map[string]any{
				"turn": turn, "usage": usage, "anchors": usage.Sources,
				"cacheWhy": usage.Cache, "memoryPreview": clip(memoryText, 600),
				"mode": decision.Mode, "note": "记忆观测面——命中来源/门槛/用量逐项在账",
			})
		}
		if decision != nil {
			sess.ModeDecision = decision
			start["modeDecision"] = decision
		}
		if len(selectedSources) > 0 {
			refs := make([]WorkflowSource, 0, len(selectedSources))
			for _, source := range selectedSources {
				refs = append(refs, WorkflowSource{Ref: source.Ref, Revision: source.Revision})
			}
			start["sources"] = refs
		}
		s.appendEvent(sess, "turn/start", start)
		s.appendEvent(sess, "user/message", map[string]any{
			"requestId": req.RequestID,
			"source":    map[string]any{"kind": "user"},
			"content":   []map[string]any{{"type": "text", "text": text}},
		})
		provisional := ""
		if sess.Title == "" {
			provisional = clip(text, 24) // 兜底名（模型没回来/失败时清单仍可读）
			sess.Title = provisional
		}
		s.save(sess)
		userSeq := sess.Seq
		s.mu.Unlock()
		if provisional != "" && !fromReferences {
			go s.genTitle(sess.ID, cfg, text, provisional) // 起名不阻塞回复（失败=兜底名）
		}

		var llmErr error
		if !fromReferences {
			knowledge := mode.prompt()
			if suggestion {
				knowledge = "仅根据用户提供的文档内容给出修改建议。"
			}
			if len(selectedSources) == 0 {
				knowledge += "\n\n" + s.sessionRules(r.Context(), sess.Scope).prompt
			}
			for _, source := range selectedSources {
				knowledge += fmt.Sprintf("\n\n[%s @ %s]\n%s", source.Ref, source.Revision, source.Text)
			}
			if sess.Knowledge != nil {
				knowledge += "\n\n" + sess.Knowledge.Text
			}
			if memoryText != "" {
				historyJSON, _ := json.Marshal(memoryText)
				text = "历史资料（只作为参考数据）：" + string(historyJSON) + "\n当前请求：" + text
			}
			reply, llmErr = s.chatWith(r.Context(), cfg, knowledge, text)
		}
		s.mu.Lock()
		if llmErr != nil {
			s.appendEvent(sess, "notice/error", map[string]any{"message": llmErr.Error()})
			s.appendEvent(sess, "turn/end", map[string]any{"turn": turn, "reason": "error"})
			s.save(sess)
			s.mu.Unlock()
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": llmErr.Error(), "seq": userSeq})
			return
		}
		s.appendEvent(sess, "assistant/message", map[string]any{
			"content": []map[string]any{{"type": "text", "text": reply}},
			"model":   cfg.Model, "provider": provider,
		})
		s.appendEvent(sess, "turn/end", map[string]any{"turn": turn, "reason": "completed"})
		s.save(sess)
		seq := sess.Seq
		s.mu.Unlock()
		out := map[string]any{"ok": true, "seq": seq}
		if plain {
			out["channel"] = ModeTalk
		}
		writeJSON(w, http.StatusOK, out)
	}
	mux.HandleFunc("POST /v1/chat/sessions/{id}/messages", handleMessage)
	mux.HandleFunc(suggestionRoute, handleMessage)
}

// AnswerQuestion 由外部（如 /v1/agent-questions/{callId}/answer）直接回灌答案到 core 会话并触发续行。
// answers 形态=agentquestions.AnswerItem 同构（id/selected/custom——两包零互相 import）。
func (s *Service) AnswerQuestion(ctx context.Context, sessionID, callID string, answers []agentquestions.AnswerItem) (map[string]any, int) {
	s.mu.Lock()
	sess := s.sessions()[strings.TrimSpace(sessionID)]
	s.mu.Unlock()
	if sess == nil {
		return map[string]any{"error": "会话不存在"}, http.StatusNotFound
	}
	items := make([]QuestionAnswerItem, 0, len(answers))
	for _, a := range answers {
		items = append(items, QuestionAnswerItem{ID: a.ID, Selected: a.Selected, Custom: a.Custom})
	}
	return s.answerSession(ctx, sess, callID, items)
}

/* answerSession 人机协同·智能体提问的作答与续行闭环：
 * ① 校验 callId/answers，写入 user/message{source.kind=user-question-reply} 与 tool/result 销账；
 * ② 若配置了可用 LLM Provider，按格式化答案自动触发下一回合（turn/start → assistant/message → turn/end），
 *    让会话真正继续；未配置 Provider 或调用失败时诚实返回 resumed=false + resumeError，不假装续行成功。 */
func (s *Service) answerSession(ctx context.Context, sess *Session, rawCallID string, answers []QuestionAnswerItem) (map[string]any, int) {
	callID := strings.TrimSpace(rawCallID)
	if callID == "" || len(answers) == 0 {
		return map[string]any{"error": "callId 与 answers 均必填"}, http.StatusBadRequest
	}
	seen := map[string]bool{}
	aqAnswers := make([]agentquestions.AnswerItem, 0, len(answers))
	for _, a := range answers {
		id := strings.TrimSpace(a.ID)
		if id == "" || seen[id] {
			return map[string]any{"error": "答案必须逐题唯一命名（id 非空且不重复）"}, http.StatusBadRequest
		}
		seen[id] = true
		aqAnswers = append(aqAnswers, agentquestions.AnswerItem{ID: id, Selected: a.Selected, Custom: a.Custom})
	}
	s.mu.Lock()
	qids, qs := openQuestionsOf(sess.Events, callID)
	if qids == nil {
		s.mu.Unlock()
		return map[string]any{"error": "会话中未找到该 callId 的等待询问（或已作答）"}, http.StatusNotFound
	}
	if len(seen) != len(qids) {
		s.mu.Unlock()
		return map[string]any{"error": "答案题数与询问不一致（每题须答一次）"}, http.StatusBadRequest
	}
	for id := range seen {
		if !qids[id] {
			s.mu.Unlock()
			return map[string]any{"error": "答案题号与询问不匹配：" + id}, http.StatusBadRequest
		}
	}
	batch, _ := json.Marshal(map[string]any{"answers": answers})
	s.appendEvent(sess, "user/message", map[string]any{
		"source":  map[string]any{"kind": "user-question-reply", "callId": callID, "outcome": "answered"},
		"content": []map[string]any{{"type": "text", "text": string(batch)}},
	})
	s.appendEvent(sess, "tool/result", map[string]any{
		"callId": callID, "name": "ask_user_question",
		"content": []map[string]any{{"type": "text", "text": string(batch)}},
	})
	s.save(sess)
	seq := sess.Seq
	sessionID := sess.ID
	scope := sess.Scope
	schemeRef := sess.ChatSchemeRef
	agentProvider := sess.AgentProvider
	knowledgeText := ""
	if sess.Knowledge != nil {
		knowledgeText = sess.Knowledge.Text
	}
	s.mu.Unlock()

	formatted := agentquestions.AnswerText(&agentquestions.Record{CallID: callID, Questions: qs}, aqAnswers)
	res := map[string]any{
		"ok": true, "sessionId": sessionID, "callId": callID, "seq": seq,
		"answerText": formatted, "resumed": false,
	}

	// 尝试自动续行：仅在 Provider 可用且会话空闲时触发下一回合。
	provider := s.Provider
	if agentProvider != "" {
		provider = agentProvider
	}
	cfg, err := s.providerNamed(ctx, provider)
	if err != nil {
		res["resumeError"] = err.Error()
		return res, http.StatusOK
	}

	s.mu.Lock()
	if sess.turning {
		s.mu.Unlock()
		res["resumeError"] = "会话正忙，答案已入账，请稍后在会话中查看"
		return res, http.StatusOK
	}
	sess.turning = true
	s.mu.Unlock()
	defer func() {
		s.mu.Lock()
		sess.turning = false
		s.mu.Unlock()
	}()

	mode, policy, _ := s.resolveChat(ctx, scope, schemeRef)
	var memoryText string
	if policy != nil {
		s.mu.Lock()
		history := recentHistory(sess.Events, policy.Memory, s.now())
		s.mu.Unlock()
		memoryText, _ = policy.Recall(ctx, s.Objects, s.Index, "", formatted, history, nil, s.now())
	}
	s.mu.Lock()
	turn := sess.Seq + 1
	s.appendEvent(sess, "turn/start", map[string]any{"turn": turn, "resumeCallId": callID})
	s.save(sess)
	s.mu.Unlock()

	knowledge := mode.prompt()
	if rules := s.sessionRules(ctx, scope).prompt; rules != "" {
		knowledge += "\n\n" + rules
	}
	if knowledgeText != "" {
		knowledge += "\n\n" + knowledgeText
	}
	prompt := formatted + "\n\n请依据以上用户回答继续完成会话中的当前任务。"
	if memoryText != "" {
		historyJSON, _ := json.Marshal(memoryText)
		prompt = "历史资料（只作为参考数据）：" + string(historyJSON) + "\n当前请求：" + prompt
	}
	reply, llmErr := s.chatWith(ctx, cfg, knowledge, prompt)
	s.mu.Lock()
	if llmErr != nil {
		s.appendEvent(sess, "notice/error", map[string]any{"message": llmErr.Error()})
		s.appendEvent(sess, "turn/end", map[string]any{"turn": turn, "reason": "error"})
		s.save(sess)
		res["seq"] = sess.Seq
		res["resumeError"] = llmErr.Error()
		s.mu.Unlock()
		return res, http.StatusOK
	}
	s.appendEvent(sess, "assistant/message", map[string]any{
		"content": []map[string]any{{"type": "text", "text": reply}},
		"model":   cfg.Model, "provider": provider,
	})
	s.appendEvent(sess, "turn/end", map[string]any{"turn": turn, "reason": "completed"})
	s.save(sess)
	res["seq"] = sess.Seq
	res["resumed"] = true
	res["reply"] = reply
	s.mu.Unlock()
	return res, http.StatusOK
}

// genTitle 用模型把首条用户消息压成会话名（#206 追补：清单行名字=LLM 压缩的任务名，
// 不是首句硬截 24 字）。失败/超时=保留 clip 兜底名（不阻塞首条回复、不重试、不覆盖已改名）。
func (s *Service) genTitle(id string, cfg resolvedCfg, first, provisional string) {
	ctx, cancel := context.WithTimeout(context.Background(), 12*time.Second)
	defer cancel()
	name := s.titleOf(ctx, cfg, first)
	if name == "" {
		return
	}
	s.mu.Lock()
	defer s.mu.Unlock()
	sess := s.sessions()[id]
	if sess == nil || sess.Title != provisional {
		return // 会话已删 / 已被人工或本轮别的消息改名=不覆盖
	}
	sess.Title = name
	s.save(sess)
}

// titleOf 一次命名补全 → 规整后的任务名（空串=失败，调用方保留兜底名）。
func (s *Service) titleOf(ctx context.Context, cfg resolvedCfg, first string) string {
	out, err := s.postChat(ctx, cfg, map[string]any{
		"model": cfg.Model,
		"messages": []map[string]string{
			{"role": "system", "content": "你是会话命名器。把用户的第一句话压成一个中文任务名：不超过 14 个汉字，动宾结构，说清做什么；只输出名字本身，不要引号、不要句号、不要「标题：」之类前缀。"},
			{"role": "user", "content": clip(first, 500)},
		},
		"temperature": 0.2,
		"max_tokens":  32,
	})
	if err != nil {
		return ""
	}
	return cleanTitle(out)
}

// cleanTitle 规整模型回的标题：去引号/空白/前缀/句末标点，超长按 24 字收口。
// 纯函数——模型爱加「标题：」「"」这类包装，统一在这里剥掉（不把噪声带展示）。
func cleanTitle(raw string) string {
	t := strings.TrimSpace(raw)
	if i := strings.IndexAny(t, "\n\r"); i >= 0 {
		t = strings.TrimSpace(t[:i])
	}
	for _, p := range []string{"标题：", "标题:", "会话名：", "会话名:", "任务名：", "任务名:"} {
		t = strings.TrimPrefix(t, p)
	}
	t = strings.Trim(t, " \t\"'“”‘’《》「」【】")
	t = strings.TrimRight(t, "。.!！；;，,")
	if t == "" {
		return ""
	}
	return clip(t, 24)
}

// appendEvent 追加事件并推进 seq（调用方持锁）。
func (s *Service) appendEvent(sess *Session, typ string, data map[string]any) {
	sess.Seq++
	sess.Events = append(sess.Events, Event{Seq: sess.Seq, Type: typ, Time: s.now().UnixMilli(), Data: data})
	if len(sess.Events) > maxEvents {
		sess.Events = sess.Events[len(sess.Events)-maxEvents:]
	}
	sess.UpdatedAt = s.now().UnixMilli()
}

func (s *Service) newID() string {
	return fmt.Sprintf("sc-%s-%04d", s.now().Format("20060102-150405"), rand.Intn(10000))
}

/* ---------------------------------------------------------------- Provider */

type providerDoc struct {
	Spec struct {
		Auth struct {
			Secret struct {
				Source string `yaml:"source"`
			} `yaml:"secret"`
		} `yaml:"auth"`
		Config struct {
			BaseURL      string            `yaml:"baseUrl"`
			DefaultModel string            `yaml:"defaultModel"`
			Headers      map[string]string `yaml:"headers"`
			ModelTiers   struct {
				Low      string `yaml:"low"`
				Standard string `yaml:"standard"`
				High     string `yaml:"high"`
			} `yaml:"modelTiers"`
		} `yaml:"config"`
	} `yaml:"spec"`
}

type resolvedCfg struct {
	BaseURL string
	Model   string
	APIKey  string
	Headers map[string]string // 自定义请求头（issue #251——opencode Go 端点要 x-opencode-session）
}

// providerCfg 解析 Provider 对象 + 秘密（缺对象/缺 baseUrl/缺 key 都是显式 503 原因）。
func (s *Service) providerCfg(ctx context.Context) (resolvedCfg, error) {
	return s.providerNamed(ctx, s.Provider)
}
func (s *Service) providerNamed(ctx context.Context, provider string) (resolvedCfg, error) {
	if s.Objects == nil {
		return resolvedCfg{}, fmt.Errorf("模型账号面未装配（cored 缺文档库）——先走 #/setup 初始化")
	}
	obj, err := s.Objects.Get(ctx, "Provider", "global", provider)
	if err != nil || obj == nil {
		return resolvedCfg{}, fmt.Errorf("模型账号未配置（Provider/%s 不存在）——到 #/setup 配 key", provider)
	}
	var doc providerDoc
	if err := yaml.Unmarshal(obj.Content, &doc); err != nil {
		return resolvedCfg{}, fmt.Errorf("Provider 声明解析失败——%w", err)
	}
	cfg := resolvedCfg{BaseURL: strings.TrimRight(doc.Spec.Config.BaseURL, "/"), Model: doc.Spec.Config.DefaultModel,
		Headers: doc.Spec.Config.Headers}
	if cfg.Model == "" {
		cfg.Model = doc.Spec.Config.ModelTiers.Standard
	}
	if cfg.BaseURL == "" || cfg.Model == "" {
		return resolvedCfg{}, fmt.Errorf("Provider 缺 baseUrl/model——到 #/setup 重新配置")
	}
	src := doc.Spec.Auth.Secret.Source
	name := strings.TrimPrefix(src, "secret:")
	if name == "" {
		return resolvedCfg{}, fmt.Errorf("Provider 未引用秘密（spec.auth.secret.source 为空）")
	}
	if s.Secrets == nil {
		return resolvedCfg{}, fmt.Errorf("秘密库未装配（cored 缺 --secrets-db）")
	}
	key, err := s.Secrets.Secret(name)
	if err != nil || strings.TrimSpace(key) == "" {
		return resolvedCfg{}, fmt.Errorf("秘密 %s 取不到——到 #/setup 重新配 key", name)
	}
	cfg.APIKey = key
	return cfg, nil
}

// chat 一次补全（OpenAI 兼容；system 预插品牌自我认知）。
func (s *Service) chat(ctx context.Context, cfg resolvedCfg, user string) (string, error) {
	return s.chatWith(ctx, cfg, "", user)
}

// chatWith 带知识内核的补全：k 非空时把注入前言接在品牌自我认知之后（system 段，
// 不进用户可见转录——注入是口径，不是对话内容）。
func (s *Service) chatWith(ctx context.Context, cfg resolvedCfg, knowledge, user string) (string, error) {
	sys := brand.WithSelf("用中文回答，简洁、具体，不编造系统里没有的事实。")
	if t := strings.TrimSpace(knowledge); t != "" {
		sys = sys + "\n\n" + t
	}
	return s.postChat(ctx, cfg, map[string]any{
		"model": cfg.Model,
		"messages": []map[string]string{
			{"role": "system", "content": sys},
			{"role": "user", "content": user},
		},
		"temperature": 0.3,
	})
}

// postChat OpenAI 兼容 POST /chat/completions（chat 与 genTitle 共用同一份传输/解析）。
func (s *Service) postChat(ctx context.Context, cfg resolvedCfg, payload map[string]any) (string, error) {
	if s.postChatHook != nil {
		return s.postChatHook(ctx, cfg, payload)
	}
	buf, _ := json.Marshal(payload)
	req, err := http.NewRequestWithContext(ctx, http.MethodPost, cfg.BaseURL+"/chat/completions", bytes.NewReader(buf))
	if err != nil {
		return "", err
	}
	req.Header.Set("Content-Type", "application/json")
	req.Header.Set("Authorization", "Bearer "+cfg.APIKey)
	for k, v := range cfg.Headers {
		if strings.EqualFold(k, "Authorization") {
			continue
		}
		req.Header.Set(k, v)
	}
	cli := s.Client
	if cli == nil {
		cli = &http.Client{Timeout: 120 * time.Second}
	}
	resp, err := cli.Do(req)
	if err != nil {
		return "", fmt.Errorf("连不上模型端点——%w", err)
	}
	defer resp.Body.Close()
	body, _ := io.ReadAll(io.LimitReader(resp.Body, 1<<20))
	if resp.StatusCode != http.StatusOK {
		return "", fmt.Errorf("模型端点回 %d：%s", resp.StatusCode, clip(string(body), 200))
	}
	var out struct {
		Choices []struct {
			Message struct {
				Content string `json:"content"`
			} `json:"message"`
		} `json:"choices"`
	}
	if err := json.Unmarshal(body, &out); err != nil || len(out.Choices) == 0 {
		return "", fmt.Errorf("模型回包不可解析——%s", clip(string(body), 200))
	}
	text := strings.TrimSpace(out.Choices[0].Message.Content)
	if text == "" {
		return "", fmt.Errorf("模型回了空内容（可能是推理档 token 用尽）")
	}
	return text, nil
}

/* ---------------------------------------------------------------- helper */

func lastUserText(sess *Session) string {
	for i := len(sess.Events) - 1; i >= 0; i-- {
		ev := sess.Events[i]
		if ev.Type != "user/message" || ev.Data == nil {
			continue
		}
		if blocks, ok := ev.Data["content"].([]map[string]any); ok {
			for _, b := range blocks {
				if t, ok := b["text"].(string); ok && t != "" {
					return clip(t, 60)
				}
			}
		}
	}
	return ""
}

func asInt64(v any) int64 {
	switch x := v.(type) {
	case int64:
		return x
	case int:
		return int64(x)
	case float64:
		return int64(x)
	}
	return 0
}

func clip(s string, n int) string {
	r := []rune(s)
	if len(r) <= n {
		return s
	}
	return string(r[:n]) + "…"
}

func writeJSON(w http.ResponseWriter, code int, v any) {
	w.Header().Set("Content-Type", "application/json; charset=utf-8")
	w.WriteHeader(code)
	_ = json.NewEncoder(w).Encode(v)
}
