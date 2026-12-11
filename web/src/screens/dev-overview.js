/* dev-overview.js —— dev 工作台首屏（#/dev-overview；NAV level=dev 的 home 落点）。
 * 权威：D systems/builtin/developer-system/system.yaml（spec.pages.dev-overview，
 * domain=dev——与 #116 devops 工作台同级的第四+第五域切换）；builtin-developer-system
 * =本地目录+本地 git+本地 build 的开发系统（goalRef/descRef 同文档）。
 * 四区（SRE 之于 devops = 构建健康之于 developer）：
 *   ① 开发流水线（在途 run/会话——developer-loop 的 run 与 service 会话活性投影）
 *   ② build 闸（build-gate/push-receipt 指标面——三闸声明的前两道）
 *   ③ 产物版本（GET /v1/version——#107 构建注入联动，缺席诚实显示）
 *   ④ 待审交付（交付闸行集——[decision:done] 回执的送达投影）
 * 数据取 scope=developer 的既有投影，缺样本=诚实空态（#138 口径），零实现纪律文案上屏。
 * 渲染函数均为纯字符串工厂——node 单测可机械直测，零 DOM 依赖。 */

import { esc } from '../core/format.js';
import { chip, emptyBox, screenHead, skeletonRows } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { bindDevopsRecovery, recoveryGroups, recoveryGroupsHtml } from './devops-recovery.js';
import {
  DEV_SCOPE, DEV_ROUTE, PAGE_DECL, DEV_METRICS,
  metricsListUrl, metricsQueryUrl, buildDevViewModel,
} from './dev-status.js';

/* 颜色只作展示区分：ok=声明期望值命中；warn=有读数但不等于期望；不改原值不新增状态机。 */
const VERDICT_CLS = Object.freeze({ ok: 'ok', warn: 'warn' });

function zoneSectionHtml(zone, title, bodyHtml) {
  return '<section class="card sre-zone" data-dev-zone="' + esc(zone) + '">' +
    '<div class="card-h"><span class="h-title">' + esc(tr(title)) + '</span></div>' +
    '<div class="card-b">' + bodyHtml + '</div></section>';
}

/** 指标行：读数直读（值原样），期望命中与否只用 chip 颜色区分——不翻译数值不造状态机。 */
function metricLineHtml(spec, result) {
  const label = esc(tr(spec.label));
  if (result && result.state === 'ok') {
    const cls = VERDICT_CLS[result.verdict] || 'mute';
    return '<div class="mini-row"><div class="mr-main"><div><b>' + label + '</b> ' +
      '<span class="mono">' + esc(String(result.value)) + '</span> ' + chip(cls === 'ok' ? tr('达标') : tr('未达标'), cls) +
      '</div></div></div>';
  }
  if (result && result.state === 'error') {
    return '<div class="mini-row"><div class="mr-main"><div><b>' + label + '</b> ' +
      chip(tr('读取失败') + ' HTTP ' + String(result.status || '?'), 'esc') +
      '</div></div></div>';
  }
  return '<div class="mini-row"><div class="mr-main"><div><b>' + label + '</b> ' +
    chip(tr('暂无样本'), 'mute') + '</div></div></div>';
}

/** 区一：开发流水线（在途 run + developer 会话行）。 */
export function pipelineZoneHtml(vm) {
  const runRows = vm.runs.filter((r) => r.status !== 'suspended').map((r) => {
    const st = String(r.status || r.phase || '');
    return '<div class="mini-row" data-dev-run="' + esc(String(r.run == null ? '' : r.run)) + '">' +
      '<div class="mr-main"><div><b>#' + esc(String(r.run == null ? '?' : r.run)) + '</b> ' +
      esc(trunc(String(r.workflow || ''), 30)) + ' ' + chip(st || '—', st === 'suspended' ? 'warn' : 'acc') +
      (r.involved ? '<div class="small faint mono">' + esc(String(r.involved)) + '</div>' : '') +
      '</div></div></div>';
  }).join('');
  const waiting = new Map();
  for (const run of vm.runs) {
    if (run.status !== 'suspended') continue;
    const runs = waiting.get(run.workflow) || [];
    runs.push(run);
    waiting.set(run.workflow, runs);
  }
  const waitingRows = [...waiting].map(([workflow, runs]) =>
    '<details><summary>' + esc(workflow) + ' · ' + esc(tr('挂起')) + ' ×' + runs.length + '</summary>' +
    recoveryGroupsHtml(workflow, recoveryGroups(runs, 'suspended'), 'suspended') + '</details>').join('');
  const sessRows = vm.sessions.map((s) => {
    const sid = String(s.sessionId || s.id || '');
    const state = String(s.state || '');
    const cls = state === 'escalated' || state === 'suspected-stall' ? 'esc' : 'acc';
    return '<div class="mini-row" data-dev-session="' + esc(sid) + '">' +
      '<div class="mr-main"><div><b class="mono">' + esc(trunc(sid, 26)) + '</b> ' +
      (state ? chip(state, cls) : '') +
      (s.taskName ? '<div class="small faint">' + esc(String(s.taskName)) + '</div>' : '') +
      '</div></div></div>';
  }).join('');
  const body = (runRows || waitingRows || sessRows)
    ? runRows + waitingRows + sessRows
    : emptyBox(tr('没有在途 run 或会话'), tr('developer-loop 未在跑——零计数不代表流水线健康。'));
  return zoneSectionHtml('pipeline', '开发流水线', body);
}

/** 区二：build 闸。 */
export function buildZoneHtml(vm) {
  const body = DEV_METRICS.filter((m) => m.zone === 'build')
    .map((m) => metricLineHtml(m, vm.queries[m.id])).join('');
  return zoneSectionHtml('build', 'build 闸', body);
}

/** 区三：产物版本（#107 版本注入联动；未注入=显式缺口词形）。 */
export function versionZoneHtml(vm) {
  const v = vm.version;
  let body;
  if (v.state === 'ok') {
    body = '<div class="mini-row"><div class="mr-main"><div><b>' + esc(tr('当前版本')) + '</b> ' +
      '<code>' + esc(v.version || '—') + '</code>' +
      (v.commit ? ' <span class="small faint mono">commit ' + esc(v.commit) + '</span>' : '') +
      '</div></div></div>';
  } else {
    body = '<div class="mini-row"><div class="mr-main"><div><b>' + esc(tr('当前版本')) + '</b> ' +
      chip(tr('版本未注入'), 'mute') + '</div></div></div>';
  }
  return zoneSectionHtml('version', '产物版本', body);
}

/** 区四：待审交付（交付闸行集；空=没有待审交付——不是没有交付）。 */
export function deliverZoneHtml(vm) {
  const rows = vm.deliveries.map((d) => {
    const route = String(d.route || '');
    return '<div class="mini-row" data-dev-delivery="' + esc(String(d.delivery || d.dedupKey || '')) + '">' +
      '<div class="mr-main"><div><b>' + esc(trunc(route, 30)) + '</b> ' +
      chip(String(d.status || '—'), 'warn') +
      (d.owner ? '<div class="small faint">' + esc(String(d.owner)) + '</div>' : '') +
      '</div></div></div>';
  }).join('');
  const body = rows || emptyBox(tr('没有待审交付'), tr('accepted 未收尾的交付为零——不代表交付闸无事发生。'));
  return zoneSectionHtml('deliver', '待审交付', body);
}

function trunc(s, n) {
  const t = String(s == null ? '' : s);
  return t.length > n ? t.slice(0, n - 1) + '…' : t;
}

/** 四区整页 HTML（读面结果注水后调用；纯函数）。
 * #474：单页头纪律——screenHead 只在 devShellHtml（壳层）渲染一次，本函数只出四区正文；
 * 此前壳+注水各渲染一遍「dev 工作台」页头=同名同副题堆叠两遍。 */
export function renderDevHtml(vm) {
  return '<div class="sre-zones">' +
    pipelineZoneHtml(vm) + buildZoneHtml(vm) + versionZoneHtml(vm) + deliverZoneHtml(vm) +
    '</div>';
}

/** 首屏骨架。 */
export function devShellHtml() {
  return '<div class="view-inner">' +
    screenHead(
      tr(PAGE_DECL.title),
      tr('正在跑什么、构建过没过、交付到哪一版'),
      chip(DEV_SCOPE, 'mute')
    ) +
    '<div data-dev-body>' + skeletonRows(4) + '</div></div>';
}

/** dev 工作台屏（#/' + DEV_ROUTE + '）。snapshot 直读（store 已注水），build 闸指标走
 * GET /v1/metrics/query；版本走 GET /v1/version；hash 戳防串屏（既有屏注水惯例）。 */
export function render(el, ctx) {
  if (!el) return;
  el.innerHTML = devShellHtml();
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const api = ctx && ctx.api;
  const req = (path) => {
    if (!api || typeof api.request !== 'function') {
      return Promise.resolve({ ok: false, status: 0, error: tr('读面不可用') });
    }
    try {
      const p = api.request(path);
      const settled = p && typeof p.then === 'function' ? p : Promise.resolve(p);
      return settled.catch((e) => ({ ok: false, status: 0, error: String((e && e.message) || e) }));
    } catch (e) {
      return Promise.resolve({ ok: false, status: 0, error: String((e && e.message) || e) });
    }
  };
  const store = ctx && ctx.store;
  const snapshotOf = (k) => (store && typeof store[k] === 'function' ? store[k]() : null);
  Promise.all([
    req(metricsListUrl()),
    ...DEV_METRICS.map((s) => req(metricsQueryUrl(s))),
    req('v1/version'),
  ]).then((results) => {
    if (typeof location !== 'undefined' && location.hash !== stamp) return;
    const body = el.querySelector && el.querySelector('[data-dev-body]');
    if (!body) return;
    const queryResults = {};
    DEV_METRICS.forEach((s, i) => { queryResults[s.id] = results[i + 1]; });
    body.innerHTML = renderDevHtml(buildDevViewModel({
      listRes: results[0],
      queryResults,
      versionRes: results[1 + DEV_METRICS.length],
      runs: snapshotOf('runs'),
      sessions: snapshotOf('sessions'),
      deliveries: snapshotOf('deliveries'),
    }));
    bindDevopsRecovery(body, ctx);
  }).catch(() => {
    if (typeof location !== 'undefined' && location.hash !== stamp) return;
    const body = el.querySelector && el.querySelector('[data-dev-body]');
    if (!body) return;
    body.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('研发总览')) + '</span></div><div class="card-b">' +
      emptyBox(tr('读数失败'), tr('稍后重试即可；失败不显示成正常。')) + '</div></div>';
  });
}
