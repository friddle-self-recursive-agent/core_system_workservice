// proposal_dedup380.go —— issue #380 装配半边：同内容提案已 apply 登记表读面。
//
// approvaldiff.Runner.ProposalAppliedLookup 注入源——judge 源头减产闸（guardProposalDedup）
// 的「已 apply 登记表」半边。读法=apply_log 里 Proposal 对象的入库行集（ok/noop 行）收提案名——
// 与审批面挂起半边（guardProposalDedup 内建 Repo/Drafts 读法）同名对账（bind-friddle 族
// 提案名确定性：BindFriddleProposalName(repo,key) 同 repo+issue 恒同名——名字是稳定身份，
// 正文半边随 run 号逐波漂移）。
//
// 纪律：只读投影查询（零写动作）；行窗收敛（apply_log 尾窗 500——读面防拖库同口径）；
// 行集缺席/查询失败=诚实空表。登记表行的摘要形态（rv/判定结果）随名单回带
// ——defer 理由固化可追溯。
package main

import (
	"context"
	"strconv"
	"strings"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/approvaldiff"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/opslog"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/repository"
	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// proposalLedgerLookup380 已 apply 登记表读面（apply_log 行窗 → Proposal 名 → 行摘要）。
// repo/store 缺席=nil（装配层零翻转——登记表半边缺席不拦，诚实缺口）。
func proposalLedgerLookup380(repo repository.Repository, store *opslog.SQLiteStore) approvaldiff.ProposalAppliedLookup {
	if repo == nil || store == nil {
		return nil
	}
	return &proposalLedger380{Store: store}
}

type proposalLedger380 struct {
	Store *opslog.SQLiteStore
}

// AppliedProposalNames apply_log 尾窗 Proposal 行集 → 提案名 → 登记表行摘要。
// 只认 ok/noop 入库行（denied/conflict 不算已 apply——红线 1：落地=成功事实）；
// 同名多行留最新（QueryApplies rv 降序——遍历首个即最新）。
func (p *proposalLedger380) AppliedProposalNames(_ context.Context) (map[string]string, error) {
	rows, err := p.Store.QueryApplies("", 500)
	if err != nil {
		return nil, err
	}
	out := map[string]string{}
	for i := range rows {
		r := rows[i]
		if r.Result != "ok" && r.Result != "noop" {
			continue
		}
		segs := strings.SplitN(r.Obj, "/", 3)
		if len(segs) != 3 || segs[0] != schemelib.KindProposal {
			continue // 非提案对象不入登记表指纹面
		}
		name := segs[2]
		if _, exists := out[name]; exists {
			continue // 已留最新行（rv 降序遍历序）
		}
		out[name] = "rv=" + strconv.FormatInt(r.ResourceVersion, 10) + " " + r.Result
	}
	return out, nil
}
