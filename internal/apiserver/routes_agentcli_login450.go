// routes_agentcli_login450.go —— openai CLI 登录引导态读/写面（#450 G1：codex OAuth 授权
// 的 chat 引导与 API-key 代录）。
//
//	GET  /v1/workflows/runs/{run}/agent-cli-login   引导态投影（纯读——chat 屏轮询）：
//	    {active, kind, hint, loginUrl, secretRef, startedAt}
//	    loginUrl=OAuth 自行完成路（浏览器回调完成，路径①）；secretRef 空=代录面缺席
//	    （装配层未注入探活锚——人工面缺口诚实词形，不冒充可代录）。
//	POST /v1/workflows/runs/{run}/agent-cli-login   API-key 代录（路径②；--allow-apply 门控）：
//	    请求 {apiKey}（或 {secretName}——已按既有 POST /v1/secrets 自落值的引用式复用）。
//	    通路：apiKey→secretstore 落值（受理即吞值，回执零值）→固定 argv 执行 `codex login`
//	    （stdin 传递不进 argv 进程表，零 shell 拼接）→探活复核转绿→清引导态+run 复位
//	    running（下拍 advance 重新拉起同节点续行）。任何一步失败=显式错误回执（引导态保持，
//	    不静默冒充已登录——#299 不空等口径）。回执零 key 零回显。
//
// 代录执行面（loginFunc/探针 probe）由装配层经 WithAgentCLILoginRecorder 注入；缺席=503
// （代录面未装配——诚实缺口，路径①仍可用）。写面走统一 token 闸（POST 方法判别），无白名单。
package apiserver

import (
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// registerAgentCLILoginRoutes 登录引导态两路由（runs face 可选能力断言——RunTitleFace 同代际口径）。
func registerAgentCLILoginRoutes(d *deps, mux *http.ServeMux) {
	// GET /v1/workflows/runs/{run}/agent-cli-login —— 引导态投影（纯读）。
	mux.HandleFunc("GET /v1/workflows/runs/{run}/agent-cli-login", func(w http.ResponseWriter, r *http.Request) {
		probeFace, ok := d.runs.(workflow.AgentCLILoginGuideFace)
		if !ok {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "登录引导读面未接线（旧投影面缺席——代际判别器）"})
			return
		}
		runID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("run")), 10, 64)
		if err != nil || runID <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "run 序号必须是正整数"})
			return
		}
		g, found := probeFace.AgentCLILoginGuide(runID)
		if !found {
			writeJSON(w, http.StatusOK, map[string]any{"active": false, "run": runID})
			return
		}
		loginURL, secretRef := "", ""
		if g.AuthTerminal != nil {
			loginURL = g.AuthTerminal.URL
		}
		for _, gap := range g.Gaps {
			if strings.TrimSpace(gap.SecretRef) != "" {
				secretRef = gap.SecretRef
				break
			}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"active": true, "run": runID, "kind": g.Kind, "hint": g.Hint,
			"loginUrl": loginURL, "secretRef": secretRef, "startedAt": g.Since,
		})
	})

	// POST /v1/workflows/runs/{run}/agent-cli-login —— API-key 代录（路径②）。
	mux.HandleFunc("POST /v1/workflows/runs/{run}/agent-cli-login", func(w http.ResponseWriter, r *http.Request) {
		recorder, ok := d.runs.(workflow.AgentCLIKeyRecorder)
		if !ok || d.o.cliLogin == nil {
			writeJSON(w, http.StatusMethodNotAllowed, map[string]any{"error": "API-key 代录面未装配（WithAgentCLILoginRecorder 缺席——路径①点登录 URL 仍可用）"})
			return
		}
		runID, err := strconv.ParseInt(strings.TrimSpace(r.PathValue("run")), 10, 64)
		if err != nil || runID <= 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "run 序号必须是正整数"})
			return
		}
		var body struct {
			APIKey     string `json:"apiKey"`
			SecretName string `json:"secretName"`
		}
		if err := json.NewDecoder(io.LimitReader(r.Body, 64<<10)).Decode(&body); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": fmt.Sprintf("请求体不可解析（JSON {apiKey} 或 {secretName}）: %v", err)})
			return
		}
		apiKey := strings.TrimSpace(body.APIKey)
		name := strings.TrimSpace(body.SecretName)
		if apiKey == "" && name == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "apiKey 必填（或已落值的 secretName 引用式复用）"})
			return
		}
		// 秘密落值（受理即吞值）：显式 secretName 走引用式复用（值已在 secretstore——
		// 零重复落值）；apiKey 走代录专用固定名（与引导态 gap.SecretRef 同锚——probe/
		// login 四面同源，动态名会与探活锚错配导致代录恒失败）。
		secretRef := "secret:" + workflow.AgentCLIKeySecretName
		if name != "" {
			secretRef = "secret:" + name
		} else if err := d.o.cliLogin.SetSecret(workflow.AgentCLIKeySecretName, apiKey); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "key 落值失败（引导态保持）: " + err.Error()})
			return
		}
		// 代录（引擎面 AgentCLIKeyRecord：探活→codex login→探活复核→清引导态+复位 running）。
		// 回执零 key 零 secret 值回显（受理即吞值红线）。loginFunc 接 secretRef——装配层
		// 引用式取值 codex login（stdin），引擎/HTTP 面都不见明文。
		okDone, err := recorder.AgentCLIKeyRecord(runID, secretRef, d.o.cliLogin.Probe, d.o.cliLogin.Login)
		if err != nil || !okDone {
			reason := "代录未完成（探活未转绿）——引导态保持"
			if err != nil {
				reason = err.Error()
			}
			writeJSON(w, http.StatusConflict, map[string]any{"error": reason, "active": true, "run": runID})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{"ok": true, "run": runID, "resumed": true})
	})
}
