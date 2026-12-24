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
  if (!api || !(api.workflowRunsPage || api.workflowRuns || api.workflowRunTrace)) {
    paint(runMissingHtml({ name: p.name, no: p.no, reason: exact.reason }));
    return true;
  }
  paint(runMissingHtml({ name: p.name, no: p.no, reason: exact.reason }));
  /* 同步发起现读（迟到命中仍由下方 isConnected 闸拦）——读失败保留诚实空态。
   * #338：按号下推现读（run=<n> 行级瘦词面），不再全量窗口拉回。 */
  const stamp = typeof location === 'undefined' ? '' : location.hash;
  const current = () => el && el.isConnected !== false &&
    (typeof location === 'undefined' || location.hash === stamp);
  void (async () => {
    try {
      const res = await (api.workflowRunsPage
        ? api.workflowRunsPage({ run: Number(p.no) || 0, limit: 5 })
        : api.workflowRuns?.());
      const hit = runIdentityOf(wfApiRuns(res), p.name, p.no);
      if (!current()) return;
      if (hit.ok) {
        renderFn(el, ctx, p.name, p.no, hit.run);
        return;
      }
    } catch { /* A trace can still exist outside the list window. */ }
    try {
      const trace = await api.workflowRunTrace?.(Number(p.no));
      const hit = runIdentityOf(trace?.ok && trace.data?.run ? [trace.data.run] : [], p.name, p.no);
      if (hit.ok && current()) renderFn(el, ctx, p.name, p.no, hit.run, true);
    } catch { /* Keep the empty state when neither runtime read succeeds. */ }
  })();
  return true;
}

// Old system management bookmarks contain only the run number. Resolve it
// against the trace before replacing the URL, including for archived runs.
export async function resolveNumberedRun(el, ctx, raw, loc = location) {
  const no = parseRunSeq(raw);
  const hash = loc.hash;
  el.textContent = '正在查找运行记录…';
  let run;
  if (no) {
    try {
      const result = await ctx.api.workflowRunTrace(no);
      if (result?.ok) run = result.data?.run;
    } catch { /* Render a recoverable missing-run state below. */ }
  }
  if (loc.hash !== hash || ctx.signal?.aborted || el.isConnected === false) return;
  if (no && parseRunSeq(run?.run) === no && typeof run.workflow === 'string' && run.workflow.trim()) {
    loc.replace('#/wf/' + encodeURIComponent(run.workflow) + '/r/' + no);
    return;
  }
  el.innerHTML = runMissingHtml({ name:'', no:raw, reason:no ? 'missing' : 'bad-run-no' });
}
