// dedup40.go —— issue #40 judge 防重扇出（2026-11-29 批次3+文档差距波）：
// batch-judge briefing 的 issue 清单带「处理状态」标记，已处理项默认 defer，杜绝同一 issue
// 被多批重复修复（168 批修完 #22-#25、182 批又扇出重修的活体教训）。
//
// 状态判据（两条独立，命中任一=handled）：
//
//	① 回评记录：issue comments 含「已下发自动修复链」标记词 **且带 commit 落地词形
//	  （#129：commit=sha）** → 已有修复链处理记录；失败链回评（「已下发修复链（终态
//	  failed，零提交）」/老词形无 SHA）不算 handled——失败的修复链写了回评反而曾把 issue
//	  锁死（run379 实证：#108/#112/#114 零提交却被判 handled，每波 defer 永不重修）。
//	  回评后又有 reopened 事件（人重开=修没修对/重修诉求）→ 状态清零（re-fix 资格恢复）。
//	② 在途扇出：runs 投影存在 dedup 锚 fanout:<parent>:<n> 且 run 未收敛（未落
//	  converged/failed 终态）→ 该 issue 已有在途修复链，不重复扇出。**failed 终态不在
//	  在途集合**——失败链自动让位重发（#129 建议①：failed(inner-timeout/service-timeout)
//	  不进入 handled 集合；inFlightStatus 既有口径已把 failed 排除，本批补齐回评半边）。
//
// 执行面（双层）：
//   - 呈现层：状态注入 judge briefing（issue 行补 status 字段 + 系统词明示「默认 defer，
//     除非明确 re-fix 理由」）；
//   - 防越轨层：judge 对 handled 项判 fix 且理由无 re-fix 词形时，机械收敛回 defer
//     （理由固化防重依据——判决可审计，不依赖 LLM 自觉）。
//
// 用户明示（2026-11-29）：issue 不自动关闭——#40 的「修完自动关」（auto-close）部分
// **明确不实现**，回评说明即可；本文件只落防重半边。
package approvaldiff

import (
	"context"
	"encoding/json"
	"fmt"
	"io"
	"net/http"
	"reflect"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/workflow"
)

// fixCommentMarker 修复链回评标记词——与 I/examples/workflows/gh-issue-trigger.yaml 的
// issue-feedback 节点 body（「gh-issue-trigger 自动修复链已处理该 issue…」）同源；
// 改回评模板需同源改此处，否则 handled 判据静默失灵。兼容早期「已下发自动修复链」词形。
const fixCommentMarker = "自动修复链已处理"

var fixCommentMarkers = []string{fixCommentMarker, "已下发自动修复链"}

// fixChainCommitMarker 修复链**落地**回评标记词（#129 cmd/cored/ops_bridge.go enrichFeedbackBody
// 的 fix 分支 converged 词形「…commit=<sha>…」同源）——只有带本标记（有 commit SHA 落地）的
// 修复链回评才算 handled 证据；fixChainFailMarkers 词形（失败链回评）不进 handled 集合。
const fixChainCommitMarker = "commit="

// fixChainFailMarkers 失败链回评词形（#129 同源——ops_bridge.go fix 分支零提交词形）：
// 回评命中任一=该修复链未落地（零提交），防重判据不得把它当已处理。
var fixChainFailMarkers = []string{"已下发修复链（终态 failed，零提交）", "终态 failed"}

// ghAPIBase GitHub REST 基址（包内可注入——单测用 httptest 桩替换；生产恒 api.github.com，
// 不在测试里外呼 GitHub）。
var ghAPIBase = "https://api.github.com"

// reFixWords judge 明确 re-fix 理由的词形（理由含任一=承认重修正当，不机械收敛）。
var reFixWords = []string{"re-fix", "refix", "重开", "reopened", "重修", "修错", "修没修对", "未修对", "新评论"}

// inFlightStatuses 在途 run 状态词（终态 converged/failed/done//archived 之外的都算在途——
// triggered/running/suspended 均拦重复扇出）。
func inFlightStatus(status string) bool {
	// #398/#400 终态闭合集单点声明（workflow.IsTerminalRunStatus——含 cancelled/error 补齐；
	// 本函数额外把 "" 与 archived 计作非在途——重复扇出闸的既有口径）。
	if status == "" || status == "archived" {
		return false
	}
	return !workflow.IsTerminalRunStatus(status)
}

// issueKeys issue 批键提取（briefing JSON 行的 key 字段——状态判定的对齐锚）。
func issueKeys(issues []byte) []string {
	var rows []struct {
		Key string `json:"key"`
	}
	if err := json.Unmarshal(issues, &rows); err != nil {
		return nil
	}
	keys := make([]string, 0, len(rows))
	for _, r := range rows {
		if r.Key != "" {
			keys = append(keys, r.Key)
		}
	}
	return keys
}

// issueHandlingState 单个 issue 的处理状态（briefing 注入与防越轨收敛共用词形）。
type issueHandlingState struct {
	Key          string   `json:"key"`                      // issue 号
	Handled      bool     `json:"handled"`                  // 命中任一判据=已处理/在途
	FixCommentAt string   `json:"fixCommentAt,omitempty"`   // 最近修复链回评时间（RFC3339，可空）
	Reopened     bool     `json:"reopened,omitempty"`       // 回评后被人重开=状态清零（re-fix 资格恢复）
	InFlight     []string `json:"inFlightFanout,omitempty"` // 在途扇出 run 锚（fanout:<parent>:<n>）
	FailedChain  bool     `json:"failedChain,omitempty"`    // #129：修复链终态 failed（零提交）——回评在但不算 handled，自动重新可下发
	FailedRuns   []string `json:"failedRuns,omitempty"`     // #129：失败链 run 锚+分类（runs 投影——briefing 显式携带子链终态）
	Merged       bool     `json:"merged,omitempty"`         // #259：origin/main 已有锚定本 issue 的修复提交
	MergedCommit string   `json:"mergedCommit,omitempty"`   // #259：命中 commit（短 sha）
	MergedClosed bool     `json:"mergedClosed,omitempty"`   // #259：judge 已主动关闭（关闭失败=false 留缺口）
	// #360 close-on-merge 分型：merge≠deploy——merged commit 触碰运行时行为面
	// （internal/workflow|cmd/cored|web/src）且产线无换装实证（GhDeployEvent 锚定该 commit）
	// 时保持 open 转 deploy 待办（needs-deploy），不立即关闭。
	NeedsDeploy   bool   `json:"needsDeploy,omitempty"`   // 运行时面修复待部署实证（挂起中）
	NeedsDeployed bool   `json:"needsDeployed,omitempty"` // deploy 实证已到——本拍可走原关闭路
	NeedsDeployNote string `json:"needsDeployNote,omitempty"` // 挂起因由（briefing 词面）
	ExtFixed       bool   `json:"extFixed,omitempty"`       // #323：外部修复声明验证绿——已回评证据并关闭
	ExtVerifyFailed bool  `json:"extVerifyFailed,omitempty"` // #323：声明 commit 验证不绿——已回评差距，转修复稿路径
	ExtCommit      string `json:"extCommit,omitempty"`      // #323：外部声明的 commit（短 sha）
	Status       string   `json:"status"`                   // handled|handled-reopened|merged|failed-chain|open（briefing 词面）
}

// suggest 默认动作词（handled 且未重开=defer；其余=由 judge 正常判定）。
func (s *issueHandlingState) suggest() string {
	if s.Handled && !s.Reopened {
		return "defer"
	}
	return ""
}

// handlingIssueRepo 批判 issue 所属仓解析（#367）：timer 驱动的 batch-judge 父 run
// involved=Workflow/global/<workflow>（#321 同款词形），involvedRepo 直取末段得 workflow 名
// （gh-issue-trigger）——拼进 MainIssueFixCommit/REST 后 404/无检出 → checked=false 诚实降级
// → #259 合并事实闸与 #129 回评判据整段静默失灵（三链反复重派实证）。解析序：Repository/
// 锚直取 involvedRepo；否则走 issueRepoCandidates（workflow issue-list params.repo 声明，
// 与 issueBatch/批取同源）；全缺席回落 involvedRepo（单测/异构零翻转）。
func (r *Runner) handlingIssueRepo(ctx context.Context, run workflow.RunRecord) string {
	if strings.HasPrefix(run.Involved, "Repository/") {
		return involvedRepo(run.Involved)
	}
	if cands := r.issueRepoCandidates(ctx, run); len(cands) > 0 {
		return cands[0]
	}
	return involvedRepo(run.Involved)
}

// handlingStatuses 批量判定 issue 处理状态：在途扇出查 runs 投影（零外呼），回评记录查
// GitHub REST（ghIssueFixState——缺 token/网络失败=查不到=不标记，诚实降级不误拦）。
func (r *Runner) handlingStatuses(ctx context.Context, run workflow.RunRecord, keys []string) map[string]*issueHandlingState {
	out := make(map[string]*issueHandlingState, len(keys))
	repo := r.handlingIssueRepo(ctx, run) // #367：timer 父 run 不再把 workflow 名当仓名
	// ② 在途扇出：runs 投影 dedup 锚扫描（Runs 缺席或装配层注入 typed-nil 读面=查不到=不标记）。
	// #111：判据扩到任意非终态 run 锚（fanout 子链锚 + involved#<n>），弥合连发波次的子链竞态；
	// 原 fanout-only 口径由 inFlightIssueAnchors 首分支完整保留（#40 回归零翻转）。
	inFlight := inFlightIssueAnchorsMemo(r.Runs, r.Memo)
	for _, k := range keys {
		// #231：状态查询预算到点即停，保留已查到部分继续判——不把整个 judge 拖死。
		if err := ctx.Err(); err != nil {
			break
		}
		st := &issueHandlingState{Key: k, Status: "open"}
		if anchors := inFlight[k]; len(anchors) > 0 {
			st.Handled = true
			st.InFlight = anchors
		}
		// ① 回评记录（REST；Generator/Repo 缺席或网络失败=skip——不把查不到当已处理）。
		// r.G 缺席（单测纯投影桩/装配未注入）时只走在途扇出判据，不冒充 REST 已查。
		// #129：失败链回评（终态 failed/零提交）不算 handled——它反而曾把 issue 锁死
		// （每波 defer、零修复下发）；只有带 commit=sha 落地词形的回评才是处理证据。
		if repo != "" && r.G != nil {
			lastFix, chainFailed, reopenedAfter, ok := r.G.ghIssueFixState(ctx, repo, k)
			if ok && !lastFix.IsZero() {
				if chainFailed {
					st.FailedChain = true
					st.FixCommentAt = lastFix.UTC().Format(time.RFC3339)
				} else {
					st.Handled = true
					st.FixCommentAt = lastFix.UTC().Format(time.RFC3339)
					st.Reopened = reopenedAfter // 重开在回评之后=状态清零
				}
			} else if ok && reopenedAfter && !st.Handled {
				// 无回评但重开过：正常进批（重开即重修），不标记。
			}
		}
		// ③ 已合入 main（#259）：跨批已修但未关闭的 issue——main 上有锚定本 issue 的
		// fix/feat/docs commit 即判已处理；重开事件优先（重开=重修诉求，不能被旧 commit 锁死）。
		// 与回评判据独立：回评可能缺失/无 SHA，但 main 上的修复提交是更强的落地证据。
		if r.IssueMergedLookup != nil && repo != "" && ctx.Err() == nil {
			if sha, checked := r.IssueMergedLookup(ctx, repoNameOf(repo), k); checked && sha != "" {
				st.Merged = true
				st.MergedCommit = sha
				if !st.Reopened {
					st.Handled = true
					st.FailedChain = false
				}
			}
		}
		if st.Handled {
			if st.Reopened {
				st.Status = "handled-reopened"
			} else if st.Merged {
				st.Status = "merged"
			} else {
				st.Status = "handled"
			}
		}
		// 已合入且未重开=直接关闭（#259：不建子 run；关闭失败留缺口，下一批重试）。
		// #360 close-on-merge 分型：merge 只证明代码就绪，不证明产线运行——merged commit
		// 触碰运行时行为面且无 deploy 实证时保持 open（标 needs-deploy 转 deploy 待办），
		// 不立即关；deploy 实证（GhDeployEvent 锚定该 commit）到位后下一拍走原关闭路。
		if st.Merged && !st.Reopened && r.IssueClose != nil && ctx.Err() == nil {
			if touched, checked := commitTouchesRuntimeFaces(ctx, repoNameOf(repo), st.MergedCommit); checked && touched {
				// #367：实证单点 DeployEvidence360（与 cmd/cored repo-push 对账闸同源零分叉）——
				// runs 投影 deploy 事件 或 产线版本探针（ProdBuildCommit=本进程 buildCommit，
				// 与 GET /v1/version 同源）任一命中 → 回评【deploy-evidence】实证词形再走关闭路。
				// 原 DeployEvidenceFor-only 判据在「外部换装、无 GhDeployEvent 落账」环境下
				// 永远查不到实证 → merged 运行时面修复 needs-deploy 挂死、issue 永不闭合。
				if ok, note := DeployEvidence360(ctx, repoNameOf(repo), st.MergedCommit, r.ProdBuildCommit, r.Runs); ok {
					st.NeedsDeployed = true // 产线已跑上新代码——原关闭路放行（回评+关闭不再 reopen）
					if r.IssueComment != nil {
						if err := r.IssueComment(ctx, repo, k, note); err != nil && r.G != nil && r.G.Logf != nil {
							r.G.Logf("judge: issue #%s deploy 实证回评失败（缺口留痕）: %v", k, err)
						}
					}
					if r.G != nil && r.G.Logf != nil {
						r.G.Logf("judge: issue #%s merged commit=%s 触碰运行时面，deploy/版本实证已到 → 回评实证并放行关闭", k, st.MergedCommit)
					}
				} else {
					st.NeedsDeploy = true
					st.NeedsDeployNote = needsDeployHoldBody(st)
					if r.IssueComment != nil {
						if err := r.IssueComment(ctx, repo, k, st.NeedsDeployNote); err != nil && r.G != nil && r.G.Logf != nil {
							r.G.Logf("judge: issue #%s needs-deploy 回评失败（缺口留痕）: %v", k, err)
						}
					}
					if r.IssueLabel != nil {
						if err := r.IssueLabel(ctx, repo, k, needsDeployLabel); err != nil && r.G != nil && r.G.Logf != nil {
							r.G.Logf("judge: issue #%s needs-deploy 标签失败（缺口留痕）: %v", k, err)
						}
					}
					if r.G != nil && r.G.Logf != nil {
						r.G.Logf("judge: issue #%s merged commit=%s 触碰运行时面且无 deploy 实证 → 保持 open（needs-deploy 转 deploy 待办，不立即关）", k, st.MergedCommit)
					}
				}
			}
			// 挂起中不关（本拍转待办）；放行/纯仓内产物/触碰面不可判定（checked=false 不冒充
			// 结论）=原 #259 行为面零翻转。
			if !st.NeedsDeploy {
				if err := r.IssueClose(ctx, repo, k); err != nil {
					if r.G != nil && r.G.Logf != nil {
						r.G.Logf("judge: issue #%s 已合入 main（commit=%s）但关闭失败: %v", k, st.MergedCommit, err)
					}
				} else {
					st.MergedClosed = true
				}
			}
		}
		out[k] = st
	}
	// ③ runs 投影失败链并入（#129 建议③——runs 注入面显式携带子链终态；REST 缺席时
	// 失败终态同样可判 failed-chain，不再只靠回评词形）。
	mergeFailedChains(out, failedChainRuns(r.Runs))
	// #219：无 issue 锚的失败 run（终止重派/重启截断/整仓父波）独立上报，不进处理状态——
	// 它们既不是任何批内 issue 的失败链证据，也不能被 judge 当 issue 键消费。
	if orphans := orphanFailedRuns(r.Runs); len(orphans) > 0 && r.G != nil && r.G.Logf != nil {
		r.G.Logf("judge: run %d 孤儿失败 run %d 条（无 issue 锚，独立上报不入合判）: %s",
			run.Run, len(orphans), strings.Join(orphans, ", "))
	}
	for _, st := range out {
		if !st.Handled && st.FailedChain {
			st.Status = "failed-chain" // #129：失败链≠已处理——briefing 明示重新可下发
		}
	}
	// #360 reopen 洗牌抑制：needs-deploy 挂起项被人重开时，judge 词面明示「优先重派在途
	// 同链而非重新全量判定」——修复代码已在 main、只差产线换装，重新全量判定不产生新事实，
	// 只会重演关闭/重开洗牌（保留上下文=重派在途链）。
	markNeedsDeployReopened(out)
	return out
}

// markNeedsDeployReopened needs-deploy 挂起项的 reopened 状态标注（#360——词面
// needs-deploy-reopened；briefing 行由 annotateIssueBatch 同词形分支承接）。
func markNeedsDeployReopened(states map[string]*issueHandlingState) {
	for _, st := range states {
		if st.Reopened && st.NeedsDeploy {
			st.Status = "needs-deploy-reopened"
		}
	}
}

// runsReadable 读面可用性判定：nil 接口与「接口装着 typed-nil 指针」（装配层漏注入的
// *RunLog）都视为缺席——State() 会直接解引用，漏判即 panic。反射只查指针 Kind，
// 不触碰实现细节，任何 ChildRunReader 实现同口径。
func runsReadable(runs ChildRunReader) bool {
	if runs == nil {
		return false
	}
	v := reflect.ValueOf(runs)
	return v.Kind() != reflect.Ptr || !v.IsNil()
}

// annotateIssueBatch briefing 状态注入：issue 行 JSON 补 handling 字段 + 尾部状态清单
// （judge 词面可读——LLM 不必从 raw JSON 自行提取）。
func annotateIssueBatch(issues []byte, states map[string]*issueHandlingState) []byte {
	var rows []map[string]any
	if err := json.Unmarshal(issues, &rows); err != nil || len(rows) == 0 {
		return issues // 批词形不可解析=原样透传（不冒充状态）
	}
	var lines []string
	for _, row := range rows {
		k, _ := row["key"].(string)
		st, ok := states[k]
		if !ok || st.Status == "open" {
			continue
		}
		row["handling"] = st.Status
		line := "- issue #" + k + "："
		if st.Reopened && st.NeedsDeploy {
			// #360 reopen 洗牌抑制：挂起项被重开=优先重派在途同链（保留上下文），不重新全量判定。
			line += "needs-deploy 挂起项被人重开（commit=" + st.MergedCommit + " 已在 main，只差产线换装）→ 优先重派在途同链而非重新全量判定；产线部署实证到位后下一拍自动回评并关闭"
		} else if st.Reopened {
			line += "曾有修复链回评但 issue 已被重开（re-fix 资格恢复，可正常判定）"
		} else if st.ExtFixed {
			// #323：外部修复声明验证绿——已回评证据并关闭，不重复下发。
			line += "外部修复声明已实证验收（commit=" + st.ExtCommit + "）→ 已回评证据并关闭，不重复下发"
		} else if st.ExtVerifyFailed {
			// #323：声明 commit 验证不绿——差距已回评，转正常修复稿路径（可判 fix）。
			line += "外部修复声明（commit=" + st.ExtCommit + "）verify 实证不绿，差距已回评 → 转正常修复稿路径（可正常下发修复）"
		} else if st.Merged {
			// #259/#360：main 上已有修复提交——不建空 worktree 子 run；judge 直接关闭/跳过。
			// #360 分型词面：触碰运行时面且无 deploy 实证=needs-deploy 挂起（保持 open 转
			// deploy 待办），judge 不得据此判已终了；deploy 实证已到=关闭放行（本拍落地）。
			line += "origin/main 已有锚定本 issue 的修复提交（commit=" + st.MergedCommit + "）→ 已合入，不重复下发（judge 直接关闭，不建子 run）"
			switch {
			case st.NeedsDeploy:
				line = "- issue #" + k + "：origin/main 已有修复提交（commit=" + st.MergedCommit +
					"）但触碰运行时行为面且产线无换装实证 → needs-deploy 挂起中（保持 open 转 deploy 待办，部署实证到位后下一拍自动回评并关闭；#360 merge≠deploy）"
			case st.NeedsDeployed:
				line += "（deploy 实证已到——本拍按产线已运行新代码关闭）"
			}
			if st.MergedClosed {
				line += "（已关闭）"
			} else if !st.NeedsDeploy {
				line += "（关闭缺口：下一批重试关闭）"
			}
		} else if st.FailedChain {
			// #129：失败链回评不是已处理——明示重新可下发（不拦 fix）；runs 投影
			// 失败终态（inner/service-timeout 分类）显式入词面（建议③）。
			line += "此前修复链终态 failed（零提交，无 commit 落地）→ 不算已处理，可正常下发修复"
			if len(st.FailedRuns) > 0 {
				line += "（失败链：" + strings.Join(st.FailedRuns, ", ") + "）"
			}
			if st.FixCommentAt != "" {
				line += "（失败链回评 " + st.FixCommentAt + "）"
			}
			if len(st.InFlight) > 0 {
				line += "（另有在途：" + strings.Join(st.InFlight, ", ") + "——在途滤重仍生效）"
			}
		} else {
			line += "已有修复链处理记录/在途扇出 → 默认 defer（在途滤重，不重复下发）"
			if len(st.InFlight) > 0 {
				line += "（在途：" + strings.Join(st.InFlight, ", ") + "）"
			}
			if st.FixCommentAt != "" {
				line += "（回评 " + st.FixCommentAt + "）"
			}
		}
		lines = append(lines, line)
	}
	if len(lines) == 0 {
		return issues // 全 open：原样透传（不输出空清单——judge briefing 词形零扰动）
	}
	out, err := json.Marshal(rows)
	if err != nil {
		return issues
	}
	var b strings.Builder
	b.WriteString("\n处理状态清单（judge 防重扇出）：\n")
	for _, line := range lines {
		b.WriteString(line + "\n")
	}
	return append(out, []byte(b.String())...)
}

// guardHandledFixes 防越轨收敛：judge 对 handled（未重开）项判 fix 且理由无 re-fix 词形
// → 机械改 defer（理由固化防重依据）。#129：failed-chain（失败链零提交）不收敛——失败链
// 把 issue 锁死正是本 issue 要拆的闸。返回改写数。
func guardHandledFixes(items []planItem, states map[string]*issueHandlingState) int {
	n := 0
	for i := range items {
		if items[i].Action != "fix" {
			continue
		}
		st, ok := states[items[i].Key]
		if !ok || !st.Handled || st.Reopened {
			continue
		}
		low := strings.ToLower(items[i].Reason)
		reFix := false
		for _, w := range reFixWords {
			if strings.Contains(low, w) || strings.Contains(items[i].Reason, w) {
				reFix = true
				break
			}
		}
		if reFix {
			continue // judge 明确给出 re-fix 理由——放行
		}
		items[i].Action = "defer"
		items[i].Reason = "judge 防重扇出：该 issue 已有修复链处理记录/在途扇出（#" + items[i].Key +
			"），默认 defer 不重复下发；judge 原判 fix 但未给出明确 re-fix 理由" +
			mergeReason(items[i].Reason)
		n++
	}
	return n
}

// mergeReason 保留 judge 原理由（空=省略）。
func mergeReason(reason string) string {
	if strings.TrimSpace(reason) == "" {
		return ""
	}
	return "（原理由：" + reason + "）"
}

// dropMergedItems #259：已合入 main（未重开）的 issue 从计划项剔除——不建子 run。
// 处理状态已在 handlingStatuses 里直接关闭 issue；若仍留在计划里，最轻也会扇出一条
// defer 子链，重演「无改动可审」的父 join 拖尾。返回剔除后的项与剔除数。
func dropMergedItems(items []planItem, states map[string]*issueHandlingState) ([]planItem, int) {
	if len(items) == 0 || len(states) == 0 {
		return items, 0
	}
	out := items[:0]
	dropped := 0
	for _, it := range items {
		if st := states[it.Key]; st != nil && ((st.Merged && !st.Reopened) || st.ExtFixed) {
			dropped++
			continue
		}
		out = append(out, it)
	}
	return out, dropped
}

// hasFixMarker 回评文本判据（多词形兼容：现行模板词 + 早期词形）。
func hasFixMarker(body string) bool {
	for _, m := range fixCommentMarkers {
		if strings.Contains(body, m) {
			return true
		}
	}
	return false
}

// hasFixChainCommitMarker 回评带 commit 落地词形（#129 fixChainCommitMarker——
// fix 回评正文带 commit SHA 才算修复落地证据）。
func hasFixChainCommitMarker(body string) bool {
	return strings.Contains(body, fixChainCommitMarker)
}

// hasFixChainFailMarker 回评带失败链词形（#129 fixChainFailMarkers——
// 「已下发修复链（终态 failed，零提交）」回评不得计为 handled）。
func hasFixChainFailMarker(body string) bool {
	for _, m := range fixChainFailMarkers {
		if strings.Contains(body, m) {
			return true
		}
	}
	return false
}

// HasFixChainCommitMarker 落地词形判据导出面（#129——cmd/cored 回评词形与 judge 判据
// 同源回归测试用；词形漂移即测试红）。
func HasFixChainCommitMarker(body string) bool { return hasFixChainCommitMarker(body) }

// HasFixChainFailMarker 失败链词形判据导出面（#129 同上——跨包同源校验）。
func HasFixChainFailMarker(body string) bool { return hasFixChainFailMarker(body) }

// ghIssueFixState GitHub REST 查单 issue 回评记录与重开事件：
// 返回 (最近修复链回评时间, 回评是否为失败链（终态 failed/零提交——不算 handled）,
// 回评后是否被重开, ok)。ok=false=网络/凭证缺席（不标记）。
// #129 判据：修复链回评分三路——失败链词形（终态 failed/零提交）与落地词形（commit=sha）
// 显式分类；老词形（无 #129 词形）保守按失败链处理（零提交不可证≠已处理——run379
// 实证零提交回评冒充 handled 把 issue 永久锁死）。
func (g *Generator) ghIssueFixState(ctx context.Context, repo, num string) (time.Time, bool, bool, bool) {
	if repo == "" || num == "" {
		return time.Time{}, false, false, false
	}
	if !strings.Contains(repo, "/") {
		if owner := g.ghOwner(ctx); owner != "" {
			repo = owner + "/" + repo
		}
	}
	client := &http.Client{Timeout: 10 * time.Second}
	mk := func(url string) *http.Request {
		req, err := http.NewRequestWithContext(ctx, http.MethodGet, url, nil)
		if err != nil {
			return nil
		}
		// #329 GH 凭据面统一经 secretRef → secrets-db（env 仅降级后备）；声明 ref 解析失败=显式缺口。
		tok, _, tokErr := g.ghToken()
		if tokErr != nil {
			g.trace("gh 凭据解析失败（修复链回评扫描）: " + tokErr.Error())
			return nil
		}
		if tok != "" {
			req.Header.Set("Authorization", "Bearer "+tok)
		}
		return req
	}
	// 回评：取最近 50 条（修复链标记词命中取最近一条——失败链词形同样命中标记族，
	// 词形分类决定 handled 资格）。
	lastFix := time.Time{}
	chainFailed := false
	if req := mk(fmt.Sprintf(ghAPIBase+"/repos/%s/issues/%s/comments?per_page=50", repo, num)); req != nil {
		if resp, err := client.Do(req); err == nil {
			if resp.StatusCode == http.StatusOK {
				var cs []struct {
					Body      string    `json:"body"`
					CreatedAt time.Time `json:"created_at"`
				}
				if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&cs) == nil {
					for _, c := range cs {
						// 标记族扩到失败链词形（#129）：「已下发修复链（终态 failed，零提交）」
						// 也算修复链回评——只是不算 handled 证据。
						if c.CreatedAt.After(lastFix) && (hasFixMarker(c.Body) || hasFixChainFailMarker(c.Body)) {
							lastFix = c.CreatedAt
							if hasFixChainFailMarker(c.Body) || !hasFixChainCommitMarker(c.Body) {
								chainFailed = true
							} else if sha := commitShaOf(c.Body); sha != "" {
								// 回评写「commit=sha」时校验它是否真在基线 main 上：
								// 不在=没落地→按失败链处理（#224/#185 实证：否则永久 handled→defer）；
								// 本机判定不了（无检出/git 错）=不降级，维持 handled。
								if landed, checked := commitLandState(ctx, repoNameOf(repo), sha); checked && !landed {
									chainFailed = true
								} else {
									chainFailed = false
								}
							} else {
								chainFailed = false
							}
						}
					}
				}
			}
			_ = resp.Body.Close()
		}
	}
	if lastFix.IsZero() {
		return time.Time{}, false, false, true // 无修复链回评：ok（未标记），重开事件无需再看
	}
	// 重开事件：任一 reopened 晚于最近修复链回评=状态清零（失败链回评不算锚——
	// 失败链本就不拦重修，重开只对已落地 handled 语义有意义）。
	reopenedAfter := false
	if !chainFailed {
		if req := mk(fmt.Sprintf(ghAPIBase+"/repos/%s/issues/%s/events?per_page=50", repo, num)); req != nil {
			if resp, err := client.Do(req); err == nil {
				if resp.StatusCode == http.StatusOK {
					var evs []struct {
						Event     string    `json:"event"`
						CreatedAt time.Time `json:"created_at"`
					}
					if json.NewDecoder(io.LimitReader(resp.Body, 2<<20)).Decode(&evs) == nil {
						for _, e := range evs {
							if e.Event == "reopened" && e.CreatedAt.After(lastFix) {
								reopenedAfter = true
								break
							}
						}
					}
				}
				_ = resp.Body.Close()
			}
		}
	}
	return lastFix, chainFailed, reopenedAfter, true
}
