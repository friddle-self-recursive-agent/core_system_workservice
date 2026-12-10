// connectops_face.go —— POST /v1/connectops/{name}/{op} ops 调试面。
//
// 分发通路现状（R-ENG-3 / R-TYPE-3）：正式通路=workflow Verify 接线（dev-delivery Verifying
// 相位硬 gate 经 ConnectorOps 调 connectops-code-audit 的 audit/findings），待 workflow 侧
// 接入；本路由=通路建成前的最小调试暴露面（JSON body，subject 记录审计行）。只读语义由
// 实现侧契约保证（connectops-code-audit 只读不写；其他实现接入时随其自身契约），路由层
// 不做即兴写动作。
//
// 权限门（G-03 fail-closed，权限门契约 subject 三段必须 check）：subject 解析后先过权限
// 判定再 Invoke——资源域=ops/<name> × 动作=call（permission.md §1 资源域词形 {scope:
// "ops/onedev-ci", actions: [call]}；Role 对象按 ops/<name> 授权 call）。装配未注入权限
// 系统=零值系统（空授权面——仅 DefaultAdmin 字面量兜底；进程级本地信任不兜底 HTTP 匿名
// 请求，与 apply 写面同口径）；无效/无权 subject → 403，Invoke 不达（先拒后调）。
//
// 错误码：connector 未注册=404；op 不在声明集=400；params 不可解析=400；subject 无效/
// 无权=403（fail-closed）；op 执行失败=502（ErrNoAudit=404——回查未命中与执行失败分立）；
// 成功=200 透传实现侧 JSON 结果。
package apiserver

import (
	"encoding/json"
	"errors"
	"io"
	"log"
	"net/http"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/codeaudit"
	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors/magpie"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/metricsystem"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// connectopsBodyMax 调试面请求体上限（1MiB——audit params 体量：target+checks/ruleChecks 投影）。
const connectopsBodyMax = 1 << 20

// connectops 资源域词形（permission.md §1 资源域：{scope: "ops/<name>", actions: [call]}
// ——Role.Holds 资源域形态精确比对，与 events publish 域分立同范式：ops call 权限不产生
// 对象 write，对象 write 不产生 ops call）。
const (
	connectOpsDomainPrefix = "ops/"
	connectOpsActionCall   = "call"
)

// WithPerm 注入权限系统（G-03 connectops 权限门判定权威；装配层与 eventpub.Publisher/apply
// 写面共用同一 *permission.System——同一代权威快照，判定依据可追。nil=零值系统 fail-closed：
// 仅 subject 断言 role/global/admin 字面量可过，Role 对象授权面缺席）。
func WithPerm(s *permission.System) Option {
	return func(o *options) { o.perm = s }
}

// WithPermissionMode 注入 agent 权限模式四态配置（#456 / permission.md 规则 6）。
// mode 词表 auto|pass|deny|ask（非法回落 auto），authLevel 1..5（非法回落 1）。
// 缺省未注入（mode=""）=既有 role 判定零翻转；注入后 ops 调用点按 CheckMode 四态判定。
func WithPermissionMode(mode string, authLevel int) Option {
	return func(o *options) { o.permMode, o.authLevel = mode, authLevel }
}

// WithFenceScope 注入 workflow 围栏 scope 解析面（#458 规则 24——connectops/ghissues 两段
// 判定挂收敛过滤；nil=解析缺席=无围栏零翻转）。解析返回 (scope, ok)：ok=false=该 workflow
// 无围栏面（对象缺席/解析缺口——不静默收窄，缺口可见口径与 enabled 判定同范式）。
func WithFenceScope(f func(wf string) (string, bool)) Option {
	return func(o *options) { o.fenceScopeResolver = f }
}

// fenceScopeOf ①段判定面的围栏 scope 解析（resolver 缺席/未命中=无围栏面——按主体自身
// role 判定，不收窄）。
func (o *options) fenceScopeOf(wf string) (string, bool) {
	if o.fenceScopeResolver == nil || strings.TrimSpace(wf) == "" {
		return "", false
	}
	return o.fenceScopeResolver(wf)
}

// codeAuditFindingsLister 只读 findings 投影口面（*codeaudit.Connector 满足）。
type codeAuditFindingsLister interface {
	ListRecent() []codeaudit.Result
}

// codeAuditSnapshotPayload 代码审核只读投影载荷（V-18：GET /v1/code-audit/findings 与
// /v1/snapshot 共用零双源；驱动未注册=nil 诚实缺席）。
func codeAuditSnapshotPayload() map[string]any {
	c, ok := connectors.LookupOpsConnector(codeaudit.TypeName)
	if !ok {
		return nil
	}
	lister, ok := c.(codeAuditFindingsLister)
	if !ok {
		return nil
	}
	audits := lister.ListRecent()
	if audits == nil {
		audits = []codeaudit.Result{}
	}
	return map[string]any{
		"count":  len(audits),
		"audits": audits,
		"source": codeaudit.TypeName,
	}
}

// registerConnectOpsRoutes ops 调试面与代码审核只读投影路由注册（server.go New 尾段装配；
// POST 调试面 subject 权限门 fail-closed；GET /v1/code-audit/findings 为只读投影零写面）。
// o 携 fenceScopeResolver（#458）：请求头/体声明所在 workflow 时，ops call 判定过
// workflow scope 收敛（agent.role ∩ workflow.scope——越 scope 条目不参与，注记可见）。
func registerConnectOpsRoutes(mux *http.ServeMux, perm *permission.System, o *options) {
	// GET /v1/connectops/magpie/metric-query —— issue #255 指标读面（window/groupBy 查询参数；
	// 只读零写，不走 POST 调试面的权限门——与 /v1/usage 同属读面）。
	mux.HandleFunc("GET /v1/connectops/magpie/metric-query", func(w http.ResponseWriter, r *http.Request) {
		params := map[string]string{
			"window":  strings.TrimSpace(r.URL.Query().Get("window")),
			"groupBy": strings.TrimSpace(r.URL.Query().Get("groupBy")),
			"scope":   strings.TrimSpace(r.URL.Query().Get("scope")),
		}
		if params["groupBy"] == "" {
			params["groupBy"] = strings.TrimSpace(r.URL.Query().Get("group_by"))
		}
		c, ok := connectors.LookupOpsConnector(magpie.TypeName)
		if !ok {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "connectops-magpie 未装配（驱动未注册）"})
			return
		}
		raw, err := json.Marshal(params)
		if err != nil {
			writeJSON(w, http.StatusInternalServerError, map[string]any{"error": "params 编码失败: " + err.Error()})
			return
		}
		out, err := c.Invoke(r.Context(), "metric-query", raw)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "metric-query 失败: " + err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, json.RawMessage(out))
	})
	// GET /v1/connectops/magpie/health —— 网关存活与版本（只读；版本缺席不回填）。
	mux.HandleFunc("GET /v1/connectops/magpie/health", func(w http.ResponseWriter, r *http.Request) {
		c, ok := connectors.LookupOpsConnector(magpie.TypeName)
		if !ok {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "connectops-magpie 未装配（驱动未注册）"})
			return
		}
		out, err := c.Invoke(r.Context(), "health", nil)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "health 失败: " + err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, json.RawMessage(out))
	})
	// GET /v1/metric-system —— llm-metric-system / magpie-metric-system-instance 声明读面
	// （页面据此建实例/一键安装；声明不合法=503 显式缺口）。
	mux.HandleFunc("GET /v1/metric-system", func(w http.ResponseWriter, _ *http.Request) {
		view, err := metricsystem.View()
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "llm-metric-system 声明准入失败: " + err.Error()})
			return
		}
		writeJSON(w, http.StatusOK, view)
	})
	mux.HandleFunc("GET /v1/code-audit/findings", func(w http.ResponseWriter, _ *http.Request) {
		p := codeAuditSnapshotPayload()
		if p == nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": "connectops-code-audit 只读投影未装配（驱动未注册）"})
			return
		}
		writeJSON(w, http.StatusOK, p)
	})
	mux.HandleFunc("POST /v1/connectops/{name}/{op}", func(w http.ResponseWriter, r *http.Request) {
		name, op := r.PathValue("name"), r.PathValue("op")
		// issue #255：/v1/connectops/magpie/* 是 connectops-magpie 的短名路由别名
		// （读面/写面共用同一 canonical 名做注册表查找与权限域判定）。
		canonical := name
		if name == magpie.Alias {
			canonical = magpie.TypeName
		}
		c, ok := connectors.LookupOpsConnector(canonical)
		if !ok {
			writeJSON(w, http.StatusNotFound, map[string]any{"error": "connectops " + name + " 未注册（驱动包未导入/装配缺席）"})
			return
		}
		if !connectors.HasOp(c, op) {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "op " + op + " 不在 " + name + " 声明集 " + fmtOps(c.Ops())})
			return
		}
		body, err := io.ReadAll(io.LimitReader(r.Body, connectopsBodyMax+1))
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体读取失败: " + err.Error()})
			return
		}
		if len(body) > connectopsBodyMax {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体超上限（1MiB）"})
			return
		}
		// 信封拆封：subject 记录审计（v0.9 请求级主体同款投影——subject 字段优先，
		// 缺席回退 X-Core-Subject 头）；其余字段=op params 原样透传（契约归实现侧）。
		var envelope map[string]json.RawMessage
		if len(body) > 0 {
			if err := json.Unmarshal(body, &envelope); err != nil {
				writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不可解析: " + err.Error()})
				return
			}
		}
		var subj *subjectRequest
		if raw, has := envelope["subject"]; has {
			var s subjectRequest
			if err := json.Unmarshal(raw, &s); err == nil {
				subj = &s
			}
			delete(envelope, "subject")
		}
		subject := subjectFrom(r, subj)
		// 权限门（G-03 fail-closed——先拒后调）：subject 三段必须 check 才可 Invoke。判定方
		// ByRole=请求级主体 role 表查表（permission.md §4 b 路，events 发布面同款）；域=ops/<name>
		// 资源域精确比对 × 动作=call。装配未注入权限系统=零值系统（空授权面——匿名/无权一律
		// 403，DefaultAdmin 字面量是最低保障；宁拒不降级）。
		sys := perm
		if sys == nil {
			sys = &permission.System{}
		}
		// ①段判定（#458 起=查表 ∩ workflow 围栏收敛）：请求携带 workflow 词形（subject.workflow
		// 头/体词形——节点 agent 随执行链声明）时，agent.role ∩ workflow.scope 收敛后再判 call；
		// 越 scope 条目不参与判定=403 注记可查（不静默）；无围栏面=既有判定零翻转。
		callScope := connectOpsDomainPrefix + canonical
		fenced := *subject
		fenceScope, hasFence := o.fenceScopeOf(fenced.Workflow)

		// #456 四态判定入口（permission.md 规则 6）：显式注入 mode/authLevel 时，ops 调用点
		// 先按 CheckMode 判定——pass 跳过 role 查表直接放行；deny 全拒；ask/auto 高敏动作
		// 产 ApprovalNeeded 词形并复用 GrantStore 记忆键（同 workflow 同动作已批且未过期=放行）。
		// 缺省未注入=既有 role/fence 判定零翻转。判定行含 mode/authLevel/结论（规则 3 留痕）。
		modeGateActive := false
		if o.permMode != "" {
			mode, mok := permission.ParseMode(o.permMode)
			if !mok {
				mode = permission.DefaultMode
			}
			al, aok := permission.ParseAuthLevel(o.authLevel)
			if !aok {
				al = permission.DefaultAuthLevel
			}
			verdict := sys.CheckMode(fenced, callScope, connectOpsActionCall, permission.ByRole, mode, al)
			log.Printf("permission verdict subject=%s scope=%s action=%s %s", fenced.ID(), callScope, connectOpsActionCall, verdict.AuditLine())
			if verdict.NeedApproval {
				authorized := false
				if o.grants != nil && strings.TrimSpace(fenced.Workflow) != "" {
					authorized, _ = o.grants.Check(fenced.Workflow, "connectops:"+canonical, 0)
				}
				if !authorized {
					writeJSON(w, http.StatusConflict, map[string]any{
						"error": "权限模式判定需人审批（ApprovalNeeded）", "needApproval": true,
						"mode": string(mode), "authLevel": al, "verdict": verdict.Reason,
					})
					return
				}
				modeGateActive = true // 已批准：本次放行
			} else if !verdict.Allow {
				writeJSON(w, http.StatusForbidden, map[string]any{
					"error": "connectops 权限拒绝（fail-closed）: " + verdict.Reason,
					"mode":  string(mode), "authLevel": al,
				})
				return
			} else if mode != permission.ModeAuto {
				modeGateActive = true // pass / ask 低敏：跳过 role 查表
			}
			// auto 低敏未升级：继续走既有 role/fence 判定（既有语义零翻转）。
		}

		if !modeGateActive {
			if hasFence {
				fr := sys.CheckFenced(fenced, fenceScope, callScope, connectOpsActionCall, permission.ByRole)
				if !fr.Admitted {
					note := map[string]any{"error": "connectops 权限拒绝（fail-closed）: agent.role ∩ workflow.scope 收敛后无命中条目", "fence": map[string]any{"workflow": fenced.Workflow, "scope": fenceScope, "domain": fr.Domain, "fencedOff": fr.FencedOff, "note": workflow.FenceNote(fenced.Workflow, fenceScope)}}
					if fr.FencedOff > 0 {
						writeJSON(w, http.StatusForbidden, note)
						return
					}
					writeJSON(w, http.StatusForbidden, map[string]any{"error": "connectops 权限拒绝（fail-closed）: " + sys.Check(fenced, callScope, connectOpsActionCall, permission.ByRole).Error()})
					return
				}
			} else if err := sys.Check(fenced, callScope, connectOpsActionCall, permission.ByRole); err != nil {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": "connectops 权限拒绝（fail-closed）: " + err.Error()})
				return
			}
		}
		params, err := json.Marshal(envelope)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "params 编码失败: " + err.Error()})
			return
		}
		result, err := c.Invoke(r.Context(), op, params)
		if err != nil {
			if errors.Is(err, codeaudit.ErrNoAudit) {
				writeJSON(w, http.StatusNotFound, map[string]any{"error": err.Error()})
				return
			}
			// issue #255：写面关闭=403（词形可见，不静默降级）；安装失败=502 且带步骤/回滚记录。
			if errors.Is(err, magpie.ErrWriteDisabled) {
				writeJSON(w, http.StatusForbidden, map[string]any{"error": err.Error(), "code": "write-disabled"})
				return
			}
			var ie *magpie.InstallError
			if errors.As(err, &ie) {
				writeJSON(w, http.StatusBadGateway, map[string]any{"error": err.Error(), "install": ie.Result})
				return
			}
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "op 执行失败: " + err.Error()})
			return
		}
		// 审计留痕：subject+op 结构化行（调试面 stderr；正式审计=workflow Verify 接线走
		// apply_log/VerifyDoc/Event 链——rule-verification.md 生命周期第 4 步口径）。
		log.Printf("apiserver: connectops %s/%s subject.user=%q bytes=%d", canonical, op, subject.User, len(result))
		writeJSON(w, http.StatusOK, json.RawMessage(result))
	})
}

// fmtOps op 集展示串（错误提示用；字典序保持实现侧声明顺序）。
func fmtOps(ops []string) string {
	out := "["
	for i, o := range ops {
		if i > 0 {
			out += " "
		}
		out += o
	}
	return out + "]"
}
