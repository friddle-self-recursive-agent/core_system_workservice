// ops_bridge.go —— connectops 节点 op 执行桥（2026-11-28 用户裁定「做成workflow的一个节点。
// 即gh-release包括git push/release[scheme调用]」——workflow.md §1.3 opsrun.go 装配半边）。
//
// 链路（service 桥同族——非阻塞契约、锁外派发；完成源在进程内故直接回执不走事件注入面）：
//
//	① run 推进落 unit=connectops 节点 → 引擎挂起（suspendWhy=connectops，on=connectops-run）
//	   → 本桥 RunOp（goroutine）：connectors 注册表按 node.Connector 解析 op 连接器 →
//	   params=node.Params 静态声明 ∪ run.Involved 溯源派生（repo/number——缺席键才补，声明值
//	   优先）→ Invoke(ctx, node.Op, params)；
//	② 回执：成功=OpsSignal(ok, 结果摘要) 续行（on=connectops-resume）；失败=OpsSignal(false,
//	   显式错误) 留挂起（on=connectops-error——缺口可见不静默，service 失败同口径）。
//
// 边界：只在 CORE_SYSTEM_CONNECTOPS_RUN=on 时挂接（runOpts.ConnectOpsRunner 非零才挂起面——
// 缺席时非交付节点零翻转纯查表推进；交付类 op（#228：issue-comment/issue-close/repo-push/
// release-publish）在引擎侧 fail-closed 显式失败）；op 调用即效果
// （connector.md 规则 11），本桥零即兴写动作、params 之外不发明参数；连接器缺席/op 不在
// 声明集=显式失败（诚实缺口）。
package main

import (
	"context"
	"encoding/json"
	"errors"
	"fmt"
	"os"
	"os/exec"
	"path/filepath"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/connectors"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/approvaldiff"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/objectmanager"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/skill"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// opsRunBridge connectops 节点 op 执行桥（workflow.ConnectOpsRunner 实现——cored 装配层注入
// RunOptions.ConnectOpsRunner）。
type opsRunBridge struct {
	repo    repository.Repository
	runs    *workflow.RunLog  // 回执续行面（构造后注入——runOpts 需桥、桥需 runs 的解环同款）
	memo    *workflow.RunMemo // run 上下文账（op 结果全文入账——下游 judge/summary 的输入实体；nil=只续行）
	bus     *eventbus.Bus     // release 完成上报面（GhReleaseEvent 自产——2026-11-28 用户裁定「有Release最新版本[Report的Event]→触发更新」的产源半边；nil=只续行不发布）
	managed *objectmanager.Manager
	secrets secretResolver
	// scheme #544 运行治理热读面（runGovernance.agentCli.sessionTimeout——agent-cli 会话
	// 总预算单源；nil=纯缺省 6h）。
	scheme *scheme.Scheme
	// 能力→Provider→Skill 缓存（provider.md 规则 8）：op 成功即沉淀「这个能力在这里怎么用成」；
	// skills=nil（--skills-dir 缺席）=不沉淀；providerOfConnector=nil=不解析归属（零翻转）。
	skills              *skill.FileStore
	providerOfConnector func(connector string) (string, int64, bool)
	logf                func(string, ...any)
	// codeRepos --code-repo name=path 本地检出映射（#341 参数缺口：repo-push 的 dir
	// 解析源——声明面/involved 都不带检出位置，映射缺席=显式缺口形态保留，不猜测路径）。
	codeRepos map[string]string
}

// opsInvokeTimeout 单 op 调用上限（release-publish=docs 导出+gh 两跳；deploy 侧凭据就绪时
// 常规秒级——上限给足余量，超时=显式失败留挂起）。
const opsInvokeTimeout = 120 * time.Second

// opsNoteMax 回执摘要上限。
const opsNoteMax = 220

// 子流程只审实际 worktree。fix 项缺工作目录时不能用干净基线冒充验收成功。
func (b *opsRunBridge) resolveAuditTarget(run workflow.RunRecord, params map[string]any) error {
	if run.ParentRun <= 0 || b.memo == nil {
		return nil
	}
	item := b.memo.GetMap(run.Run, "planItem")
	key, _ := item["key"].(string)
	target, _ := params["target"].(string)
	if key == "" || target == "" {
		return nil
	}
	wt := target + "/" + worktreeWordForm(key)
	if _, err := os.Stat(wt); err == nil {
		params["target"] = wt
	} else if action, _ := item["action"].(string); action == "fix" {
		return fmt.Errorf("无 worktree=无改动可审（issue %s fix 项未建分支/提交，审计拒绝在基线上谎称通过）", key)
	}
	return nil
}

// RunOp 实现 workflow.ConnectOpsRunner（非阻塞：本函数即 goroutine 体内——advance 派发层
// 已 goroutine 包裹；回执直接调 RunLog.OpsSignal）。
func (b *opsRunBridge) RunOp(run workflow.RunRecord, node workflow.NodeView) {
	logf := b.logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	// 三通道分派（node-execute.md v2 §1）：interface=builtin 进程内 OpsConnector（默认）；
	// cli=独立可执行信封；http=签名客户端。空 dispatch=interface（零翻转既有行为面）。
	dispatch := node.Dispatch
	if dispatch == "" {
		dispatch = connectors.DispatchInterface
	}
	// params=node.Params 静态声明 ∪ involved 溯源派生（声明值优先——缺席键才补）。
	params := map[string]any{}
	for k, v := range node.Params {
		params[k] = v
	}
	for _, field := range node.ContextFields {
		if v, bound := run.BoundInput(field); bound {
			if len(v) == 0 {
				b.done(run, "交接产物不可读: "+field, false, "")
				return
			}
			params[field] = v
			continue
		}
		switch field {
		case "planItem":
			params[field] = nodeExecutePlanItem(run, b.memo)
		case "diff", "result":
			params[field] = nodeExecutionOutput(run, field)
		case "commits":
			params[field] = run.Relations.Commits
		}
	}
	if repo, num, hit := involvedRepoIssue(run.Involved); hit {
		if _, has := params["repo"]; !has {
			params["repo"] = repo
		}
		if _, has := params["number"]; !has && num > 0 {
			params["number"] = num
		}
	}
	// 按当前操作准备参数。回执之后的动作在记录结果后分派。
	paramSets := []map[string]any{params}
	switch node.Op {
	case "repo-push":
		b.resolvePushParams(run, params)
		// #48 仅有旧式注册表实例时尝试逐支合并，否则走通用调用。
		if c, ok := connectors.LookupOpsConnector(node.Connector); ok && b.repoPushBatch(run, node, params, c) {
			return
		}
	case "audit":
		if err := b.resolveAuditTarget(run, params); err != nil {
			b.fatal(run, node, params, err.Error())
			return
		}
	case "issue-comment":
		// #216 同簇每条 issue 单独回帖。
		if ts := b.clusterIssueCommentParams(run, params); len(ts) > 0 {
			paramSets = ts
		}
	}
	for _, p := range paramSets {
		if body, ok := p["body"].(string); ok {
			p["body"] = b.enrichFeedbackBodyForIssue(run, p, body)
		}
	}
	ctx, cancel := context.WithTimeout(context.Background(), opsInvokeTimeout)
	defer cancel()
	ctx = context.WithValue(ctx, monitorRunKey{}, run)
	results := make([][]byte, 0, len(paramSets))
	for _, p := range paramSets {
		res, err := b.invokeWorkflowOp(ctx, run, dispatch, node, p)
		if err != nil {
			logf("ops 桥 %s/%s/%s 失败（workflow=%s run=%d number=%v）: %v", dispatch, node.Connector, node.Op, run.Workflow, run.Run, p["number"], err)
			// issue #244 失败即证据：connector/op/dispatch/params 与原始错误一并随失败回执留账，
			// 页面展开即可核对「到底调了谁、参数是什么、HTTP 码/响应体是什么」。
			evidence := workflow.OpsEvidenceText(node.Connector, node.Op, node.Phase, dispatch, p, err.Error())
			b.doneEvidence(run, truncateNote("op 执行失败: "+err.Error()), evidence, false, "")
			return
		}
		results = append(results, res)
	}
	// 修完验证通过 → issue 主动关闭（2026-12-01 用户令「修完验证通过了 issue 主动关闭」；
	// 旧裁决「只回帖留痕保持 open」作废）：子流程走 fix 路径（Verifying --advance--> Feedback =
	// 验收已过）时，回帖成功后同轮补一次 issue-close，issue 正式关闭（state=closed，
	// state_reason 缺省 completed）；defer 路径（Planning --defer--> Feedback，从未进
	// Verifying）只回帖不关——留 open 待裁。关闭失败不回滚回帖：失败行显式留痕（缺口可见）。
	if node.Op == "issue-comment" && fixPathVerified(run) {
		b.closeIssuesAfterFeedback(ctx, dispatch, node, paramSets, run.Run)
	}

	res := results[len(results)-1]
	artifacts, err := executionOutputArtifacts(run, node, res)
	if err != nil {
		b.done(run, err.Error(), false, "")
		return
	}
	logf("ops 桥 %s/%s/%s 完成（workflow=%s run=%d 调用=%d bytes=%d）", dispatch, node.Connector, node.Op, run.Workflow, run.Run, len(results), len(res))
	// op 结果全文入账（run 上下文账 op:<op> 键——下游 judge/merge 的输入实体；E3 context
	// 实体传递的产源半边。上限 512KB 防异常大结果占账；失败只注记不翻转回执）。
	if len(results) > 1 {
		var sb strings.Builder
		for i, p := range paramSets {
			fmt.Fprintf(&sb, "issue %v: %s\n", p["number"], results[i])
		}
		b.memoResult(run, node.Op, []byte(sb.String()))
	} else {
		b.memoResult(run, node.Op, res)
	}
	switch node.Op {
	case "repo-push":
		base, _ := params["baseBranch"].(string)
		b.recordDelivery(run, res, stringParam(params, "dir"), base)
		// #360 deploy 事实产源半边：本批合并 commit 触碰运行时面 → GhDeployEvent 自产
		// （needs-deploy 挂起项的解除证据；judge 读 runs 投影消费）。
		b.reportDeployEvent(run, params)
		// #372 自动升级派发（触发面 A）：合并 commit 触碰运行时行为面 → 同轮派发独立升级
		// 执行件（构建→替换部署→READY→版本实证→失败回滚；CORE_SYSTEM_SELF_UPGRADE=on 装配
		// 才动作——缺省零翻转既有部署面零变化；flock 单飞+冷却窗双层防抖不堆单）。
		maybeDispatchSelfUpgradeAfterPush(b, run)
		// 子流程回帖早于父流程合并，合并成功后再对账关闭已落地的 issue。
		b.closeLandedAfterPush(ctx, dispatch, node, run)
	case "release-publish":
		b.reportRelease(run, node, params, res)
	}
	// #449（2026-12-09 裁决）：首次成功调用后自动沉淀 Skill 缓存的通路**已停用**——服务能力
	// 改由 Provider 对象直供（baseUrl/model/工具声明），不再经缓存中转。原 depositSkillCache
	// 调用点断开（函数保留作证据/重审参考，永不调用）；已沉淀条目由启动面 DisableProviderCache 标 stale。
	note := truncateNote(string(res))
	if len(results) > 1 {
		note = fmt.Sprintf("逐 issue 回帖 %d 条完成", len(results))
	}
	if b.runs != nil {
		b.runs.CompleteOps(run, note, "", true, opsDecision(res), artifacts)
	}
}

// invokeOp 单次 op 调用（三通道分派 + ConnectorScheme 契约对账——RunOp 的单发/逐 issue
// 回帖多发放共用；失败原样返回由调用方 done(false) 显式留挂起）。
func (b *opsRunBridge) invokeOp(ctx context.Context, dispatch string, node workflow.NodeView, params map[string]any) ([]byte, error) {
	return b.invokeWorkflowOp(ctx, workflow.RunRecord{}, dispatch, node, params)
}

func (b *opsRunBridge) invokeWorkflowOp(ctx context.Context, run workflow.RunRecord, dispatch string, node workflow.NodeView, params map[string]any) ([]byte, error) {
	dnsWrite := (b.scheme.DNSMaintenanceConfigured() || node.Op == scheme.DNSRecordUpsert) && scheme.DNSWrite(node.Connector, node.Op)
	if dnsWrite && (node.Op != scheme.DNSRecordUpsert || dispatch != connectors.DispatchCLI || b.managed == nil ||
		!b.authorizesDNSRecord(ctx, run, node, params)) {
		return nil, fmt.Errorf("DNS 写入未获得当前系统 scheme 的授权")
	}
	contract := b.schemeFor(ctx, node)
	raw, err := json.Marshal(params)
	if err != nil {
		return nil, fmt.Errorf("params 编码失败: %w", err)
	}
	var res []byte
	if dispatch == connectors.DispatchInterface {
		c, ok := connectors.LookupOpsConnector(node.Connector)
		if !ok {
			return nil, fmt.Errorf("连接器 %s 未注册（驱动包未导入/装配缺席）", node.Connector)
		}
		if !connectors.HasOp(c, node.Op) {
			return nil, fmt.Errorf("op %s 不在 %s 声明集", node.Op, node.Connector)
		}
		res, err = c.Invoke(ctx, node.Op, raw)
	} else {
		// cli/http 通道：传输参数从 params 取（key 只走 env 引用——绝不明文进信封）；
		// 调用前剥离传输字段，避免 binary/baseURL/token 混入 op payload。
		spec := connectors.ChannelSpec{
			Dispatch:  dispatch,
			Connector: node.Connector,
			Binary:    stringParam(params, "binary"),
			BaseURL:   stringParam(params, "baseURL"),
			Scheme:    stringParam(params, "scheme"),
			Token:     stringParam(params, "token"),
			KeyEnv:    stringParam(params, "keyEnv"),
		}
		var executor connectors.ChannelExecutor
		var cliEnv []string
		if b.managed != nil && node.Connector != "" {
			value, loadErr := b.managed.Get(ctx, objectmanager.Key{Kind: schemelib.KindConnectorOps, Name: node.Connector})
			if loadErr != nil && !errors.Is(loadErr, repository.ErrNotFound) {
				return nil, fmt.Errorf("连接器 %s 配置不可用: %w", node.Connector, loadErr)
			}
			if frozen := run.ReviewedInputs(); frozen != nil {
				config, ok := value.(connectorAuthConfig)
				if !ok || config.revision <= 0 || frozen.Versions[config.ref] != config.revision {
					return nil, fmt.Errorf("ConnectorOps 与计划固定版本不符")
				}
			}
			if dnsWrite {
				config, ok := value.(connectorAuthConfig)
				if !ok || config.cli == nil || config.Spec.Provider != node.Provider {
					return nil, fmt.Errorf("DNS connector 与授权的 Provider 不匹配")
				}
			}
			if config, ok := value.(connectorAuthConfig); ok {
				if dispatch == connectors.DispatchCLI && config.cli != nil &&
					(spec.Binary == "" || spec.Binary == config.cli.Binary) {
					executor = config.cli
					env, err := (&connectorAuthBridge{secrets: b.secrets}).resolveEnv(config)
					if err != nil {
						return nil, fmt.Errorf("连接器 %s 环境声明无法解析: %w", node.Connector, err)
					}
					cliEnv = env
				}
				if dispatch == connectors.DispatchHTTP {
					if spec.BaseURL == "" {
						spec.BaseURL = config.settings.BaseURL
					}
					if spec.Scheme == "" {
						spec.Scheme = config.settings.Scheme
					}
					if spec.KeyEnv == "" {
						spec.KeyEnv = config.settings.KeyEnv
					}
				}
			}
		}
		for _, k := range []string{"binary", "baseURL", "scheme", "token", "keyEnv", "key"} {
			delete(params, k)
		}
		clean, mErr := json.Marshal(params)
		if mErr != nil {
			return nil, fmt.Errorf("params 编码失败（通道封装）: %w", mErr)
		}
		if executor == nil {
			var xErr error
			executor, xErr = connectors.NewChannelExecutor(spec)
			if xErr != nil {
				return nil, fmt.Errorf("%s 通道装配失败: %w", dispatch, xErr)
			}
		}
		if cli, ok := executor.(*connectors.CLIChannel); ok && len(cliEnv) > 0 {
			res, err = cli.InvokeWithEnv(ctx, node.Op, clean, cliEnv)
		} else {
			res, err = executor.Invoke(ctx, node.Op, clean)
		}
	}
	if err != nil {
		return nil, err
	}
	if contract != nil {
		status := 0
		if dispatch == connectors.DispatchHTTP {
			status = 200 // 非 2xx 已由 HTTPChannel 转为 error
		}
		if verr := contract.ValidateResponse(node.Op, res, status); verr != nil {
			return nil, fmt.Errorf("契约对账失败: %w", verr)
		}
	}
	return res, nil
}

// fixPathVerified 子流程是否走完 fix 路径的验收（进入过 Verifying 且最终到达 Feedback）。
// 判据取 run history 实际轨迹（不取声明表）：verify 通过后默认 Verifying --advance--> Feedback，
// 走发版分支则是 Verifying→Deploying→Delivering→Feedback——两条都算验收已过（#226 验收：
// 子流程 converged + verify 通过即 close，不因是否发版而漏关）。verify 失败走 retry-develop 回
// Executing 或整链 failed 时不会到达 Feedback；defer 项从 Planning 直达 Feedback，轨迹里无
// Verifying 相位——两条路在轨迹上天然可分，不需要额外决策载荷键。
func fixPathVerified(run workflow.RunRecord) bool {
	enteredVerify, reachedFeedback := false, false
	for _, h := range run.History {
		if h.To == "Verifying" {
			enteredVerify = true
		}
		if h.To == "Feedback" {
			reachedFeedback = true
		}
	}
	return enteredVerify && reachedFeedback
}

// issueFixCommitOnMain 在 origin/main 上找锚定该 issue 的修复提交（subject 含 "#N" 且以
// fix/feat/docs 起头；merge 提交不算）。worktree 在 repo-push 后会被清理，不能用 worktree 取证。
func (b *opsRunBridge) issueFixCommitOnMain(repoName string, num int64) (string, string) {
	repoName = strings.TrimSpace(repoName)
	if repoName == "" || num <= 0 {
		return "", ""
	}
	root := strings.TrimSpace(os.Getenv("CORE_DEV_ROOT"))
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return "", ""
		}
		root = filepath.Join(home, "Project", "self-recursive-agent")
	}
	dir := filepath.Join(root, repoName)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return "", ""
	}
	out := gitOut(dir, "log", approvaldiff.OriginBase(nil, dir), "--format=%h\x09%s", "--grep", fmt.Sprintf("#%d", num))
	for _, line := range strings.Split(out, "\n") {
		line = strings.TrimSpace(line)
		if line == "" {
			continue
		}
		parts := strings.SplitN(line, "\t", 2)
		if len(parts) != 2 {
			continue
		}
		subj := parts[1]
		if !strings.Contains(subj, fmt.Sprintf("#%d", num)) {
			continue
		}
		if strings.HasPrefix(subj, "merge ") || strings.Contains(subj, "(auto batch push)") {
			continue
		}
		if strings.HasPrefix(subj, "fix") || strings.HasPrefix(subj, "feat") || strings.HasPrefix(subj, "docs") {
			return parts[0], subj
		}
	}
	return "", ""
}

// closeLandedAfterPush repo-push 成功后按子流程 issue 对账关闭：只关 origin/main 上确有修复
// 提交的（worktree 已被清理，取证改走 main 日志）。这是「子流程回帖早于合并」之后必须补的一脚
// （run 1067/1073 实证：#185/#224/#230/#146/#158/#172 均已 merge 进 main 却仍 open）。
func (b *opsRunBridge) closeLandedAfterPush(ctx context.Context, dispatch string, node workflow.NodeView, run workflow.RunRecord) {
	logf := b.logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	repoBase, _, _ := involvedRepoIssue(run.Involved)
	if repoBase == "" {
		return
	}
	// #360 close-on-merge 分型对账闸：运行时面修复（commit 触碰
	// internal/workflow|cmd/cored|web/src）在产线无替换部署实证（GhDeployEvent 锚定该 commit）
	// 时不关——回帖 needs-deploy 待办形态并打标签，保持 open 转 deploy 待办；deploy 实证
	// 到位或纯仓内产物（文档/测试）走原关闭路（#259 对账现状保留）。与 judge 侧同一判据
	// 单点（approvaldiff.DeployEvidenceFor/NeedsDeployByFiles），双路径零分叉。
	runtimeDeployPending := false
	closer := node
	closer.Op = "issue-close"
	for _, sub := range run.SubRuns {
		num := int64(0)
		bad := false
		for _, ch := range sub.ItemKey {
			if ch < '0' || ch > '9' {
				bad = true
				break
			}
			num = num*10 + int64(ch-'0')
		}
		if bad || num <= 0 {
			continue
		}
		sha, subj := b.issueFixCommitOnMain(repoBase, num)
		if sha == "" {
			logf("ops 桥 推送后关闭跳过（run=%d issue=%s#%d）：远端默认分支 无修复提交", run.Run, repoBase, num)
			continue
		}
		// #360 分型闸：运行时面修复且无 deploy 实证 → 回帖待办+打标签，保持 open。
		// #360 ②③（close 前置校验）：实证单点 DeployEvidence360——runs 投影 deploy 事件或
		// 产线版本（本进程 buildCommit，与 GET /v1/version 同源）任一命中 → 先回帖实证形态
		// 再走关闭路；全缺席 → needs-deploy 挂起。
		if touched, checked := approvaldiff.CommitTouchesRuntimeFaces(ctx, repoBase, sha); checked && touched {
			if ok, note := approvaldiff.DeployEvidence360(ctx, repoBase, sha, buildCommit, b.runs); ok {
				commenter := node
				commenter.Op = "issue-comment"
				if _, err := b.invokeOp(ctx, dispatch, commenter, map[string]any{"repo": repoBase, "number": num, "body": note}); err != nil {
					logf("ops 桥 deploy 实证回帖失败（run=%d issue=%s#%d，缺口留痕）: %v", run.Run, repoBase, num, err)
				}
				logf("ops 桥 推送后关闭（run=%d issue=%s#%d commit=%s %s）：产线版本/deploy 实证在册——回帖实证后关闭", run.Run, repoBase, num, sha, truncateNote(subj))
			} else if covered, vchecked := approvaldiff.VersionCoversFix(ctx, repoBase, buildCommit, sha); vchecked && covered {
				// #366 兜底半边：GhDeployEvent 丢轮/漏发但产线 buildCommit（与 GET /v1/version
				// 同源）已越过修复 commit=替换部署事实在册——按 #360 ②③同形态回帖实证后关闭
				// （VersionCoversFix 的 prodCommit=本进程 buildCommit，非自证：本桥就是
				// repo-push 进程读面，与 deploy 事件同一事实域）。
				commenter := node
				commenter.Op = "issue-comment"
				note := "【deploy-evidence】产线版本实证（#360 close-on-merge 分型）：产线 cored commit=" +
					buildCommit + " 已含修复 commit=" + sha + "（证据=version-probe）——运行时面修复已上产线，issue 关闭。"
				if _, err := b.invokeOp(ctx, dispatch, commenter, map[string]any{"repo": repoBase, "number": num, "body": note}); err != nil {
					logf("ops 桥 version-probe 实证回帖失败（run=%d issue=%s#%d，缺口留痕）: %v", run.Run, repoBase, num, err)
				}
				logf("ops 桥 推送后关闭（run=%d issue=%s#%d commit=%s %s）：产线 buildCommit 实证覆盖（version-probe，#366 兜底）——回帖实证后关闭", run.Run, repoBase, num, sha, truncateNote(subj))
			} else {
				body := "【needs-deploy】修复 commit=" + sha + " 已并入 origin/main，但触碰运行时行为面" +
					"（internal/workflow|cmd/cored|web/src）——merge≠deploy，产线未跑上新代码不关 issue" +
					"（#360 close-on-merge 分型）。待产线替换部署+重启实证（deploy 事件锚定该 commit，" +
					"/v1/version 与之对齐）后下一轮自动回帖并关闭。"
				commenter := node
				commenter.Op = "issue-comment"
				if _, err := b.invokeOp(ctx, dispatch, commenter, map[string]any{"repo": repoBase, "number": num, "body": body}); err != nil {
					logf("ops 桥 needs-deploy 回帖失败（run=%d issue=%s#%d，缺口留痕）: %v", run.Run, repoBase, num, err)
				}
				labeler := node
				labeler.Op = "issue-label"
				if _, err := b.invokeOp(ctx, dispatch, labeler, map[string]any{"repo": repoBase, "number": num, "labels": []string{"needs-deploy"}}); err != nil {
					logf("ops 桥 needs-deploy 标签失败（run=%d issue=%s#%d，缺口留痕）: %v", run.Run, repoBase, num, err)
				}
				logf("ops 桥 推送后关闭挂起（run=%d issue=%s#%d commit=%s %s）：触碰运行时面且无 deploy 实证——保持 open 转 deploy 待办（needs-deploy）", run.Run, repoBase, num, sha, truncateNote(subj))
				runtimeDeployPending = true
				continue
			}
		}
		if _, err := b.invokeOp(ctx, dispatch, closer, map[string]any{"repo": repoBase, "number": num}); err != nil {
			logf("ops 桥 推送后关闭失败（run=%d issue=%s#%d）: %v", run.Run, repoBase, num, err)
			continue
		}
		logf("ops 桥 推送后关闭完成（run=%d issue=%s#%d commit=%s %s）", run.Run, repoBase, num, sha, truncateNote(subj))
	}
	// runtimeDeployPending 仅作日志留痕（挂起面已逐 issue 回帖+打标——本桥零额外副作用）。
	if runtimeDeployPending {
		logf("ops 桥 推送后对账含 needs-deploy 挂起项（deploy 实证到位后下一轮自动关闭）")
	}
}

// closeIssuesAfterFeedback 回帖后逐 issue 主动关闭（node 临时换成 issue-close op，参数集沿用
// 回帖的 repo/number 定位——簇项=逐簇员各关一条）。body 不清空也不影响：连接器 issue-close
// 只发 {state:closed}，多余键不透传。
func (b *opsRunBridge) closeIssuesAfterFeedback(ctx context.Context, dispatch string, node workflow.NodeView, sets []map[string]any, runNum int64) {
	closer := node
	closer.Op = "issue-close"
	logf := b.logf
	if logf == nil {
		logf = func(string, ...any) {}
	}
	for _, p := range sets {
		// 关闭证据闸（2026-12-01 血案：#206/#207/#211/#215/#220/#222 验收轨迹放行但 main 零 commit
		// 也被标 completed——假消化比不关更糟）。只认 worktree 里锚定本 issue 的落地 commit
		// （issueCommitSha：分支名 + commit subject 含 #N）；无 commit=保持 open 并留缺口日志。
		repo, _ := p["repo"].(string)
		num := run2Num(p)
		sha := b.issueCommitSha(repo, num)
		if sha == "" {
			logf("ops 桥 issue-close 跳过（run=%d issue=%s#%d）：验收轨迹放行但无落地 commit——保持 open，不假消化", runNum, repo, num)
			continue
		}
		// 落地 ≠ 交付：worktree 有 commit 但分支没并进基线（origin/main）也算没上——#222 回归族
		// 实证（run 1038 关闭 #199 时 agent/issue-199 仍停在分支上，main 上零 commit）。
		if !issueMergedToBase(repo, sha) {
			logf("ops 桥 issue-close 跳过（run=%d issue=%s#%d commit=%s）：commit 未并入 远端默认分支——保持 open（未交付不关）", runNum, repo, num, sha)
			continue
		}
		if _, err := b.invokeOp(ctx, dispatch, closer, p); err != nil {
			logf("ops 桥 issue-close 失败（workflow=%s run=%d number=%v）: %v", node.Connector, run2Num(p), err)
			continue
		}
		logf("ops 桥 issue-close 完成（workflow=%s number=%v 验收通过主动关闭）", node.Connector, p["number"])
	}
}

// issueMergedToBase 校验落地 commit 是否已并进基线分支 origin/main（分支 -r --contains 判定，
// 不依赖 exit code）。worktree 有 commit 但没并 main=没交付，不构成关闭依据。
func issueMergedToBase(repo, sha string) bool {
	if repo == "" || sha == "" {
		return false
	}
	root := strings.TrimSpace(os.Getenv("CORE_DEV_ROOT"))
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return false
		}
		root = filepath.Join(home, "Project", "self-recursive-agent")
	}
	dir := filepath.Join(root, repo)
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return false
	}
	return approvaldiff.ContainsBase(gitOut(dir, "branch", "-r", "--contains", sha), approvaldiff.OriginBase(nil, dir))
}

// run2Num 参数集里 number 的观测形态（日志用；缺键=0 不编造）。
func run2Num(p map[string]any) int64 {
	switch v := p["number"].(type) {
	case int64:
		return v
	case int:
		return int64(v)
	case float64:
		return int64(v)
	}
	return 0
}

// clusterIssueCommentParams 簇项逐 issue 回帖参数集（#216）：planItem.cluster 每个成员一条
// issue-comment（repo/number 各自定位，body 模板同源、逐条增富）。非簇项=返回 nil（单发）。
func (b *opsRunBridge) clusterIssueCommentParams(run workflow.RunRecord, base map[string]any) []map[string]any {
	if b.memo == nil {
		return nil
	}
	members := planClusterMembers(b.memo.GetMap(run.Run, "planItem"))
	if len(members) == 0 {
		return nil
	}
	baseRepo, _ := base["repo"].(string)
	if baseRepo == "" {
		baseRepo, _, _ = involvedRepoIssue(run.Involved)
	}
	out := make([]map[string]any, 0, len(members))
	for _, m := range members {
		repo, num, hit := involvedRepoIssue(m.Involved)
		if !hit || num <= 0 {
			// 簇员 involved 缺席：按簇头 repo + 簇员 issue 号定位（不因载荷缺键漏回帖）。
			num = issueNumberOf(m.Key)
			repo = baseRepo
		}
		if repo == "" || num <= 0 {
			continue
		}
		p := cloneParams(base)
		p["repo"] = repo
		p["number"] = num
		out = append(out, p)
	}
	if len(out) <= 1 {
		return nil
	}
	return out
}

// enrichFeedbackBodyForIssue 单 issue 回帖增富（簇项=本 issue 头 + 本分支 commit 落地形态；
// commit 以开发目录 worktree 实查为准——查不到才走通用失败链形态，不编造 SHA；有 SHA 时
// 不得再拼「终态 failed 零提交」形态，否则 judge 侧失败链判据会盖掉落地证据）。
func (b *opsRunBridge) enrichFeedbackBodyForIssue(run workflow.RunRecord, params map[string]any, body string) string {
	if b.memo == nil {
		return body
	}
	num := int64(0)
	switch v := params["number"].(type) {
	case int64:
		num = v
	case int:
		num = int64(v)
	case float64:
		num = int64(v)
	}
	if num <= 0 {
		return b.enrichFeedbackBody(run, body)
	}
	plan := b.memo.GetMap(run.Run, "planItem")
	members := planClusterMembers(plan)
	if len(members) == 0 {
		return b.enrichFeedbackBody(run, body)
	}
	repo, _ := params["repo"].(string)
	for _, m := range members {
		if m.Key != fmt.Sprint(num) {
			continue
		}
		header := fmt.Sprintf("\n\n---\n**簇内 issue #%d**%s：", num, func() string {
			if strings.TrimSpace(m.Title) != "" {
				return "（" + m.Title + "）"
			}
			return ""
		}())
		if sha := b.issueCommitSha(repo, num); sha != "" {
			out := body + "\n\n**修复链已落地**（converged，commit=" + sha +
				"；apply 写入→developer-system 会话逐 issue 独立 branch/build/commit→connectops 审计验收），执行留痕见本 run 卡与 DocumentDiff（inneragent-*）。"
			if s := b.memo.GetString(run.ParentRun, "planSummary"); s != "" {
				out += "\n\n批次判定：" + s
			}
			return out + header + "本 issue 独立分支修复已落地，commit=" + sha + "。"
		}
		header += "本 issue 的执行结论见本簇 run 卡与 worktrees/issue-" + fmt.Sprint(num) + "。"
		return b.enrichFeedbackBody(run, body) + header
	}
	return b.enrichFeedbackBody(run, body)
}

// issueCommitSha 子流程 worktree 实查本 issue 分支 HEAD（#216 逐 issue 独立 commit 证据）：
// 只认 branch=agent/issue-<n> 的 worktree；目录/分支缺席=空词（不编造 SHA）。
func (b *opsRunBridge) issueCommitSha(repo string, num int64) string {
	repo = strings.TrimSpace(repo)
	if repo == "" || num <= 0 {
		return ""
	}
	root := strings.TrimSpace(os.Getenv("CORE_DEV_ROOT"))
	if root == "" {
		home, err := os.UserHomeDir()
		if err != nil || home == "" {
			return ""
		}
		root = filepath.Join(home, "Project", "self-recursive-agent")
	}
	dir := filepath.Join(root, repo, worktreeWordForm(fmt.Sprint(num)))
	if st, err := os.Stat(dir); err != nil || !st.IsDir() {
		return ""
	}
	branch := gitOut(dir, "rev-parse", "--abbrev-ref", "HEAD")
	if strings.TrimSpace(branch) != branchWordForm(fmt.Sprint(num)) {
		return ""
	}
	// 必须确有一条锚定本 issue 的 commit（防 worktree 刚建、HEAD 仍是基线时谎称落地）。
	subject := gitOut(dir, "log", "-1", "--format=%s")
	if !strings.Contains(subject, fmt.Sprintf("#%d", num)) {
		return ""
	}
	return strings.TrimSpace(gitOut(dir, "rev-parse", "--short=12", "HEAD"))
}

// gitOut 短超时 git 只读查询（失败=空串——反馈侧诚实降级不阻塞回帖）。
func gitOut(dir string, args ...string) string {
	ctx, cancel := context.WithTimeout(context.Background(), 3*time.Second)
	defer cancel()
	out, err := exec.CommandContext(ctx, "git", append([]string{"-C", dir}, args...)...).Output()
	if err != nil {
		return ""
	}
	return string(out)
}

// cloneParams 参数 map 浅拷贝（逐 issue 回帖各自覆写 repo/number，不串值）。
func cloneParams(in map[string]any) map[string]any {
	out := make(map[string]any, len(in))
	for k, v := range in {
		out[k] = v
	}
	return out
}

// opsDecision op 结果 JSON 的判断词提取（2026-11-28 分叉裁决——实现侧可在 result 声明
// decision 词驱动 workflow 分叉边；缺席/不可解析=空=机械 advance 兜底）。
func opsDecision(res []byte) string {
	var parsed struct {
		Decision string `json:"decision"`
	}
	if err := json.Unmarshal(res, &parsed); err != nil {
		return ""
	}
	return strings.TrimSpace(parsed.Decision)
}

// reportRelease release-publish 成功后的 GhReleaseEvent 自产（2026-11-28 用户裁定产源半边）：
// 仅当 release 跳实际发送（result.release.tag_name 在场——tag 未声明=跳过不发，无版可报不编造）。
// 事件：source=connector（gh-release 节点经连接器产版），involved=Repository/global/<repo>，
// dedup=gh-release:<repo>:<tag>（同 tag 聚合防重复触发）。发布失败=stderr 注记不回滚续行
// （版已成事实；订阅方丢轮可由 release-list 对账兜底）。
func (b *opsRunBridge) reportRelease(run workflow.RunRecord, node workflow.NodeView, params map[string]any, res []byte) {
	if b.bus == nil {
		return
	}
	var parsed struct {
		Release struct {
			TagName string `json:"tag_name"`
		} `json:"release"`
	}
	if err := json.Unmarshal(res, &parsed); err != nil || parsed.Release.TagName == "" {
		return // 跳过/不可解析=无版可报（诚实缺席——不编造事件）
	}
	repo, _ := params["repo"].(string)
	if repo == "" {
		repo = run.Involved
	}
	evt := eventbus.Event{
		Type:     schemelib.EventTypeGhReleaseEvent,
		Source:   "connector",
		Involved: "Repository/global/" + repo,
		DedupKey: "gh-release:" + repo + ":" + parsed.Release.TagName,
		Level:    "info",
	}
	if err := b.bus.Publish(&evt); err != nil {
		b.logf("ops 桥 GhReleaseEvent 发布失败（release=%s 已成事实，订阅方丢轮走 release-list 对账兜底）: %v", parsed.Release.TagName, err)
	}
}

// reportDeployEvent GhDeployEvent 自产（#360 close-on-merge 分型的 deploy 事实产源半边——
// 常驻进程族产线替换部署+重启实证）：仅当 repo-push 结果真实合并（merged=true）且该批 commit
// 触碰运行时行为面（internal/workflow|cmd/cored|web/src——approvaldiff.NeedsDeployByFiles
// 同一判据）时按面发布 kind=cored|console 各一条；dedup=gh-deploy:<kind>[:<commit>] 锚定
// 替换部署基线 commit。发布失败=stderr 注记不回滚续行（替换部署已成事实；judge 读 runs 投影取
// deploy 证据，丢轮走下一轮对账兜底）。
func (b *opsRunBridge) reportDeployEvent(run workflow.RunRecord, params map[string]any) {
	if b.bus == nil {
		return
	}
	repo, _ := params["repo"].(string)
	if repo == "" {
		repo = run.Involved
	}
	for _, ref := range run.Relations.Commits {
		kind := deployKindForRunCommit(ref, run)
		if kind == "" {
			continue // 非运行时面 commit（纯仓内产物）=
		}
		evt := eventbus.Event{
			Type:     schemelib.EventTypeGhDeployEvent,
			Source:   "connector",
			Involved: "Repository/global/" + ref.Repo,
			DedupKey: "gh-deploy:" + kind + ":" + ref.Short,
			Level:    "info",
		}
		if err := b.bus.Publish(&evt); err != nil {
			b.logf("ops 桥 GhDeployEvent 发布失败（kind=%s commit=%s 已成事实，judge 丢轮走下一轮对账兜底）: %v", kind, ref.Short, err)
		}
	}
}

// deployKindForRunCommit run 关联 commit 的部署类型形态（#360：repo-push batch 合并结果
// 触碰运行时面才产——per-branch 合并 commit 形态 cored/console 分别对应；判据与 judge 侧
// runtimeFaceDirs 同源，形态漂移即测试红）。
func deployKindForRunCommit(ref workflow.RunCommitRef, run workflow.RunRecord) string {
	if approvaldiff.NeedsDeployByFiles(ref.Files) {
		return "cored"
	}
	if ref.Repo == "console" {
		return "console"
	}
	return ""
}

// done 回执续行（runs 缺席=装配序缺口——留挂起显式注记，不静默不崩溃）。
func (b *opsRunBridge) done(run workflow.RunRecord, note string, ok bool, decision string) {
	b.doneEvidence(run, note, "", ok, decision)
}

// doneEvidence 回执+失败/派发证据（issue #244：失败回执随 history Evidence 留账；成功可空）。
func (b *opsRunBridge) doneEvidence(run workflow.RunRecord, note, evidence string, ok bool, decision string) {
	if b.runs == nil {
		fmt.Fprintf(os.Stderr, "cored: ops 桥回执缺席 runs（装配序缺口——run=%d 留挂起）: %s\n", run.Run, note)
		return
	}
	b.runs.CompleteOps(run, note, evidence, ok, decision, nil)
}

// fatal 确定性失败回执（#259）：错误不再可重试——直接终态，不进入 connectops 重试梯子。
// 证据沿用 #244 结构（connector/op/params + 错误文本），页面展开可回指。
func (b *opsRunBridge) fatal(run workflow.RunRecord, node workflow.NodeView, params map[string]any, note string) {
	evidence := workflow.OpsEvidenceText(node.Connector, node.Op, node.Phase, node.Dispatch, params, note)
	if b.runs == nil {
		fmt.Fprintf(os.Stderr, "cored: ops 桥回执缺席 runs（装配序缺口——run=%d 终态丢失）: %s\n", run.Run, note)
		return
	}
	b.runs.FailOps(run, note, evidence)
}

// opsMemoCap op 结果入账上限（512KB——异常大结果截断留账头，不占爆内存）。
const opsMemoCap = 512 << 10

// memoResult op 结果全文入账（run 上下文账 op:<op> 键——judge/merge/简报的输入实体）。
func (b *opsRunBridge) memoResult(run workflow.RunRecord, op string, res []byte) {
	if b.memo == nil || op == "" || len(res) == 0 {
		return
	}
	s := string(res)
	if len(s) > opsMemoCap {
		s = s[:opsMemoCap] + "…（截断）"
	}
	b.memo.Set(run.Run, "op:"+op, s)
}

// recordDelivery repo-push 单次回执 → run 交付状态投影（#222 建议③）。connector 自称
// pushed 不足以证明落地：接入 dir 时按本 run 子流程分支逐支核对 origin/<base> 包含或
// origin/<branch> 同 SHA——有 commit 未落地=local-only（责任真空，引擎 converged 闸拒收）；
// 分支已被 connector 清理（已并）或 dir 缺席=回退回执字段（诚实降级，不编造）。
// 批量分诊路径在 repoPushBatch 内自行核对逐支落地并存账，本函数只兜普通 Invoke 路径。
func (b *opsRunBridge) recordDelivery(run workflow.RunRecord, res []byte, dir, base string) {
	if b.runs == nil {
		return
	}
	if base == "" {
		base = strings.TrimPrefix(approvaldiff.OriginBase(nil, dir), "origin/")
	}
	if dir != "" && len(run.SubRuns) > 0 {
		if status, verified := repoPushRunDeliveryStatus(context.Background(), dir, base, run); verified {
			b.runs.SetDeliveryStatus(run.Run, status)
			return
		}
	}
	var p struct {
		Pushed bool     `json:"pushed"`
		Merged []string `json:"merged"`
	}
	status := workflow.DeliveryNone
	if json.Unmarshal(res, &p) == nil && (p.Pushed || len(p.Merged) > 0) {
		status = workflow.DeliveryPushed
	}
	b.runs.SetDeliveryStatus(run.Run, status)
}

// repoPushRunDeliveryStatus 按 run.SubRuns 逐支核对 origin 落地（#222）：分支仍在本地的
// 才可核（connector 成功并后 -d 的支=已交付，交由回执字段兜底）；全部落地=pushed，任一
// 未落地=local-only。verified=false=无本地分支可核（已清理/零子流程）。
func repoPushRunDeliveryStatus(ctx context.Context, dir, base string, run workflow.RunRecord) (string, bool) {
	hasCommit, allDelivered := false, true
	for _, sr := range run.SubRuns {
		if sr.ItemKey == "" {
			continue
		}
		branch := repoPushDefaultPrefix + "issue-" + sr.ItemKey
		tip, err := repoPushGit(ctx, dir, "rev-parse", "--verify", branch)
		if err != nil {
			continue // 分支已删（已并清理）/子流程零提交——无本地 commit 可核
		}
		hasCommit = true
		if !repoPushDelivered(ctx, dir, base, branch, strings.TrimSpace(tip)) {
			allDelivered = false
		}
	}
	if !hasCommit {
		return workflow.DeliveryNone, false
	}
	if allDelivered {
		return workflow.DeliveryPushed, true
	}
	return workflow.DeliveryLocalOnly, true
}

// enrichFeedbackBody 回帖 body 增富（「不做也有反馈。不做原因」）：子 run 读计划项——
// defer=不做原因原样反馈；fix=下发事实+执行锚（run 卡/写入/审计）。父 run（无计划项）
// 附聚合汇总（merge 结论——批量批注的面）。只写账面有的形态，零编造。
func (b *opsRunBridge) enrichFeedbackBody(run workflow.RunRecord, body string) string {
	if b.memo == nil {
		return body
	}
	var extra string
	if m := b.memo.GetMap(run.Run, "planItem"); m != nil {
		action, _ := m["action"].(string)
		reason, _ := m["reason"].(string)
		title, _ := m["title"].(string)
		switch action {
		case "defer":
			extra = "\n\n**本次未下发修复**（judge 判定不做）：" + reason
			if title != "" {
				extra = "\n\n**本次未下发修复**（judge 判定不做「" + title + "」）：" + reason
			}
		case "fix":
			// #129 防重复判决据区分形态：零提交的失败链回帖不得谎称 handled。回帖正文带
			// 终态与 commit SHA（有）或「零提交」显式缺口（无）——judge 侧 fixChainHandled
			// 只认 commit=sha 形态，失败链不进 handled 集合，issue 自动重新可下发。
			if sha := b.memo.GetString(run.Run, "commitSha"); sha != "" {
				extra = "\n\n**修复链已落地**（converged，commit=" + sha + "；apply 写入→developer-system 会话拉代码/编辑/build/提交→connectops 审计验收），执行留痕见本 run 卡与 DocumentDiff（inneragent-*）。"
			} else {
				if fixPathVerified(run) {
					// #226：fix 项经验收通过却无代码提交（文档/配置类，或 worktree 未随链提交）——
					// 不得套用 failed 形态（与紧随的 issue-close 矛盾；run 1030 实证）。
					extra = "\n\n**修复链已验收通过**（converged；本链无代码提交落地）：结论来自 connectops 审计验收，变更见 worktree/issue-<N> 与 run 卡 DocumentDiff（inneragent-*）。"
				} else {
					extra = "\n\n**已下发修复链（终态 failed，零提交）**：本链未能完成修复（无 commit 落地，不构成已处理依据）；执行留痕见本 run 卡与 DocumentDiff（inneragent-*）。"
				}
			}
			if s := b.memo.GetString(run.ParentRun, "planSummary"); s != "" {
				extra += "\n\n批次判定：" + s
			}
		}
	} else {
		if s := b.memo.GetString(run.Run, "mergeSummary"); s != "" {
			extra = "\n\n**批次聚合汇总**：" + s
		}
		// repo-push 冲突分诊（issue #48）：defer 支回帖「修复已就绪但与批次内其他修复
		// 冲突，进下一批处理」+ issue 保持 open——不静默扣留，也。账源=
		// repoPushBatch 写入的 op:repo-push 全文（已在场，零新载荷键）。
		if raw := b.memo.GetString(run.Run, "op:repo-push"); raw != "" {
			var pr struct {
				Deferred []string `json:"deferred"`
			}
			if json.Unmarshal([]byte(raw), &pr) == nil && len(pr.Deferred) > 0 {
				extra += "\n\n**冲突 defer（修复已就绪但与批次内其他修复冲突，进下一批处理；issue 保持 open）**：" + strings.Join(pr.Deferred, "；")
			}
		}
	}
	if extra == "" {
		return body
	}
	return body + extra
}

// involvedRepoIssue run.Involved 溯源派生（Repository/global/<repo>#<n> 形态——issue 域 op
// 的 repo/number 缺省源；其余 involved 形态=不派生）。
func involvedRepoIssue(involved string) (repo string, number int64, ok bool) {
	name := involved
	if i := strings.LastIndex(name, "/"); i >= 0 {
		name = name[i+1:]
	}
	hi := strings.IndexByte(name, '#')
	if hi <= 0 || hi == len(name)-1 {
		return "", 0, false
	}
	repo = name[:hi]
	n := int64(0)
	for _, ch := range name[hi+1:] {
		if ch < '0' || ch > '9' {
			return "", 0, false // 非纯数字后缀（标签形态）——不派生
		}
		n = n*10 + int64(ch-'0')
	}
	return repo, n, true
}

// truncateNote 回执摘要截断（opsNoteMax 上限——超出截断+省略号注记）。
func truncateNote(s string) string {
	s = strings.TrimSpace(strings.ReplaceAll(s, "\n", " "))
	if len(s) <= opsNoteMax {
		return s
	}
	return s[:opsNoteMax] + "…"
}

// Read only the configuration projection. Other ConnectorOps fields may
// contain extensions that the driver does not interpret.
func connectorSettings(content []byte) (map[string]any, error) {
	var decl schemelib.ConnectorConfigDocument
	if err := yaml.Unmarshal(content, &decl); err != nil {
		return nil, err
	}
	if decl.Config == nil {
		return decl.Spec.Config, nil
	}
	for key, value := range decl.Spec.Config {
		decl.Config[key] = value
	}
	return decl.Config, nil
}

// applyConnectorConfigs ConnectorOps 对象声明值注入（registry 可配置契约——spec.config /
// 顶层 config 两形态同源合并，spec 优先；解析失败=跳过该对象 stderr 注记，不崩装配）。
// 实现=类型断言 ApplyConfig（connectops-docs/gh 等可配置连接器）；缺席=不可配置连接器零动作。
func applyConnectorConfigs(repo repository.Repository) {
	ctx, cancel := context.WithTimeout(context.Background(), 5*time.Second)
	defer cancel()
	objs, err := repo.List(ctx, schemelib.KindConnectorOps, "")
	if err != nil {
		fmt.Fprintf(os.Stderr, "cored: ConnectorOps 声明枚举失败（连接器缺省配置在位——声明注入跳过）: %v\n", err)
		return
	}
	for _, o := range objs {
		if o == nil {
			continue
		}
		merged, err := connectorSettings(o.Content)
		if err != nil {
			fmt.Fprintf(os.Stderr, "cored: ConnectorOps %s/%s 原文不可解析（跳过声明注入）: %v\n", o.Scope, o.Name, err)
			continue
		}
		if len(merged) == 0 {
			continue
		}
		c, ok := connectors.LookupOpsConnector(o.Name)
		if !ok {
			continue // 驱动未导入=无实现可配（注册表闸门前置——静默跳过非失败）
		}
		ca, ok := c.(interface{ ApplyConfig([]byte) error })
		if !ok {
			continue // 不可配置连接器（codeaudit 等无状态）——零动作
		}
		raw, err := json.Marshal(merged)
		if err != nil {
			continue
		}
		if err := ca.ApplyConfig(raw); err != nil {
			fmt.Fprintf(os.Stderr, "cored: ConnectorOps %s/%s 配置注入失败（显式缺口——op 执行时照实报错）: %v\n", o.Scope, o.Name, err)
		}
	}
}

// stringParam params 字符串取值（缺席/非字符串=空）。
func stringParam(params map[string]any, key string) string {
	s, _ := params[key].(string)
	return strings.TrimSpace(s)
}

// schemeFor 按连接器名或节点声明的 scheme 名取 ConnectorScheme（契约缺席=nil=跳过对账）。
func (b *opsRunBridge) schemeFor(ctx context.Context, node workflow.NodeView) *connectors.ConnectorScheme {
	if b == nil || b.managed == nil {
		return nil
	}
	for _, name := range []string{node.Connector, stringParam(node.Params, "scheme")} {
		if name == "" {
			continue
		}
		value, err := b.managed.Get(ctx, objectmanager.Key{Kind: schemelib.KindConnectorScheme, Name: name})
		if err == nil {
			return value.(*connectors.ConnectorScheme)
		}
	}
	return nil
}
