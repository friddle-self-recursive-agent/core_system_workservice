// grant_memory.go —— approval-gate 授权记忆装配（T-SEC-01b 判定半边接线）。
//
// SEC-01 遗留 TODO（routes_authorizations.go 头注）：GrantStore 此前只有服务端记账+HTTP
// 面，审批闸判定路径未接。本件把 apiserver.GrantStore 适配成 workflow.AuthorizationChecker
// 注入 RunOptions——闸锚人审判断前先 Check（remembered=放行+grant-remembered 轨迹行）、
// 人工批准回调 Grant 记账（引擎侧已接，见 workflow/grant_memory.go / run_signal.go）。
//
// rv 权威=文档库现值：引擎投影不载 rv（引擎传 0），适配实现按 workflow 锚现读 Workflow
// 对象 resourceVersion——rv 漂移=stale 自动失效语义单点在案。同一实例经 WithAuthorizationGrants
// 注入 apiserver（/v1/authorizations/* API 与闸门判定零双源）。
package main

import (
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// grantMemoryChecker GrantStore 引擎侧适配（实现 workflow.AuthorizationChecker）。
type grantMemoryChecker struct {
	store      *apiserver.GrantStore
	repo       repository.Repository
	defaultTtl int64 // scheme 缺省审批有效期（秒，三态；permission.md 规则 6/7）
}

// workflowRv 现读 Workflow 对象 resourceVersion（global 同名优先——workflowDocLookup 同
// precedence 口径；未命中=0：与任何记账 rv 不一致=stale，保守重新询问）。
func (c grantMemoryChecker) workflowRv(wf string) int64 {
	for _, o := range workflowDocObjects(c.repo, wf) {
		if o.Scope == "global" {
			return o.ResourceVersion
		}
	}
	if objs := workflowDocObjects(c.repo, wf); len(objs) > 0 {
		return objs[0].ResourceVersion
	}
	return 0
}

// Check 授权记忆查询：remembered=命中且 rv 一致；stale=命中但对象已改版。
func (c grantMemoryChecker) Check(wf, action string, _ int64) (bool, bool, error) {
	if c.store == nil {
		return false, false, nil
	}
	remembered, hit := c.store.Check(wf, action, c.workflowRv(wf))
	return remembered, hit != nil && !remembered, nil
}

// workflowGrantTtl 生效审批有效期（秒，三态）：Workflow spec.approval.grantTtl 显式声明
// 优先，缺席回落 scheme 缺省（装配面注入）——与 permissionMode 同款「对象覆写 > scheme 缺省」
// 优先级。解析在 workflow.DocsSpecs 投影与 scheme.ParseGrantTtl 单点承担，适配层不重复判词形。
func (c grantMemoryChecker) workflowGrantTtl(wf string) int64 {
	if c.repo == nil {
		return c.defaultTtl
	}
	spec := (workflow.DocsSpecs{Lookup: workflowDocLookup(c.repo)}).ResolveSpec(wf)
	if spec.Approval.GrantTtl != nil {
		return *spec.Approval.GrantTtl
	}
	return c.defaultTtl
}

// Grant 人工批准记账（rv 记现读现值——upsert 刷新语义由 store 承担；TTL 按 workflow spec
// 覆写 > scheme 缺省解析，三态 0/时长/-1 落到 GrantRecord.ExpiresAt）。
func (c grantMemoryChecker) Grant(wf, action string, _ int64, by string) {
	if c.store == nil {
		return
	}
	c.store.GrantWithTtl(wf, action, c.workflowRv(wf), c.workflowGrantTtl(wf), by)
}

// RecordOutcome 授权记忆结局账回写（issue #293——引擎 run 终态时调用，阈值/幂等语义由
// GrantStore.RecordOutcome 单点承担；invalidated=true 由引擎 Escalate 回人审）。
func (c grantMemoryChecker) RecordOutcome(wf, action string, runID int64, ok bool) bool {
	if c.store == nil {
		return false
	}
	return c.store.RecordOutcome(wf, action, runID, ok)
}

// grantMemoryCheckerFor 构造授权记忆面（store/repo 缺席=nil=零授权记忆零翻转——闸门每次询问）。
// defaultTtl=scheme 解析后的审批有效期缺省（秒，三态）；第二返回值=同一实例（注入 apiserver
// /v1/authorizations/* 面，API 与闸门判定零双源）。
func grantMemoryCheckerFor(repo repository.Repository, store *apiserver.GrantStore, defaultTtl int64) (workflow.AuthorizationChecker, *apiserver.GrantStore) {
	if store == nil || repo == nil {
		return nil, store
	}
	return grantMemoryChecker{store: store, repo: repo, defaultTtl: defaultTtl}, store
}
