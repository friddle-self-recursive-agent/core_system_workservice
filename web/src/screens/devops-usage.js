/* devops-usage.js —— #202 devops usage plugin 页面渲染（纯字符串工厂 + 一个注水渲染入口）。
 * 三片：developer 产物片（作业列表）/ scope=all 节点 session 片（深链 #/session/:id）/
 * usage 卡（token/model/耗时，缺锚=空态）。关态（缺省）usage 卡不渲染且零 magpie 请求。
 * 所有历史运行轨迹/产物取自既有读面，零新机制、零明文 secret。 */

import { esc } from '../core/format.js';
import { chip, chipGo, emptyBox, screenHead, skeletonRows } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import {
  PAGE_DECL, MAGPIE_CONNECTOR, USAGE_OPS, OFF_REASON,
  sessionRoute, wfRoute, normalizeUsage, usageOf, artifactsOf, nodeRowsOf,
} from './devops-usage-status.js';

function trunc(s, n) { const x = String(s || ''); return x.length > n ? x.slice(0, n) + '…' : x; }
function humanMs(ms) {
  const v = Number(ms) || 0;
  if (v < 1000) return v + ' ms';
  if (v < 60000) return (v / 1000).toFixed(1) + ' s';
  return (v / 60000).toFixed(1) + ' min';
}

/** 开关按钮（点击走 usageToggle API，不在这里发 magpie 请求）。 */
export function toggleButtonHtml(enabled) {
  return '<button class="btn btn-secondary sm" data-usage-toggle="' + (enabled ? '0' : '1') + '">' +
    esc(tr(enabled ? '关闭 usage 追踪' : '开启 usage 追踪')) + '</button>';
}

/** usage 卡（判别联合）：关=不渲染（V1）；缺锚/未装配=诚实空态（V3）；ok=token/model/耗时。 */
export function usageCardHtml(result) {
  const r = result && typeof result === 'object' ? result : normalizeUsage(null);
  if (r.state === 'off') return '';
  if (r.state === 'empty') {
    return '<div class="usage-card empty" data-usage-state="empty">' +
      esc(r.reason || tr('usage 锚未回填')) + '</div>';
  }
  if (r.state === 'error') {
    return '<div class="usage-card err" data-usage-state="error">' +
      chip(tr('读取失败'), 'esc') + ' ' + esc(r.reason) + '</div>';
  }
  const u = r.usage;
  if (!u) return '';
  return '<div class="usage-card" data-usage-state="ok">' +
    '<span class="usage-metric"><b>' + esc(tr('token')) + '</b> ' +
    '<span class="mono" data-usage-total>' + esc(String(u.totalTokens)) + '</span> ' +
    '<span class="small faint">(' + esc(String(u.promptTokens)) + '/' + esc(String(u.completionTokens)) + ')</span></span>' +
    '<span class="usage-metric"><b>' + esc(tr('模型')) + '</b> <span data-usage-model>' + esc(u.model) + '</span></span>' +
    '<span class="usage-metric"><b>' + esc(tr('耗时')) + '</b> <span data-usage-elapsed>' + esc(humanMs(u.elapsedMs)) + '</span></span>' +
    '</div>';
}

/** 节点 session 行：sessionId 可点进 #/session/:id（既有透链），usage 卡随开关渲染。 */
export function nodeSessionHtml(node, enabled, result) {
  const sid = String(node.sessionId || '');
  const link = sid
    ? chipGo(trunc(sid, 24), sessionRoute(sid), 'acc', true, sid)
    : '<span class="small faint">' + esc(tr('会话未记录')) + '</span>';
  const route = wfRoute(node.workflow, node.run);
  const wfLink = node.workflow
    ? chipGo(tr('工作流节点'), route, 'mute', true, node.workflow + ' #' + node.run) : '';
  return '<div class="usage-node" data-usage-node data-session="' + esc(sid) + '">' +
    '<div class="usage-node-h">' + wfLink + ' ' + chip(node.phase || '—', 'mute') + '</div>' +
    '<div class="usage-node-sess">' + link + '</div>' +
    (enabled ? usageCardHtml(result) : '') +
    '</div>';
}

/** developer 产物片行（程序名 / run 锚 / 会话 / 状态；机器账词形原样）。 */
export function artifactsHtml(rows) {
  const list = Array.isArray(rows) ? rows : artifactsOf(rows);
  if (!list.length) return emptyBox(tr('暂无 developer 产物'), tr('作业会话锚缺席时诚实空态'));
  return list.map((a) => '<div class="usage-artifact" data-artifact>' +
    '<b>' + esc(a.node || tr('未命名程序')) + '</b> ' +
    chip(a.status || '—', a.status === 'completed' ? 'ok' : 'mute') +
    '<div class="small faint">run ' + esc(String(a.run)) + ' · ' +
    (a.sessionId
      ? chipGo(trunc(a.sessionId, 24), sessionRoute(a.sessionId), 'acc', true, a.sessionId)
      : esc(tr('会话未记录'))) +
    '</div></div>').join('');
}

function draw(body, st, arts, nodes, results, ctx) {
  const enabled = st.enabled;
  const actions = toggleButtonHtml(enabled) +
    '<span class="small faint">' + chip(enabled ? tr('已开启') : tr('缺省关'), enabled ? 'ok' : 'mute') + '</span>';
  const sub = tr('developer 产物 · 工作流节点 session · magpie usage 深链') +
    ' · ' + esc(MAGPIE_CONNECTOR) + ' · ' + esc(USAGE_OPS.join(' / '));
  let html = screenHead(tr(PAGE_DECL.title), sub, actions);
  html += '<section class="card"><div class="card-h"><span class="h-title">' +
    esc(tr('developer 产物')) + '</span></div><div class="card-b">' + artifactsHtml(arts) + '</div></section>';
  html += '<section class="card"><div class="card-h"><span class="h-title">' +
    esc(tr('工作流节点 session')) + '</span></div><div class="card-b">';
  if (!nodes.length) {
    html += emptyBox(tr('暂无带会话锚的节点'), tr('history 未回填 sessionId 时诚实空态'));
  } else {
    html += nodes.map((n) => nodeSessionHtml(n, enabled, usageOf(results, n.sessionId))).join('');
  }
  html += '</div></section>';
  if (!enabled) {
    html += '<div class="usage-off-note small faint">' + esc(tr(OFF_REASON)) + '</div>';
  }
  body.innerHTML = html;
  const btn = body.querySelector('[data-usage-toggle]');
  if (btn) btn.addEventListener('click', () => {
    ctx.api.usageToggle(!st.enabled).then(() => render(ctx.el, ctx)).catch(() => { /* 失败保持现值 */ });
  });
}

/** 页面入口（screenOf 包装调用）：先读开关 + 自有数据；仅开启时才取 magpie usage。 */
export function render(el, ctx) {
  ctx.el = el;
  el.innerHTML = screenHead(tr(PAGE_DECL.title), tr('注水中…'), '') +
    '<div data-usage-body>' + skeletonRows(3) + '</div>';
  const body = el.querySelector('[data-usage-body]');
  const stamp = ctx.router.current ? ctx.router.current.route : '';
  const alive = () => !ctx.router.current || ctx.router.current.route === stamp;
  (async () => {
    const st = normalizeStatus(await ctx.api.usageStatus());
    const spawns = await ctx.api.serviceSpawns();
    const runsRes = await ctx.api.workflowRuns();
    const arts = artifactsOf(spawns);
    const nodes = nodeRowsOf(runsRes && runsRes.data ? runsRes.data.runs : runsRes);
    if (!alive()) return;
    draw(body, st, arts, nodes, {}, ctx);
    if (!st.enabled) return; // 关=零 magpie 请求（V1）
    const refs = Array.from(new Set(nodes.map((n) => n.sessionId).filter(Boolean)));
    const results = {};
    await Promise.all(refs.map(async (sid) => {
      results[sid] = normalizeUsage(await ctx.api.usageSession(sid));
    }));
    if (alive()) draw(body, st, arts, nodes, results, ctx);
  })().catch((err) => {
    if (alive()) body.innerHTML = emptyBox(tr('usage 读取失败'), String((err && err.message) || err));
  });
}
