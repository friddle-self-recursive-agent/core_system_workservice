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
	"context"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/apiserver"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
	"gopkg.in/yaml.v3"
)

// grantMemoryChecker GrantStore 引擎侧适配（实现 workflow.AuthorizationChecker）。
// #458 围栏③档：fenceLookup 非 nil 时——workflow 对象 scope 派生收敛面域，主体断言 role
// 形态不触达该域=「越 scope 条目不参与判定」→ 保守视为未记住（回人审，围栏注记可见）；
// 域触达=③档放行（rv 一致前提下）。nil=①段既有行为零翻转（手动 run/无围栏面不收窄）。
type grantMemoryChecker struct {
	store      *apiserver.GrantStore
	repo       repository.Repository
	defaultTtl int64 // scheme 缺省审批有效期（秒，三态；permission.md 规则 6/7）
	// fenceLookup workflow 锚 → 对象 scope（#458——workflowDocObjects 同 precedence；
	// nil=围栏面缺席=不收窄）。
	fenceLookup func(wf string) (string, bool)
}

// fenceAdmitted 围栏收敛判定（③档——agent.role ∩ workflow.scope）：
// 无围栏面（lookup 缺席/未命中）=恒 admitted（上限缺席=不收窄）；
// 任一断言 role 形态触达收敛域=admitted（形态判交与 Role.Holds 同词汇表——系统层
// role/<system> 前缀、global 全局面、通配尾收敛）；全不触达=false（围栏吃掉全部条目）。
func (c grantMemoryChecker) fenceAdmitted(wf string) bool {
	if c.fenceLookup == nil {
		return true
	}
	scope, ok := c.fenceLookup(wf)
	if !ok || strings.TrimSpace(scope) == "" || workflow.FenceDomain(scope) == "global" {
		return true // global workflow/解析缺口=无围栏面（不静默收窄）
	}
	domain := workflow.FenceDomain(scope)
	roles := c.subjectRoles(wf)
	for _, r := range roles {
		if fenceRoleTouches(r, domain) {
			return true
		}
	}
	return len(roles) == 0 // 无主体断言=程序化通路（无围栏面语义——不收窄）
}

// subjectRoles workflow 锚 → 该 workflow 声明执行链的主体断言 role 形态集
// （spec.agent → Agent 对象 spec.roles 现读；缺席=空=程序化/未声明——不收窄）。
func (c grantMemoryChecker) subjectRoles(wf string) []string {
	if c.repo == nil {
		return nil
	}
	objs := workflowDocObjects(c.repo, wf)
	if len(objs) == 0 {
		return nil
	}
	decl := struct {
		Spec struct {
			Agent string `yaml:"agent"`
		} `yaml:"spec"`
	}{}
	if err := yaml.Unmarshal(objs[0].Content, &decl); err != nil || decl.Spec.Agent == "" {
		return nil
	}
	agentName := workflow.AgentRefName(decl.Spec.Agent)
	if agentName == "" {
		return nil
	}
	agentObjs, err := c.repo.List(context.Background(), schemelib.KindAgent, "")
	if err != nil {
		return nil
	}
	for _, o := range agentObjs {
		if o.Name != agentName {
			continue
		}
		ad := struct {
			Spec struct {
				Roles []string `yaml:"roles"`
			} `yaml:"spec"`
		}{}
		if err := yaml.Unmarshal(o.Content, &ad); err != nil {
			return nil
		}
		return ad.Spec.Roles
	}
	return nil
}

// fenceRoleTouches 主体断言 role 形态是否触达收敛域（形态判交——快照缺席时的兜底口径，
// 与 permission.scopeMatch 同词汇表：精确/前缀通配/域形前缀三种命中形）。
func fenceRoleTouches(roleRef, domain string) bool {
	r := strings.TrimSpace(roleRef)
	r = strings.TrimPrefix(strings.TrimPrefix(r, "role/"), "group/")
	if r == "" {
		return false
	}
	if r == "global/admin" || r == "global/*" {
		return true // admin 全域形态=触达任意域（③档只在无形态断言时才吃光——admin 授权面是显式 Role 对象授的）
	}
	if r == domain || r == "global" {
		return true
	}
	if base, ok := strings.CutSuffix(r, "/*"); ok {
		return domain == base || strings.HasPrefix(domain, base+"/")
	}
	if strings.HasPrefix(r, "systems/") {
		return strings.HasPrefix(domain, r) || strings.HasPrefix(r, domain)
	}
	return false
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
// #458 ③档：rv 一致 ∧ 围栏收敛后主体仍有触达条目=放行；围栏吃光=未记住回人审（注记形态
// grant-fence-denied 由引擎轨迹行承载）。
func (c grantMemoryChecker) Check(wf, action string, _ int64) (bool, bool, error) {
	if c.store == nil {
		return false, false, nil
	}
	remembered, hit := c.store.Check(wf, action, c.workflowRv(wf))
	if remembered && !c.fenceAdmitted(wf) {
		return false, hit != nil, nil // 围栏收敛吃光=回人审（缺口可见——非 stale 语义）
	}
	return remembered, hit != nil && !remembered, nil
}

// workflowGrantTtl 生效审批有效期（秒，三态）：Workflow spec.approval.grantTtl 显式声明
// 优先，缺席回落 scheme 缺省（装配面注入）——与 permissionMode 同款「对象覆写 > scheme 缺省」
// 优先级。解析在 workflow.DocsSpecs 投影与 scheme.ParseGrantTtl 单点承担，适配层不重复判形态。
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
// fenceLookup 非 nil=③档围栏收敛挂接（#458）；nil=①段既有行为零翻转。
func grantMemoryCheckerFor(repo repository.Repository, store *apiserver.GrantStore, defaultTtl int64) (workflow.AuthorizationChecker, *apiserver.GrantStore) {
	return grantMemoryCheckerForFenced(repo, store, defaultTtl, nil)
}

// grantMemoryCheckerForFenced 同 grantMemoryCheckerFor 带 #458 围栏解析面（装配层注入
// workflowDocObjects 派生的 scope 解析；nil=fenceLookup 缺席=不收窄）。
func grantMemoryCheckerForFenced(repo repository.Repository, store *apiserver.GrantStore, defaultTtl int64, fenceLookup func(wf string) (string, bool)) (workflow.AuthorizationChecker, *apiserver.GrantStore) {
	if store == nil || repo == nil {
		return nil, store
	}
	return grantMemoryChecker{store: store, repo: repo, defaultTtl: defaultTtl, fenceLookup: fenceLookup}, store
}
