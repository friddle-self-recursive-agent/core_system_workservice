// run_title.go —— run 任务名（issue #339）：run 创建时命名任务并全链路展示。
//
// 取名口径（function 确定性优先）：
//   - TimerTick → workflow 名 + 触发时刻（时间窗一眼可读）；
//   - SystemChannel → 「应用 <对象名>」（objKey 尾段——文档/动作提炼）；
//   - involved 带 issue 形态（Repository/…/<repo>#<N>，gh-issue-trigger fanout 同形态）
//     → 「#N <issue 标题>」（标题经 IssueTitle 缓存面命中才落；缓存未命中=留空交给异步补名）；
//   - 其它 trigger 类型：从 involved/target 提炼对象名（尾段；空=留空）。
//
// 无确定语义源时 TitleSummarizer（LLM 摘要）兜底：**锁外异步**调用（StartRun 在 hub 订阅
// 路径上同步执行——热路径禁止 LLM/网络调用），产出经 SetTitle 回填并写穿透；缺席或失败
// =留空，读侧回退显示 workflow@target（前端 runDisplayName 单点）。
package workflow

import (
	"context"
	"database/sql"
	"github.com/friddle-self-recursive-agent/core_system_workservice/internal/runtimestore"
	"strconv"
	"strings"
	"time"

	"github.com/friddle-self-recursive-agent/core_system_workservice/schemelib"
)

// titleAsyncWait 异步补名的兜底时限（IssueTitle 现读/LLM 摘要超时上限——goroutine 泄漏保险机制）。
const titleAsyncWait = 60 * time.Second

// deriveRunTitle 受理时刻的确定性任务名（同步纯推导——不发网络请求：issue 标题只在
// IssueTitle **缓存命中**时随行；未命中返回空串，异步补名面二次尝试）。
//
// #352 嵌套子 run（ParentRun>0）取名回退链末段加「继承父 run 人读任务名」：嵌套 ref 链的
// briefing 带 issue 锚，但子 run.Involved 常退化为 Workflow 形态（实体锚只在祖先/briefing 上），
// 上面的 issue 锚取名在子 run 路径落空 → hero 回退 workflow@target 技术形态。父名（"#345 …"）
// 是零网络零缓存的确定性同 issue 人读名——只在无任何更具体确定性源时取用，不覆盖子 run 自己
// 的 issue 锚/对象名。
func deriveRunTitle(rec TriggerRecord, wf string, issueTitle func(repo string, num int64) (string, bool)) string {
	// #352 嵌套子 run 末段回退：父 run 的人读任务名（同 issue 锚，"#345 …"）。嵌套 ref 链
	// briefing 带 issue 锚，但子 run 常落两种退化：① involved 退成 Workflow 形态（实体锚只在
	// 祖先/briefing）；② involved 是 Repository 锚但 issue 标题缓存冷、异步补名缺席。两路都
	// 会让 hero 落回 workflow@target 技术形态。父名是零网络零缓存的确定性同 issue 人读名，
	// 只在所有更具体的确定性源都落空时取用（不覆盖子 run 自己的 issue 锚名/对象名）。
	parentHint := ""
	if rec.ParentRun > 0 {
		parentHint = strings.TrimSpace(rec.TitleHint)
	}
	switch rec.Type {
	case ChatTaskEvent:
		line, _, _ := strings.Cut(rec.Note, "\n")
		if title, ok := strings.CutPrefix(line, "routeRecord: title="); ok && title != "" {
			return title
		}
	case TypeTimerTick:
		if !rec.ReceivedAt.IsZero() {
			return wf + " " + rec.ReceivedAt.Format("01-02 15:04")
		}
		return wf
	case schemelib.EventTypeSystemChannel:
		if name := involvedNameOf(rec.Involved); name != "" {
			return "应用 " + name
		}
		return wf
	}
	// issue 形态优先（gh-issue-trigger fanout 派生 run：involved=Repository/global/<repo>#<N>）。
	if repo, num, ok := ParseInvolvedIssue(rec.Involved); ok {
		if issueTitle != nil {
			if t, ok := issueTitle(repo, num); ok && strings.TrimSpace(t) != "" {
				return "#" + strconv.FormatInt(num, 10) + " " + strings.TrimSpace(t)
			}
		}
		// issue 形态但标题缺席：**留空**（裸 "#N"/技术形态不做主标题，UE 规则 1）；
		// 嵌套子 run 改用父名做确定性人读锚（#352）。
		if parentHint != "" {
			return parentHint
		}
		return ""
	}
	// 其它 trigger：从 involved/target 提炼对象名（尾段即对象名——链路形态尾段人读友好）。
	if name := involvedNameOf(rec.Involved); name != "" && name != wf {
		return name
	}
	// 嵌套子 run 末段回退：继承父 run 人读任务名（同 issue 锚），避免 hero 落回技术形态。
	if parentHint != "" {
		return parentHint
	}
	return ""
}

// involvedNameOf involved 形态（Kind/scope/name[#num]）尾段对象名（空=空串）。
func involvedNameOf(involved string) string {
	involved = strings.TrimSpace(involved)
	if involved == "" {
		return ""
	}
	seg := involved
	if i := strings.LastIndex(seg, "/"); i >= 0 {
		seg = seg[i+1:]
	}
	return strings.TrimSpace(seg)
}

// asyncFillRunTitle 锁外异步补名（issue 形态缓存未命中→IssueTitle 现读；仍无名且
// TitleSummarizer 已挂接→LLM 摘要；产出非空且 run 尚无名才回填——人工/确定性词不被覆盖）。
func (r *RunLog) asyncFillRunTitle(run RunRecord) {
	go func() {
		title := ""
		if repo, num, ok := ParseInvolvedIssue(run.Involved); ok {
			// 现读优先（异步路径允许网络），缓存兜底（现读面缺席=受理时缓存未命中的第二次机会）。
			fetch, cache := r.opts.IssueTitleFetch, r.opts.IssueTitle
			if fetch != nil {
				if t, ok := fetch(repo, num); ok && strings.TrimSpace(t) != "" {
					title = "#" + strconv.FormatInt(num, 10) + " " + strings.TrimSpace(t)
				}
			}
			if title == "" && cache != nil {
				if t, ok := cache(repo, num); ok && strings.TrimSpace(t) != "" {
					title = "#" + strconv.FormatInt(num, 10) + " " + strings.TrimSpace(t)
				}
			}
		}
		if title == "" && r.opts.TitleSummarizer != nil {
			ctx, cancel := context.WithTimeout(context.Background(), titleAsyncWait)
			defer cancel()
			if t, err := r.opts.TitleSummarizer(ctx, run); err == nil {
				title = strings.TrimSpace(t)
			}
		}
		if strings.TrimSpace(title) == "" {
			return // 缺席=诚实留空，读侧回退 workflow@target（不编造）
		}
		r.SetTitle(run.Run, title)
	}()
}

// SetTitle 回填 run 任务名（issue #339——异步补名面写穿透入口）：按 run 号命中环内 run，
// 已有名/人工重命名（titleSource=manual）不覆盖（确定性词与人工词优先），落名后写穿透
// upsert。命中且回填=true；未命中（环已挤出）=false（诚实缺席）。
func (r *RunLog) SetTitle(runID int64, title string) bool {
	return r.setTitle(runID, title)
}

// RenameTitle 人工重命名 run 任务名（issue #339 追加 UE 规则 2——右键「重命名」写面）：
// 无条件覆盖现有形态（含自动生成名）并落 titleSource=manual 标记（自动补名面永不再覆盖
// 人工词）。title 空=拒绝。已落盘但不在环内的运行也能改名。
func (r *RunLog) RenameTitle(runID int64, title string) bool {
	return r.EditRunDisplay(runID, title, nil) == nil
}

// EditRunDisplay preserves the numeric identity and updates cold rows without
// replaying a run or overwriting its recorded inputs, status or evidence.
func (r *RunLog) EditRunDisplay(id int64, title string, description *string) error {
	title = strings.TrimSpace(title)
	if title == "" || id <= 0 {
		return sql.ErrNoRows
	}
	r.mu.Lock()
	defer r.mu.Unlock()
	idx := r.indexOfRunLocked(id)
	if store, ok := r.opts.Store.(runtimestore.DisplayStore); ok {
		if err := store.UpdateRunDisplay(id, title, description); err != nil {
			return err
		}
	} else if idx < 0 {
		return sql.ErrNoRows
	}
	if idx >= 0 {
		updated := r.ring[idx]
		updated.Title, updated.TitleSource = title, TitleSourceManual
		if description != nil {
			updated.Description = *description
		}
		if _, ok := r.opts.Store.(runtimestore.DisplayStore); !ok && r.opts.Store != nil {
			if err := r.opts.Store.AppendRun(runToRow(updated)); err != nil {
				return err
			}
		}
		r.ring[idx] = updated
	}
	return nil
}

func (r *RunLog) setTitle(runID int64, title string) bool {
	title = strings.TrimSpace(title)
	if runID <= 0 || title == "" {
		return false
	}
	r.mu.Lock()
	idx := r.indexOfRunLocked(runID)
	if idx < 0 {
		r.mu.Unlock()
		return false
	}
	if strings.TrimSpace(r.ring[idx].Title) != "" || r.ring[idx].TitleSource == TitleSourceManual {
		r.mu.Unlock()
		return true
	}
	r.ring[idx].Title = title
	row := runToRow(r.ring[idx])
	defer r.mu.Unlock()
	if r.opts.Store != nil {
		persistAppend("run 任务名回填", r.opts.Store.AppendRun(row))
	}
	return true
}

// TitleSourceManual 人工重命名标记形态（issue #339 追加 UE 规则——manual=自动回填不覆盖）。
const TitleSourceManual = "manual"

// RunTitleFace 人工重命名能力口面（issue #339 追加 UE 规则 2——apiserver 经类型断言取用；
// RunLog 满足，测试替身可只实现本面）。
type RunTitleFace interface {
	RenameTitle(runID int64, title string) bool
}
