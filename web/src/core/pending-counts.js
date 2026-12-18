/* pending-counts.js —— 待处理计数单一事实源（T-UI-01，2026-12-04）。
 *
 * 同一个「待处理」此前在 5 处有 5 个数（首页胶囊 / 总览 KPI / 审批页侧栏徽标 /
 * corectl inbox / 审批页计数）——各页自算口径（草稿数+事件数+挂起 run 各拼各的）。
 * 修法：唯一口径 = GET /v1/inbox 的 approvals.count/pending + classes.ApprovalNeeded
 * （服务端已做终态死账出队与 reports 拆桶，是最接近「人现在要批几件」的投影）。
 *
 * 模块内 30s 缓存共享：首页/总览/侧栏徽标读同一份响应，不每页各自拉数；
 * 拉取失败/读面缺席 = 回退 0 或调用方自己的 store 口径。 */

const TTL_MS = 30000;

let cache = { inbox: null, at: 0 };
let inflight = null;

/** 待审数（纯函数）：inbox.approvals.pending 优先（派单+run 闸挂起，服务端已对账）；
 * 缺席回退 classes.ApprovalNeeded；两者都缺席=0（不编造）。 */
export function pendingCountOf(inbox) {
  if (!inbox || typeof inbox !== 'object') return 0;
  const ap = inbox.approvals;
  if (Array.isArray(ap?.items)) return ap.items.length;
  if (ap && typeof ap === 'object' && Number.isFinite(Number(ap.pending))) {
    return Math.max(0, Number(ap.pending));
  }
  const classes = inbox.classes;
  if (classes && typeof classes === 'object' && Number.isFinite(Number(classes.ApprovalNeeded))) {
    return Math.max(0, Number(classes.ApprovalNeeded));
  }
  return 0;
}

/** 收件箱总数（纯函数）：inbox.count（reports/NeedsHuman 已由服务端剥离，不计入）。 */
export function inboxTotalOf(inbox) {
  if (!inbox || typeof inbox !== 'object') return 0;
  const n = Number(inbox.count);
  return Number.isFinite(n) && n > 0 ? n : 0;
}

/** 一次拉取的两个数（首页胶囊/总览 KPI/徽标共用）。 */
export function pendingCountsOf(inbox) {
  return { pending: pendingCountOf(inbox), total: inboxTotalOf(inbox) };
}

/** 最近一次成功拉取的 inbox（缺席=null——调用方回退自身口径）。 */
export function cachedPendingInbox() { return cache.inbox; }

export function invalidatePendingCounts() { cache = { inbox: null, at: 0 }; inflight = null; }

// A page snapshot includes the same inbox as GET /v1/inbox. Older requests
// must not restore a badge after a decision or a fresh snapshot.
export function rememberPendingInbox(inbox) {
  if (!inbox || typeof inbox !== 'object') return;
  cache = { inbox, at: Date.now() };
  inflight = null;
}

/** 拉取 GET /v1/inbox（30s 缓存；并发去重——同窗多次调用共用同一在途请求）。
 * force=true 跳过缓存（审批动作后立刷）。失败返回 null（缓存保留旧值不吞）。 */
export async function fetchPendingInbox(api, opts = {}) {
  const force = !!(opts && opts.force);
  if (!force && cache.inbox && Date.now() - cache.at < TTL_MS) return cache.inbox;
  if (!force && inflight) return inflight;
  if (!api || typeof api.inbox !== 'function') return cache.inbox;
  const request = (async () => {
    try {
      const r = await api.inbox();
      const data = r && r.ok ? r.data : null;
      if (inflight === request) rememberPendingInbox(data);
    } catch { /* 读面失败=保留旧缓存 */ }
    return cache.inbox;
  })();
  inflight = request;
  try { return await request; }
  finally { if (inflight === request) inflight = null; }
}

/** 火后不理刷新（侧栏徽标/快照钩子用；尊重 30s 缓存——不每帧打接口）；解析为 inbox 或 null。 */
export function refreshPendingInbox(api) {
  return Promise.resolve(fetchPendingInbox(api)).catch(() => null);
}

// An inbox notification can outlive the run or draft. Its detail page is read-only
// unless the existing approval model can independently resolve an actionable item.
export function inboxDetailRoute(item) {
  const route = String(item?.link || '').replace(/^#!?\/?/, '');
  if (item?.eventId && (!route || /^(approvals|inbox)$/.test(route))) {
    return 'approval/' + encodeURIComponent(item.eventId);
  }
  return route;
}
