/**
 * paint.js —— 「等数据就绪再画」的统一入口（opt-43/任务中心同族问题的收敛点）。
 *
 * 背景：store 是异步注水的。屏幕首帧若在数据到达前画，会渲染成「全 0 / 暂无」，
 * 而屏幕自己通常不再重绘——用户看到的是「系统什么都没有」的假象。
 * 此前每个屏各写一遍轮询（welcome / tasks），重复且容易漏。
 *
 * 用法：
 *   paintWhenReady(el, ctx, () => ctx.store.tasks(), () => { 真正渲染 });
 * 语义：先画一次；若取数结果为空则订阅 store + 轮询（默认 500ms × 30 拍 ≈15s），
 *       拿到非空即重画一次并停止；屏幕卸载或超时也停止（不泄漏定时器）。
 */
export function paintWhenReady(el, ctx, pick, paint, opts = {}) {
  const intervalMs = Number(opts.intervalMs) || 500;
  const maxTicks = Number(opts.maxTicks) || 30;
  const store = ctx && ctx.store;

  const isEmpty = () => {
    try {
      const v = typeof pick === 'function' ? pick() : null;
      if (Array.isArray(v)) return v.length === 0;
      if (v && typeof v === 'object' && typeof v.length === 'number') return v.length === 0;
      return !v;
    } catch {
      return true;
    }
  };

  paint();

  if (!store || typeof document === 'undefined' || !isEmpty()) return;

  let ticks = 0;
  let done = false;
  const stop = () => { done = true; };

  const attempt = () => {
    if (done || !el || !el.isConnected) { stop(); return; }
    if (isEmpty()) {
      ticks += 1;
      if (ticks <= maxTicks) return;
    }
    stop();
    try { paint(); } catch { /* 屏幕已卸载 */ }
  };

  try { if (typeof store.subscribe === 'function') store.subscribe(attempt); } catch { /* 靠轮询 */ }
  const timer = setInterval(() => { attempt(); if (done) clearInterval(timer); }, intervalMs);
  if (timer && typeof timer === 'object' && typeof timer.unref === 'function') timer.unref();
}
