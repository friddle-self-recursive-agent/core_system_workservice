/* events.js —— 事件流 + 事件详情。列表=快照 events 聚合（patch 增量实时推进）；
 * 详情=GET /v1/events/{id} 全文现读 + involved 可点链路 + 关联 run/session/loop 链路条
 * （可得的字段才显示，契约未携带=不显示不编造）。过滤态=视图态（非业务状态）。 */

import { esc, relAge, timeHtml, trunc } from '../core/format.js';
import { chip, chipGo, kv, emptyBox, screenHead, involvedRoute } from '../render/chips.js';
import { priorityNoteHtml } from '../core/ux11.js';
import { renderMarkdown } from '../render/md.js';
import { wfAnchorOfRoute } from './workflows.js';
import { t as tr } from '../core/i18n.js';
import { copyLinkBtn } from '../core/trace.js';

/* 视图过滤态（内存态——刷新回默认；同旧 console S.evFilter 词形）。 */
const filter = { level: '', q: '', object: '' };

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

/** 事件流列表。 */
function listScreen(el, ctx) {
  let rows = ctx.store.events().slice();
  if (filter.level) rows = rows.filter((e) => String(e && e.level || '') === filter.level);
  if (filter.object) {
    const obj = filter.object.toLowerCase();
    rows = rows.filter((e) => String((e && e.involved) || '').toLowerCase().includes(obj));
  }
  if (filter.q) {
    const q = filter.q.toLowerCase();
    rows = rows.filter((e) => (
      String(e && (e.type || '') + ' ' + (e.involved || '') + ' ' + (e.summary || e.message || ''))
    ).toLowerCase().includes(q));
  }
  const fbar = '<div class="filter-bar">' +
    tr('<input class="inp" id="ev-q" placeholder="按类型/对象/摘要过滤…" value="') + esc(filter.q) + '">' +
    ['', 'error', 'warn', 'info'].map((lv) =>
      '<span class="fchip' + (filter.level === lv ? ' on' : '') + '" data-act="ev-level" data-lv="' + esc(lv) + '">' + esc(lv || tr('全部级别')) + '</span>'
    ).join('') +
    (filter.object ? '<span class="chip acc tiny click" data-act="ev-object-clear" title="' +
      esc(tr('清除对象过滤')) + '">' + esc(tr('对象：') + trunc(filter.object, 24)) + ' ×</span>' : '') + '</div>';

  const groups = groupEventRows(rows);
  /* R-UX-11 §2 高优声明+最大版面：error/critical 组置顶（同计数内原序稳定），
   * 屏头下第一行=本屏高优声明（人话）。 */
  groups.sort((a, b) => (isHighLevel(b) - isHighLevel(a)));
  el.innerHTML = '<div class="view-inner">' + screenHead(tr('事件流'), tr('系统发生过什么：完整事件记录，点开看来龙去脉')) +
    priorityNoteHtml('events') +
    fbar +
    (rows.length
      ? '<div class="card">' + eventRowsHtml(groups.slice(0, 300)) + (groups.length > 300 ? tr('<div class="small faint" style="padding:8px 14px">…共 ') + rows.length + tr(' 行（') + groups.length + tr(' 组）——用过滤收窄。</div>') : '') + '</div>'
      : emptyBox(tr('暂无事件'), filter.q || filter.level ? tr('当前过滤零命中——放宽条件再试。') : tr('暂无事件。'))) +
    '</div>';

  const inp = el.querySelector('#ev-q');
  if (inp) {
    inp.addEventListener('input', () => { filter.q = inp.value; listScreen(el, ctx); });
    inp.addEventListener('keydown', (ev) => { if (ev.key === 'Enter') ev.preventDefault(); });
  }
  el.querySelectorAll('[data-act="ev-level"]').forEach((c) => {
    c.addEventListener('click', () => { filter.level = c.dataset.lv || ''; listScreen(el, ctx); });
  });
  // #120 对象 chip=按对象过滤（行内 stopPropagation——不触发行深链）；再点过滤条上的 chip 清除。
  el.querySelectorAll('[data-ev-filter]').forEach((c) => {
    c.addEventListener('click', (ev) => {
      ev.stopPropagation();
      filter.object = c.dataset.evFilter || '';
      listScreen(el, ctx);
    });
  });
  el.querySelectorAll('[data-act="ev-object-clear"]').forEach((c) => {
    c.addEventListener('click', (ev) => { ev.stopPropagation(); filter.object = ''; listScreen(el, ctx); });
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

/** 事件详情正文（纯函数，node 可直测）：长文先行渲染卡 → 标识符 kv → involved → 原始 JSON 折叠。 */
export function detailBodyHtml(e) {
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
    tr('<details class="md-raw"><summary>原始载荷（JSON）</summary><pre class="mono md-raw-pre">') + esc(JSON.stringify(ev, null, 2)) + '</pre></details>';
}

/** 事件详情（全文现读——GET /v1/events/{id}）。 */
async function detailScreen(el, ctx, id) {
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  el.innerHTML = '<div class="view-inner">' + screenHead(tr('事件详情'), 'id=' + id) +
    '<div class="card"><div class="card-b">' + kv([[tr('状态'), chip(tr('现读中…'), 'mute')]]) + '</div></div>' +
    '<div class="dh-actions" style="margin-top:10px">' + chipGo(tr('← 回事件流'), 'events', 'mute', false) + '</div></div>';

  const r = await ctx.api.event(id);
  if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return; // 路由已变=丢弃
  const box = el.querySelector('.card .card-b');
  if (!box) return;
  if (!r.ok) {
    box.innerHTML = tr('<div class="ob-empty">事件全文暂不可达（') + esc(String(r.error || r.status)) + tr('）——恢复后重进即现读。</div>');
    return;
  }
  const e = r.data && typeof r.data === 'object' ? r.data : { raw: r.data };
  box.innerHTML = detailBodyHtml(e);
}

export function render(el, ctx) {
  const id = ctx.params && ctx.params.id;
  if (id != null && id !== '') detailScreen(el, ctx, String(id));
  else listScreen(el, ctx);
}
