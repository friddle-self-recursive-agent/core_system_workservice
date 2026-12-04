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
import { devopsTabsHtml } from './devops-tabs.js';
/* 本机资源=builtin-deploy-metric 的实现面（模块自持口径/单位/刷新）；本页只挂载。 */
import { hostMetricBlockHtml, hydrateHostMetric, stopHostMetric } from './deploy-metric.js';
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

/** 聚合词 → 中文口径（页面上原样打 last/avg 是内部术语，读者读不出「这是最新值还是均值」）。 */
const AGG_TEXT = Object.freeze({
  last: '最新值', avg: '均值', count: '计数', sum: '合计', max: '最大', min: '最小',
});

/** 样本值 → 可读数字：整数原样，浮点最多 2 位小数。
 * 2026-12-04 实拍：`CPU 占用 1231675.4344583594 avg` 与上面「本机 CPU 24.5%」并列，
 * 读者无法判断量级与口径——裸浮点本身就是缺陷，不是精度越高越诚实。 */
export function sampleValueText(v) {
  if (v == null || v === '') return '—';
  const n = typeof v === 'number' ? v : Number(v);
  if (!isFinite(n)) return String(v);
  if (Number.isInteger(n)) return String(n);
  return String(Math.round(n * 100) / 100);
}

function metricLineHtml(spec, result) {
  const label = esc(tr(spec.label));
  if (result && result.state === 'ok') {
    return '<div class="mini-row"><div class="mr-main"><div><b>' + label + '</b> ' +
      '<span class="mono" title="' + esc(String(result.value)) + '">' + esc(sampleValueText(result.value)) + '</span> ' +
      '<span class="small faint">' + esc(tr(AGG_TEXT[String(spec.agg)] || String(spec.agg))) + '</span>' +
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
    chip(tr('暂无样本'), 'mute') + '</div></div></div>';
}

function phaseHtml(vm) {
  const st = vm.queries['service-status'];
  if (st.state === 'error') {
    return '<div class="small">' + chip(tr('读取失败') + ' HTTP ' + String(st.status || '?'), 'esc') +
      '</div>';
  }
  if (vm.phase) {
    return '<div class="small">' + chip(vm.phase, PHASE_CLS[vm.phase] || 'mute') + '</div>';
  }
  return '<div class="small">' + chip(tr('暂无运行相位'), 'mute') + '</div>';
}

function catalogHtml(vm) {
  if (vm.catalog.state === 'error') {
    return '<div class="small faint" style="margin-top:6px">' +
      esc(tr('指标清单暂不可读（HTTP ') + String(vm.catalog.status || '?') + tr('）')) +
      '</div>';
  }
  return '';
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

/** 事件时刻 → 本地「MM-DD HH:mm:ss」（原始 ISO 进 title 保留可追溯）。
 * 屏上直接铺 `2026-12-04T09:00:38.348249222Z` 是 UTC + 纳秒，读者要自己换算时区。 */
export function eventTimeText(ts) {
  const raw = String(ts == null ? '' : ts);
  const t = new Date(raw);
  if (isNaN(t.getTime())) return raw; // 不可解析=原样（不编造时刻）
  const p = (n) => String(n).padStart(2, '0');
  return p(t.getMonth() + 1) + '-' + p(t.getDate()) + ' ' +
    p(t.getHours()) + ':' + p(t.getMinutes()) + ':' + p(t.getSeconds());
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
    '<span class="mono small faint" title="' + esc(e.ts) + '">' + esc(eventTimeText(e.ts)) + '</span> ' +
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
    chip(tr('样本缺席'), 'mute') + eventRowsHtml(vm.events);
  return zoneSectionHtml('abnormal', '异常告警', body);
}

/* ── 区四：资源占用 ──
 * 本机资源块由 builtin-deploy-metric 模块自持（./deploy-metric.js）——本页只做挂载：
 * 排位置、调注水，不持有它的口径/单位/定时器（R-ENG-12 功能拆解按模块归属）。 */

/** 区四：资源占用（本机资源读数 + CPU / 内存样本）。 */
export function resourceZoneHtml(vm) {
  const body = hostMetricBlockHtml() +
    '<div class="sre-host-sep"></div>' +
    '<div class="small faint" style="margin-bottom:2px">' + esc(tr('服务样本（/v1/metrics 聚合）')) + '</div>' +
    SRE_METRICS.filter((m) => m.zone === 'resource')
      .map((m) => metricLineHtml(m, vm.queries[m.id])).join('');
  return zoneSectionHtml('resource', '资源占用', body);
}

/** 四区注水内容（读面结果注水后调用；纯函数。屏头由 sreShellHtml 壳层唯一渲染，此处不再重复）。 */
export function renderSreHtml(vm) {
  return '<div class="sre-zones">' +
    overviewZoneHtml(vm) + runtimeZoneHtml(vm) + abnormalZoneHtml(vm) + resourceZoneHtml(vm) +
    '</div>';
}

/** 首屏骨架（读数未回来时不冒充内容；标题在此唯一渲染）。 */
export function sreShellHtml() {
  return '<div class="view-inner">' +
    screenHead(
      tr(PAGE_DECL.title),
      tr('服务现在怎么样、哪里在报警、占用多少资源'),
      chip(DEV_SCOPE, 'mute')
    ) +
    /* #262：devops 工作台内页面 tab（SRE 服务监控 / LLM 指标）——同一工作台身份下直达。 */
    devopsTabsHtml(SRE_ROUTE) +
    '<div data-sre-body>' + skeletonRows(4) + '</div></div>';
}

/** SRE 屏（#/' + SRE_ROUTE + '）。每个读请求独立兜底，单项失败不拖垮其余三区；
 * hash 戳防串屏（沿用既有屏的注水惯例）。 */
export function render(el, ctx) {
  if (!el) return;
  stopHostMetric(); // 重绘前先停模块定时器（模块自持，本页只负责叫停）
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
      hydrateHostMetric(el, ctx);
    })
    .catch(() => {
      if (typeof location !== 'undefined' && location.hash !== stamp) return;
      const body = el.querySelector && el.querySelector('[data-sre-body]');
      if (!body) return;
      body.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('服务监控')) + '</span></div><div class="card-b">' +
        emptyBox(tr('指标读取失败'), tr('稍后重试')) + '</div></div>';
    });
}
