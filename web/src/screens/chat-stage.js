/* chat-stage.js —— #68 ① Agent 流程三阶段 tab（R-ENG-7 #84 零语义拆分）。
 * 依赖单向：chat-state.js + 既有公用模块；不 import chat.js / chat-dock.js / chat-apply.js。
 * 所有函数体逐字保留 HEAD，仅补 export 关键字。 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { deriveStageState, renderStageChunks, renderStageDocs } from './session-stages.js';
import { commandRunSummary } from './chat-nodes.js';
import { CHAT } from './chat-state.js';

/* ========== #68 会话工作台：纯函数层（零 DOM——node 直测） ========== */

export const STAGE_LABELS = ['背景装配', '预算执行', '属性回整'];
/** ① 三阶段 tab 模型：完成/进行中/待触发三态，阶段推进即点亮，已完成可回看。
 * 数据源=deriveStageState（#64 闭环纯函数）——缺席一律显式，不编造阶段产物。 */
export function stageTabModel(input) {
  const stages = deriveStageState(input || {});
  return [1, 2, 3].map((n) => {
    const s = stages.find((x) => x && x.n === n) || {};
    return {
      n,
      label: tr(STAGE_LABELS[n - 1]),
      full: String(s.name || ''),
      state: s.done ? 'done' : s.active ? 'active' : 'idle',
      detail: String(s.detail || ''),
      chunks: s.chunks || [],
      artifacts: s.artifacts || [],
    };
  });
}

export function stageBodyHtml(tab) {
  if (!tab) return '<div class="small faint">' + esc(tr('本阶段暂无可展开的过程或产物。')) + '</div>';
  const head = '<div class="chat-stage-detail">' + esc(tab.detail || tr('本阶段暂无记录。')) + '</div>';
  if (tab.n === 1) return head + renderStageChunks(tab.chunks);
  return head + renderStageDocs(tab.artifacts);
}

/** ① 中间段一行状态条 + 点开才现过程（#124：三步徽章默认收成「N 步完成 ✓」，
 * 运行命令按人话摘要合流；点开后三 tab 与终端原文才占版面——对话正文拿回首屏）。
 * 保留 data-cc-stage-tab / aria-selected / dsh tab 锚——既有点击委托零改。 */
export function stageTabsHtml(tabs, activeN, cmd) {
  const list = (Array.isArray(tabs) ? tabs : []).filter(Boolean);
  const active = Number(activeN) || 1;
  const strip = list.map((x) =>
    '<button type="button" class="chat-stage-tab ' + esc(x.state) + (x.n === active ? ' on' : '') +
    '" data-cc-stage-tab="' + x.n + '" data-dockkit-tab aria-selected="' + (x.n === active ? 'true' : 'false') +
    '" title="' + esc(x.full || x.label) + '">' +
    '<span class="chat-stage-no">' + x.n + '</span><span class="chat-stage-label">' + esc(x.label) + '</span>' +
    (x.state === 'done' ? '<span class="chat-stage-mark">✓</span>' : '') + '</button>').join('');
  const current = list.find((x) => x.n === active) || list[0] || null;
  const done = list.filter((x) => x.state === 'done').length;
  const summary = cmd && cmd.text
    ? tr('{n} 步完成').replace('{n}', String(done)) + ' ✓ · ' + cmd.text
    : tr('{n} 步完成').replace('{n}', String(done)) + ' ✓';
  return '<details class="chat-stage-fold" data-stage-bar>' +
    '<summary class="chat-stage-bar-sum"><span class="ex-chev">▸</span>' +
    '<span class="chat-stage-bar-text">' + esc(summary) + '</span>' +
    '<span class="chat-stage-bar-hint">' + esc(tr('点开看过程')) + '</span></summary>' +
    '<div class="chat-stage-bar-body">' +
    '<div class="chat-stage-tabs" data-cc-stage-tabs>' + strip + '</div>' +
    '<div class="chat-stage-body" data-cc-stage-body>' + stageBodyHtml(current) + '</div>' +
    (cmd && cmd.rawHtml ? cmd.rawHtml : '') +
    '</div></details>';
}
export function paintStageTabs(el) {
  const slot = el && el.querySelector ? el.querySelector('[data-cc-stage-slot]') : null;
  if (!slot) return;
  slot.innerHTML = stageTabsHtml(stageTabModel({
    ctxReady: CHAT.ctxAssembly != null || CHAT.refsChunks.length > 0,
    running: !!(CHAT.state && CHAT.state.running === true),
    writebacks: CHAT.stageWritebacks,
    chunks: CHAT.refsChunks,
    artifacts: CHAT.refs.docs,
  }), CHAT.stageTab, commandRunSummary(CHAT.lastNodes));
}

/** ① 回整账现读（缺席=空账；不把读失败当空）。 */
export async function refreshStageTabs(el, ctx) {
  const api = (ctx && ctx.api) || null;
  if (api && typeof api.sessionWritebacks === 'function') {
    try {
      const r = await api.sessionWritebacks(5);
      if (r && r.ok && r.data && Array.isArray(r.data.items)) CHAT.stageWritebacks = r.data.items;
    } catch { /* 读失败保留上一拍，不冒充空账 */ }
  }
  paintStageTabs(el);
}
