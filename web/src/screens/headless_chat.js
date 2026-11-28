/* headless_chat.js —— run→session 透明下钻的执行会话视图（issue #51 缺口 5；session.md §7）。
 *
 * 与 chat.js（人挂 chat 会话）分立：本屏展示 workflow agent 节点的 **headless 执行会话**——
 * 渲染管线复用 chat.js 那一套（chat-nodes.mapTranscript → chat-views.nodeHtml + nodeKey
 * 增量），不另造一套转录渲染；差别只在：工具档=headless（只读+执行），且 headless 反复
 * ask 问人时是「通知送达 + 审批待处理」双默认工具——如实呈现，不冒充人的对话气泡。
 *
 * 纯函数（askHumanOf / renderHeadlessTranscript）零 DOM 直测；render 只做挂载与取数。 */

import { esc, trunc } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { mapTranscript, nodeKey } from './chat-nodes.js';
import { nodeHtml } from './chat-views.js';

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
  const rows = [];
  for (const e of (Array.isArray(events) ? events : [])) {
    if (askHumanOf(e)) {
      const key = 'ask:' + String((e && (e.seq || e.id || e.at)) || '');
      if (!painted.has(key)) {
        painted.add(key);
        rows.push(askHumanHtml(e));
      }
    }
    for (const n of mapTranscript([e])) {
      const key = nodeKey(n);
      if (painted.has(key)) continue;
      painted.add(key);
      const html = nodeHtml(n, null);
      if (html) rows.push(html);
    }
  }
  return { html: rows.join(''), painted };
}

/** 屏骨架（沿用 chat.css 类，零新增样式依赖）。 */
export function headlessShellHtml(sid) {
  return '<div class="chat-screen route-headless">' +
    '<div class="chat-top"><div class="chat-top-title"><h1 class="chat-h1">' + esc(tr('Headless 会话')) + '</h1>' +
    '<div class="dh-sub">' + esc(tr('执行体会话——复用会话渲染管线；问人经通知+审批双默认工具如实呈现')) + '</div></div>' +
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
  const faces = (typeof window !== 'undefined' && window.__CC && window.__CC.chatFaces) || null;
  if (!faces || typeof faces.transcript !== 'function') {
    if (col) col.innerHTML = '<div class="chat-empty"><div class="chat-empty-sub">' +
      esc(tr('转录通路未注入（chatFaces.transcript 缺席）——显式缺席，不冒充。')) + '</div></div>';
    return;
  }
  const painted = new Set();
  faces.transcript(sid, 200).then((r) => {
    if (!col || !col.isConnected) return; // 路由已切走=丢弃注水（与 chat.js 同 stamp 口径）
    const events = (r && r.status === 200 && r.data && Array.isArray(r.data.events)) ? r.data.events : [];
    const out = renderHeadlessTranscript(events, painted);
    col.innerHTML = out.html || '<div class="chat-empty"><div class="chat-empty-sub">' +
      esc(tr('该执行会话暂无转录——不编造对话。')) + '</div></div>';
  }).catch(() => {
    if (col && col.isConnected) col.innerHTML = '<div class="chat-empty"><div class="chat-empty-sub">' +
      esc(tr('转录面暂不可读——不冒充空。')) + '</div></div>';
  });
}
