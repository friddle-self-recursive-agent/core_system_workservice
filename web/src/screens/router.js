/* router.js —— #91 run 深链接入参数校验 + 身份接管（screens 局部，不改 core/router.js）。
 *
 * 深链形状：#/wf/:name/r/:n。core/router.js 只做段匹配，不校验编号是否为合法 run 号，
 * 也不保证 URL 编号与所渲染 run 是同一条——#91 的 #252→#255 顶替即由此而来。
 * 本模块把「参数校验 → store 精确取 → API 按号现读兜底 → 诚实空态」收成一次调用，
 * workflows.js 只需一行接线（见 notes）。 */

import { runIdentityOf, runMissingHtml, parseRunSeq } from './run-identity.js';
import { wfApiRuns } from './workflow-parts.js';

/** 深链参数校验：name 非空 + n 为合法正整数序号。返回 { ok, name, no, reason }。 */
export function runRouteParams(params) {
  const p = params && typeof params === 'object' ? params : {};
  const name = String(p.name == null ? '' : p.name).trim();
  const rawNo = p.n == null ? '' : String(p.n).trim();
  const no = parseRunSeq(rawNo);
  if (!name) return { ok: false, name, no: null, reason: 'missing-name' };
  if (no == null) return { ok: false, name, no: null, reason: 'bad-run-no' };
  return { ok: true, name, no, reason: '' };
}

/** 纯判定：从 store 的 run 集合精确取 URL 对应 run（零 DOM，直测）。 */
export function runRouteResolve(ctx, params) {
  const p = runRouteParams(params);
  if (!p.ok) return { ok: false, reason: p.reason, name: p.name, no: null, html: runMissingHtml({ name: p.name, no: String((params && params.n) || ''), reason: p.reason }) };
  const rows = ctx && ctx.store && typeof ctx.store.runs === 'function' ? ctx.store.runs() : [];
  const hit = runIdentityOf(rows, p.name, p.no);
  if (hit.ok) return { ok: true, name: p.name, no: p.no, run: hit.run, from: 'store' };
  return { ok: false, reason: hit.reason, name: p.name, no: p.no, candidates: hit.candidates, from: 'store' };
}

/**
 * 一行接线入口：render() 内把 `runScreen(el, ctx, p.name, p.n)` 换成
 * `w6RunRoute(el, ctx, p, runScreen)`。
 *
 * 行为：
 * - 参数非法 → 诚实空态（不渲染任何 run）；
 * - store 精确命中 → 把命中的 run 作为第 5 参交给 renderFn（调用方用它，不再 runs[0] 顶替）；
 * - store 未命中 → 按号现读 API（ctx.api.workflowRuns），命中交给 renderFn；
 * - API 也未命中 → 诚实空态（运行记录不在册/已归档），hero 编号恒等于 URL 编号。
 *
 * renderFn 签名：(el, ctx, name, no, exactRun) —— 前四参与旧 runScreen 兼容。
 * 返回 true=已接管该深链（调用方应结束分支）；参数根本不是 run 深链时返回 false。
 */
export function w6RunRoute(el, ctx, params, renderFn) {
  const p = runRouteParams(params);
  if (params == null || (params.n == null && params.name == null)) return false;
  const paint = (html) => { if (el) el.innerHTML = html; };
  if (!p.ok) {
    paint(runMissingHtml({ name: p.name, no: String((params && params.n) || ''), reason: p.reason }));
    return true;
  }
  const exact = runRouteResolve(ctx, params);
  if (exact.ok) {
    renderFn(el, ctx, exact.name, exact.no, exact.run);
    return true;
  }
  /* store 窗口缺号——按号现读全量 runs 面；不命中即诚实空态，绝不用窗口首条顶替。 */
  const api = ctx && ctx.api;
  if (!api || typeof api.workflowRuns !== 'function') {
    paint(runMissingHtml({ name: p.name, no: p.no, reason: exact.reason }));
    return true;
  }
  paint(runMissingHtml({ name: p.name, no: p.no, reason: exact.reason }));
  /* 同步发起现读（迟到命中仍由下方 isConnected 闸拦）——读失败保留诚实空态。
   * #338：按号下推现读（run=<n> 行级瘦词面），不再全量窗口拉回。 */
  let pending;
  try {
    pending = Promise.resolve(typeof api.workflowRunsPage === 'function'
      ? api.workflowRunsPage({ run: Number(p.no) || 0, limit: 5 })
      : api.workflowRuns());
  } catch (e) { pending = Promise.reject(e); }
  pending
    .then((res) => {
      const rows = wfApiRuns(res);
      const hit = runIdentityOf(rows, p.name, p.no);
      if (!hit.ok || !el || el.isConnected === false) return; // 路由已切走=丢弃迟到注水
      renderFn(el, ctx, p.name, p.no, hit.run);
    })
    .catch(() => { /* 现读失败保留诚实空态，不装成功 */ });
  return true;
}
