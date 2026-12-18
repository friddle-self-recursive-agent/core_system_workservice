import { eventSourceHtml } from './workflow-event-sources.js';
/* events.js —— 事件管控（#209 一级 tab：发事件 + 事件流）+ 事件详情。列表按归档游标分页，过滤候选补读已有快照；
 * 详情=GET /v1/events/{id} 全文现读 + involved 可点链路 + 关联 run/session/loop 链路条
 * + 「触发了」反查区（eventId/dedupKey/route/involved+history 命中才列，零命中不编造）。
 * 过滤/排序态=#/events 查询串（深链回放，#154 同法；内存零留存）。 */

import { esc, relAge, timeHtml, trunc } from '../core/format.js';
import { chip, chipGo, kv, emptyBox, screenHead, involvedRoute } from '../render/chips.js';
import { renderMarkdown } from '../render/md.js';
import { diffLines, renderDiff } from '../render/diff.js';
import { wfAnchorOfRoute } from './workflows.js';
import { t as tr } from '../core/i18n.js';
import { copyLinkBtn } from '../core/trace.js';
import { listPagerHtml, listQuery } from '../core/paged-list.js';
import { incidentEvidenceOf, workloadRoute } from './incident-evidence.js';

/* ---------- #164 过滤/排序态：URL 查询串唯一权威 ---------- */

const EVENT_PAGE_SIZE = 15;
let lastListRoute = '';

export const EVENT_SORTS = ['level', 'time-desc', 'time-asc'];
const SORT_LABELS = { level: () => tr('级别优先'), 'time-desc': () => tr('时间倒序'), 'time-asc': () => tr('时间正序') };

function hashOf() { return typeof location !== 'undefined' ? location.hash : ''; }

/** '#/events?type=…&scope=…&level=…&sort=…&q=…&object=…' → 可直测状态对象。 */
export function parseEventQuery(hash) {
  const s = String(hash || '');
  const i = s.indexOf('?');
  const p = new URLSearchParams(i >= 0 ? s.slice(i + 1) : '');
  const sort = p.get('sort') || 'level';
  return {
    type: p.get('type') || '',
    scope: p.get('scope') || '',
    level: p.get('level') || '',
    /* #209 来源轴（human/agent/connector/system/apply/core——事件行 source 字段）。 */
    source: p.get('source') || '',
    q: p.get('q') || '',
    object: p.get('object') || '',
    cursor: p.get('cursor') || '',
    sort: EVENT_SORTS.indexOf(sort) >= 0 ? sort : 'level',
  };
}

/** 状态 → data-go 形态（去 '#'；默认 sort=level 不落串，深链可回放）。 */
export function eventListRoute(state = {}) {
  const p = new URLSearchParams();
  ['type', 'scope', 'level', 'source', 'q', 'object', 'cursor'].forEach((k) => {
    const v = state[k];
    if (v != null && String(v) !== '') p.set(k, String(v));
  });
  if (state.sort && state.sort !== 'level') p.set('sort', String(state.sort));
  const s = p.toString();
  return 'events' + (s ? '?' + s : '');
}

function applyState(ctx, patch) {
  const route = eventListRoute({ ...parseEventQuery(hashOf()), ...patch, cursor: '' });
  if (ctx && typeof ctx.go === 'function') ctx.go(route);
  else if (typeof location !== 'undefined') location.hash = '#/' + route;
}

const LEVEL_CLS = { critical: 'esc', error: 'esc', fatal: 'esc', warn: 'warn', warning: 'warn', info: 'mute', debug: 'mute' };

/** 高优级别（R-UX-11 §2：error/critical 置顶——1=高优，0=其余）。 */
function isHighLevel(g) {
  const lv = String((g && g.level) || 'info').toLowerCase();
  return (lv === 'error' || lv === 'critical' || lv === 'fatal') ? 1 : 0;
}

/** raw 引号清理：只去首尾成对引号（'"session-…"' → 'session-…'——形态面不漏存储器噪声）。 */
function clean(x) { return String(x == null ? '' : x).replace(/^"+|"+$/g, ''); }

function levelChip(e) {
  const lv = String((e && e.level) || 'info');
  return chip(lv, LEVEL_CLS[lv] || 'mute');
}

/** involved → 可点 chip 串（Kind/scope/name 与 '#/' 形态可点，其余纯文本）。 */
function involvedHtml(e, incident) {
  const s = clean(e && e.involved);
  if (!s) return chip('involved：—', 'mute');
  return s.split(/[,;]\s*/).filter(Boolean).map((part) => {
    const p = part.trim();
    const runtime = incident?.workload;
    const runRef = e.runRef;
    const route = runtime && p === s ? workloadRoute(runtime)
      : runRef?.workflow && /^Workflow\//.test(p) && p.endsWith('/' + runRef.workflow)
        ? 'wf/' + encodeURIComponent(runRef.workflow)
        : involvedRoute(p);
    return route ? chipGo(p, route, 'mute', true, tr('查看 ') + p) : chip(p, 'mute');
  }).join(' ');
}

/** 列表行对象 chip（#120）：灰色不可点的 involved 改为「按该对象过滤」——
 * 列表行只做过滤；详情正文的 involvedHtml 保留原导航语义。 */
function involvedFilterHtml(e) {
  const s = clean(e && e.involved);
  if (!s) return chip(tr('involved：—'), 'mute');
  return s.split(/[,;]\s*/).filter(Boolean).map((part) => {
    const p = part.trim();
    return '<span class="chip mute tiny click" data-ev-filter="' + esc(p) + '" title="' +
      esc(tr('按此对象过滤')) + '">' + esc(p) + '</span>';
  }).join(' ');
}

/** 链路条：事件字段尽力关联 run/session/loop（可得才显示）。 */
/** ApprovalNeeded 事件 → Agent 辅助「审批详情」深链（2026-12-04 用户令）。
 * 优先取收件箱同 eventId 行的权威 link（#/approvals/<run>），缺席时用事件自带 run 号；
 * 非审批事件=空串（不把任意 run 都画成审批入口）。纯函数，单测直测。 */
export function approvalDetailRouteOf(e, inboxItems) {
  const ev = e && typeof e === 'object' ? e : {};
  if (String(ev.type || '') !== 'ApprovalNeeded') return '';
  const id = String(ev.eventId || ev.id || '');
  if (id && Array.isArray(inboxItems)) {
    const hit = inboxItems.find((x) => x && String(x.eventId || '') === id && x.link);
    if (hit) return String(hit.link).replace(/^#\/?/, '');
  }
  if (ev.run != null && String(ev.run) !== '') return 'approvals/' + encodeURIComponent(String(ev.run));
  return '';
}

function linksHtml(e, approvalRoute) {
  const out = [];
  const apRoute = String(approvalRoute || '');
  if (apRoute) out.push(chipGo(tr('去 Agent 辅助 · 审批详情'), apRoute, 'acc', true, tr('打开该 Approval 的详情页')));
  const route = String(e?.route || '');
  const wf = e?.runRef?.workflow || wfAnchorOfRoute(route);
  if (wf) out.push(chipGo(wf, 'wf/' + encodeURIComponent(wf), 'acc', true, tr('查看工作流')));
  if (e?.runRef?.run && wf) out.push(chipGo('run #' + e.runRef.run,
    'wf/' + encodeURIComponent(wf) + '/r/' + encodeURIComponent(String(e.runRef.run)), 'mute', true, tr('关联运行')));
  const sess = clean(e && (e.agentSession || e.session));
  if (sess) out.push(chipGo(tr('会话 ') + trunc(sess, 18), 'session/' + encodeURIComponent(sess), 'mute', true, tr('会话详情')));
  const wake = e && (e.wake != null ? e.wake : (e.loopId != null ? e.loopId : null));
  if (wake != null) out.push(chipGo(tr('循环唤醒 #') + wake, 'welcome', 'mute', true, tr('总览循环卡——loop 唤醒关联')));
  return out.join(' ');
}

function eventRow(e) {
  const id = e && (e.id != null ? e.id : (e.eventId != null ? e.eventId : ''));
  const parts = clean(e && e.involved).split(/[,;]\s*/).filter(Boolean);
  const invHtml = parts.length ? involvedFilterHtml(e) : '<span class="mono">—</span>';
  const hasClipboard = typeof navigator !== 'undefined' && !!(navigator.clipboard && navigator.clipboard.writeText);
  const eventRoute = 'event/' + encodeURIComponent(String(id));
  return '<div class="mini-row" data-go="' + esc(eventRoute) + '">' +
    '<span class="w-ev-dot" data-level="' + esc(String(e && e.level || 'info')) + '"></span>' +
    '<div class="mr-main"><div>' + esc(String(e && e.type || tr('未命名事件'))) + ' ' + levelChip(e) + '</div>' +
    '<div class="mr-sub mono">' + invHtml + '</div></div>' +
    '<span class="w-ev-time mono">' + esc(relAge(e && (e.ts || e.at || e.time)) || '—') + '</span>' +
    '<div class="ev-row-actions"><button type="button" class="btn btn-ghost sm" data-event-detail="' + esc(String(id)) + '">' + esc(tr('详情')) + '</button>' +
    copyLinkBtn(eventRoute) +
    '<button class="btn btn-ghost sm" data-copy-id="' + esc(String(id)) + '"' +
    (hasClipboard ? '' : ' disabled title="' + esc(tr('剪贴板不可用')) + '"') + '>' + esc(tr('复制 id')) + '</button></div>' +
    '</div>';
}

/* #88 同因折叠：分组键=type+involved+level（与「同类同对象同等级」口径一致），
 * Escalate 再取稳定原因细分——巡检键里的 run 号/时间戳先剥离，故同因 30 条能合，
 * service-hang 与 fanout-hang 不会误合。权重兼容服务端聚合字段：count=合并后条数、
 * deduped=被合并数（1+deduped）；字段缺席=1（老快照零变化）。时间戳只用于
 * 「最近/最早」显示，绝不入分组键。 */
function stableReasonOf(e) {
  if (String((e && e.type) || '') !== 'Escalate') return '';
  const raw = String((e && e.dedupKey) || '');
  if (!raw) return '';
  if (raw.startsWith('escalate:')) {
    const parts = raw.split(':');
    return parts.length >= 4 ? parts.slice(3).join(':') : raw;
  }
  return raw.replace(/-r(?:un)?\d+-\d{9,13}$/, '').replace(/-\d{9,13}$/, '');
}

function rowWeight(e) {
  const deduped = Math.max(0, Number((e && e.deduped) || 0) || 0);
  const count = Math.max(1, Number((e && e.count) || 0) || 0);
  return Math.max(1, count, deduped + 1);
}

function eventTime(e) {
  const raw = e && (e.ts || e.at || e.time);
  if (raw == null || raw === '') return null;
  const n = Number(raw);
  const ms = Number.isFinite(n) && n > 0 ? (n < 1e12 ? n * 1000 : n) : new Date(raw).getTime();
  return Number.isFinite(ms) ? ms : null;
}

/** 事件行按同因折叠（纯函数，node 可直测）：返回按最近时刻倒序的组数组。 */
export function groupEventRows(rows) {
  const groups = new Map();
  (Array.isArray(rows) ? rows : []).forEach((raw) => {
    const e = raw && typeof raw === 'object' ? raw : {};
    const type = String(e.type || '');
    const involved = clean(e.involved);
    const level = String(e.level || 'info');
    const reason = stableReasonOf(e);
    const key = type + '|' + involved + '|' + level + '|' + reason;
    let g = groups.get(key);
    if (!g) {
      g = { key, type, involved, level, reason, events: [], count: 0, latest: null, earliest: null, latestMs: null, earliestMs: null };
      groups.set(key, g);
    }
    g.events.push(e);
    g.count += rowWeight(e);
    const ms = eventTime(e);
    if (ms != null) {
      if (g.latestMs == null || ms > g.latestMs) { g.latestMs = ms; g.latest = e; }
      if (g.earliestMs == null || ms < g.earliestMs) { g.earliestMs = ms; g.earliest = e; }
    }
  });
  const out = Array.from(groups.values());
  out.forEach((g) => {
    if (!g.latest) g.latest = g.events[g.events.length - 1];
    if (!g.earliest) g.earliest = g.events[0];
    if (g.count < g.events.length) g.count = g.events.length;
  });
  out.sort((a, b) => (b.latestMs == null ? -Infinity : b.latestMs) - (a.latestMs == null ? -Infinity : a.latestMs));
  return out;
}

/** 组 → 列表 HTML：单行照旧；同因多行折一行「×N（最近 X，最早 Y）」，点开看逐条明细。 */
export function eventRowsHtml(groups, nowMs) {
  return (Array.isArray(groups) ? groups : []).map((g) => {
    if (!g) return '';
    if (!g.count || g.count <= 1) return (g.events || [g]).map(eventRow).join('');
    const recent = esc(relAge(g.latest && (g.latest.ts || g.latest.at || g.latest.time), nowMs) || '—');
    const earliest = esc(relAge(g.earliest && (g.earliest.ts || g.earliest.at || g.earliest.time), nowMs) || '—');
    return '<details class="ev-group" data-group="' + esc(String(g.key)) + '">' +
      '<summary class="mini-row ev-group-sum">' +
      '<span class="w-ev-dot" data-level="' + esc(String(g.level || 'info')) + '"></span>' +
      '<div class="mr-main"><div>' + esc(String(g.type || tr('未命名事件'))) + ' ' + levelChip(g) +
      ' <span class="w-ev-count mono">×' + g.count + '</span></div>' +
      '<div class="mr-sub mono">' + involvedFilterHtml(g) + ' <span class="small faint">' +
      tr('（最近 ') + recent + tr('，最早 ') + earliest + tr('）') + '</span></div></div>' +
      '<span class="ev-expand" aria-hidden="true">⌄</span></summary><div class="ev-group-items">' +
      (g.events || []).map(eventRow).join('') +
      '</div></details>';
  }).join('');
}

/* ---------- #164 轴选项 / 过滤 / 排序（纯函数，node 可直测） ---------- */

function registeredEventTypes(ctx) {
  const c = ctx && ctx.store && typeof ctx.store.get === 'function' ? ctx.store : null;
  const raw = c ? (c.get('eventTypes') || c.get('scheme.eventTypes')) : null;
  const arr = Array.isArray(raw) ? raw : (raw && Array.isArray(raw.eventTypes) ? raw.eventTypes : []);
  return arr.map((x) => String(typeof x === 'string' ? x : (x && (x.type || x.name) || ''))).filter(Boolean);
}

/** 类型 tab：注册类型表优先，按当前窗频次降序（未注册野类型附尾，不藏）。 */
export function eventTypeOptions(rows, registered = []) {
  const counts = new Map();
  (Array.isArray(rows) ? rows : []).forEach((e) => {
    const v = String((e && e.type) || '').trim();
    if (v) counts.set(v, (counts.get(v) || 0) + 1);
  });
  const reg = (Array.isArray(registered) ? registered : []).filter(Boolean);
  const names = reg.length
    ? reg.concat(Array.from(counts.keys()).filter((x) => reg.indexOf(x) < 0))
    : Array.from(counts.keys());
  return names.slice(0, 80).sort((a, b) => (counts.get(b) || 0) - (counts.get(a) || 0) || a.localeCompare(b));
}

/** #191 左栏类型清单模型（纯函数）：按频次降序，每项带计数；首项=「全部」。 */
export function eventTypeRailModel(rows, registered = [], activeType = '') {
  const counts = new Map();
  (Array.isArray(rows) ? rows : []).forEach((e) => {
    const v = String((e && e.type) || '').trim();
    if (v) counts.set(v, (counts.get(v) || 0) + 1);
  });
  const items = eventTypeOptions(rows, registered).map((v) => ({ type: v, count: counts.get(v) || 0, on: activeType === v }));
  return { items, total: Array.isArray(rows) ? rows.length : 0 };
}

/** 左栏类型清单 HTML（纯函数）：首项「全部」+ 类型项（计数 chip）；on=当前选中。 */
export function eventTypeRailHtml(model) {
  const m = model || { items: [], total: 0 };
  const item = (type, label, count, on) =>
    '<button type="button" class="ev-rail-item' + (on ? ' on' : '') + '" data-act="ev-type" data-type="' +
    esc(type) + '" aria-pressed="' + on + '"><span class="mr-main">' + esc(label) + '</span>' +
    (count == null ? '' : '<span class="ev-rail-count mono">' + count + '</span>') + '</button>';
  const active = m.items.filter((x) => x.count > 0 || x.on);
  const idle = m.items.filter((x) => !x.count && !x.on);
  const rows = (items) => items.map((x) => item(x.type, x.type, x.showCount === false ? null : x.count, x.on)).join('');
  return '<div data-ev-rail><div class="ev-rail">' +
    item('', tr('全部'), m.total, !active.some((x) => x.on)) + rows(active) + '</div>' +
    (idle.length ? '<details class="ev-more-types"><summary>' + esc(tr('其他事件类型')) + ' · ' + idle.length +
      '</summary><div class="ev-rail">' + rows(idle) + '</div></details>' : '') + '</div>';
}

/* ---------- #209 事件管控：来源/级别 tab + 公用水位行 + 发事件表单（纯函数，node 直测） ---------- */

/** 来源固定词汇（事件行 source：human=注入通道专有；agent/connector/system=机器通路；
 * apply=apply 管线；core=引擎内部。观测到野源按频次附尾——不藏来源）。 */
export const EVENT_SOURCES = ['human', 'agent', 'connector', 'system', 'apply', 'core'];
const SOURCE_WORDS = { human: '人工', agent: '代理', connector: '连接器', system: '系统', apply: '落地', core: '核心' };

function tabChip(act, attr, value, label, on, count) {
  return '<span class="fchip ev-tab' + (on ? ' on' : '') + '" role="button" tabindex="0" aria-pressed="' +
    (on ? 'true' : 'false') + '" data-act="' + act + '" ' +
    attr + '="' + esc(value) + '">' + esc(label) +
    (Number(count) > 0 ? '<span class="ev-tab-count mono">' + Number(count) + '</span>' : '') + '</span>';
}

/** 来源候选（当前窗观测源，固定词汇先行、野源频次附尾；空窗=固定词汇零计数可发现面）。 */
export function eventSourceOptions(rows) {
  const counts = new Map();
  (Array.isArray(rows) ? rows : []).forEach((e) => {
    const v = String((e && e.source) || '').trim();
    if (v) counts.set(v, (counts.get(v) || 0) + 1);
  });
  const seen = Array.from(counts.keys());
  if (!seen.length) return EVENT_SOURCES.map((v) => ({ value: v, count: 0 }));
  const ordered = EVENT_SOURCES.filter((v) => counts.has(v))
    .concat(seen.filter((v) => EVENT_SOURCES.indexOf(v) < 0)
      .sort((a, b) => (counts.get(b) || 0) - (counts.get(a) || 0) || a.localeCompare(b)));
  return ordered.map((v) => ({ value: v, count: counts.get(v) || 0 }));
}

/** 来源 tab（辅助轴第 2 层）：全部 + 来源（计数 chip）；主词人话，未登记形态回退原名。 */
export function eventSourceTabsHtml(active = '', options = null) {
  const cur = String(active || '');
  const opts = Array.isArray(options) && options.length ? options : eventSourceOptions([]);
  return '<div class="ev-tab-row" data-ev-source-tabs><span class="small faint ev-tab-label">' + esc(tr('来源')) + '</span>' +
    tabChip('ev-source', 'data-source', '', tr('全部'), !cur) +
    opts.map((o) => tabChip('ev-source', 'data-source', o.value, tr(SOURCE_WORDS[o.value] || o.value), cur === o.value, o.count)).join('') +
    '</div>';
}

/** 级别 tab（辅助轴第 3 层；error/fatal 在前=高优级别先见——与注册表 level 词汇同源）。 */
export function eventLevelTabsHtml(active = '') {
  const cur = String(active || '');
  return '<div class="ev-tab-row" data-ev-level-tabs><span class="small faint ev-tab-label">' + esc(tr('级别')) + '</span>' +
    tabChip('ev-level', 'data-lv', '', tr('全部'), !cur) +
    ['error', 'fatal', 'warn', 'info'].map((v) => tabChip('ev-level', 'data-lv', v, v, cur === v)).join('') +
    '</div>';
}

/** 公用水位行（R-UX-11 §3）：标题下第一行收搜索/排序/作用域/过滤回执——本页不自造第二位置。
 * count=当前过滤行数，total=全窗行数。 */
export function eventWaterRowHtml(state = {}, counts = {}, scopeOptions = []) {
  const st = state || {};
  const n = Number(counts.count) || 0;
  const total = Number(counts.total) || 0;
  const chips = [];
  if (st.type) chips.push('<button type="button" class="chip acc tiny click" data-act="ev-type" data-type="" title="' + esc(tr('清除类型过滤')) + '">' + esc(tr('类型：') + trunc(st.type, 24)) + ' ×</button>');
  if (st.source) chips.push('<button type="button" class="chip acc tiny click" data-act="ev-source" data-source="" title="' + esc(tr('清除来源过滤')) + '">' + esc(tr('来源：') + (SOURCE_WORDS[st.source] || st.source)) + ' ×</button>');
  if (st.level) chips.push('<button type="button" class="chip acc tiny click" data-act="ev-level" data-lv="" title="' + esc(tr('清除级别过滤')) + '">' + esc(tr('级别：') + st.level) + ' ×</button>');
  if (st.object) chips.push('<button type="button" class="chip acc tiny click" data-act="ev-object-clear" title="' + esc(tr('清除对象过滤')) + '">' + esc(tr('对象：') + trunc(st.object, 24)) + ' ×</button>');
  const scopes = (Array.isArray(scopeOptions) ? scopeOptions : []).filter(Boolean);
  const scope = '<label class="small faint ev-water-scope">' + esc(tr('作用域')) + '<select class="inp" data-evsel="scope">' +
    '<option value=""' + (!st.scope ? ' selected' : '') + '>' + esc(tr('全部作用域')) + '</option>' +
    scopes.map((v) => '<option value="' + esc(v) + '"' + (st.scope === v ? ' selected' : '') + '>' + esc(v) + '</option>').join('') +
    '</select></label>';
  const dirty = !!(st.type || st.source || st.level || st.scope || st.object || st.q || (st.sort && st.sort !== 'level'));
  return '<div class="ev-water" data-ev-water>' +
    '<input class="inp" id="ev-q" type="search" aria-label="' + esc(tr('搜索事件')) + '" placeholder="' + esc(tr('按类型/对象/摘要过滤…')) + '" value="' + esc(st.q) + '">' +
    scope +
    '<label class="small faint ev-water-sort">' + esc(tr('排序')) + '<select class="inp" data-evsel="sort">' +
    EVENT_SORTS.map((v) => '<option value="' + v + '"' + (st.sort === v ? ' selected' : '') + '>' + esc(SORT_LABELS[v]()) + '</option>').join('') +
    '</select></label>' +
    (counts.showCount === false ? '' : '<span class="small faint mono">' + esc(tr('显示 ') + n + tr(' / 共 ') + total) + '</span>') +
    (chips.length ? '<span class="ev-water-chips">' + chips.join(' ') + '</span>' : '') +
    (dirty ? '<button type="button" class="chip acc tiny click" data-act="ev-clear" title="' + esc(tr('清空过滤')) + '">' + esc(tr('清空过滤')) + ' ×</button>' : '') +
    '</div>';
}

/** 发事件表单（R-UX-11 标准页面写动作位）：type=scheme.eventTypes 词表直出（声明序）；
 * involved/level/dedupKey 可选——字段与 POST /v1/events 同形态；source 恒由服务侧判定。 */
export function eventPublishFormHtml(types = []) {
  const list = (Array.isArray(types) ? types : []).map((x) => String(x || '').trim()).filter(Boolean);
  const typeOpts = list.map((v) => '<option value="' + esc(v) + '">' + esc(v) + '</option>').join('');
  return '<div class="card ev-pub" data-ev-pub>' +
    '<div class="card-h"><span class="h-title">' + esc(tr('发事件')) + '</span>' +
    '<span class="h-right small faint">' + esc(tr('来源=人工（服务端判定）')) + '</span></div>' +
    '<div class="card-b"><div class="ev-pub-grid">' +
    '<label class="small faint">' + esc(tr('类型')) + '<select class="inp" data-pub-field="type"' + (list.length ? '' : ' disabled') + '>' +
    (list.length ? typeOpts : '<option value="">' + esc(tr('类型词表未注入')) + '</option>') + '</select></label>' +
    '<label class="small faint">' + esc(tr('对象')) + '<input class="inp" data-pub-field="involved" placeholder="' + esc(tr('Kind/scope/name（可选）')) + '"></label>' +
    '<label class="small faint">' + esc(tr('级别')) + '<select class="inp" data-pub-field="level"><option value="">' + esc(tr('注册表缺省')) + '</option>' +
    ['debug', 'info', 'warn', 'error', 'fatal'].map((v) => '<option value="' + v + '">' + v + '</option>').join('') + '</select></label>' +
    '<label class="small faint">' + esc(tr('去重键')) + '<input class="inp" data-pub-field="dedupKey" placeholder="' + esc(tr('重复事件合并键（可选）')) + '"></label>' +
    '<button class="btn btn-primary sm" data-pub-submit' + (list.length ? '' : ' disabled') + '>' + esc(tr('发事件')) + '</button>' +
    '</div><div class="small faint ev-pub-note" data-pub-note>' +
    esc(tr('类型选项来自已注册事件类型；其余三项可选。')) + '</div></div></div>';
}

/** 注入一条事件（#351）：api.eventPub 已内建「直连 v1/events 优先 → 宿主 event-pub
 * 回退（404/405 才回退——权限拒绝/载荷错误原样呈现，不静默换通道）」双通路，
 * 此处不再各自实现一份主体声明/回退判据。 */
async function publishEvent(ctx, payload) {
  return ctx.api.eventPub(payload);
}

/** 发事件动作接线（直连 v1/events / 宿主 event-pub 双通路——source=human 恒服务端判定）。
 * 成功=回执 chip（id/来源）+ 清宽窗缓存让下一轮现读；失败=显式形态可重试；前端不伪造事件行。 */
function bindPublish(el, ctx, refresh) {
  const btn = el.querySelector('[data-pub-submit]');
  if (!btn || btn.disabled) return;
  const note = el.querySelector('[data-pub-note]');
  const val = (k) => {
    const n = el.querySelector('[data-pub-field="' + k + '"]');
    return n ? String(n.value || '').trim() : '';
  };
  btn.addEventListener('click', async () => {
    if (btn.disabled) return;
    const type = val('type');
    if (!type) {
      if (note) note.innerHTML = chip(tr('先选事件类型（词表直出）'), 'warn');
      return;
    }
    const payload = { type };
    ['involved', 'level', 'dedupKey'].forEach((k) => { const v = val(k); if (v) payload[k] = v; });
    const old = btn.textContent;
    btn.disabled = true;
    btn.textContent = tr('发送中…');
    const r = await publishEvent(ctx, payload);
    if (!el.isConnected) return;
    btn.disabled = false;
    btn.textContent = old;
    if (r && r.ok) {
      const d = (r.data && typeof r.data === 'object') ? r.data : {};
      if (note) note.innerHTML = chip(tr('已发事件 ') + String(d.type || type) +
        (d.id != null ? '（id=' + String(d.id) + tr('，来源 ') + String(d.source || 'human') + '）' : ''), 'ok');
      if (btn.isConnected) void refresh();
    } else if (note) {
      note.innerHTML = chip(tr('发事件失败（') + String((r && r.status) || '—') +
        ((r && r.error) ? ' ' + String(r.error) : '') + tr('）——可重试'), 'danger');
    }
  });
}

/** 作用域 tab：global 恒首位，其余按当前窗频次降序（对象清单只补词表，不造事件）。 */
export function eventScopeOptions(rows, objects = []) {
  const counts = new Map();
  (Array.isArray(rows) ? rows : []).forEach((e) => {
    const v = String((e && e.scope) || 'global') || 'global';
    counts.set(v, (counts.get(v) || 0) + 1);
  });
  (Array.isArray(objects) ? objects : []).forEach((o) => {
    const v = String((o && o.scope) || 'global') || 'global';
    if (!counts.has(v)) counts.set(v, 0);
  });
  const rest = Array.from(counts.keys()).filter((x) => x !== 'global')
    .sort((a, b) => (counts.get(b) || 0) - (counts.get(a) || 0) || a.localeCompare(b));
  return ['global'].concat(rest).slice(0, 40);
}

/** type/scope/level/q/object 组合过滤（纯函数，空态=零命中不编造）。
 * #120 的 filter.object 对象轴在本轮扩成五维，语义不变（行内 chip 仍按 involved 过滤）。 */
export function filterEventRows(rows, filter = {}) {
  filter = filter || {};
  let out = Array.isArray(rows) ? rows.slice() : [];
  if (filter.type) out = out.filter((e) => String(e && e.type || '') === String(filter.type));
  if (filter.scope) out = out.filter((e) => (String(e && e.scope || '') || 'global') === String(filter.scope));
  if (filter.level) out = out.filter((e) => String(e && e.level || '') === String(filter.level));
  /* #209 来源维（事件行 source=human/agent/connector/system；缺席不误伤空串过滤）。 */
  if (filter.source) out = out.filter((e) => String(e && e.source || '') === String(filter.source));
  if (filter.object) {
    const obj = String(filter.object).toLowerCase();
    out = out.filter((e) => String((e && e.involved) || '').toLowerCase().includes(obj));
  }
  if (filter.q) {
    const q = String(filter.q).toLowerCase();
    out = out.filter((e) => String(e && ((e.type || '') + ' ' + (e.involved || '') + ' ' + (e.summary || e.message || ''))).toLowerCase().includes(q));
  }
  return out;
}

const msOf = (g, k) => (Number.isFinite(g && g[k]) ? g[k] : 0);

/** 排序切换：级别优先（R-UX-11 高优置顶）/ 时间倒序 / 时间正序（纯函数，原数组不变）。 */
export function sortEventGroups(rows, sort = 'level') {
  const groups = (Array.isArray(rows) ? rows : []).slice();
  if (sort === 'time-asc') groups.sort((a, b) => msOf(a, 'earliestMs') - msOf(b, 'earliestMs') || msOf(a, 'latestMs') - msOf(b, 'latestMs'));
  else if (sort === 'time-desc') groups.sort((a, b) => msOf(b, 'latestMs') - msOf(a, 'latestMs'));
  else {
    /* R-UX-11 §2 高优声明：error/critical 组置顶。先按最近时刻倒序预排，
     * 再稳定排序置顶高优——同级保留时间序，原数组零改动。 */
    groups.sort((a, b) => msOf(b, 'latestMs') - msOf(a, 'latestMs'));
    groups.sort((a, b) => (isHighLevel(b) - isHighLevel(a)));
  }
  return groups;
}

/* ---------- #164 事件 → run 反向聚合（不编造：命中才列） ---------- */

function invTokens(raw) {
  return clean(raw).split(/[,;]\s*/).map((x) => clean(x).trim().toLowerCase()).filter(Boolean);
}

const RUN_STATUS_CLS = { running: 'acc', triggered: 'acc', suspended: 'warn', failed: 'esc', converged: 'ok', ok: 'ok' };

function runKeyOf(run) {
  return String(run && run.run != null ? run.run : ((run && run.workflow || '') + '|' + (run && run.startedAt || '')));
}

/** 反查 runs 投影：eventId / dedupKey / route 精确命中，或 involved 重合且 history on=entry:<type>（或有同 type 投影）。 */
export function triggeredRunsOf(e, runs) {
  const ev = e && typeof e === 'object' ? e : {};
  const pool = (Array.isArray(runs) && runs.length ? runs : (Array.isArray(ev.runs) ? ev.runs : [])).filter((x) => x && typeof x === 'object');
  const id = clean(ev.eventId != null ? ev.eventId : ev.id);
  const dedup = clean(ev.dedupKey);
  const route = clean(ev.route || ev.routedTo);
  const typ = String(ev.type || '');
  const evInv = invTokens(ev.involved);
  const found = new Map();
  pool.forEach((run) => {
    let why = '';
    if (id && String(run.eventId || '') === id) why = 'eventId';
    else if (Array.isArray(ev.runs) && ev.runs.some((x) => String(x && x.run) === String(run.run))) why = 'detail';
    else if (id && run.eventId) return;
    else if (dedup && String(run.dedupKey || '') === dedup) why = 'dedupKey';
    else if (route && String(run.route || '') === route) why = 'route';
    else {
      const rInv = invTokens(run.involved);
      const invHit = evInv.length > 0 && rInv.some((rt) => evInv.some((et) => rt === et || rt.indexOf(et) >= 0));
      const hist = Array.isArray(run.history) ? run.history : [];
      const entryHit = !!typ && hist.some((h) => { const on = String(h && h.on || ''); return on === 'entry:' + typ || on === typ; });
      const typeHit = !!typ && String(run.type || '') === typ;
      if (invHit && (entryHit || typeHit)) why = entryHit ? 'involved+entry' : 'involved';
    }
    if (!why) return;
    const key = runKeyOf(run);
    if (!found.has(key)) found.set(key, { run, why });
  });
  return Array.from(found.values()).sort((a, b) => (Number(b.run.run) || 0) - (Number(a.run.run) || 0));
}

/** 「触发了」区：run# 直达 wf/<name>/r/<n> 深链 + 当前 status；零命中显式说明。 */
export function triggeredHtml(e, runs) {
  const hits = triggeredRunsOf(e, runs);
  const head = '<div class="card ev-triggered"><div class="card-h"><span class="h-title">' + esc(tr(e?.runRef?.relation === 'target' ? '关联运行' : '触发了')) + '</span></div><div class="card-b">';
  if (!hits.length) return head + '<div class="small faint">' + esc(tr('未触发任何 run')) + '</div></div></div>';
  const body = hits.map(({ run }) => {
    const no = run.run != null ? String(run.run) : '';
    const wf = String(run.workflow || '');
    const route = wf && no ? 'wf/' + encodeURIComponent(wf) + '/r/' + encodeURIComponent(no)
      : (wf ? 'wf/' + encodeURIComponent(wf) : 'workflows');
    const status = String(run.status || '');
    return '<span class="triggered-run">' +
      chipGo(tr('run #') + (no || '—'), route, 'acc', true, tr('查看运行详情')) +
      (wf ? chip(wf, 'mute') : '') +
      (status ? chip(status === 'triggered' && !run.phase ? tr('只收到触发') : status, RUN_STATUS_CLS[status] || 'mute') : '') +
      (run.phase ? ' <span class="small faint">' + esc(String(run.phase)) + '</span>' : '') +
      '</span>';
  }).join(' ');
  return head + '<div class="triggered-runs">' + body + '</div></div></div>';
}

export function eventPageQuery(state) {
  return listQuery('v1/events', { ...state, view: 'catalog' }, EVENT_PAGE_SIZE);
}

export function eventPageResultsHtml(result, state) {
  if (!result?.ok) {
    return emptyBox(tr('事件暂不可读'), result?.status === 400 ? tr('请重新打开事件列表。') : '',
      result?.status === 400 && state.cursor
        ? chipGo(tr('回到第一页'), eventListRoute({ ...state, cursor: '' }), 'acc')
        : '<button type="button" class="btn btn-chip sm" data-ev-retry>' + esc(tr('重试')) + '</button>');
  }
  const rows = Array.isArray(result.data?.events) ? result.data.events : [];
  const hasFilter = !!(state.type || state.source || state.scope || state.level || state.q || state.object);
  const groups = sortEventGroups(groupEventRows(rows), state.sort);
  const pager = listPagerHtml('events', state, result.data);
  const summary = '<span class="small faint">' + esc(tr('本页') + ' ' + rows.length + ' / ' + tr('每页') + ' ' + EVENT_PAGE_SIZE) + '</span>';
  return '<div class="card" data-ev-page-count="' + rows.length + '"><div class="card-h"><span class="h-title">' +
    esc(tr('事件')) + '</span>' + summary + '</div><div class="card-b">' +
    (groups.length ? eventRowsHtml(groups) : emptyBox(tr(hasFilter ? '没有符合筛选条件的事件' : '暂无事件'))) + pager + '</div></div>';
}

function listScreen(el, ctx) {
  const state = parseEventQuery(hashOf());
  lastListRoute = eventListRoute(state);
  const recentRows = ctx.store?.events?.() || [];
  const registered = registeredEventTypes(ctx);
  const knownTypes = state.type && !registered.includes(state.type) ? [state.type, ...registered] : registered;
  const typeOptions = eventTypeOptions(recentRows, registered);
  const objects = ctx.store?.objects?.() || [];
  const scopeOptions = [...new Set(eventScopeOptions(recentRows, objects).concat(state.scope || []))];
  const sourceOptions = [...new Set([...EVENT_SOURCES, ...eventSourceOptions(recentRows).map(({ value }) => value), state.source])]
    .filter(Boolean).map((value) => ({ value }));
  const railModel = eventTypeRailModel(recentRows, knownTypes, state.type);
  const rail = eventTypeRailHtml({ ...railModel, total: null, items: railModel.items.map((item) => ({ ...item, showCount: false })) });
  const water = eventWaterRowHtml(state, { showCount: false }, scopeOptions);
  const filterTabs = '<div class="ev-filter-tabs" data-ev-filter-tabs>' +
    eventSourceTabsHtml(state.source, sourceOptions) + eventLevelTabsHtml(state.level) + '</div>';
  const twoCol = '<div class="ev-layout"><div class="ev-side">' + rail + '</div>' +
    '<div class="ev-main"><div data-ev-results></div>' +
    eventPublishFormHtml(registered.length ? registered : typeOptions) + '</div></div>';

  const wasQFocused = typeof document !== 'undefined' && el.querySelector('#ev-q') && el.querySelector('#ev-q') === document.activeElement;
  el.innerHTML = '<div class="view-inner workspace-page">' +
    screenHead(tr('事件')) +
    water + filterTabs + twoCol + '</div>';

  if (wasQFocused) {
    const next = el.querySelector('#ev-q');
    if (next) { next.focus(); if (next.setSelectionRange) next.setSelectionRange(next.value.length, next.value.length); }
  }
  let qTimer = null;
  const inp = el.querySelector('#ev-q');
  if (inp) {
    inp.addEventListener('input', (ev) => {
      if (ev.isComposing) { clearTimeout(qTimer); return; }
      const v = inp.value;
      if (qTimer) clearTimeout(qTimer);
      qTimer = setTimeout(() => {
        if (inp.isConnected && !ctx.signal?.aborted) applyState(ctx, { q: v });
      }, 250);
    });
    inp.addEventListener('keydown', (ev) => {
      if (ev.key !== 'Enter' || ev.isComposing || ev.keyCode === 229) return;
      ev.preventDefault();
      clearTimeout(qTimer);
      applyState(ctx, { q: inp.value });
    });
  }
  el.querySelectorAll('[data-act="ev-type"]').forEach((c) => {
    c.addEventListener('click', () => applyState(ctx, { type: c.dataset.type || '' }));
  });
  el.querySelectorAll('[data-act="ev-source"]').forEach((c) => {
    c.addEventListener('click', () => applyState(ctx, { source: c.dataset.source || '' }));
  });
  el.querySelectorAll('[data-act="ev-level"]').forEach((c) => {
    c.addEventListener('click', () => applyState(ctx, { level: c.dataset.lv || '' }));
  });
  // #382 多层 tab 键盘可达（role=button + Enter/Space 同 click；选中互斥沿用 applyState 单值覆盖）。
  el.querySelectorAll('[data-ev-filter-tabs] [role="button"]').forEach((c) => {
    c.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' || ev.key === ' ') { ev.preventDefault(); c.click(); }
    });
  });
  el.querySelectorAll('[data-evsel]').forEach((sel) => {
    sel.addEventListener('change', () => {
      const k = sel.dataset.evsel;
      if (k === 'sort') applyState(ctx, { sort: sel.value || 'level' });
      else if (k === 'scope') applyState(ctx, { scope: sel.value || '' });
    });
  });
  el.querySelectorAll('[data-act="ev-clear"]').forEach((c) => {
    c.addEventListener('click', () => applyState(ctx, { type: '', scope: '', level: '', source: '', q: '', object: '', sort: 'level' }));
  });
  el.querySelectorAll('[data-act="ev-object-clear"]').forEach((c) => {
    c.addEventListener('click', (ev) => { ev.stopPropagation(); applyState(ctx, { object: '' }); });
  });
  const results = el.querySelector('[data-ev-results]');
  let sequence = 0;
  async function loadResults() {
    const request = ++sequence;
    results.innerHTML = '<p class="small faint" role="status">' + esc(tr('正在读取事件…')) + '</p>';
    const response = await ctx.api.request(eventPageQuery(state), { signal: ctx.signal }).catch(() => null);
    if (!results.isConnected || ctx.signal?.aborted || request !== sequence) return;
    results.innerHTML = eventPageResultsHtml(response, state);
  }
  results.addEventListener('click', (ev) => {
    const button = ev.target.closest('[data-event-detail], [data-copy-id], [data-ev-filter], [data-ev-retry]');
    if (!button) return;
    ev.stopPropagation();
    if (button.hasAttribute('data-event-detail')) {
      const route = 'event/' + encodeURIComponent(String(button.dataset.eventDetail || ''));
      if (ctx.go) ctx.go(route);
      else if (typeof location !== 'undefined') location.hash = '#/' + route;
    } else if (button.hasAttribute('data-ev-filter')) {
      applyState(ctx, { object: button.dataset.evFilter || '' });
    } else if (button.hasAttribute('data-ev-retry')) {
      void loadResults();
    } else if (!button.disabled) {
      navigator.clipboard.writeText(String(button.dataset.copyId || '')).then(() => {
        button.textContent = tr('已复制');
        setTimeout(() => { button.textContent = tr('复制 id'); }, 1200);
      }).catch(() => {
        button.textContent = tr('复制失败');
      });
    }
  });
  bindPublish(el, ctx, loadResults);
  void loadResults();
}

/* 详情字段分层（R-UX-4/10 内容优先）：summary/message=长文 markdown 全文卡（不截断）；
 * 其余标识符/时间戳/链路字段=kv（esc 后有界）；原始载荷恒折叠兜底。 */
const LONG_FIELDS = ['summary', 'message', 'note'];
const SHORT_FIELDS = ['type', 'level', 'ts', 'at', 'time', 'involved', 'dedupKey', 'routedTo', 'route', 'run', 'agentSession', 'session', 'wake'];

/** 事件详情正文（纯函数，node 可直测）：长文先行渲染卡 → 标识符 kv → involved → 触发了 → 原始 JSON 折叠。 */
export function detailBodyHtml(e, runs, approvalRoute) {
  const ev = e && typeof e === 'object' ? e : {};
  const incident = incidentEvidenceOf(ev);
  const evidence = incident ? '<div class="card ev-md" data-incident-evidence><div class="card-h"><span class="h-title">' +
    esc(tr('触发证据')) + '</span></div><div class="card-b">' +
    (incident.message ? '<pre class="mono run-raw-text">' + esc(incident.message) + '</pre>' :
      '<p class="small faint">' + esc(tr('该事件只留存了故障分类')) + '</p>') +
    (incident.context ? '<div class="small faint">' + esc(incident.context) + '</div>' : '') +
    '</div></div>' : '';
  const cards = LONG_FIELDS.filter((k) => (!incident || k !== 'note') && ev[k] != null && String(ev[k]).trim() !== '').map((k) =>
    '<div class="card ev-md" data-md-render="1"><div class="card-h"><span class="h-title">' +
    esc(tr(k === 'summary' ? '摘要' : k === 'note' ? '事件说明' : '消息')) + '</span></div>' +
    '<div class="card-b">' + renderMarkdown(clean(ev[k])) + '</div></div>'
  ).join('');
  const rows = SHORT_FIELDS.filter((k) => ev[k] != null && ev[k] !== '').map((k) => {
    const v = (k === 'involved' || k === 'agentSession' || k === 'session') ? clean(ev[k]) : String(ev[k]);
    return [k, k === 'ts' || k === 'at' || k === 'time' ? timeHtml(ev[k]) : esc(trunc(v, 200))];
  });
  return '<div class="ev-head">' + esc(String(ev.type || tr('未命名事件'))) + ' ' + levelChip(ev) + ' ' + linksHtml(ev, approvalRoute) + '</div>' +
    eventSourceHtml(ev) + evidence + cards +
    (ev.type === 'DocApplied' ? '<div data-ev-doc-change></div>' : '') +
    (rows.length ? kv(rows) : '') +
    (ev.involved ? '<div class="ev-involved">' + involvedHtml(ev, incident) + '</div>' : '') +
    triggeredHtml(ev, runs) +
    tr('<details class="md-raw"><summary>原始载荷（JSON）</summary><pre class="mono md-raw-pre">') + esc(JSON.stringify(ev, null, 2)) + '</pre></details>';
}

async function paintAppliedChange(box, ctx, e) {
  const ref = e.involvedRef;
  const prefix = 'apply:' + e.involved + ':';
  const key = String(e.dedupKey || '');
  const rv = key.startsWith(prefix) ? Number(key.slice(prefix.length)) : 0;
  if (!ref || !Number.isSafeInteger(rv) || rv < 1 || !box) return;
  box.innerHTML = '<section class="card"><div class="card-h"><span class="h-title">' +
    esc(tr('文档变更')) + ' · r' + rv + '</span></div><div class="card-b" data-change-body>' + esc(tr('读取版本和审批记录…')) + '</div></section>';
  const body = box.querySelector('[data-change-body]');
  const before = rv > 1 ? ctx.api.revContent(ref.kind, ref.scope, ref.name, rv - 1) : Promise.resolve({ ok: true, data: { content: '' } });
  const [previous, current, ledger, audit] = await Promise.all([
    before, ctx.api.revContent(ref.kind, ref.scope, ref.name, rv),
    ctx.api.approvals(100, { obj: e.involved }), ctx.api.applyHistory(ref.kind, ref.scope, ref.name),
  ]);
  if (!box.isConnected) return;
  const decision = ledger.data?.approvals?.find((a) => Number(a.rv) === rv && a.decision === 'granted');
  const apply = audit.data?.entries?.find((row) => Number(row.rv) === rv && row.result === 'ok');
  const rows = [
    [tr('操作'), esc(tr(rv === 1 ? '创建文档并发布变更事件' : '保存新版本并发布变更事件'))],
    [tr('审批'), esc(decision ? (decision.judgedBy || tr('审批人未记录')) : tr(ledger.ok ? '该版本没有审批记录' : '审批记录暂不可读'))],
  ];
  if (apply?.subject || apply?.fieldManager) rows.push([tr('提交方'), esc(apply.subject || apply.fieldManager)]);
  if (apply?.reasonRef) rows.push([tr('原因'), esc(apply.reasonRef)]);
  body.innerHTML = kv(rows) + (previous.ok && current.ok
    ? renderDiff(diffLines(previous.data.content, current.data.content))
    : '<div class="small faint">' + esc(tr('历史版本不足，无法比较完整变更')) + '</div>');
}

/** 事件详情（全文现读——GET /v1/events/{id}）。 */
async function detailScreen(el, ctx, id) {
  const stamp = hashOf();
  /* 回事件流带上离开时的 query（#164 深链回放：详情不丢 type/scope/level/sort 过滤态）。 */
  const backRoute = lastListRoute || eventListRoute(parseEventQuery(stamp));
  el.innerHTML = '<div class="view-inner workspace-page">' + screenHead(tr('事件详情'), 'id=' + id) +
    '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('事件详情')) + '</span></div><div class="card-b">' + kv([[tr('状态'), chip(tr('现读中…'), 'mute')]]) + '</div></div>' +
    '<div class="dh-actions mt-25">' + chipGo(tr('← 回事件管控'), backRoute, 'mute', false) + '</div></div>';

  const r = await ctx.api.event(id);
  if (!el.isConnected || hashOf() !== stamp) return; // 路由已变=丢弃
  const box = el.querySelector('.card .card-b');
  if (!box) return;
  if (!r.ok) {
    box.innerHTML = tr('<div class="ob-empty">事件全文暂不可达（') + esc(String(r.error || r.status)) + tr('）——恢复后重进即现读。</div>');
    return;
  }
  const e = r.data && typeof r.data === 'object' ? r.data : { raw: r.data };
  const detailRuns = Array.isArray(e.runs) ? e.runs.slice() : [];
  const inboxRows = (ctx.store.inbox && ctx.store.inbox() && ctx.store.inbox().items) || [];
  const approvalRoute = approvalDetailRouteOf(e, inboxRows);
  box.innerHTML = detailBodyHtml(e, detailRuns, approvalRoute);
  void paintAppliedChange(box.querySelector('[data-ev-doc-change]'), ctx, e);

  /* 反查全量 runs 投影（详情面 eventId 命中可能缺席——dedupKey/involved+history 才看得出触发链；
   * 读失败=保留现读明细，不编造空账）。 */
  /* #338 下推现读（store 瘦窗口 200 条）——不再全量拉回。 */
  if (ctx.api && typeof ctx.api.workflowRunsPage === 'function') {
    try {
      const rr = await ctx.api.workflowRunsPage({ limit: 200 });
      if (!rr || !rr.ok || !box.isConnected || hashOf() !== stamp) return;
      const arr = Array.isArray(rr.data && rr.data.runs) ? rr.data.runs : (Array.isArray(rr.data) ? rr.data : []);
      const byKey = new Map();
      arr.forEach((x) => { const k = runKeyOf(x); if (k) byKey.set(k, x); });
      detailRuns.forEach((x) => { const k = runKeyOf(x); if (k && !byKey.has(k)) byKey.set(k, x); });
      const slot = box.querySelector('.ev-triggered');
      if (slot) slot.outerHTML = triggeredHtml(e, Array.from(byKey.values()));
    } catch { /* runs 面读失败不挡事件全文 */ }
  }
}

export function render(el, ctx) {
  const id = ctx.params && ctx.params.id;
  if (id != null && id !== '') detailScreen(el, ctx, String(id));
  else listScreen(el, ctx);
}
