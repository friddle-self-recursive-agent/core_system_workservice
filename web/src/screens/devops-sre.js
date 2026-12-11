/* devops-sre.js —— devops 工作台首页：SRE 服务监控（2026-12-04 用户令重设计，个人运维视角）。
 *
 * 一屏回答三件事：**这台机器有没有事 / 它跑的东西有没有事 / 我该动哪一下**。
 * 结构（自上而下）：
 *   ① 体检条   结论（一切正常 / N 项需处置）+ cored 版本/运行时长/verify gate
 *   ② 这台机器  本机读数（builtin-deploy-metric 模块自持渲染，本页只挂载）
 *   ③ 运行面    在跑/挂起/失败 + 近期失败按 workflow 归组
 *   ④ 需处置    error 级事件（最近 6 条，本地时刻）；空态=真的没有 error 级事件
 *   ⑤ 服务自报  cored 自观测六指标（在线/相位/运行/CPU/内存/异常）+ 口径说明
 *
 * 旧四区（运行状态总览 / runtime / 异常告警 / 资源占用）退役：
 *   - 「服务在线 1 / 服务相位 1」两个常数 1 并列，读者读不出任何东西；
 *   - runtime 区只有一行却独占整卡，栅格失衡；
 *   - 异常区是全局审批事件的流水，与「服务器/服务状态」不是一回事；
 *   - 六指标 CPU/内存裸浮点与「本机 CPU%」并列，两套数打架（见 deploy-metric 模块口径）。
 *
 * 判定与阈值全部在 ./devops-sre-health.js（纯函数，node 单测直测）；本文件只做渲染与注水。 */

import { esc } from '../core/format.js';
import { chip, emptyBox, screenHead, skeletonRows } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { devopsTabsHtml } from './devops-tabs.js';
/* 本机资源=builtin-deploy-metric 的实现面（模块自持口径/单位/刷新）；本页只挂载。 */
import { hostMetricBlockHtml, hydrateHostMetric, stopHostMetric } from './deploy-metric.js';
import {
  DEV_SCOPE, SRE_ROUTE, PAGE_DECL, SRE_METRICS,
  metricsListUrl, metricsQueryUrl, normalizeQueryResult,
} from './devops-sre-status.js';
import { buildHealthModel, durationText, workflowRunRoute } from './devops-sre-health.js';
import { bindDevopsRecovery, recoveryGroupsHtml, workflowPauseHtml } from './devops-recovery.js';

/** 读地址（本页自持，全在模块内）：运行面与告警面。 */
export const RUNS_SUMMARY_URL = 'v1/workflows/runs/summary';
export const RUNS_WINDOW_URL = 'v1/workflows/runs?source=store&limit=200&before=9223372036854775807&recovery=1';
export const ERROR_EVENTS_URL = 'v1/events?level=error&limit=20';

const LEVEL_CLS = Object.freeze({ ok: 'ok', warn: 'warn', bad: 'esc', unknown: 'mute' });

function zoneCard(title, sub, bodyHtml, extra) {
  return '<section class="card sre-zone">' +
    '<div class="card-h"><span class="h-title">' + esc(tr(title)) + '</span>' +
    (sub ? '<span class="small faint">' + esc(tr(sub)) + '</span>' : '') +
    (extra || '') + '</div>' +
    '<div class="card-b">' + bodyHtml + '</div></section>';
}

/** ① 体检条：一句结论 + 谁在看（版本/运行时长/verify gate）。 */
export function verdictBarHtml(model) {
  const v = model.verdict;
  const bits = [];
  bits.push('<span class="sv-verdict ' + LEVEL_CLS[v.level] + '">' +
    '<b>' + esc(tr(v.text)) + '</b></span>');
  for (const c of v.items.slice(0, 3)) {
    bits.push('<span class="small faint">' + esc(c.label) + '</span>');
  }
  const meta = [];
  if (model.meta.commit) meta.push('cored ' + model.meta.commit);
  if (model.meta.verifyGateOn === true) meta.push(tr('verify gate 开'));
  if (model.meta.verifyGateOn === false) meta.push(chip(tr('verify gate 关'), 'warn'));
  return '<div class="sre-verdict" data-sre-verdict="' + esc(v.level) + '">' +
    '<div class="sv-left">' + bits.join('') + '</div>' +
    '<div class="sv-right small faint">' + esc(meta.join(' · ')) + '</div></div>';
}

/** ② 这台机器：本机读数（模块自持块，本页只给容器与标题）。 */
export function machineZoneHtml() {
  return zoneCard('这台机器', 'cored 所在机器（10 秒刷新）', hostMetricBlockHtml());
}

/** ③ 运行面：三个计数 + 近期失败按 workflow 归组。 */
export function fleetZoneHtml(model) {
  const f = model.fleet;
  if (!f.available) {
    return zoneCard('运行面', '', emptyBox(tr('运行面读取失败'), f.error || tr('稍后重试')));
  }
  const stat = (label, value, cls) => '<div class="sre-stat"><div class="ss-num ' + (cls || '') + '">' +
    esc(String(value)) + '</div><div class="small faint">' + esc(tr(label)) + '</div></div>';
  const rows = (workflows, status) => workflows.map((x) =>
    '<details class="mini-row"><summary><b>' + esc(x.workflow) + '</b> ' +
    chip('×' + x.count, 'warn') + '</summary>' + workflowPauseHtml(x.declaration) +
    recoveryGroupsHtml(x.workflow, x.groups, status) +
    '<a class="lk" href="#/' + esc(workflowRunRoute(x.workflow)) + '">' + esc(tr('查看工作流')) +
    '</a></details>').join('');
  const failedBlock = f.recentFailed.length
    ? '<details><summary>' + esc(tr('近期失败（窗口内 ' + f.window + ' 条运行记录）')) + '</summary>' +
      rows(f.recentFailed, 'failed') + '</details>'
    : '<div class="small faint" style="margin-top:10px">' + esc(tr('窗口内没有失败运行记录（空 ≠ 从来没有失败）')) + '</div>';
  const suspendedBlock = f.recentSuspended?.length
    ? '<details><summary>' + esc(tr('窗口内挂起运行')) + '</summary>' +
      rows(f.recentSuspended, 'suspended') + '</details>' : '';
  return zoneCard('运行面', '',
    '<div class="sre-stat-row">' +
      stat('在跑', f.running, 'ok') + stat('挂起（等审批/超时）', f.suspended, f.suspended > 400 ? 'warn' : '') +
      stat('失败', f.failed, f.failed > 0 ? 'warn' : '') + stat('在册 total', f.total, '') +
    '</div>' + failedBlock + suspendedBlock);
}

/** ④ 需处置：error 级事件（本地时刻；原始 ISO 进 title）。 */
export function alertsZoneHtml(model) {
  const a = model.alerts;
  if (!a.available) {
    return zoneCard('需要处置', 'error 级事件', emptyBox(tr('事件读面不可用'), a.error));
  }
  if (!a.rows.length) {
    return zoneCard('需要处置', 'error 级事件',
      '<div class="small faint">' + esc(tr('最近没有 error/fatal 级事件；warn 级与审批流水不在此列（去「事件管控」看全量）。')) + '</div>');
  }
  const rows = a.rows.map((r) => {
    const workflow = r.workflow || /^Workflow\/.+\/([^/]+)$/.exec(r.involved)?.[1];
    const href = workflowRunRoute(workflow, r.run) || (r.eventId ? 'event/' + encodeURIComponent(r.eventId) : '');
    return '<div class="mini-row"><div class="mr-main"><div>' +
      '<span class="mono small faint" title="' + esc(r.ts) + '">' + esc(eventTime(r.ts)) + '</span> ' +
      chip(r.level, r.level === 'fatal' ? 'esc' : 'warn') + ' <b>' + esc(r.type) + '</b> ' +
      (r.involved ? '<span class="small faint">' + esc(r.involved) + '</span> ' : '') +
      (href ? '<a class="lk" href="#/' + esc(href) + '">' + esc(tr('查看详情')) + '</a>' : '') +
      '</div></div></div>';
  }).join('');
  return zoneCard('需要处置', 'error 级事件 · 最近 ' + a.rows.length + ' 条', rows);
}

/** ⑤ 服务自报：cored 自观测六指标（值+单位+口径说明，不裸放数字）。 */
export function selfZoneHtml(model) {
  const rows = model.self.map((s) => '<div class="mini-row"><div class="mr-main"><div>' +
    '<b>' + esc(tr(s.label)) + '</b> <span class="mono">' + esc(s.value) + '</span> ' +
    '<span class="small faint">' + esc(tr(s.detail)) + '</span>' +
    (s.level === 'unknown' ? ' ' + chip(tr('未上报'), 'mute') : '') +
    '</div></div></div>').join('');
  return zoneCard('服务自报', 'cored 自观测探针 · 30 秒一拍', rows +
    '<div class="small faint" style="margin-top:8px">' +
    esc(tr('这些是 cored 对自己进程的读数；第三方服务（容器/k8s/中间件）在接上指标生产者前不会出现在这里——空不是正常，是没接。')) +
    '</div>');
}

/** 事件时刻 → 本地 MM-DD HH:mm:ss（无法解析=原样，不编造）。 */
export function eventTime(ts) {
  const raw = String(ts == null ? '' : ts);
  const t = new Date(raw);
  if (isNaN(t.getTime())) return raw;
  const p = (n) => String(n).padStart(2, '0');
  return p(t.getMonth() + 1) + '-' + p(t.getDate()) + ' ' +
    p(t.getHours()) + ':' + p(t.getMinutes()) + ':' + p(t.getSeconds());
}

/** 整页正文（注水后调用；纯函数）。 */
export function renderSreHtml(model) {
  return '<div class="sre-body">' +
    verdictBarHtml(model) +
    '<div class="sre-grid">' + machineZoneHtml() + fleetZoneHtml(model) + '</div>' +
    '<div class="sre-grid">' + alertsZoneHtml(model) + selfZoneHtml(model) + '</div>' +
    '</div>';
}

/** 首屏骨架。 */
export function sreShellHtml() {
  return '<div class="view-inner">' +
    screenHead(
      tr(PAGE_DECL.title),
      tr('这台机器和它跑的服务，现在有没有事'),
      chip(DEV_SCOPE, 'mute')
    ) +
    devopsTabsHtml(SRE_ROUTE) +
    '<div data-sre-body>' + skeletonRows(4) + '</div></div>';
}

/** 读面调用（每项独立兜底：单项失败只影响自己那块，不拖垮整页）。 */
function requester(ctx) {
  const api = ctx && ctx.api;
  return (path) => {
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
}

/** SRE 屏（#/devops-sre）。hash 戳防串屏（沿用既有屏的注水惯例）。 */
export function render(el, ctx) {
  if (!el) return;
  stopHostMetric(); // 重绘前先停模块定时器（模块自持，本页只负责叫停）
  el.innerHTML = sreShellHtml();
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const req = requester(ctx);
  const paths = [
    metricsListUrl(),
    ...SRE_METRICS.map((s) => metricsQueryUrl(s)),
    RUNS_SUMMARY_URL, RUNS_WINDOW_URL, ERROR_EVENTS_URL,
    'v1/host-metrics', 'v1/version', 'v1/workflows',
  ];
  Promise.all(paths.map(req))
    .then((results) => {
      if (typeof location !== 'undefined' && location.hash !== stamp) return;
      const body = el.querySelector && el.querySelector('[data-sre-body]');
      if (!body) return;
      const queries = {};
      SRE_METRICS.forEach((s, i) => { queries[s.id] = normalizeQueryResult(results[i + 1]); });
      const n = SRE_METRICS.length;
      const model = buildHealthModel({
        queries,
        summary: results[n + 1],
        runs: results[n + 2],
        events: results[n + 3],
        host: results[n + 4],
        version: results[n + 5],
        workflows: results[n + 6],
      });
      body.innerHTML = renderSreHtml(model);
      bindDevopsRecovery(body, ctx);
      hydrateHostMetric(el, ctx);
    })
    .catch(() => {
      if (typeof location !== 'undefined' && location.hash !== stamp) return;
      const body = el.querySelector && el.querySelector('[data-sre-body]');
      if (!body) return;
      body.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' +
        esc(tr('服务监控')) + '</span></div><div class="card-b">' +
        emptyBox(tr('读数失败'), tr('稍后重试')) + '</div></div>';
    });
}
