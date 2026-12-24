// dedup380.go —— issue #380 同内容提案去重（内容指纹 + 源头减产）。
//
// 2026-12-08 盲批教训：同一提案（同目标文档 + 同正文）被多波重复派发成 5 条 identical
// 链 → 审批中心 5 张一模一样的卡 → 用户盲批 5 次（同内容重复 apply 5 次）。根因：fanout/
// 重派只查 issue 处理状态（#40/#111——commit/在途链维度），不查「审批面与已 apply 登记表」
// 里是否已有同类提案；每波 judge 各自成链各自产稿，同一裁决点反复占卡。
//
// 三件（零新写路径零旁路——批准仍走 console:approve|reject 既有判定通路）：
//  1. Fingerprint（内容指纹单点）：sha256(kind + "/" + scope + "/" + identity + "\n" + body)
//     前 16 hex（与 lessongap.LessonKey 同宽形态）。前端 `proposalFpOf`
//     （approvals-model.js + core/fingerprint.js）同算法同形态——「badge 同类 N 条」的
//     合并域与后端登记表半边同一把尺，跨端同类判定零分叉。identity=目标身份（提案落点/
//     影响面锚——同内容重复提交常换对象名，目标身份才是「同一提案」的稳定半边）；
//     body=提案正文形态（标题+摘要+验收——判定六要素中不随波次漂移的部分）。
//  2. guardProposalDedup（源头减产，judge 写入前执行）：bind-friddle 族提案名确定性
//     （BindFriddleProposalName(repo,key) 同 repo+issue 恒同名）——同名提案已在
//     ① 审批面挂起（草稿缓存 pending / 在册对象 submitted）或 ② 已 apply 登记表
//     （ProposalAppliedLookup 注入面）→ 该计划项机械收敛 defer，理由固化「同类提案
//     已挂起/已批」+ 命中面形态（可审计可追溯，不依赖 LLM 自觉）。#344 handled 滤重的
//     同类扩展——读法=审批面与已 apply 登记表，而非只看 issue 处理状态。
//     （bind-friddle 内容半边随 run 号逐波漂移，名字才是稳定身份；内容级合并由前端
//     proposalDupGroupsOf 承载——两半各取稳定锚，互。）
//  3. Dedupe 纪律：只读投影查询（Repo.List/Get + Drafts.List + 注入面），零写动作；
//     查询面缺席=诚实不拦。
package approvaldiff

import (
	"context"
	"crypto/sha256"
	"encoding/hex"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/draft"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/proposal"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// Fingerprint 内容指纹（单点，kind/scope/identity/body 四段）：sha256 前 16 hex。
// 前端 core/fingerprint.js proposalFingerprintOf 同算法同形态（跨端互证向量见 dedup380_test）。
// 输入空白按空串参与哈希——零值指纹是合法指纹。
func Fingerprint(kind, scope, identity, body string) string {
	sum := sha256.Sum256([]byte(strings.TrimSpace(kind) + "/" + strings.TrimSpace(scope) + "/" +
		strings.TrimSpace(identity) + "\n" + strings.TrimSpace(body)))
	return hex.EncodeToString(sum[:])[:16]
}

// ProposalAppliedLookup 已 apply 登记表读面（#380 注入面；装配层喂 apply_log/对象库投影；
// nil=登记表半边缺席不拦——只拦审批面挂起半边，缺口可见）。返回 提案名 → 登记表行摘要
// （如 "rv=3 ok"——理由固化留痕用）；空表=无命中。
type ProposalAppliedLookup interface {
	AppliedProposalNames(ctx context.Context) (map[string]string, error)
}

// proposalDedupHit 单条同类命中证据（defer 理由固化用；Where=哪里命中——可审计）。
type proposalDedupHit struct {
	Name   string // 提案名（bind-friddle 族确定性——同 repo+issue 同名）
	Where  string // 命中面：ledger（已 apply 登记表）| submitted（审批面在册对象）| draft（待批草稿）
	Detail string // 登记表行摘要（rv/判定词——ledger 半边留痕；空=挂起面无此字段）
}

// guardReason380 defer 判定形态（plan 项 reason 固化——judge 文档与审批 judge 可见）。
func guardReason380(hit proposalDedupHit) string {
	where := map[string]string{
		"ledger":    "已 apply 登记表（同类提案已批准/入库）",
		"submitted": "审批面在册（同类提案已挂起待批）",
		"draft":     "审批面草稿（同类提案待批中）",
	}[hit.Where]
	if where == "" {
		where = hit.Where
	}
	return "judge 同类提案滤重（#380）：同内容提案" + where + "（提案 " + hit.Name +
		strings.TrimSpace(detailSuffix(hit.Detail)) + "），不重复派链产稿——批准后其余同类收敛「同类已批」"
}

// detailSuffix 登记表行摘要后缀（空=空串；非空="；" 前缀衔接）。
func detailSuffix(detail string) string {
	if strings.TrimSpace(detail) == "" {
		return ""
	}
	return "；" + strings.TrimSpace(detail)
}

// pendingProposalNames 审批面挂起提案名集（草稿 pending 优先、在册 submitted 次之——
// 同名时挂起面是更强证据）。ds/repo 缺席=该半边空集（诚实不拦）。
func pendingProposalNames(ctx context.Context, ds *draft.Store, repo repository.Repository) map[string]proposalDedupHit {
	out := map[string]proposalDedupHit{}
	if ds != nil {
		for _, d := range ds.List() {
			if d == nil || d.Stale() || d.Kind != schemelib.KindProposal {
				continue // 作废稿/非提案不占待批面（保留稿才是实际）
			}
			if spec, ok := proposal.Parse(d.Content); !ok || spec.Status != proposal.StatusSubmitted {
				continue // 非待批形态不算同类挂起
			}
			if _, exists := out[d.Name]; !exists {
				out[d.Name] = proposalDedupHit{Name: d.Name, Where: "draft"}
			}
		}
	}
	if repo != nil {
		objs, err := repo.List(ctx, schemelib.KindProposal, "")
		if err == nil {
			for _, o := range objs {
				if o == nil {
					continue
				}
				spec, ok := proposal.Parse(o.Content)
				if !ok || spec.Status != proposal.StatusSubmitted {
					continue
				}
				if _, exists := out[o.Name]; !exists {
					out[o.Name] = proposalDedupHit{Name: o.Name, Where: "submitted"}
				}
			}
		}
	}
	return out
}

// ledgerProposalNames 已 apply 登记表提案名集（lookup 缺席/查询失败=空表诚实）。
func ledgerProposalNames(ctx context.Context, lookup ProposalAppliedLookup) map[string]proposalDedupHit {
	out := map[string]proposalDedupHit{}
	if lookup == nil {
		return out
	}
	m, err := lookup.AppliedProposalNames(ctx)
	if err != nil {
		return out
	}
	for name, detail := range m {
		if strings.TrimSpace(name) == "" {
			continue
		}
		out[name] = proposalDedupHit{Name: name, Where: "ledger", Detail: detail}
	}
	return out
}

// guardProposalDedup 源头减产闸（judge 计划写入前、guardBindFriddle 之前执行）：
// 对每个 defer 计划项按其 bind-friddle 确定性提案名查审批面挂起/已 apply 登记表，命中任一
// → 机械收敛 defer（理由固化命中面——LLM 自觉之外的第二道闸；#345 的产稿状态机不动，
// 本闸在它之前把「同类已挂起/已批」的项提前固化理由，审批面不再堆 identical 卡）。
// 返回收敛条数（理由已写回 item.Reason——与 #40/#111 guard 同款纪律）。
func (r *Runner) guardProposalDedup(ctx context.Context, items []planItem,
	ds *draft.Store, repo repository.Repository, lookup ProposalAppliedLookup, repoName string) int {
	if r == nil || len(items) == 0 || strings.TrimSpace(repoName) == "" {
		return 0
	}
	hits := pendingProposalNames(ctx, ds, repo)
	for name, h := range ledgerProposalNames(ctx, lookup) {
		if _, exists := hits[name]; !exists { // 登记表优先（已批=更强证据）
			hits[name] = h
		}
	}
	if len(hits) == 0 {
		return 0
	}
	n := 0
	for i := range items {
		it := &items[i]
		if it.Action != "defer" || it.BindFriddle {
			continue // 已收敛项/bind 项不重复改写（guardBindFriddle 自有状态机）
		}
		propName := BindFriddleProposalName(repoName, it.Key)
		hit, ok := hits[propName]
		if !ok {
			continue
		}
		it.Reason = guardReason380(hit) + "；" + strings.TrimSpace(it.Reason)
		n++
	}
	return n
}
