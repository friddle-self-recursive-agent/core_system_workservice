package pageaudit

import (
	"context"
	"os"
	"strconv"
)

// chrome 并发闸（issue #362 chromium 风暴实证：多 run 并发审计各起一个 chrome-headless-shell，
// 机器 load 一度 50）——进程级同时 chrome 实例上限，缺省 2；env
// CORE_SYSTEM_PAGEAUDIT_MAX_CHROME 可调（>0 整数；缺席/非法=缺省 2）。
// 闸在 Launch 顶获取、Browser.Close 归还（幂等关停面只归还一次）；获取阻塞尊重 ctx 取消。
const defaultMaxChrome = 2

// chromeGateLaunch 并发闸缺省实例（包级共享——所有 Launch 同一闸）。
var chromeGateLaunch = newChromeGate()

// maxChromeFromEnv env 词形解析（测试/装配同源；缺省 2）。
func maxChromeFromEnv() int {
	v := os.Getenv("CORE_SYSTEM_PAGEAUDIT_MAX_CHROME")
	if v == "" {
		return defaultMaxChrome
	}
	n, err := strconv.Atoi(v)
	if err != nil || n <= 0 {
		return defaultMaxChrome
	}
	return n
}

func newChromeGate() chan struct{} {
	return make(chan struct{}, maxChromeFromEnv())
}

// acquireChrome 取一个 chrome 并发位（满额=排队；ctx 取消=显式失败不无限等）。
func acquireChrome(ctx context.Context) error {
	select {
	case chromeGateLaunch <- struct{}{}:
		return nil
	case <-ctx.Done():
		return ctx.Err()
	}
}

// releaseChrome 归还并发位（仅由 Browser.Close 成功路径调用一次）。
func releaseChrome() {
	select {
	case <-chromeGateLaunch:
	default:
	}
}
