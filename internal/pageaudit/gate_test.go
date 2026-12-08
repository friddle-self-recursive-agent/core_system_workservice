// gate_test.go —— issue #362 chrome 并发闸验收：上限内并发放行；超额阻塞；ctx 取消显式失败。
package pageaudit

import (
	"context"
	"sync"
	"testing"
	"time"
)

func TestChromeGateLimitsConcurrency(t *testing.T) {
	orig := chromeGateLaunch
	chromeGateLaunch = make(chan struct{}, 2)
	defer func() { chromeGateLaunch = orig }()

	ctx := context.Background()
	if err := acquireChrome(ctx); err != nil {
		t.Fatalf("第 1 位获取失败: %v", err)
	}
	if err := acquireChrome(ctx); err != nil {
		t.Fatalf("第 2 位获取失败: %v", err)
	}
	// 满额：非阻塞探测应超时。
	tctx, cancel := context.WithTimeout(ctx, 50*time.Millisecond)
	defer cancel()
	if err := acquireChrome(tctx); err == nil {
		t.Fatalf("满额仍获取成功（闸失效）")
	}
	releaseChrome()
	dctx, dcancel := context.WithTimeout(ctx, time.Second)
	defer dcancel()
	if err := acquireChrome(dctx); err != nil {
		t.Fatalf("归还后获取失败: %v", err)
	}
	releaseChrome()
	releaseChrome()
}

func TestChromeGateRespectsCtxCancel(t *testing.T) {
	orig := chromeGateLaunch
	chromeGateLaunch = make(chan struct{}, 1)
	defer func() { chromeGateLaunch = orig }()
	_ = acquireChrome(context.Background())
	ctx, cancel := context.WithCancel(context.Background())
	done := make(chan error, 1)
	go func() { done <- acquireChrome(ctx) }()
	time.Sleep(10 * time.Millisecond)
	cancel()
	select {
	case err := <-done:
		if err == nil {
			t.Fatalf("取消后仍获取成功")
		}
	case <-time.After(time.Second):
		t.Fatalf("ctx 取消未解除阻塞")
	}
	releaseChrome()
}

func TestMaxChromeFromEnv(t *testing.T) {
	t.Setenv("CORE_SYSTEM_PAGEAUDIT_MAX_CHROME", "4")
	if n := maxChromeFromEnv(); n != 4 {
		t.Fatalf("env=4 解析得 %d", n)
	}
	t.Setenv("CORE_SYSTEM_PAGEAUDIT_MAX_CHROME", "bogus")
	if n := maxChromeFromEnv(); n != defaultMaxChrome {
		t.Fatalf("非法 env 应落缺省，得 %d", n)
	}
	t.Setenv("CORE_SYSTEM_PAGEAUDIT_MAX_CHROME", "")
	if n := maxChromeFromEnv(); n != defaultMaxChrome {
		t.Fatalf("缺席 env 应落缺省，得 %d", n)
	}
}

// 并发归还压力：多 goroutine acquire/release 不死锁不超额。
func TestChromeGateConcurrent(t *testing.T) {
	orig := chromeGateLaunch
	chromeGateLaunch = make(chan struct{}, 2)
	defer func() { chromeGateLaunch = orig }()
	var wg sync.WaitGroup
	for i := 0; i < 16; i++ {
		wg.Add(1)
		go func() {
			defer wg.Done()
			ctx, cancel := context.WithTimeout(context.Background(), 2*time.Second)
			defer cancel()
			if err := acquireChrome(ctx); err != nil {
				t.Errorf("并发获取失败: %v", err)
				return
			}
			releaseChrome()
		}()
	}
	wg.Wait()
}
