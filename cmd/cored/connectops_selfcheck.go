// connectops_selfcheck.go —— connectops 执行面启动自检（#228）。
//
// 背景（2026-12-01 实际）：cored 启动缺 CORE_SYSTEM_CONNECTOPS_RUN → connectops 执行=off，
// 129 个 Feedback-converged run 零回帖、GitHub 零评论，且只有启动日志一行、无人可见。
// 本文件把「配置缺席」从日志行升级为可见事件：connectops=off 且 workflow 声明里存在交付类
// 节点（issue-comment/issue-close/repo-push/release-publish）时发一条 Escalate（level=error，
// 稳定 dedup 键防重复启风暴）——可见性靠事件，不靠人读日志。
//
// 落点 fail-closed 由引擎侧保证（internal/workflow/advance.go：交付节点遇 ConnectOpsRunner
// 缺席显式失败终态），本自检只负责启动期可见性；事件发布 best-effort——失败只 stderr 注记，
// 不翻转启动（自检非权威，落点仍会显式失败）。
package main

import (
	"context"
	"sort"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventbus"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/eventpub"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/scheme"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// connectOpsSelfCheckEventType 承载启动自检回执的已注册事件类型。复用恒注册的 Escalate
// （signal_miss.go 同口径——跨仓 scheme 声明面不在本 issue 最小改动面内），显式 level=error。
const connectOpsSelfCheckEventType = schemelib.EventTypeEscalate

// deliveryNodeHit 一个 workflow 声明面的交付类 connectops 节点（自检留痕形态）。
type deliveryNodeHit struct {
	Workflow string
	Node     string
	Op       string
}

func (h deliveryNodeHit) String() string { return h.Workflow + ":" + h.Node + "(" + h.Op + ")" }

// workflowDeliveryNodes 扫描文档库 Workflow 声明里的交付类 connectops 节点（#228 自检判据）。
// 零缓存现读现投（与 Specs 热装载同口径）；文档库缺席/读失败=空（自检非权威，落点仍
// fail-closed）。同名对象按 workflowDocLookup 同源优先级投影（global 优先）。
func workflowDeliveryNodes(repo repository.Repository) []deliveryNodeHit {
	if repo == nil {
		return nil
	}
	objs, err := repo.List(context.Background(), schemelib.KindWorkflow, "")
	if err != nil {
		return nil
	}
	seen := map[string]bool{}
	var names []string
	for _, o := range objs {
		if o == nil || strings.TrimSpace(o.Name) == "" || seen[o.Name] {
			continue
		}
		seen[o.Name] = true
		names = append(names, o.Name)
	}
	sort.Strings(names) // 确定性：事件载荷/去重键跨重启稳定
	specs := workflow.DocsSpecs{Lookup: workflowDocLookup(repo)}
	var hits []deliveryNodeHit
	for _, name := range names {
		view := specs.ResolveSpec(name)
		for _, n := range view.Nodes {
			if n.Unit == schemelib.NodeUnitConnectops && workflow.IsDeliveryOp(n.Op) {
				hits = append(hits, deliveryNodeHit{Workflow: name, Node: n.Name, Op: n.Op})
			}
		}
	}
	sort.Slice(hits, func(i, j int) bool { return hits[i].String() < hits[j].String() })
	return hits
}

// connectOpsStartupCheck 启动自检：connectops=off 且 workflow 声明含交付类节点 → Escalate。
// logf 可为 nil（测试/静默装配）；bus/sch 缺席=只留 stderr 注记（缺口仍可见）。
func connectOpsStartupCheck(repo repository.Repository, bus *eventbus.Bus, sch *scheme.Scheme, logf func(string, ...any)) {
	if sch.FacesOver(scheme.FacesConfig{}).ConnectOpsRun == "on" { // #270 B5（env 兜底在 FacesOver 内）
		return // 执行面已挂接：无缺口
	}
	if logf == nil {
		logf = func(string, ...any) {}
	}
	if repo == nil {
		logf("connectops 执行=off：文档库未挂接——无法扫描 workflow 交付节点声明（落点仍按交付 op fail-closed）")
		return
	}
	hits := workflowDeliveryNodes(repo)
	if len(hits) == 0 {
		logf("connectops 执行=off：workflow 声明未检出交付类节点（issue-comment/issue-close/repo-push/release-publish）——零翻转")
		return
	}
	parts := make([]string, len(hits))
	for i, h := range hits {
		parts[i] = h.String()
	}
	msg := "connectops 执行=off 但 workflow 声明了交付类节点（" + strings.Join(parts, ", ") +
		"）——落点将 fail-closed 显式失败，"
	logf("%s", msg)
	if bus == nil || sch == nil {
		return // 总线/注册面缺席=只留 stderr，自检非权威
	}
	pub := &eventpub.Publisher{Sch: sch, Bus: bus}
	involved := "Workflow/global/" + hits[0].Workflow
	if _, err := pub.PublishAs(eventpub.Request{
		Type:     connectOpsSelfCheckEventType,
		Involved: involved,
		Level:    "error",
		// 稳定键：同一批声明跨重启/多轮只回执一次（#88 语义 dedup 同因合并）。
		DedupKey: "connectops-off-delivery-decl:" + strings.Join(parts, ","),
	}, eventpub.SourceSystem); err != nil {
		logf("connectops 启动自检 Escalate 发布失败（stderr 已留痕，落点仍 fail-closed）: %v", err)
	}
}
