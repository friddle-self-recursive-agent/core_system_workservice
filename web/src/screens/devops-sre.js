/* devops-sre.js —— 阶段 4：SRE 监控页面（#/devops-sre；路由注册位 main.js 本波被占用）。
 * 四区：运行状态总览 / runtime / 异常告警 / 资源占用；只读 GET /v1/metrics 与
 * GET /v1/metrics/query（六指标样本）+ GET /v1/events（#141 异常告警区 level>=warn
 * 事件行，与 service-abnormal 同源）。服务相位直取 k8s phase（Running/Pending/Failed/
 * Unknown），不建状态机；缺样本=诚实空态，不补零、不冒充正常/无异常。
 * 页面声明 kind native / section devops / selfControlled true / defaultOn true
 * 在 system.yaml；挂载闸 BIZ-WF-3 人审（见 devops-sre-page-contract.md），本页不造审批。
 * 渲染函数均为纯字符串工厂——node 单测可机械直测，零 DOM 依赖。 */

import { esc } from '../core/format.js';
import { chip, emptyBox, screenHead, skeletonRows } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import {
  DEV_SCOPE, SRE_ROUTE, PAGE_DECL, SRE_METRICS, SRE_METRIC_IDS,
  metricsListUrl, metricsQueryUrl, eventsUrl, buildSreViewModel,
} from './devops-sre-status.js';

/* 颜色只是展示区分，不改 phase 原值、不新增状态机。 */
const PHASE_CLS = Object.freeze({ Running: 'ok', Pending: 'warn', Failed: 'esc', Unknown: 'mute' });

function zoneSectionHtml(zone, title, bodyHtml) {
  return '<section class="card sre-zone" data-sre-zone="' + esc(zone) + '">' +
    '<div class="card-h"><span class="h-title">' + esc(tr(title)) + '</span></div>' +
    '<div class="card-b">' + bodyHtml + '</div></section>';
}

function metricLineHtml(spec, result) {
  const label = esc(tr(spec.label));
  if (result && result.state === 'ok') {
    return '<div class="mini-row"><div class="mr-main"><div><b>' + label + '</b> ' +
      '<span class="mono">' + esc(String(result.value)) + '</span> ' +
      '<span class="small faint">' + esc(String(spec.agg)) + '</span>' +
      (spec.id === 'service-abnormal' && result.raw && result.raw.reason
        ? ' ' + chip(String(result.raw.reason), 'warn') : '') +
      '</div></div></div>';
  }
  if (result && result.state === 'error') {
    return '<div class="mini-row"><div class="mr-main"><div><b>' + label + '</b> ' +
      chip(tr('读取失败') + ' HTTP ' + String(result.status || '?'), 'esc') +
      ' <span class="small faint">' + esc(String(result.error || '')) + '</span></div></div></div>';
  }
  return '<div class="mini-row"><div class="mr-main"><div><b>' + label + '</b> ' +
    chip(tr('暂无样本'), 'mute') +
    ' <span class="small faint">' + esc(tr('没有数据不代表正常。')) + '</span></div></div></div>';
}

function phaseHtml(vm) {
  const st = vm.queries['service-status'];
  if (st.state === 'error') {
    return '<div class="small">' + chip(tr('读取失败') + ' HTTP ' + String(st.status || '?'), 'esc') +
      ' ' + esc(tr('拿不到状态，不能判断服务是否正常。')) + '</div>';
  }
  if (vm.phase) {
    return '<div class="small">' + chip(vm.phase, PHASE_CLS[vm.phase] || 'mute') +
      ' <span class="faint">' + esc(tr('直接显示服务上报的运行相位。')) + '</span></div>';
  }
  const note = st.state === 'ok' && vm.phaseRaw
    ? tr('上报值不是运行相位：') + vm.phaseRaw
    : tr('没有数据不代表运行中。');
  return '<div class="small">' + chip(tr('暂无运行相位'), 'mute') + ' ' + esc(note) + '</div>';
}

function catalogHtml(vm) {
  if (vm.catalog.state === 'error') {
    return '<div class="small faint" style="margin-top:6px">' +
      esc(tr('指标清单暂不可读（HTTP ') + String(vm.catalog.status || '?') + tr('）；下面按声明项逐项显示。')) +
      '</div>';
  }
  const seen = SRE_METRIC_IDS.filter((id) => Object.prototype.hasOwnProperty.call(vm.catalog.byName, id)).length;
  return '<div class="small faint" style="margin-top:6px">' +
    esc(tr('声明 ') + SRE_METRIC_IDS.length + tr(' 项，数据面可见 ') + seen + tr(' 项；缺项不补零。')) +
    '</div>';
}

/** 区一：运行状态总览（相位 + 在线样本 + 指标可见账）。 */
export function overviewZoneHtml(vm) {
  const body = phaseHtml(vm) + catalogHtml(vm) +
    '<div style="margin-top:8px">' +
    SRE_METRICS.filter((m) => m.zone === 'overview').map((m) => metricLineHtml(m, vm.queries[m.id])).join('') +
    '</div>';
  return zoneSectionHtml('overview', '运行状态总览', body);
}

/** 区二：runtime（运行时长样本；无样本不猜测）。 */
export function runtimeZoneHtml(vm) {
  const body = SRE_METRICS.filter((m) => m.zone === 'runtime')
    .map((m) => metricLineHtml(m, vm.queries[m.id])).join('');
  return zoneSectionHtml('runtime', 'runtime', body);
}

/** 异常区事件行（#141）：与 service-abnormal 同源的 /v1/events level>=warn 最近行；
 * 时间/等级/类型/involved 直投且转义。空态/读失败各自成态，不冒充无异常。 */
export function eventRowsHtml(events) {
  if (!events || events.state === 'empty' || (events.state === 'ok' && !events.rows.length)) {
    return '<div class="small faint" style="margin-top:6px">' +
      esc(tr('没有可读的警告级事件行；空态不等于没有异常。')) + '</div>';
  }
  if (events.state === 'error') {
    return '<div class="small" style="margin-top:6px">' +
      chip(tr('事件读取失败') + ' HTTP ' + String(events.status || '?'), 'esc') +
      ' <span class="small faint">' + esc(String(events.error || '')) + '</span></div>';
  }
  const rows = events.rows.slice(0, 8).map((e) =>
    '<div class="mini-row"><div class="mr-main"><div>' +
    '<span class="mono small faint">' + esc(e.ts) + '</span> ' +
    chip(e.level, e.level === 'fatal' ? 'esc' : 'warn') + ' ' +
    '<b>' + esc(e.type) + '</b> ' +
    (e.involved ? '<span class="small faint">' + esc(e.involved) + '</span>' : '') +
    '</div></div></div>').join('');
  return '<div style="margin-top:8px">' + rows + '</div>';
}

/** 区三：异常告警（异常计数样本 + cored 事件行；空态明确「不是没有异常」）。 */
export function abnormalZoneHtml(vm) {
  const body = SRE_METRICS.filter((m) => m.zone === 'abnormal')
    .map((m) => metricLineHtml(m, vm.queries[m.id])).join('') +
    '<div class="small faint" style="margin-top:6px">' +
    esc(tr('没有异常样本不代表没有异常；有样本才按样本显示。')) + '</div>' +
    eventRowsHtml(vm.events);
  return zoneSectionHtml('abnormal', '异常告警', body);
}

/** 区四：资源占用（CPU / 内存样本）。 */
export function resourceZoneHtml(vm) {
  const body = SRE_METRICS.filter((m) => m.zone === 'resource')
    .map((m) => metricLineHtml(m, vm.queries[m.id])).join('');
  return zoneSectionHtml('resource', '资源占用', body);
}

/** 四区整页 HTML（读面结果注水后调用；纯函数）。 */
export function renderSreHtml(vm) {
  return '<div class="view-inner">' +
    screenHead(
      tr(PAGE_DECL.title),
      tr('服务现在怎么样、哪里在报警、占用多少资源'),
      chip(DEV_SCOPE, 'mute')
    ) +
    '<div class="small faint" style="margin-bottom:10px">' +
    esc(tr('页面挂载需人工审核（首次挂载与版本变更）；本页只读，不提供审批操作。')) +
    '</div>' +
    '<div class="sre-zones">' +
    overviewZoneHtml(vm) + runtimeZoneHtml(vm) + abnormalZoneHtml(vm) + resourceZoneHtml(vm) +
    '</div></div>';
}

/** 首屏骨架（读数未回来时不冒充内容）。 */
export function sreShellHtml() {
  return '<div class="view-inner">' +
    screenHead(
      tr(PAGE_DECL.title),
      tr('服务现在怎么样、哪里在报警、占用多少资源'),
      chip(DEV_SCOPE, 'mute')
    ) +
    '<div class="small faint" style="margin-bottom:10px">' +
    esc(tr('页面挂载需人工审核（首次挂载与版本变更）；本页只读，不提供审批操作。')) +
    '</div><div data-sre-body>' + skeletonRows(4) + '</div></div>';
}

/** SRE 屏（#/' + SRE_ROUTE + '）。每个读请求独立兜底，单项失败不拖垮其余三区；
 * hash 戳防串屏（沿用既有屏的注水惯例）。 */
export function render(el, ctx) {
  if (!el) return;
  el.innerHTML = sreShellHtml();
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
  Promise.all([
    req(metricsListUrl()), ...SRE_METRICS.map((s) => req(metricsQueryUrl(s))), req(eventsUrl()),
  ])
    .then((results) => {
      if (typeof location !== 'undefined' && location.hash !== stamp) return;
      const body = el.querySelector && el.querySelector('[data-sre-body]');
      if (!body) return;
      const queryResults = {};
      SRE_METRICS.forEach((s, i) => { queryResults[s.id] = results[i + 1]; });
      body.innerHTML = renderSreHtml(buildSreViewModel(results[0], queryResults, results[results.length - 1]));
    })
    .catch(() => {
      if (typeof location !== 'undefined' && location.hash !== stamp) return;
      const body = el.querySelector && el.querySelector('[data-sre-body]');
      if (!body) return;
      body.innerHTML = '<div class="card"><div class="card-b">' +
        emptyBox(tr('指标读取失败'), tr('稍后重试即可；失败不显示成正常。')) + '</div></div>';
    });
}
