/* events.js —— 事件流 + 事件详情。列表=快照 events 聚合（patch 增量实时推进）；
 * 详情=GET /v1/events/{id} 全文现读 + involved 可点链路 + 关联 run/session/loop 链路条
 * （可得的字段才显示，契约未携带=不显示不编造）。过滤态=视图态（非业务状态）。 */

import { esc, relAge, timeHtml, trunc } from '../core/format.js';
import { chip, chipGo, kv, emptyBox, screenHead, involvedRoute } from '../render/chips.js';
import { renderMarkdown } from '../render/md.js';
import { wfAnchorOfRoute } from './workflows.js';
import { t as tr } from '../core/i18n.js';

/* 视图过滤态（内存态——刷新回默认；同旧 console S.evFilter 词形）。 */
const filter = { level: '', q: '' };

const LEVEL_CLS = { critical: 'esc', error: 'esc', warn: 'warn', warning: 'warn', info: 'mute', debug: 'mute' };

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
  const involved = clean(e && e.involved);
  const parts = involved.split(/[,;]\s*/).filter(Boolean);
  const invHtml = parts.length
    ? parts.map((part) => {
      const p = part.trim();
      const route = involvedRoute(p);
      return route ? chipGo(p, route, 'mute', true, tr('查看 ') + p) : '<span class="mono">' + esc(p) + '</span>';
    }).join(' ')
    : '<span class="mono">—</span>';
  const hasClipboard = typeof navigator !== 'undefined' && !!(navigator.clipboard && navigator.clipboard.writeText);
  return '<div class="mini-row" data-go="event/' + encodeURIComponent(String(id)) + '">' +
    '<span class="w-ev-dot" data-level="' + esc(String(e && e.level || 'info')) + '"></span>' +
    '<div class="mr-main"><div>' + esc(String(e && e.type || tr('未命名事件'))) + ' ' + levelChip(e) + '</div>' +
    '<div class="mr-sub mono">' + invHtml + '</div></div>' +
    '<span class="w-ev-time mono">' + esc(relAge(e && (e.ts || e.at || e.time)) || '—') + '</span>' +
    '<button class="btn btn-ghost sm" data-copy-id="' + esc(String(id)) + '"' +
    (hasClipboard ? '' : ' disabled title="' + esc(tr('剪贴板不可用')) + '"') + '>' + esc(tr('复制 id')) + '</button>' +
    '</div>';
}

/** 事件流列表。 */
function listScreen(el, ctx) {
  let rows = ctx.store.events().slice();
  if (filter.level) rows = rows.filter((e) => String(e && e.level || '') === filter.level);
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
    ).join('') + '</div>';

  el.innerHTML = '<div class="view-inner">' + screenHead(tr('事件流'), tr('系统发生过什么：完整事件记录，点开看来龙去脉')) +
    fbar +
    (rows.length
      ? '<div class="card">' + rows.slice(0, 300).map(eventRow).join('') + (rows.length > 300 ? tr('<div class="small faint" style="padding:8px 14px">…共 ') + rows.length + tr(' 行——用过滤收窄。</div>') : '') + '</div>'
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
