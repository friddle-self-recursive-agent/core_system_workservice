/* events.js —— 事件流 + 事件详情。列表=快照 events 聚合（patch 增量实时推进， Wider 窗补热门轴）；
 * 详情=GET /v1/events/{id} 全文现读 + involved 可点链路 + 关联 run/session/loop 链路条
 * + 「触发了」反查区（eventId/dedupKey/route/involved+history 命中才列，零命中不编造）。
 * 过滤/排序态=#/events 查询串（深链回放，#154 同法；内存零留存）。 */

import { esc, relAge, timeHtml, trunc } from '../core/format.js';
import { chip, chipGo, kv, emptyBox, screenHead, involvedRoute } from '../render/chips.js';
import { renderMarkdown } from '../render/md.js';
import { wfAnchorOfRoute } from './workflows.js';
import { t as tr } from '../core/i18n.js';
import { copyLinkBtn } from '../core/trace.js';

/* ---------- #164 过滤/排序态：URL 查询串唯一权威 ---------- */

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
    q: p.get('q') || '',
    object: p.get('object') || '',
    sort: EVENT_SORTS.indexOf(sort) >= 0 ? sort : 'level',
  };
}

/** 状态 → data-go 词形（去 '#'；默认 sort=level 不落串，深链可回放）。 */
export function eventListRoute(state = {}) {
  const p = new URLSearchParams();
  ['type', 'scope', 'level', 'q', 'object'].forEach((k) => {
    const v = state[k];
    if (v != null && String(v) !== '') p.set(k, String(v));
  });
  if (state.sort && state.sort !== 'level') p.set('sort', String(state.sort));
  const s = p.toString();
  return 'events' + (s ? '?' + s : '');
}

function applyState(ctx, patch) {
  const route = eventListRoute({ ...parseEventQuery(hashOf()), ...patch });
  if (ctx && typeof ctx.go === 'function') ctx.go(route);
  else if (typeof location !== 'undefined') location.hash = '#/' + route;
}

const LEVEL_CLS = { critical: 'esc', error: 'esc', warn: 'warn', warning: 'warn', info: 'mute', debug: 'mute' };

/** 高优级别（R-UX-11 §2：error/critical 置顶——1=高优，0=其余）。 */
function isHighLevel(g) {
  const lv = String((g && g.level) || 'info').toLowerCase();
  return (lv === 'error' || lv === 'critical') ? 1 : 0;
}

/** raw 引号清理：只去首尾成对引号（'"session-…"' → 'session-…'——词形面不漏存储器噪声）。 */
function clean(x) { return String(x == null ? '' : x).replace(/^"+|"+$/g, ''); }

function levelChip(e) {
  const lv = String((e && e.level) || 'info');
  return chip(lv, LEVEL_CLS[lv] || 'mute');
}

/** involved → 可点 chip 串（Kind/scope/name 与 '#/' 词形可点，其余纯文本）。 */
function involvedHtml(e) {
  const s = clean(e && e.involved);
  if (!s) return chip('involved：—', 'mute');
  return s.split(/[,;]\s*/).filter(Boolean).map((part) => {
    const p = part.trim();
    const route = involvedRoute(p);
    return route ? chipGo(p, route, 'mute', true, tr('查看 ') + p) : chip(p, 'mute');
  }).join(' ');
}

/** 列表行对象 chip（#120）：灰色不可点的 involved 改为「按该对象过滤」——
 * 列表行只做过滤，不冒充对象详情导航；详情正文的 involvedHtml 保留原导航语义。 */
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
function linksHtml(e) {
  const out = [];
  const route = String(e && e.route || '');
  const wf = wfAnchorOfRoute(route);
  if (wf) out.push(chipGo(tr('workflow 锚 ') + wf, 'wf/' + encodeURIComponent(wf), 'acc', true, 'route ' + route + tr(' → 工作流')));
  if (e && e.run) out.push(chipGo('run #' + e.run, route && wf ? 'wf/' + encodeURIComponent(wf) + '/r/' + encodeURIComponent(String(e.run)) : 'workflows', 'mute', true, tr('关联运行')));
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
    '<button type="button" class="btn btn-ghost sm" data-event-detail="' + esc(String(id)) + '">' + esc(tr('详情')) + '</button>' +
    copyLinkBtn(eventRoute) +
    '<button class="btn btn-ghost sm" data-copy-id="' + esc(String(id)) + '"' +
    (hasClipboard ? '' : ' disabled title="' + esc(tr('剪贴板不可用')) + '"') + '>' + esc(tr('复制 id')) + '</button>' +
    '</div>';
}

/* #88 同因折叠：分组键=type+involved+level（与「同类同对象同等级」口径一致），
 * Escalate 再取稳定因由细分——巡检键里的 run 号/时间戳先剥离，故同因 30 条能合，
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
      '</summary><div class="ev-group-items">' +
      (g.events || []).map(eventRow).join('') +
      '</div></details>';
  }).join('');
}

/* ---------- #164 轴选项 / 过滤 / 排序（纯函数，node 可直测） ---------- */

function eventIdOf(e) {
  return String((e && e.eventId != null ? e.eventId : (e && e.id != null ? e.id : '')) || '');
}

function dedupeRows(rows) {
  const m = new Map();
  (Array.isArray(rows) ? rows : []).forEach((e) => {
    if (!e || typeof e !== 'object') return;
    m.set(eventIdOf(e) || JSON.stringify(e), e); // 后者（实时窗）覆盖前者（宽窗）
  });
  return Array.from(m.values());
}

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
  const item = (t, label, count, on) =>
    '<div class="ev-rail-item' + (on ? ' on' : '') + '" data-act="ev-type" data-type="' + esc(t) + '" role="button" tabindex="0">' +
    '<span class="mr-main">' + esc(label) + '</span>' +
    '<span class="ev-rail-count mono">' + count + '</span></div>';
  return '<div class="ev-rail" data-ev-rail>' +
    item('', tr('全部'), m.total || 0, !m.items.some((x) => x.on)) +
    (m.items || []).map((x) => item(x.type, x.type, x.count, x.on)).join('') +
    '</div>';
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
  const head = '<div class="card ev-triggered"><div class="card-h"><span class="h-title">' + esc(tr('触发了')) + '</span></div><div class="card-b">';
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
      (status ? chip(status, RUN_STATUS_CLS[status] || 'mute') : '') +
      (run.phase ? ' <span class="small faint">' + esc(String(run.phase)) + '</span>' : '') +
      '</span>';
  }).join(' ');
  return head + '<div class="triggered-runs">' + body + '</div></div></div>';
}

/* 宽窗补轴：snapshot events 只有 50 行，27 类频次轴需要更宽的事件窗（读失败=保持原窗）。 */
let widerRows = null;
let widerPending = false;
let lastList = null;

function ensureWider(ctx) {
  if (widerRows || widerPending || !ctx || !ctx.api || typeof ctx.api.events !== 'function') return;
  widerPending = true;
  try {
    Promise.resolve(ctx.api.events(500)).then((r) => {
      widerPending = false;
      if (!r || !r.ok) return;
      const arr = Array.isArray(r.data && r.data.events) ? r.data.events : (Array.isArray(r.data) ? r.data : []);
      if (!arr.length) return;
      widerRows = arr;
      if (lastList && lastList.el && lastList.el.isConnected && /^#!?\/?events/.test(hashOf())) listScreen(lastList.el, lastList.ctx);
    }).catch(() => { widerPending = false; });
  } catch { widerPending = false; }
}

/** 事件流列表。 */
function listScreen(el, ctx) {
  const state = parseEventQuery(hashOf());
  lastList = { el, ctx, route: eventListRoute(state) };
  ensureWider(ctx);
  const allRows = dedupeRows((widerRows || []).concat((ctx.store && ctx.store.events ? ctx.store.events() : [])));
  const rows = filterEventRows(allRows, state);
  const typeOptions = eventTypeOptions(allRows, registeredEventTypes(ctx));
  const objects = ctx.store && ctx.store.objects ? ctx.store.objects() : [];
  const scopeOptions = eventScopeOptions(allRows, objects);
  const groups = sortEventGroups(groupEventRows(rows), state.sort);
  // #191 左右双栏：左=类型清单（rail，含级别/作用域辅助下拉），右=事件流；
  // 三行 fchip 平铺与「异常置顶」教条横幅退役——置顶行为本身由级别优先排序做出。
  const opt = (vals, cur, label) => '<option value=""' + (!cur ? ' selected' : '') + '>' + esc(label) + '</option>' +
    vals.map((v) => '<option value="' + esc(v) + '"' + (cur === v ? ' selected' : '') + '>' + esc(v) + '</option>').join('');
  const rail = eventTypeRailHtml(eventTypeRailModel(allRows, registeredEventTypes(ctx), state.type)) +
    '<div class="ev-rail-aux">' +
    '<label class="small faint">' + esc(tr('级别')) + '<select class="inp" data-evsel="level">' +
    opt(['error', 'warn', 'info'], state.level, tr('全部级别')) + '</select></label>' +
    '<label class="small faint">' + esc(tr('作用域')) + '<select class="inp" data-evsel="scope">' +
    opt(scopeOptions, state.scope, tr('全部作用域')) + '</select></label>' +
    '</div>';
  const listHead = '<div class="ev-list-head">' +
    '<input class="inp" id="ev-q" placeholder="' + esc(tr('按类型/对象/摘要过滤…')) + '" value="' + esc(state.q) + '">' +
    '<label class="small faint">' + esc(tr('排序')) + '<select class="inp" data-evsel="sort">' +
    EVENT_SORTS.map((v) => '<option value="' + v + '"' + (state.sort === v ? ' selected' : '') + '>' + esc(SORT_LABELS[v]()) + '</option>').join('') +
    '</select></label>' +
    (state.object ? '<span class="chip acc tiny click" data-act="ev-object-clear" title="' +
      esc(tr('清除对象过滤')) + '">' + esc(tr('对象：') + trunc(state.object, 24)) + ' ×</span>' : '') +
    (hasFilter ? '<span class="chip acc tiny click" data-act="ev-clear" title="' +
      esc(tr('清空过滤')) + '">' + esc(tr('清空过滤')) + ' ×</span>' : '') + '</div>';
  const twoCol = '<div class="ev-layout">' +
    '<div class="ev-side">' + rail + '</div>' +
    '<div class="ev-main">' + listHead +
    (rows.length
      ? '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('事件')) + '</span></div><div class="card-b">' + eventRowsHtml(groups.slice(0, 300)) + (groups.length > 300
        ? '<div class="small faint" style="padding:8px 14px">' + esc(tr('…共 ')) + rows.length + esc(tr(' 行（')) + groups.length + esc(tr(' 组）')) + '</div>' : '') + '</div>'
      : emptyBox(tr('暂无事件'), hasFilter ? tr('当前过滤零命中。') : tr('暂无事件。'))) +
    '</div></div>';

  /* R-UX-11 §2 高优声明+最大版面：默认级别优先时 error/critical 组置顶（同计数内原序稳定），
   * 屏头下第一行=本屏高优声明（人话）。 */
  const wasQFocused = typeof document !== 'undefined' && el.querySelector('#ev-q') && el.querySelector('#ev-q') === document.activeElement;
  el.innerHTML = '<div class="view-inner">' + screenHead(tr('事件流'), tr('系统发生过什么：完整事件记录，点开看来龙去脉')) +
    twoCol + '</div>';

  if (wasQFocused) {
    const next = el.querySelector('#ev-q');
    if (next) { next.focus(); if (next.setSelectionRange) next.setSelectionRange(next.value.length, next.value.length); }
  }
  let qTimer = null;
  const inp = el.querySelector('#ev-q');
  if (inp) {
    inp.addEventListener('input', () => {
      const v = inp.value;
      if (qTimer) clearTimeout(qTimer);
      qTimer = setTimeout(() => applyState(ctx, { q: v }), 250);
    });
    inp.addEventListener('keydown', (ev) => { if (ev.key === 'Enter') ev.preventDefault(); });
  }
  el.querySelectorAll('[data-act="ev-type"]').forEach((c) => {
    c.addEventListener('click', () => applyState(ctx, { type: c.dataset.type || '' }));
  });
  el.querySelectorAll('[data-act="ev-scope"]').forEach((c) => {
    c.addEventListener('click', () => applyState(ctx, { scope: c.dataset.scope || '' }));
  });
  el.querySelectorAll('[data-act="ev-level"]').forEach((c) => {
    c.addEventListener('click', () => applyState(ctx, { level: c.dataset.lv || '' }));
  });
  el.querySelectorAll('[data-evsel]').forEach((sel) => {
    sel.addEventListener('change', () => {
      const k = sel.dataset.evsel;
      if (k === 'sort') applyState(ctx, { sort: sel.value || 'level' });
      else if (k === 'level') applyState(ctx, { level: sel.value || '' });
      else if (k === 'scope') applyState(ctx, { scope: sel.value || '' });
    });
  });
  el.querySelectorAll('[data-act="ev-clear"]').forEach((c) => {
    c.addEventListener('click', () => applyState(ctx, { type: '', scope: '', level: '', q: '', object: '', sort: 'level' }));
  });
  // #120 对象 chip=按对象过滤（行内 stopPropagation——不触发行深链）；再点过滤条上的 chip 清除。
  el.querySelectorAll('[data-ev-filter]').forEach((c) => {
    c.addEventListener('click', (ev) => {
      ev.stopPropagation();
      applyState(ctx, { object: c.dataset.evFilter || '' });
    });
  });
  el.querySelectorAll('[data-act="ev-object-clear"]').forEach((c) => {
    c.addEventListener('click', (ev) => { ev.stopPropagation(); applyState(ctx, { object: '' }); });
  });
  // #120 显式「详情」入口（行本身也可点，按钮给读屏/键盘明确去处）。
  el.querySelectorAll('[data-event-detail]').forEach((b) => {
    b.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const route = 'event/' + encodeURIComponent(String(b.dataset.eventDetail || ''));
      if (ctx.go) ctx.go(route);
      else if (typeof location !== 'undefined') location.hash = '#/' + route;
    });
  });
  // copy-id：行内按钮 stopPropagation——不触发行深链；clipboard 缺席（非安全上下文）=按钮置灰（title 注记）
  el.querySelectorAll('[data-copy-id]').forEach((btn) => {
    if (btn.disabled) return;
    btn.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const raw = String(btn.dataset.copyId || '');
      navigator.clipboard.writeText(raw).then(() => {
        btn.textContent = tr('已复制');
        setTimeout(() => { btn.textContent = tr('复制 id'); }, 1200);
      }).catch(() => {
        btn.textContent = tr('复制失败');
        setTimeout(() => { btn.textContent = tr('复制 id'); }, 1200);
      });
    });
  });
}

/* 详情字段分层（R-UX-4/10 内容优先）：summary/message=长文 markdown 全文卡（不截断）；
 * 其余标识符/时间戳/链路字段=kv（esc 后有界）；原始载荷恒折叠兜底。 */
const LONG_FIELDS = ['summary', 'message'];
const SHORT_FIELDS = ['type', 'level', 'ts', 'at', 'time', 'involved', 'dedupKey', 'routedTo', 'route', 'run', 'agentSession', 'session', 'wake'];

/** 事件详情正文（纯函数，node 可直测）：长文先行渲染卡 → 标识符 kv → involved → 触发了 → 原始 JSON 折叠。 */
export function detailBodyHtml(e, runs) {
  const ev = e && typeof e === 'object' ? e : {};
  const cards = LONG_FIELDS.filter((k) => ev[k] != null && String(ev[k]).trim() !== '').map((k) =>
    '<div class="card ev-md" data-md-render="1"><div class="card-h"><span class="h-title">' +
    esc(tr(k === 'summary' ? '摘要' : '消息')) + '</span></div>' +
    '<div class="card-b">' + renderMarkdown(clean(ev[k])) + '</div></div>'
  ).join('');
  const rows = SHORT_FIELDS.filter((k) => ev[k] != null && ev[k] !== '').map((k) => {
    const v = (k === 'involved' || k === 'agentSession' || k === 'session') ? clean(ev[k]) : String(ev[k]);
    return [k, k === 'ts' || k === 'at' || k === 'time' ? timeHtml(ev[k]) : esc(trunc(v, 200))];
  });
  return '<div class="ev-head">' + esc(String(ev.type || tr('未命名事件'))) + ' ' + levelChip(ev) + ' ' + linksHtml(ev) + '</div>' +
    cards +
    (rows.length ? kv(rows) : '') +
    (ev.involved ? '<div class="ev-involved">' + involvedHtml(ev) + '</div>' : '') +
    triggeredHtml(ev, runs) +
    tr('<details class="md-raw"><summary>原始载荷（JSON）</summary><pre class="mono md-raw-pre">') + esc(JSON.stringify(ev, null, 2)) + '</pre></details>';
}

/** 事件详情（全文现读——GET /v1/events/{id}）。 */
async function detailScreen(el, ctx, id) {
  const stamp = hashOf();
  /* 回事件流带上离开时的 query（#164 深链回放：详情不丢 type/scope/level/sort 过滤态）。 */
  const backRoute = (lastList && lastList.route) || eventListRoute(parseEventQuery(stamp));
  el.innerHTML = '<div class="view-inner">' + screenHead(tr('事件详情'), 'id=' + id) +
    '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('事件详情')) + '</span></div><div class="card-b">' + kv([[tr('状态'), chip(tr('现读中…'), 'mute')]]) + '</div></div>' +
    '<div class="dh-actions" style="margin-top:10px">' + chipGo(tr('← 回事件流'), backRoute, 'mute', false) + '</div></div>';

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
  box.innerHTML = detailBodyHtml(e, detailRuns);

  /* 反查全量 runs 投影（详情面 eventId 命中可能缺席——dedupKey/involved+history 才看得出触发链；
   * 读失败=保留现读明细，不编造空账）。 */
  if (ctx.api && typeof ctx.api.workflowRuns === 'function') {
    try {
      const rr = await ctx.api.workflowRuns();
      if (!rr || !rr.ok || !box.isConnected || hashOf() !== stamp) return;
      const arr = Array.isArray(rr.data && rr.data.runs) ? rr.data.runs : (Array.isArray(rr.data) ? rr.data : []);
      const byKey = new Map();
      arr.forEach((x) => { const k = runKeyOf(x); if (k) byKey.set(k, x); });
      detailRuns.forEach((x) => { const k = runKeyOf(x); if (k && !byKey.has(k)) byKey.set(k, x); });
      box.innerHTML = detailBodyHtml(e, Array.from(byKey.values()));
    } catch { /* runs 面读失败不挡事件全文 */ }
  }
}

export function render(el, ctx) {
  const id = ctx.params && ctx.params.id;
  if (id != null && id !== '') detailScreen(el, ctx, String(id));
  else listScreen(el, ctx);
}
