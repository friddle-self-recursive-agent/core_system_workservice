// mergequeue.go —— M14 合并队列（同仓落地串行，task-scheduler.md §3.4/§4.5/规则 4/规则 11）
// 的最小实现：代码产物落地走 worktree/branch 后，由本队列在 Apply/合并关口串行化。
//
// 判定（机械、人可见）：
//   - 同仓（repo 键）一次只允许一个落地在途，其余进等待位并带「排队原因」（前序任务 id）；
//     不同仓互不阻塞（无关才并发）；
//   - 写集重叠（objects 交集）或显式 ConflictsWith 命中在途/排队任务 = 冲突 blocked，
//     不静默排队、不后台互踩（规则 11：人裁决 pause-first / abort-current）；落地函数返回
//     ErrLandingConflict 同样落 blocked 账；
//   - 等待/在途/blocked 三态全可查询（QueueSnapshot）——任务中心「卡在哪/谁在做/下一步」的账源。
//
// 边界：本件只排程落地动作，不执行 git merge、不写 GitHub、不碰 Apply 引擎——Landing 回调
// 由装配层注入既有落地实现（零新写路径零旁路）；ctx 取消即退出等待（不占用 lane）。
package apply

import (
	"context"
	"errors"
	"fmt"
	"sort"
	"strings"
	"sync"
	"time"
)

// ErrLandingConflict 落地关口写集冲突（blocked 终态，须人裁决；绝不静默重试）。
var ErrLandingConflict = errors.New("apply: 落地冲突（blocked——写集重叠，须人裁决 pause-first/abort-current）")

// ErrLandingJob 落地作业不合法（键不全/无执行体）。
var ErrLandingJob = errors.New("apply: 落地作业缺 taskId/repo 或 Landing 回调")

// LandingJob 一条待落地作业（repo=同仓串行键；objects=写集对账锚；Landing=既有落地实现）。
type LandingJob struct {
	TaskID        string
	Repo          string
	Service       string
	Branch        string   // worktree/branch 锚（观测随行，队列不执行 git）
	Objects       []string // 写集（对象/路径）——与在途/排队作业交集即 blocked
	ConflictsWith string   // 显式声明冲突对象（任务 id）
	Landing       func(context.Context) error
}

// WaitRow 一个等待位（排队原因可见——R-UX-9.5 并发可视的账源行）。
type WaitRow struct {
	TaskID string    `json:"taskId"`
	Repo   string    `json:"repo"`
	Reason string    `json:"reason"`
	Since  time.Time `json:"since"`
}

// BlockedRow 一条冲突挂起（人裁决锚，不随队列自动清空——由装配层依裁决移除）。
type BlockedRow struct {
	TaskID      string    `json:"taskId"`
	Repo        string    `json:"repo"`
	FirstTaskID string    `json:"firstTaskId"`
	Reason      string    `json:"reason"`
	At          time.Time `json:"at"`
}

// LaneSnapshot 单仓落地车道快照。
type LaneSnapshot struct {
	Repo    string    `json:"repo"`
	Current string    `json:"current"`
	Waiting []WaitRow `json:"waiting"`
}

// QueueSnapshot 队列现势快照（lanes 按 repo 排序，waiting 按入队时刻排序，blocked 按时刻排序）。
type QueueSnapshot struct {
	Lanes   []LaneSnapshot `json:"lanes"`
	Blocked []BlockedRow   `json:"blocked"`
}

// reservation 一条在途/排队作业的写集预留（入队时冲突判定用，令牌释放时清）。
type reservation struct {
	task    string
	objects []string
}

// mergeLane 单仓令牌（容量 1 的 channel=可 ctx 取消的串行闸）。
type mergeLane struct {
	token    chan struct{}
	current  string
	reserved []reservation
	waiting  []WaitRow
}

// MergeQueue 同仓落地串行队列（并发安全；零值可用）。
type MergeQueue struct {
	mu      sync.Mutex
	lanes   map[string]*mergeLane
	blocked []BlockedRow
}

// Submit 入队并等待本仓落地：返回 nil=落地成功；ErrLandingConflict=写集冲突已挂起；
// 其余错误=落地回调失败或 ctx 取消（不落 blocked 账——与真实冲突区分）。
func (q *MergeQueue) Submit(ctx context.Context, job LandingJob) error {
	taskID := strings.TrimSpace(job.TaskID)
	repo := strings.TrimSpace(job.Repo)
	if taskID == "" || repo == "" || job.Landing == nil {
		return ErrLandingJob
	}
	if ctx == nil {
		ctx = context.Background()
	}

	q.mu.Lock()
	if q.lanes == nil {
		q.lanes = map[string]*mergeLane{}
	}
	lane := q.lanes[repo]
	if lane == nil {
		lane = &mergeLane{token: make(chan struct{}, 1)}
		q.lanes[repo] = lane
	}
	// 写集冲突先判：同仓在途/排队任务的 objects 交集 / 显式 ConflictsWith 命中 → blocked，
	// 不进等待位（「冲突即 blocked，不是静默排队」）。
	for _, r := range lane.reserved {
		overlap := writeSetOverlap(job.Objects, r.objects)
		explicit := strings.TrimSpace(job.ConflictsWith) == r.task
		if overlap == "" && !explicit {
			continue
		}
		reason := fmt.Sprintf("与在途/排队任务 %s 写集冲突", r.task)
		if overlap != "" {
			reason += "（对象 " + overlap + "）"
		} else {
			reason += "（显式 ConflictsWith）"
		}
		q.blocked = append(q.blocked, BlockedRow{
			TaskID: taskID, Repo: repo, FirstTaskID: r.task, Reason: reason, At: time.Now(),
		})
		q.mu.Unlock()
		return ErrLandingConflict
	}
	row := WaitRow{TaskID: taskID, Repo: repo, Reason: "同仓串行：前序任务 " + lane.current + " 落地中", Since: time.Now()}
	if lane.current == "" {
		row.Reason = "同仓串行：等待取得落地令牌"
	}
	lane.waiting = append(lane.waiting, row)
	lane.reserved = append(lane.reserved, reservation{task: taskID, objects: append([]string(nil), job.Objects...)})
	q.mu.Unlock()

	select {
	case lane.token <- struct{}{}:
	case <-ctx.Done():
		q.dropWait(repo, taskID, row.Since)
		return ctx.Err()
	}

	q.mu.Lock()
	q.dropWaitLocked(lane, taskID, row.Since)
	lane.current = taskID
	q.mu.Unlock()

	err := job.Landing(ctx) // 唯一落地执行点（装配层注入既有 Apply/merge 实现）

	q.mu.Lock()
	lane.current = ""
	q.dropReserved(lane, taskID)
	if errors.Is(err, ErrLandingConflict) {
		q.blocked = append(q.blocked, BlockedRow{
			TaskID: taskID, Repo: repo,
			Reason: "落地回调报冲突（乐观锁拦截——须人裁决）", At: time.Now(),
		})
	}
	q.mu.Unlock()
	<-lane.token
	return err
}

// dropWait/dropWaitLocked 取消入队等待位（精确匹配 taskId+since，避免误删同任务另一拍）。
func (q *MergeQueue) dropWait(repo, task string, since time.Time) {
	q.mu.Lock()
	defer q.mu.Unlock()
	if lane := q.lanes[repo]; lane != nil {
		q.dropWaitLocked(lane, task, since)
		q.dropReserved(lane, task)
	}
}

func (q *MergeQueue) dropWaitLocked(lane *mergeLane, task string, since time.Time) {
	for i, w := range lane.waiting {
		if w.TaskID == task && w.Since.Equal(since) {
			lane.waiting = append(lane.waiting[:i], lane.waiting[i+1:]...)
			return
		}
	}
}

// dropReserved 令牌释放/取消时清写集预留（同任务多拍只清第一笔——队列内 taskId 唯一约定）。
func (q *MergeQueue) dropReserved(lane *mergeLane, task string) {
	for i, r := range lane.reserved {
		if r.task == task {
			lane.reserved = append(lane.reserved[:i], lane.reserved[i+1:]...)
			return
		}
	}
}

// writeSetOverlap 两个写集的交集代表元（空=不相交；按 a 顺序取首个——判定确定性）。
func writeSetOverlap(a, b []string) string {
	if len(a) == 0 || len(b) == 0 {
		return ""
	}
	set := make(map[string]bool, len(b))
	for _, v := range b {
		set[v] = true
	}
	for _, v := range a {
		if set[v] {
			return v
		}
	}
	return ""
}

// State 队列现势快照（拷贝返回，稳定排序——机械对账锚点）。
func (q *MergeQueue) State() QueueSnapshot {
	if q == nil {
		return QueueSnapshot{}
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	out := QueueSnapshot{Lanes: make([]LaneSnapshot, 0, len(q.lanes)), Blocked: append([]BlockedRow(nil), q.blocked...)}
	for repo, lane := range q.lanes {
		rows := append([]WaitRow(nil), lane.waiting...)
		sort.Slice(rows, func(i, j int) bool { return rows[i].Since.Before(rows[j].Since) })
		out.Lanes = append(out.Lanes, LaneSnapshot{Repo: repo, Current: lane.current, Waiting: rows})
	}
	sort.Slice(out.Lanes, func(i, j int) bool { return out.Lanes[i].Repo < out.Lanes[j].Repo })
	sort.Slice(out.Blocked, func(i, j int) bool { return out.Blocked[i].At.Before(out.Blocked[j].At) })
	return out
}

// ClearBlocked 人裁决后移除 blocked 行（pause-first/abort-current 由装配层依裁决调用；
// 本方法只清账，不代替人做决定）。
func (q *MergeQueue) ClearBlocked(taskID string) int {
	if q == nil {
		return 0
	}
	q.mu.Lock()
	defer q.mu.Unlock()
	kept := q.blocked[:0]
	n := 0
	for _, b := range q.blocked {
		if b.TaskID == taskID {
			n++
			continue
		}
		kept = append(kept, b)
	}
	q.blocked = kept
	return n
}
