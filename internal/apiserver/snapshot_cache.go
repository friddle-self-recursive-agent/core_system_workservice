// snapshot_cache.go —— GET /v1/snapshot 首屏聚合快照缓存（issue #427 首屏装载回归修复）。
//
// 根因（#427 实证）：/v1/snapshot 单次 TTFB 12s+、载荷 ~1.9MB——snapshotPayload 在请求
// 路径上同步触碰引擎热锁（RunLog.mu / TriggerHub.mu，经 mergedRunState/tasks 聚合）与
// 多处全量扫描（objectsByKind 跨 kind List、inboxPayload、eventLog.QueryEvents），与
// #420（GET /v1/workflows 挂死回归）同一慢点族：引擎写路径锁内 IO 滞留时聚合链被长期
// 占住，首屏注水即随账本增长线性劣化。
//
// 修复词形（复用 #420 同款模式——读面自治，零改引擎语义，单点构造器 snapshotPayload
// 零双源）：
//
//	① 路由注册即启动**单只**后台刷新 goroutine（先刷后歇；慢面构建超一个周期=退避拉长
//	   睡眠，慢面态下后台重算不变成持续轰炸）；
//	② handler 只读快照原子投递（RWMutex 快照替换，持锁纳秒级）——任何时刻 ≤100ms 出响应；
//	③ 冷启动兜底：快照未就绪时做一次 ≤100ms 预算的内联尝试（goroutine + select 超时；
//	   单飞闸防请求堆积时 goroutine 发散），超预算=200 + stale:true + refreshing:true
//	   诚实缺面词形（console 下一拍 WS patch/轮询即得全量），绝不阻塞、绝不 5xx、绝不编造键。
//
// 快照载荷=原 GET /v1/snapshot 全量词形原样（snapshotPayload 单点构造），另增 cachedAt /
// stale 两个代际判别键（新载荷键=代际判别器惯例）；generatedAt 每次刷新重打（与旧实现
// 同义——不冻结时刻）。
//
// /v1/stream 的 joinSnapshot（WS 连接即推基线快照）同走本缓存：基线优先取已就绪快照，
// patch diff 基线与 GET 面同源；泵内 recompute 保持后台现读（后台路径不占请求预算）。
package apiserver

import (
	"net/http"
	"sync"
	"sync/atomic"
	"time"
)

// snapshotRefreshInterval 快照后台刷新周期（console 首屏注水+WS patch 基线共用，10s 足够新鲜）。
const snapshotRefreshInterval = 10 * time.Second

// snapshotSlowRefreshBackoff 慢面退避周期（一次刷新耗时超一个正常周期=face 慢/锁滞留，
// 睡更久——后台重算不与引擎写路径持续抢锁，快照照常可用只是略陈旧）。
const snapshotSlowRefreshBackoff = 30 * time.Second

// snapshotSlowRefreshThreshold 一次刷新耗时超过该值即视为慢面（触发退避睡眠）。
const snapshotSlowRefreshThreshold = snapshotRefreshInterval

// snapshotColdBudget 请求面内联重采预算（需求红线：首屏任何路径绝不阻塞 >100ms）。
const snapshotColdBudget = 100 * time.Millisecond

// snapshotWarmBudget 装配期预热等待预算（New 时同步等首刷一小段——正常部署首请求即得
// 全量快照；face 慢/锁被占=超预算放行走冷启动词形，启动只多等这一段）。
const snapshotWarmBudget = 900 * time.Millisecond

// snapshotCache GET /v1/snapshot 快照缓存（单写多读——后台单只 goroutine 写，handler 读）。
type snapshotCache struct {
	mu         sync.RWMutex
	snapshot   map[string]any
	at         time.Time
	refreshing atomic.Bool // 慢面态后台刷新滞留的可见词形（诚实缺面不冒充）
	attempting atomic.Bool // 请求面内联重采单飞闸——阻塞 face 上请求堆积时 goroutine 不发散
}

// newSnapshotCache 构建缓存并启动后台刷新（先刷后歇；face 缺席由 snapshotPayload 的
// faceOrNil 防御面兜底——快照恒可构造，缺面键=null 不冒充）。
func newSnapshotCache(d *deps) *snapshotCache {
	c := &snapshotCache{}
	go func() {
		for {
			start := time.Now()
			snap := snapshotPayload(d)
			buildTook := time.Since(start)
			c.refreshing.Store(false)
			c.mu.Lock()
			c.snapshot, c.at = snap, time.Now()
			c.mu.Unlock()
			if buildTook > snapshotSlowRefreshThreshold {
				time.Sleep(snapshotSlowRefreshBackoff) // 慢面退避：后台重算不变成持续轰炸
				continue
			}
			time.Sleep(snapshotRefreshInterval)
		}
	}()
	// 装配期预热：正常部署下首刷毫秒级完成——同步等一小段，首请求即得全量快照（console
	// 首屏不落 stale 词形）；face 慢/被引擎锁占住=超预算放行，请求面冷启动词形兜底。
	for start := time.Now(); time.Since(start) < snapshotWarmBudget; time.Sleep(5 * time.Millisecond) {
		if _, _, ok := c.snapshotNow(); ok {
			break
		}
	}
	return c
}

// snapshotNow 取当前快照（无=ok=false——调用方走冷启动兜底）。
func (c *snapshotCache) snapshotNow() (map[string]any, time.Time, bool) {
	c.mu.RLock()
	defer c.mu.RUnlock()
	if c.snapshot == nil {
		return nil, time.Time{}, false
	}
	return c.snapshot, c.at, true
}

// serveSnapshotFace GET /v1/snapshot 出口（延迟预算=snapshotColdBudget，任何路径不超）：
//   - 快照在 → 快照快投（纳秒级，stale:false + cachedAt 代际键）；
//   - 快照缺席（仅冷启动）→ 内联重采（goroutine+select ≤100ms；快面毫秒级完成=出全量，
//     与旧实现「现读」语义等价；face 被引擎锁占住 → 预算内离场，出冷启动诚实缺面词形）。
//     单飞闸：内联重采同时至多一只——阻塞 face 上多端首屏请求堆积时 goroutine 不发散。
func (c *snapshotCache) serveSnapshotFace(w http.ResponseWriter, d *deps) {
	if snap, at, have := c.snapshotNow(); have {
		out := clonePayloadTop(snap)
		out["cachedAt"] = at.UTC().Format(time.RFC3339Nano)
		out["stale"] = false
		writeJSON(w, http.StatusOK, out)
		return
	}
	if c.attempting.CompareAndSwap(false, true) {
		defer c.attempting.Store(false)
		type result struct{ payload map[string]any }
		ch := make(chan result, 1)
		go func() { ch <- result{snapshotPayload(d)} }()
		select {
		case r := <-ch:
			now := time.Now()
			c.mu.Lock()
			c.snapshot, c.at = r.payload, now
			c.mu.Unlock()
			out := clonePayloadTop(r.payload)
			out["cachedAt"] = now.UTC().Format(time.RFC3339Nano)
			out["stale"] = false
			writeJSON(w, http.StatusOK, out)
			return
		case <-time.After(snapshotColdBudget):
			// 预算尽：face 慢/锁被占——走冷启动诚实缺面词形（后台刷新就绪后自愈）。
		}
	}
	c.refreshing.Store(true)
	writeJSON(w, http.StatusOK, map[string]any{
		"generatedAt": time.Now().UTC().Format(time.RFC3339Nano),
		"stale":       true, "refreshing": true, // 诚实缺面：行集不编造，后台首刷完成前每请求同词形
	})
}
