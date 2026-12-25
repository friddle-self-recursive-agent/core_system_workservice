/* headless_chat.js —— run→session 透明下钻的执行会话视图（issue #51 缺口 5；session.md §7）。
 *
 * 与 chat.js（人挂 chat 会话）分立：本屏展示 workflow agent 节点的 **headless 执行会话**——
 * 渲染管线复用 chat.js 那一套（chat-nodes.mapTranscript → chat-views.renderTranscriptBody + nodeKey
 * 增量），不另造一套转录渲染；差别只在：工具档=headless（只读+执行），且 headless 反复
 * ask 问人时是「通知送达 + 审批待处理」双默认工具——如实呈现。
 *
 * 纯函数（askHumanOf / renderHeadlessTranscript）零 DOM 直测；render 只做挂载与取数。 */

import { esc, trunc } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { mapTranscript, nodeKey } from './chat-nodes.js';
import { renderTranscriptBody } from './chat-views.js';
import { bindDesignPreview } from './design-preview.js';
import { chatFaces } from '../core/core-faces.js';

export const HEADLESS_PROFILE = 'headless'; // 权限档（tool 白名单闸 headless 档=只读+执行）

/** ask-human 事件识别（通知 + 审批双默认工具）。只认事件真带的标记——不凭空编造问人。
 * 返回 {notified, approval, question} 或 null（非问人事件）。 */
export function askHumanOf(e) {
  const type = String((e && e.type) || '');
  const d = (e && e.data && typeof e.data === 'object') ? e.data : {};
  const isAsk = /(^|\/)(ask|askhuman|ask_human|approval|notification)(\/|$)/i.test(type) ||
    d.askHuman === true || d.needsApproval === true;
  if (!isAsk) return null;
  return {
    notified: d.notified === true || /notification/i.test(type) || String(d.channel || '') === 'notification',
    approval: d.approval === true || /approval/i.test(type) || d.needsApproval === true,
    question: String(d.question || d.text || d.message || ''),
  };
}

/** ask-human 行卡：通知送达 + 审批待处理双默认工具如实呈现（仅呈现事件真带的两种默认工具）。 */
export function askHumanHtml(e) {
  const a = askHumanOf(e);
  if (!a) return '';
  const tools = [];
  if (a.notified) tools.push(chip(tr('通知已送达'), 'ok'));
  if (a.approval) tools.push(chip(tr('审批待处理'), 'warn'));
  if (!tools.length) tools.push(chip(tr('问人（默认工具未标注）'), 'mute'));
  return '<div class="chat-sysrow headless-ask" data-node="ask:' +
    esc(String(e && (e.seq || e.id || e.at) || '')) + '">' +
    esc(tr('headless 反复问人')) + ' · ' + tools.join(' ') +
    (a.question ? '<div class="small faint">' + esc(trunc(a.question, 200)) + '</div>' : '') + '</div>';
}

/** headless 转录渲染（复用 chat.js 管线，逐事件保序 + painted 增量去重）。
 * 返回 {html, painted}；painted 传入即续绘（与 chat.js applyIncremental 同语义）。 */
export function renderHeadlessTranscript(events, painted = new Set()) {
  // Pair calls with their results before grouping. Questions split adjacent runs.
  const source = Array.isArray(events) ? events : [];
  const nodes = mapTranscript(source);
  for (const event of source) {
    if (askHumanOf(event)) nodes.push({ kind: 'ask', seq: Number(event.seq) || 0, event });
  }
  nodes.sort((a, b) => a.seq - b.seq || Number(b.kind === 'ask') - Number(a.kind === 'ask'));
  const rows = [];
  let batch = [];
  for (const n of nodes) {
    const key = n.kind === 'ask' ? 'ask:' + (n.event.seq || n.event.id || n.event.at || '') : nodeKey(n);
    if (painted.has(key)) continue;
    painted.add(key);
    if (n.kind === 'ask') {
      rows.push(renderTranscriptBody(batch, { flat: true }), askHumanHtml(n.event));
      batch = [];
    } else batch.push(n);
  }
  rows.push(renderTranscriptBody(batch, { flat: true }));
  return { html: rows.join(''), painted };
}

/** 屏骨架（沿用 chat.css 类，零新增样式依赖）。 */
export function headlessShellHtml(sid) {
  return '<div class="chat-screen route-headless workspace-page">' +
    '<div class="chat-top"><div class="chat-top-title"><h1 class="chat-h1">' + esc(tr('Headless 会话')) + '</h1>' +
    '<div class="dh-sub">' + esc(tr('后台执行的对话：需要人做决定时会通知你')) + '</div></div>' +
    '<div class="chat-top-actions">' + chip(HEADLESS_PROFILE, 'llm') + chip(tr('执行档'), 'warn') +
    '<span class="mono small faint">' + esc(trunc(sid, 36)) + '</span></div></div>' +
    '<div class="chat-main"><div class="chat-stream-wrap"><div class="chat-stream" data-cc-tr>' +
    '<div class="chat-col" data-cc-col></div></div></div></div></div>';
}

/** #/headless/:sid —— run 详情会话锚下钻的执行会话屏。 */
export function render(el, ctx) {
  const sid = String((ctx && ctx.params && ctx.params.sid) || '');
  el.innerHTML = headlessShellHtml(sid);
  el.classList.add('route-headless');
  const col = el.querySelector('[data-cc-col]');
  if (!sid) {
    if (col) col.innerHTML = '<div class="chat-empty"><div class="chat-empty-sub">' +
      esc(tr('会话锚缺席——从 run 详情的会话 chip 下钻进入。')) + '</div></div>';
    return;
  }
  const faces = chatFaces(); // 宿主面缺席=core 内置 /v1/chat/* 面兜底（独立部署也读转录）
  const painted = new Set();
  if (faces && typeof faces.transcript !== 'function') {
    if (col) col.innerHTML = '<div class="chat-empty"><div class="chat-empty-sub">' +
      esc(tr('转录功能本版未接入。')) + '</div></div>';
    return;
  }
  // 2026-12-17 用户实证「Agent 会话点进去看不到 session」：dsh service 会话（developer-system
  // 等）不是 sessionchat chat 会话——/v1/chat/sessions 404。回落查 SessionLog 原始归档
  // （run 页 rawSessions 卡同源），转录渲染零分叉。归档名候选：chip 深链带 logs=（服务器
  // 写入形态 session-raw-run<N>-<node> 优先），缺席退化 session-raw-<sid> 两试（不编造）。
  const logCandidates = (() => {
    try {
      const q = new URLSearchParams(String(globalThis.location?.hash || '').split('?')[1] || '');
      return (q.get('logs') || '').split(',').map((s) => s.trim()).filter(Boolean);
    } catch { return []; }
  })();
  const paintFromSessionLog = async (docNames) => {
    try {
      const { request } = await import('../core/core-faces.js');
      for (const docName of docNames) {
        const r = await request('/v1/objects/SessionLog/global/' + encodeURIComponent(docName));
        if (!col || !col.isConnected) return;
        const content = (r && r.status === 200 && r.data && r.data.content) || '';
        if (!content) continue;
        const { parseSessionTurns, sessionLogTurnsHtml } = await import('./session-transcript.js');
        const parsed = parseSessionTurns({ raw: content });
        col.innerHTML = sessionLogTurnsHtml(parsed, { raw: content });
        bindDesignPreview(col, '.md-code-block');
        return;
      }
      col.innerHTML = '<div class="chat-empty"><div class="chat-empty-sub">' +
        esc(tr('该执行会话暂无转录——不编造对话。')) + '</div></div>';
    } catch {
      if (col && col.isConnected) col.innerHTML = '<div class="chat-empty"><div class="chat-empty-sub">' +
        esc(tr('原始会话归档暂不可读。')) + '</div></div>';
    }
  };
  const docCandidates = logCandidates.length ? logCandidates : ['session-raw-' + sid];
  faces.transcript(sid, 200).then((r) => {
    if (!col || !col.isConnected) return;
    const events = (r && r.status === 200 && r.data && Array.isArray(r.data.events)) ? r.data.events : [];
    const out = renderHeadlessTranscript(events, painted);
    if (out.html) {
      col.innerHTML = out.html;
      bindDesignPreview(col, '.md-code-block');
      return;
    }
    // chat 会话 404/空=非 sessionchat 会话（dsh 执行体）→ SessionLog 原始归档回落。
    void paintFromSessionLog(docCandidates);
  }).catch(() => {
    if (col && col.isConnected) void paintFromSessionLog(docCandidates);
  });
}
