// h5_mergequeue_test.go —— M14 合并队列可证伪单测：同仓串行/异仓并行、写集冲突 blocked
// （人可见，不是静默排队）、回调冲突落账、取消退队、clear 账由人裁决。
package apply

import (
	"context"
	"errors"
	"strings"
	"sync"
	"testing"
	"time"
)

func h5WaitSignal(t *testing.T, ch <-chan struct{}, what string) {
	t.Helper()
	select {
	case <-ch:
	case <-time.After(2 * time.Second):
		t.Fatalf("等待 %s 超时", what)
	}
}

func TestH5MergeQueueSameRepoSeriesWithReason(t *testing.T) {
	q := &MergeQueue{}
	release := make(chan struct{})
	started := make(chan struct{}, 2)
	var order []string
	var mu sync.Mutex
	record := func(s string) { mu.Lock(); order = append(order, s); mu.Unlock() }

	done := make(chan error, 2)
	go func() {
		done <- q.Submit(context.Background(), LandingJob{TaskID: "task-1", Repo: "repo-a", Objects: []string{"doc/a"}, Landing: func(context.Context) error {
			record("start-1")
			started <- struct{}{}
			<-release
			record("end-1")
			return nil
		}})
	}()
	h5WaitSignal(t, started, "task-1 启动")

	go func() {
		done <- q.Submit(context.Background(), LandingJob{TaskID: "task-2", Repo: "repo-a", Objects: []string{"doc/b"}, Landing: func(context.Context) error {
			record("start-2")
			started <- struct{}{}
			return nil
		}})
	}()
	// 等 task-2 出现在等待位（排队原因须可见）。
	deadline := time.Now().Add(2 * time.Second)
	for {
		st := q.State()
		if len(st.Lanes) == 1 && st.Lanes[0].Current == "task-1" && len(st.Lanes[0].Waiting) == 1 {
			if !strings.Contains(st.Lanes[0].Waiting[0].Reason, "前序任务 task-1") {
				t.Fatalf("排队原因不可见：%+v", st.Lanes[0].Waiting[0])
			}
			break
		}
		if time.Now().After(deadline) {
			t.Fatalf("等待位未投影：%+v", st)
		}
		time.Sleep(5 * time.Millisecond)
	}
	close(release)
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatalf("落地失败: %v", err)
		}
	}
	mu.Lock()
	got := strings.Join(order, ",")
	mu.Unlock()
	if got != "start-1,end-1,start-2" {
		t.Fatalf("同仓未串行：%s", got)
	}
}

func TestH5MergeQueueDifferentReposParallel(t *testing.T) {
	q := &MergeQueue{}
	rel := make(chan struct{})
	a, b := make(chan struct{}), make(chan struct{})
	done := make(chan error, 2)
	go func() {
		done <- q.Submit(context.Background(), LandingJob{TaskID: "a", Repo: "repo-a", Landing: func(context.Context) error {
			close(a)
			<-rel
			return nil
		}})
	}()
	go func() {
		done <- q.Submit(context.Background(), LandingJob{TaskID: "b", Repo: "repo-b", Landing: func(context.Context) error {
			close(b)
			<-rel
			return nil
		}})
	}()
	h5WaitSignal(t, a, "repo-a 落地")
	h5WaitSignal(t, b, "repo-b 落地（应与 repo-a 并行）")
	close(rel)
	for i := 0; i < 2; i++ {
		if err := <-done; err != nil {
			t.Fatalf("落地失败: %v", err)
		}
	}
}

func TestH5MergeQueueWriteSetOverlapBlocked(t *testing.T) {
	q := &MergeQueue{}
	release := make(chan struct{})
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- q.Submit(context.Background(), LandingJob{TaskID: "first", Repo: "repo-a", Objects: []string{"doc/a"}, Landing: func(context.Context) error {
			close(started)
			<-release
			return nil
		}})
	}()
	h5WaitSignal(t, started, "first 落地")

	err := q.Submit(context.Background(), LandingJob{TaskID: "second", Repo: "repo-a", Objects: []string{"doc/b", "doc/a"}, Landing: func(context.Context) error {
		t.Error("冲突作业不得执行")
		return nil
	}})
	if !errors.Is(err, ErrLandingConflict) {
		t.Fatalf("写集重叠应 blocked，得 %v", err)
	}
	st := q.State()
	if len(st.Blocked) != 1 || st.Blocked[0].TaskID != "second" || st.Blocked[0].FirstTaskID != "first" ||
		!strings.Contains(st.Blocked[0].Reason, "doc/a") {
		t.Fatalf("blocked 账不可见/不准确：%+v", st.Blocked)
	}
	if q.ClearBlocked("second") != 1 || len(q.State().Blocked) != 0 {
		t.Fatal("人裁决清账失败")
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("first 落地失败: %v", err)
	}
}

func TestH5MergeQueueExplicitConflictBlocked(t *testing.T) {
	q := &MergeQueue{}
	release := make(chan struct{})
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- q.Submit(context.Background(), LandingJob{TaskID: "paused", Repo: "repo-a", Landing: func(context.Context) error {
			close(started)
			<-release
			return nil
		}})
	}()
	h5WaitSignal(t, started, "paused 落地")
	if err := q.Submit(context.Background(), LandingJob{TaskID: "current", Repo: "repo-a", ConflictsWith: "paused", Landing: func(context.Context) error {
		t.Error("显式冲突作业不得执行")
		return nil
	}}); !errors.Is(err, ErrLandingConflict) {
		t.Fatalf("显式冲突应 blocked，得 %v", err)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("paused 落地失败: %v", err)
	}
}

func TestH5MergeQueueCallbackConflictRecorded(t *testing.T) {
	q := &MergeQueue{}
	err := q.Submit(context.Background(), LandingJob{TaskID: "task-1", Repo: "repo-a", Landing: func(context.Context) error {
		return ErrLandingConflict
	}})
	if !errors.Is(err, ErrLandingConflict) {
		t.Fatalf("回调冲突应透传，得 %v", err)
	}
	st := q.State()
	if len(st.Blocked) != 1 || st.Blocked[0].TaskID != "task-1" {
		t.Fatalf("回调冲突未落 blocked 账：%+v", st)
	}
}

func TestH5MergeQueueCancelLeavesNoWait(t *testing.T) {
	q := &MergeQueue{}
	release := make(chan struct{})
	started := make(chan struct{})
	done := make(chan error, 1)
	go func() {
		done <- q.Submit(context.Background(), LandingJob{TaskID: "hold", Repo: "repo-a", Landing: func(context.Context) error {
			close(started)
			<-release
			return nil
		}})
	}()
	h5WaitSignal(t, started, "hold 落地")
	ctx, cancel := context.WithCancel(context.Background())
	cdone := make(chan error, 1)
	go func() {
		cdone <- q.Submit(ctx, LandingJob{TaskID: "canceled", Repo: "repo-a", Landing: func(context.Context) error {
			t.Error("取消作业不得执行")
			return nil
		}})
	}()
	time.Sleep(20 * time.Millisecond)
	cancel()
	if err := <-cdone; !errors.Is(err, context.Canceled) {
		t.Fatalf("取消应返回 ctx.Err，得 %v", err)
	}
	st := q.State()
	if len(st.Lanes) != 1 || len(st.Lanes[0].Waiting) != 0 {
		t.Fatalf("取消后等待位未清：%+v", st)
	}
	close(release)
	if err := <-done; err != nil {
		t.Fatalf("hold 落地失败: %v", err)
	}
}

func TestH5MergeQueueInvalidJob(t *testing.T) {
	q := &MergeQueue{}
	if err := q.Submit(context.Background(), LandingJob{TaskID: "", Repo: "repo-a", Landing: func(context.Context) error { return nil }}); !errors.Is(err, ErrLandingJob) {
		t.Fatalf("空 taskId 应拒绝，得 %v", err)
	}
	if err := q.Submit(context.Background(), LandingJob{TaskID: "x", Repo: "repo-a"}); !errors.Is(err, ErrLandingJob) {
		t.Fatalf("无 Landing 应拒绝，得 %v", err)
	}
}
