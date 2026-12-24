// connector_questions.go —— ConnectOps Agent 来源答案投递器（人机协同闭环第三段）。
//
// 2026-12-17 用户令「ConnectOps 到 agent 的 interface 以及各 Ops 要实现满足 webhook 或
// 其他方式把询问弄出来，然后我回答后让 session 继续」的 cored 侧落地：
//   - worker 侧经 `*-waiting-input` op（connectors/agentcli/session.mjs）把问询 POST 到
//     /v1/agent-questions/webhook（机械 token 闸）——问题进入人机协同；
//   - 人作答后本 answerer 调 `*-reply` op 长轮询回灌（POST /v1/agent-questions/webhook/reply
//     已 settled 即返 answers）——worker 拿到答案继续会话；
//   - defaultOpenBrowser=true 的连接器在人机协同页额外亮「打开终端」入口（前端按
//     terminalRoute 直连 GET /v1/agent-terminal/{run}/{name} WebSocket）。
//
// 本文件只做「投递编排 + 账面回写」：真正 CLI 调用经既有 connectors 通道装配（binary+op），
// 凭据零明文——reply 分支不需要 auth/runtime image。
package main

import (
	"bytes"
	"context"
	"encoding/json"
	"fmt"
	"log"
	"net/http"
	"os/exec"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/agentquestions"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// assembledDocsRepo main.go 装配后回填的文档库引用（ConnectorOps binary 现读源）。
var assembledDocsRepo repository.Repository

// assembledQuestionsStore MarkResumed 回写目标（main.go 装配后回填；nil=面缺席）。
var assembledQuestionsStore *agentquestions.Store

// connectorQuestionAnswerer 实现 apiserver.AnswerPostFunc：把格式化答案经 CLI
// `<binary> <backend>-reply --payload-file -` 投回 worker（拉模式已 settled 即返）。
// 返回 (res, httpCode)——200=投递成功；4xx/5xx=失败形态（账面 MarkResumed false）。
func connectorQuestionAnswerer(ctx context.Context, rec *agentquestions.Record, answers []agentquestions.AnswerItem, text string) (map[string]any, int) {
	if rec == nil {
		return map[string]any{"error": "提问账缺席"}, http.StatusBadRequest
	}
	if rec.Connector == "" || rec.ResumeKey == "" {
		return map[string]any{"error": "缺 connector/resumeKey——无法回灌 worker（只能走终端续行）", "terminalOnly": true}, http.StatusUnprocessableEntity
	}
	payload, _ := json.Marshal(map[string]any{
		"callId": rec.CallID, "answers": answers, "wait": true, "waitSeconds": 10,
	})
	backend := connectorBackendOf(rec.Connector)
	if backend == "" {
		return map[string]any{"error": "connector 形态无法解析 backend（connectops-agent-<backend>）"}, http.StatusUnprocessableEntity
	}
	out, err := invokeConnectorQuestionReply(ctx, rec.Connector, backend+"-reply", payload)
	if err != nil {
		log.Printf("[agent-questions] reply 投递失败 call=%s connector=%s: %v", rec.CallID, rec.Connector, err)
		return map[string]any{"error": "reply 投递失败：" + err.Error()}, http.StatusBadGateway
	}
	var result struct {
		OK      bool           `json:"ok"`
		Result  map[string]any `json:"result,omitempty"`
		Error   string         `json:"error,omitempty"`
		Pending bool           `json:"pending,omitempty"`
	}
	if err := json.Unmarshal(out, &result); err != nil {
		// 非 JSON 信封=CLI 版本旧（不含 reply 分支）——诚实失败形态，不假装已续行。
		return map[string]any{"error": "worker reply 回执不可解析（CLI 版本不含问询通路？）"}, http.StatusBadGateway
	}
	if result.Pending {
		markConnectorResumed(assembledQuestionsStore, rec.CallID, false, "worker 侧未等到答案（pending）——可稍后重试或走终端续行")
		return map[string]any{"error": "worker 侧未等到答案（pending）"}, http.StatusGatewayTimeout
	}
	if !result.OK {
		msg := result.Error
		if msg == "" {
			msg = "worker 侧 reply 返回失败"
		}
		return map[string]any{"error": msg}, http.StatusBadGateway
	}
	return map[string]any{"ok": true, "worker": result.Result}, http.StatusOK
}

// connectorBackendOf connectops-agent-<backend> → backend（其余形态=空串不可投递）。
func connectorBackendOf(connector string) string {
	name := strings.TrimSpace(connector)
	if rest, ok := strings.CutPrefix(name, "connectops-agent-"); ok && rest != "" &&
		!strings.ContainsAny(rest, "/ ") {
		return rest
	}
	return ""
}

// invokeConnectorQuestionReply 一次 CLI reply 调用（binary 从 ConnectorOps spec.config.binary 现读；
// repo 满足 Get 即可，凭据零涉足——reply 分支不需要 auth/runtime）。
func invokeConnectorQuestionReply(ctx context.Context, connector, op string, payload []byte) ([]byte, error) {
	repo := assembledDocsRepo
	if repo == nil {
		return nil, fmt.Errorf("文档库缺席（--docs 未装配）——reply 通路不可用")
	}
	obj, err := repo.Get(ctx, schemelib.KindConnectorOps, "global", strings.TrimSpace(connector))
	if err != nil || obj == nil {
		return nil, fmt.Errorf("ConnectorOps/global/%s 不可读", connector)
	}
	var decl schemelib.QuestionConnector
	if err := yaml.Unmarshal(obj.Content, &decl); err != nil {
		return nil, fmt.Errorf("ConnectorOps 声明解析失败: %w", err)
	}
	binary := strings.TrimSpace(decl.Spec.Config.Binary)
	if binary == "" {
		return nil, fmt.Errorf("ConnectorOps 缺 spec.config.binary")
	}
	runtime, err := json.Marshal(map[string]string{schemelib.QuestionConnectorConfigFieldQuestionsWebhook: decl.Spec.Config.QuestionsWebhook})
	if err != nil {
		return nil, err
	}
	env, err := json.Marshal(map[string]json.RawMessage{
		"runtime": runtime,
		"op":      jsonRaw(op),
		"payload": payload,
	})
	if err != nil {
		return nil, err
	}
	cctx, cancel := context.WithTimeout(ctx, 15*time.Second)
	defer cancel()
	cmd := exec.CommandContext(cctx, binary, op, "--payload-file", "-")
	cmd.Stdin = bytes.NewReader(env)
	var stdout bytes.Buffer
	cmd.Stdout = &stdout
	if err := cmd.Run(); err != nil {
		return nil, fmt.Errorf("cli %s/%s: %w", binary, op, err)
	}
	out := bytes.TrimSpace(stdout.Bytes())
	if len(out) == 0 || len(out) > 1<<20 {
		return nil, fmt.Errorf("cli %s/%s 回执空或超限", binary, op)
	}
	return out, nil
}

func jsonRaw(s string) json.RawMessage {
	b, _ := json.Marshal(s)
	return b
}

// markConnectorResumed 失败续行的账面回写（成功路径由 routes_agent_questions.go 统一写）。
func markConnectorResumed(store *agentquestions.Store, callID string, resumed bool, msg string) {
	if store == nil {
		return
	}
	if err := store.MarkResumed(callID, resumed, msg); err != nil {
		log.Printf("[agent-questions] MarkResumed 失败 call=%s: %v", callID, err)
	}
}
