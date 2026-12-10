// ghissues_face.go —— gh 议题展示读面（issue #213：console gh issue 展示消费接口）。
//
// 设计口径（R-ENG-11 解耦）：console 只消费 ConnectorOps/global/connectops-gh 的
// issue-display 规范化词形 {number,title,state,body,url,labels,author,updatedAt}，
// 不直连 GitHub REST/gh 私有字段（html_url/user.login/updated_at 等）。读面 GET 恒开
// （与 /v1/code-audit/findings 同族：只读投影、零写面）；评论回写走 issue-comment，
// 与 POST /v1/connectops/{name}/{op} 同一权限门（ops/connectops-gh × call，fail-closed）。
//
// 数据通路：cored 不 import 连接器仓——经 connectors.LookupOpsConnector("connectops-gh")
// 取注册表实现；连接器缺席/op 未声明=503 显式缺口（不降级 REST、不编造空议题）。
package apiserver

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"regexp"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/permission"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

const (
	// ghIssueConnectorName gh 议题数据面连接器（与 ConnectorOps/global/connectops-gh 同名）。
	ghIssueConnectorName = "connectops-gh"
	// ghIssueDisplayOp 展示投影 op（契约=Interface/builtin/connector/gh-issue）。
	ghIssueDisplayOp = "issue-display"
	// ghIssueCommentOp 回评 op（写面）。
	ghIssueCommentOp = "issue-comment"
	// ghIssueDefaultRepo 缺省议题仓（用户视角默认看工作服务仓自身议题）。
	ghIssueDefaultRepo = "core_system_workservice"
	// ghIssueListDefaultLimit / ghIssueListMaxLimit 与 gh-issue 契约同口径
	// （limit 缺省 20 上限 100——连接器侧同值收敛，双闸防拖库）。
	ghIssueListDefaultLimit = 20
	ghIssueListMaxLimit     = 100
	// ghIssueCommentBodyMax 评论体上限（GitHub 评论上限 65536 字节）。
	ghIssueCommentBodyMax = 64 << 10
	// ghIssueOpTimeout 单次数据面时限（cli 通道无自超时——到点取消=显式失败，
	// 不让浏览器请求永久 pending）。
	ghIssueOpTimeout = 25 * time.Second
)

// ghIssueConnector 取 connectops-gh 实现（注册表契约；零 cored→连接器仓 import）。
func ghIssueConnector() (connectors.OpsConnector, error) {
	c, ok := connectors.LookupOpsConnector(ghIssueConnectorName)
	if !ok {
		return nil, fmt.Errorf("connectops-gh 未注册（驱动包未导入/装配缺席）")
	}
	return c, nil
}

// ghRepoPartRE GitHub owner/repo 段白名单（字母数字/下划线/点/中划线；拒绝 ../ 路径
// 注入与空白——repo 参数只进 /repos/{owner}/{repo}/... 路径段）。
var ghRepoPartRE = regexp.MustCompile(`^[A-Za-z0-9_.-]+$`)

// ghIssueParams repo 词形解析：支持 owner/repo 或裸 repo（owner 由连接器 config.owner
// 注入）；两段均非空才收，缺省/畸形=显式 400（不猜仓名）。
func ghIssueParams(repo string) (map[string]any, error) {
	repo = strings.TrimSpace(repo)
	if repo == "" {
		return nil, fmt.Errorf("repo 必填（owner/repo 或 repo；owner 可由连接器 config.owner 注入）")
	}
	p := map[string]any{}
	if i := strings.Index(repo, "/"); i >= 0 {
		owner, name := strings.TrimSpace(repo[:i]), strings.TrimSpace(repo[i+1:])
		if !ghRepoPartRE.MatchString(owner) || !ghRepoPartRE.MatchString(name) || owner == "." || owner == ".." || name == "." || name == ".." {
			return nil, fmt.Errorf("repo 词形非法: %s（应为 owner/repo 或 repo）", repo)
		}
		p["owner"], p["repo"] = owner, name
		return p, nil
	}
	if !ghRepoPartRE.MatchString(repo) || repo == "." || repo == ".." {
		return nil, fmt.Errorf("repo 词形非法: %s（应为 owner/repo 或 repo）", repo)
	}
	p["repo"] = repo
	return p, nil
}

// ghIssueInvoke 经注册表实现执行一次 op（带单拍时限；op 声明集前置校验由调用方做）。
func ghIssueInvoke(ctx context.Context, c connectors.OpsConnector, op string, params map[string]any) ([]byte, error) {
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("params 编码失败: %w", err)
	}
	ctx, cancel := context.WithTimeout(ctx, ghIssueOpTimeout)
	defer cancel()
	return c.Invoke(ctx, op, raw)
}

// ghIssueNumber 路径席位解析（正整数；非法=0 由调用方 400，不把 0 当合法 issue 号）。
func ghIssueNumber(raw string) int {
	n, err := strconv.Atoi(strings.TrimSpace(raw))
	if err != nil || n <= 0 {
		return 0
	}
	return n
}

// registerGHIssueRoutes gh 议题展示读面 + 回评写面注册。
//
//	GET  /v1/gh/issues?repo=&limit=            list（issue-display 列表态，数组）
//	GET  /v1/gh/issues/{number}?repo=          detail（issue-display 单条态，对象）
//	POST /v1/gh/issues/{number}/comments       comment（issue-comment；权限门 fail-closed）
//
// 读面恒开（只读投影）；回评写面随 perm 注入判定（零值系统仅 DefaultAdmin 字面量可过）。
func registerGHIssueRoutes(mux *http.ServeMux, perm *permission.System, o *options) {
	mux.HandleFunc("GET /v1/gh/issues", func(w http.ResponseWriter, r *http.Request) {
		repo := r.URL.Query().Get("repo")
		if strings.TrimSpace(repo) == "" {
			repo = ghIssueDefaultRepo
		}
		params, err := ghIssueParams(repo)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		limit := atoiDefault(r.URL.Query().Get("limit"), ghIssueListDefaultLimit)
		if limit <= 0 {
			limit = ghIssueListDefaultLimit
		}
		if limit > ghIssueListMaxLimit {
			limit = ghIssueListMaxLimit
		}
		params["limit"] = limit

		c, err := ghIssueConnector()
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
			return
		}
		if !connectors.HasOp(c, ghIssueDisplayOp) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "connectops-gh 未声明 " + ghIssueDisplayOp + "（gh-issue 契约实现缺口——展示面不直连 gh 私有字段）",
			})
			return
		}
		raw, err := ghIssueInvoke(r.Context(), c, ghIssueDisplayOp, params)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "issue-display 调用失败: " + err.Error()})
			return
		}
		var issues []json.RawMessage
		if len(strings.TrimSpace(string(raw))) > 0 {
			if err := json.Unmarshal(raw, &issues); err != nil {
				writeJSON(w, http.StatusBadGateway, map[string]any{"error": "issue-display 列表回执不可解析（应为规范化数组）: " + err.Error()})
				return
			}
		}
		if issues == nil {
			issues = []json.RawMessage{}
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"repo":   repo,
			"limit":  limit,
			"count":  len(issues),
			"issues": issues,
			"source": ghIssueConnectorName + "/" + ghIssueDisplayOp,
		})
	})

	mux.HandleFunc("GET /v1/gh/issues/{number}", func(w http.ResponseWriter, r *http.Request) {
		number := ghIssueNumber(r.PathValue("number"))
		if number == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "issue number 须为正整数"})
			return
		}
		repo := r.URL.Query().Get("repo")
		if strings.TrimSpace(repo) == "" {
			repo = ghIssueDefaultRepo
		}
		params, err := ghIssueParams(repo)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}
		params["number"] = number

		c, err := ghIssueConnector()
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
			return
		}
		if !connectors.HasOp(c, ghIssueDisplayOp) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "connectops-gh 未声明 " + ghIssueDisplayOp + "（gh-issue 契约实现缺口——展示面不直连 gh 私有字段）",
			})
			return
		}
		raw, err := ghIssueInvoke(r.Context(), c, ghIssueDisplayOp, params)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "issue-display 调用失败: " + err.Error()})
			return
		}
		if !json.Valid(raw) {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "issue-display 单条回执不可解析（应为规范化对象）"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"repo":   repo,
			"issue":  json.RawMessage(raw),
			"source": ghIssueConnectorName + "/" + ghIssueDisplayOp,
		})
	})

	mux.HandleFunc("POST /v1/gh/issues/{number}/comments", func(w http.ResponseWriter, r *http.Request) {
		number := ghIssueNumber(r.PathValue("number"))
		if number == 0 {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "issue number 须为正整数"})
			return
		}
		var req struct {
			Repo    string          `json:"repo"`
			Body    string          `json:"body"`
			Subject *subjectRequest `json:"subject"`
		}
		dec := json.NewDecoder(io.LimitReader(r.Body, ghIssueCommentBodyMax+1))
		if err := dec.Decode(&req); err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "请求体不可解析: " + err.Error()})
			return
		}
		commentBody := strings.TrimSpace(req.Body)
		if commentBody == "" {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": "评论正文必填（body 不得为空）"})
			return
		}
		params, err := ghIssueParams(req.Repo)
		if err != nil {
			writeJSON(w, http.StatusBadRequest, map[string]any{"error": err.Error()})
			return
		}

		// 权限门（G-03 fail-closed）：与 ops 调试面同域同动作——先拒后调，Invoke 不达。
		// #458 起=查表 ∩ workflow 围栏收敛（同 connectops_face.go 口径零双源）。
		sys := perm
		if sys == nil {
			sys = &permission.System{}
		}
		callSubj := subjectFrom(r, req.Subject)
		callScope := connectOpsDomainPrefix + ghIssueConnectorName
		if fenceScope, hasFence := o.fenceScopeOf(callSubj.Workflow); hasFence {
			fr := sys.CheckFenced(*callSubj, fenceScope, callScope, connectOpsActionCall, permission.ByRole)
			if !fr.Admitted {
				writeJSON(w, http.StatusForbidden, map[string]any{
					"error":  "评论权限拒绝（fail-closed）: agent.role ∩ workflow.scope 收敛后无命中条目",
					"fence":  map[string]any{"workflow": callSubj.Workflow, "scope": fenceScope, "domain": fr.Domain, "fencedOff": fr.FencedOff, "note": workflow.FenceNote(callSubj.Workflow, fenceScope)},
				})
				return
			}
		} else if err := sys.Check(*callSubj, callScope, connectOpsActionCall, permission.ByRole); err != nil {
			writeJSON(w, http.StatusForbidden, map[string]any{"error": "评论权限拒绝（fail-closed）: " + err.Error()})
			return
		}

		c, err := ghIssueConnector()
		if err != nil {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{"error": err.Error()})
			return
		}
		if !connectors.HasOp(c, ghIssueCommentOp) {
			writeJSON(w, http.StatusServiceUnavailable, map[string]any{
				"error": "connectops-gh 未声明 " + ghIssueCommentOp + "（gh-issue 契约实现缺口）",
			})
			return
		}
		params["number"] = number
		params["body"] = commentBody
		raw, err := ghIssueInvoke(r.Context(), c, ghIssueCommentOp, params)
		if err != nil {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "issue-comment 调用失败: " + err.Error()})
			return
		}
		if !json.Valid(raw) {
			writeJSON(w, http.StatusBadGateway, map[string]any{"error": "issue-comment 回执不可解析"})
			return
		}
		writeJSON(w, http.StatusOK, map[string]any{
			"op":     ghIssueCommentOp,
			"repo":   req.Repo,
			"number": number,
			"result": json.RawMessage(raw),
		})
	})
}
