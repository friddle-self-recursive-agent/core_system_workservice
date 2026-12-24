// routes_agent_questions.go —— 「人机协同 → 智能体提问」统一读面/作答面 + webhook 上报。
//
// 双来源合一（2026-12-17 用户令「这个逻辑一直没走通，一定要走通」）：
//   - session 来源：sessionchat（core 会话转录折叠，前端既有通路）；本面同时暴露
//     ConnectOps Agent Interface 上报的 connector 来源问题（internal/agentquestions 持久账）。
//   - webhook 上报：POST /v1/agent-questions/webhook 供各 agent CLI worker（codex/opencode/
//     claude/pi）以 `*-waiting-input` op 上报问询（机械 token 闸，零交互）。
//   - 作答：POST /v1/agent-questions/{callId}/answer → agentquestions.SettleBy +
//     双通路续行（session: sessionchat.AnswerQuestion 走既有 messages 链；
//     connector: webhooks 回调 worker 的 *-reply op / 默认浏览器终端入口）。
//
// 路由（R-ENG-7 域拆分）：
//
//	GET  /v1/agent-questions                     清单（pending|decided；source 过滤）
//	GET  /v1/agent-questions/{callId}            单条详情
//	POST /v1/agent-questions/{callId}/answer     作答并触发续行
//	POST /v1/agent-questions/webhook             worker 上报问询（token 闸）
//	POST /v1/agent-questions/webhook/reply       worker 拉取答案批（轮询兜底通路）
package apiserver

import (
	"context"
	"encoding/json"
	"log"
	"net/http"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/agentquestions"
	lc "github.com/friddle-self-recursive-agent/core_system_workservice/internal/lifecycle"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// AgentQuestionSink session 侧作答入口（sessionchat.Service 满足；nil=面缺席 503）。
// answers 载体=agentquestions.AnswerItem 同形态（sessionchat.QuestionAnswerItem 结构一致，
// 由调用侧 sessionchat.AnswerQuestion 消费——两包零互相 import）。
type AgentQuestionSink interface {
	AnswerQuestion(ctx context.Context, sessionID, callID string, answers []agentquestions.AnswerItem) (map[string]any, int)
}

// AnswerPostFunc connector 来源答案投递器（webhook reply / run 续行）。返回 (res, code)。
type AnswerPostFunc func(ctx context.Context, rec *agentquestions.Record, answers []agentquestions.AnswerItem, text string) (map[string]any, int)

// WithAgentQuestions 注入智能体提问面（store nil=面缺席 503 防御面；装配=--questions-dir）。
func WithAgentQuestions(store *agentquestions.Store, webhookToken string, sink AgentQuestionSink, answerer AnswerPostFunc) Option {
	return func(o *options) {
		o.agentQuestions = store
		o.agentQuestionsToken = strings.TrimSpace(webhookToken)
		o.agentQuestionsSink = sink
		o.agentQuestionsAnswerer = answerer
	}
}

// Keep the original question readable for audit. A superseded plan has
// no consumer for a new answer, including legacy records without a plan ref.
func supersededQuestion(ctx context.Context, d *deps, q *agentquestions.Record) bool {
	if q.Source != agentquestions.SourceLifecycle || d.objects == nil || q.Run <= 0 {
		return false
	}
	ref := q.Plan
	if ref == "" {
		row, ok := findRunForTrace(d.runs, d.o.runStore, q.Run)
		if !ok || row.Workflow != q.Workflow {
			return false
		}
		ref = row.Involved
	}
	parts := strings.Split(ref, "/")
	if len(parts) != 3 || parts[0] != schemelib.KindChangePlan {
		return false
	}
	obj, err := d.objects.Get(ctx, parts[0], parts[1], parts[2])
	if err != nil || obj == nil {
		return false
	}
	p, err := lc.ReadPlan(obj)
	if err != nil || p.Phase != schemelib.ChangePhaseSuperseded {
		return false
	}
	for _, st := range p.Stages {
		if st.Run == q.Run {
			return true
		}
	}
	return false
}

func registerAgentQuestionRoutes(d *deps, mux *http.ServeMux) {
	registerWorkerReports(d, mux)
	store := func() *agentquestions.Store {
		if d.o == nil {
			return nil
		}
		return d.o.agentQuestions
	}
	project := func(rec *agentquestions.Record) map[string]any {
		if rec == nil {
			return nil
		}
		return map[string]any{
			"contextSummary": rec.ContextSummary,
			"plan":           rec.Plan,
			"stage":          rec.Stage,
			"attempt":        rec.Attempt,
			"executor":       rec.Executor,
			"pod":            rec.Pod,
			"target":         rec.Target,
			"action":         rec.Action,
			"callId":         rec.CallID, "source": string(rec.Source),
			"agentSessionId": rec.AgentSessionID, "preflight": rec.Preflight,
			"sessionId": rec.SessionID, "sessionTitle": rec.SessionTitle,
			"workspace": rec.Workspace, "agent": rec.Agent, "connector": rec.Connector,
			"op": rec.Op, "resumeKey": rec.ResumeKey, "terminalRoute": rec.TerminalRoute,
			"openBrowser": rec.OpenBrowser, "run": rec.Run, "workflow": rec.Workflow, "node": rec.Node,
			"questions": rec.Questions, "answers": rec.Answers, "answerText": rec.AnswerText,
			"answeredBy": rec.AnsweredBy, "resumed": rec.Resumed, "resumeError": rec.ResumeError,
			"askAt": rec.AskAt, "answerAt": rec.AnswerAt, "expiresAt": rec.ExpiresAt,
			"settled": rec.Settled(),
		}
	}

	mux.HandleFunc("GET /v1/agent-questions", func(w http.ResponseWriter, r *http.Request) {
		s := store()
		if s == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "智能体提问面未装配（--questions-dir 缺席）"})
			return
		}
		q := r.URL.Query()
		limit := atoiDefault(q.Get("limit"), 100)
		switch strings.TrimSpace(q.Get("state")) {
		case "", "pending":
			rows := s.Pending(0)
			out := make([]map[string]any, 0, len(rows))
			for _, rec := range rows {
				if supersededQuestion(r.Context(), d, rec) {
					continue
				}
				out = append(out, project(rec))
				if limit > 0 && len(out) >= limit {
					break
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"items": out, "count": len(out)})
		case "decided":
			rows := s.Decided(limit)
			out := make([]map[string]any, 0, len(rows))
			for _, rec := range rows {
				out = append(out, project(rec))
			}
			writeJSON(w, http.StatusOK, map[string]any{"items": out, "count": len(out)})
		default:
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "state 只支持 pending|decided"})
		}
	})

	mux.HandleFunc("GET /v1/agent-questions/{callId}", func(w http.ResponseWriter, r *http.Request) {
		s := store()
		if s == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "智能体提问面未装配（--questions-dir 缺席）"})
			return
		}
		rec := s.Get(r.PathValue("callId"))
		if rec == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "询问不在账"})
			return
		}
		writeJSON(w, http.StatusOK, project(rec))
	})

	mux.HandleFunc("POST /v1/agent-questions/{callId}/answer", func(w http.ResponseWriter, r *http.Request) {
		s := store()
		if s == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "智能体提问面未装配（--questions-dir 缺席）"})
			return
		}
		var req struct {
			Answers   []agentquestions.AnswerItem `json:"answers"`
			SessionID string                      `json:"sessionId"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "答案请求不是合法 JSON"})
			return
		}
		callID := r.PathValue("callId")
		rec := s.Get(callID)
		if rec == nil {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "询问不在账"})
			return
		}
		if rec.Source == agentquestions.SourceConnector && rec.Attempt != "" && !bindQuestionOrigin(d, rec) {
			writeJSON(w, 409, map[string]string{"error": "本次执行已结束或已被替换"})
			return
		}
		if rec.Source == agentquestions.SourceLifecycle {
			if !(&systemLifecycle{deps: d}).admin(r) {
				writeJSON(w, 403, map[string]any{"error": "需要系统生命周期管理权限"})
				return
			}
			if supersededQuestion(r.Context(), d, rec) {
				writeJSON(w, http.StatusConflict, map[string]string{"error": "计划已被替换，原询问仅供查阅"})
				return
			}
			if recoveryChoice(rec, req.Answers) == "" {
				writeJSON(w, 400, map[string]any{"error": "请选择一项恢复操作"})
				return
			}
		}
		if err := agentquestions.Validate(rec, req.Answers); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		subject := subjectFrom(r, nil).ID()
		settled, err := s.SettleBy(callID, req.Answers, subject)
		if err != nil {
			if settled != nil {
				writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error(), "record": project(settled)})
			} else {
				writeJSON(w, http.StatusConflict, map[string]any{"error": err.Error()})
			}
			return
		}
		out := project(settled)
		out["answerText"] = settled.AnswerText

		// 续行通路 ①：session 来源 → sessionchat.AnswerQuestion（既有 messages 链真通路）。
		if rec.Source == agentquestions.SourceSession && d.o != nil && d.o.agentQuestionsSink != nil {
			res, code := d.o.agentQuestionsSink.AnswerQuestion(r.Context(), rec.SessionID, callID, req.Answers)
			out["sessionResume"] = map[string]any{"code": code, "response": res}
			out["resumed"] = code == http.StatusOK && res["resumed"] == true
			if msg, _ := res["error"].(string); msg != "" && code >= 400 {
				out["resumeError"] = msg
			}
		}
		// 续行通路 ②：connector 来源 → 注入的 answerer（webhook reply / run 续行）。
		if rec.Source == agentquestions.SourceLifecycle || pollQuestion(rec) {
			out["awaitingPickup"] = true
		} else if rec.Source == agentquestions.SourceConnector && d.o != nil && d.o.agentQuestionsAnswerer != nil {
			res, code := d.o.agentQuestionsAnswerer(r.Context(), settled, req.Answers, settled.AnswerText)
			out["connectorResume"] = map[string]any{"code": code, "response": res}
			if code >= 400 {
				out["resumeError"] = res["error"]
				_ = s.MarkResumed(callID, false, toString(res["error"]))
			} else {
				_ = s.MarkResumed(callID, true, "")
				out["resumed"] = true
			}
		}
		writeJSON(w, http.StatusOK, out)
	})

	// webhook 上报：agent CLI worker 把问询透出到人机协同（机械 token 闸——零交互头）。
	mux.HandleFunc("POST /v1/agent-questions/webhook", func(w http.ResponseWriter, r *http.Request) {
		s := store()
		if s == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "智能体提问面未装配（--questions-dir 缺席）"})
			return
		}
		if d.o.agentQuestionsToken != "" && !webhookTokenOK(r, d.o.agentQuestionsToken) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "webhook token 不匹配"})
			return
		}
		var req struct {
			Plan, Attempt, Pod, Target, Action string
			Preflight                          bool
			CallID                             string                    `json:"callId"`
			AgentSessionID                     string                    `json:"agentSessionId"`
			SessionID                          string                    `json:"sessionId"`
			Agent                              string                    `json:"agent"`
			Connector                          string                    `json:"connector"`
			Op                                 string                    `json:"op"`
			ResumeKey                          string                    `json:"resumeKey"`
			Run                                int64                     `json:"run"`
			Workflow                           string                    `json:"workflow"`
			Node                               string                    `json:"node"`
			Questions                          []agentquestions.Question `json:"questions"`
			ExpiresIn                          int                       `json:"expiresInMinutes"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 256<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "上报载荷不是合法 JSON"})
			return
		}
		callID := strings.TrimSpace(req.CallID)
		if callID == "" || strings.HasPrefix(callID, recoveryPrefix) || len(req.Questions) == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "callId 与 questions 均必填"})
			return
		}
		for _, question := range req.Questions {
			if strings.TrimSpace(question.ID) == "" || strings.TrimSpace(question.Question) == "" {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "每题必须带 id 与 question"})
				return
			}
		}
		rec := &agentquestions.Record{
			Plan: req.Plan, Attempt: req.Attempt, Pod: req.Pod, Target: req.Target, Action: req.Action, Preflight: req.Preflight,
			CallID: callID, Source: agentquestions.SourceConnector,
			AgentSessionID: strings.TrimSpace(req.AgentSessionID),
			SessionID:      strings.TrimSpace(req.SessionID), Agent: strings.TrimSpace(req.Agent),
			Connector: strings.TrimSpace(req.Connector), Op: strings.TrimSpace(req.Op),
			ResumeKey: strings.TrimSpace(req.ResumeKey), Run: req.Run,
			Workflow: strings.TrimSpace(req.Workflow), Node: strings.TrimSpace(req.Node),
			Questions: req.Questions, AskAt: time.Now().UnixMilli(),
		}
		if rec.Preflight && rec.Attempt != "" && (rec.Action == "" || rec.Target == "") {
			writeJSON(w, 400, map[string]string{"error": "权限请求需要操作和目标"})
			return
		}
		if !bindQuestionOrigin(d, rec) {
			writeJSON(w, 409, map[string]string{"error": "询问与当前运行或执行尝试不符"})
			return
		}
		// 来源机械分立：带 sessionId=core 会话链（sessionchat 续行）；否则=connector worker 链。
		if rec.SessionID != "" && rec.Attempt == "" {
			rec.Source = agentquestions.SourceSession
		}
		if req.ExpiresIn > 0 {
			rec.ExpiresAt = time.Now().Add(time.Duration(req.ExpiresIn) * time.Minute).UnixMilli()
		}
		if err := s.Put(rec); err != nil {
			log.Printf("[apiserver] agent-questions webhook 入库失败: %v", err)
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "上报入库失败"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "callId": callID,
			"answerPath": "/v1/agent-questions/" + callID + "/answer"})
	})

	// worker 轮询兜底：按 callId 拉答案批（webhook reply 的拉模式）。
	mux.HandleFunc("POST /v1/agent-questions/webhook/reply", func(w http.ResponseWriter, r *http.Request) {
		s := store()
		if s == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "智能体提问面未装配（--questions-dir 缺席）"})
			return
		}
		if d.o.agentQuestionsToken != "" && !webhookTokenOK(r, d.o.agentQuestionsToken) {
			writeJSON(w, http.StatusUnauthorized, map[string]any{"error": "webhook token 不匹配"})
			return
		}
		var req struct {
			CallID string `json:"callId"`
			Wait   bool   `json:"wait"`
			// WaitSeconds 轮询等待上限（webhook/POST 长 wait=防御 30s；0=立即返回）。
			WaitSeconds int `json:"waitSeconds"`
		}
		if err := json.NewDecoder(http.MaxBytesReader(w, r.Body, 64<<10)).Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "载荷不是合法 JSON"})
			return
		}
		callID := strings.TrimSpace(req.CallID)
		if callID == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "callId 必填"})
			return
		}
		reply := func(rec *agentquestions.Record) {
			if rec.Source == agentquestions.SourceConnector && rec.Attempt != "" && !bindQuestionOrigin(d, rec) {
				writeJSON(w, 409, map[string]string{"error": "原执行尝试已结束"})
				return
			}
			if pollQuestion(rec) && !rec.Resumed {
				if err := s.MarkResumed(callID, true, ""); err != nil {
					writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "无法记录答案领取"})
					return
				}
			}
			writeJSON(w, http.StatusOK, map[string]any{"ok": true, "settled": true,
				"answers": rec.Answers, "answerText": rec.AnswerText})
		}
		if rec := s.Get(callID); rec != nil && rec.Settled() {
			reply(rec)
			return
		}
		if req.Wait {
			secs := req.WaitSeconds
			if secs <= 0 || secs > 30 {
				secs = 30
			}
			ctx, cancel := context.WithTimeout(r.Context(), time.Duration(secs)*time.Second)
			defer cancel()
			rec, err := s.Wait(ctx, callID)
			if err == nil {
				reply(rec)
				return
			}
			writeJSON(w, http.StatusRequestTimeout, map[string]any{"ok": false, "error": err.Error()})
			return
		}
		writeJSON(w, http.StatusNotFound, map[string]any{"ok": false, "error": "尚未作答"})
	})
}

func webhookTokenOK(r *http.Request, token string) bool {
	if h := strings.TrimSpace(r.Header.Get("X-Agent-Question-Token")); cryptoSubtleEqual(h, token) {
		return true
	}
	if h := strings.TrimSpace(r.Header.Get("Authorization")); strings.HasPrefix(h, "Bearer ") && cryptoSubtleEqual(strings.TrimPrefix(h, "Bearer "), token) {
		return true
	}
	return cryptoSubtleEqual(strings.TrimSpace(r.URL.Query().Get("token")), token)
}

// cryptoSubtleEqual 恒时比较（机械 token 闸——短 token 场景即 crypto/subtle 语义）。
func cryptoSubtleEqual(a, b string) bool {
	if len(a) != len(b) {
		return false
	}
	var v byte
	for i := 0; i < len(a); i++ {
		v |= a[i] ^ b[i]
	}
	return v == 0
}

func toString(v any) string {
	s, _ := v.(string)
	return s
}

// An exact per-call polling key opts a connector into pull delivery.
// Recording the answer must not launch a second, push-based continuation.
func pollQuestion(rec *agentquestions.Record) bool {
	return rec.Source == agentquestions.SourceConnector && rec.CallID != "" && rec.ResumeKey == "poll:"+rec.CallID
}
