/* chat-stage.js —— #68 ① Agent 流程三阶段 tab（R-ENG-7 #84 零语义拆分）。
 * 依赖单向：chat-state.js + 既有公用模块；不 import chat.js / chat-dock.js / chat-apply.js。
 * 所有函数体逐字保留 HEAD，仅补 export 关键字。 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { deriveStageState, renderStageChunks, renderStageDocs, renderContextDoc, renderDocDiff } from './session-stages.js';
import { commandRunSummary, stepGroupsOf, stepStatusOf, commandLineOf } from './chat-nodes.js';
import { CHAT } from './chat-state.js';

/* ========== #68 会话工作台：纯函数层（零 DOM——node 直测） ========== */

export const STAGE_LABELS = ['背景装配', '任务执行', '整理复盘'];
/** ① 三阶段 tab 模型：完成/进行中/待触发三态，阶段推进即点亮，已完成可回看。
 * 数据源=deriveStageState（#64 闭环纯函数）——缺席一律显式，不编造阶段产物。 */
export function stageTabModel(input) {
  const i = input && typeof input === 'object' ? input : {};
  const stages = deriveStageState(i);
  /* #137：label 可由 scheme 的 stages[].label 驱动（前端零硬编码）；缺席回退基线词形。 */
  const labels = Array.isArray(i.labels) && i.labels.length === 3 ? i.labels : STAGE_LABELS;
  const scheme = Array.isArray(i.scheme) ? i.scheme : [];
  return [1, 2, 3].map((n) => {
    const s = stages.find((x) => x && x.n === n) || {};
    const row = scheme.find((x) => x && String(x.id) === 's' + n) || {};
    return {
      n,
      label: tr(String(labels[n - 1] || STAGE_LABELS[n - 1])),
      full: String(s.name || ''),
      state: s.done ? 'done' : s.active ? 'active' : 'idle',
      detail: String(s.detail || ''),
      chunks: s.chunks || [],
      artifacts: s.artifacts || [],
      /* #137：独立段会话锚（scheme 声明；空=宿主未派生，界面诚实标注——不冒充三条 session）。 */
      sessionId: String(row.sessionId || ''),
      canEditDoc: row.canEditDoc === true,
    };
  });
}

export function stageBodyHtml(tab) {
  if (!tab) return '<div class="small faint">' + esc(tr('本阶段暂无可展开的过程或产物。')) + '</div>';
  const head = '<div class="chat-stage-detail">' + esc(tab.detail || tr('本阶段暂无记录。')) + '</div>';
  /* #137：独立会话锚诚实上屏——scheme 未声明/宿主未派生=显式「未派生」，不冒充三条 session。 */
  const sess = tab.sessionId
    ? '<div class="small faint mono" data-cc-stage-session>本段会话：' + esc(tab.sessionId) + '</div>'
    : '<div class="small faint" data-cc-stage-session-off>本段未派生独立会话（scheme.sessionId 为空——宿主插件面残余，不冒充）</div>';
  if (tab.n === 1) {
    /* S1 允许改文档：结构化上下文文档的每一块都是来源对象——打开来源文档工作台
     * 走既有草稿→Apply 写闸（不旁路写）。优先 ContextPack 自身，其次任一可点来源块。 */
    const doc = (tab.chunks || []).find((c) => /contextpack/i.test(String(c.kind || '')) || /context/i.test(String(c.name || '')))
      || (tab.chunks || []).find((c) => c && c.name);
    const edit = tab.canEditDoc
      ? (doc
        ? '<div style="margin-top:6px"><span class="ref-chip click" data-go="doc/' + esc(String(doc.kind || 'Doc')) + '/' + esc(String(doc.scope || 'global')) + '/' + esc(String(doc.name)) + '">' + esc(tr('编辑上下文文档（草稿→Apply）')) + '</span>' +
          '<span class="small faint"> ' + esc(tr('打开来源文档工作台；写权威仍走草稿→Apply 闸')) + '</span></div>'
        : '<div class="small faint" style="margin-top:6px">' + esc(tr('本段允许改文档（canEditDoc）——尚无 ContextPack 文档可打开；不直接造草稿。')) + '</div>')
      : '<div class="small faint" style="margin-top:6px">' + esc(tr('本段只读（canEditDoc=false）。')) + '</div>';
    return head + sess + renderStageChunks(tab.chunks) + renderContextDoc(tab.chunks) + edit;
  }
  if (tab.n === 3) return head + sess + renderStageDocs(tab.artifacts) + renderDocDiff(tab.artifacts, CHAT.stageWritebacks);
  return head + sess + renderStageDocs(tab.artifacts);
}

/** #233 紧凑用时（13m / 1h 5m / 45s）——状态条「已用」词形（const 箭头=不进 80 函数基线）。 */
export const elapsedCompact = (ms) => {
  const total = Math.max(0, Math.floor(Number(ms) || 0));
  if (total < 60000) return Math.round(total / 1000) + 's';
  const m = Math.floor(total / 60000);
  if (m < 60) return m + 'm';
  return Math.floor(m / 60) + 'h ' + (m % 60) + 'm';
};

/** ① 中间段一行状态条 + 点开才现过程（#124：三步徽章默认收成「N 步完成 ✓」，
 * 运行命令按人话摘要合流；点开后三 tab 与终端原文才占版面——对话正文拿回首屏）。
 * 保留 data-cc-stage-tab / aria-selected / dsh tab 锚——既有点击委托零改。 */
export function stageTabsHtml(tabs, activeN, cmd, status) {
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
  /* #233：统一状态条（进行中 · 第 X/3 步 · 已用 13m + 停止/继续；失败=原因+重试）。
   * 状态由调用方按真实节点推导（status 缺席=旧词形，既有测试/嵌入面零破坏）。 */
  const st = status && typeof status === 'object' ? status : null;
  let statusHtml = '';
  if (st) {
    const running = st.running === true;
    const failed = !running && st.failed === true;
    const stageN = Math.min(3, Math.max(1, Number(st.stage) || (running ? 2 : (done >= 3 ? 3 : 1))));
    const elapsed = Number(st.elapsedMs) > 0 ? elapsedCompact(st.elapsedMs) : '';
    let text;
    let phase = 'idle';
    if (running) {
      phase = 'run';
      text = tr('进行中 · 第 {n}/{total} 步').replace('{n}', String(stageN)).replace('{total}', '3') +
        (elapsed ? tr(' · 已用 ') + elapsed : '');
    } else if (failed) {
      phase = 'fail';
      text = tr('失败 · 第 {n}/{total} 步').replace('{n}', String(stageN)).replace('{total}', '3') +
        (st.reason ? tr(' · 原因：') + String(st.reason) : '');
    } else {
      text = done >= 3
        ? tr('已完成 · 第 3/3 步')
        : tr('待继续 · 第 {n}/{total} 步').replace('{n}', String(stageN)).replace('{total}', '3');
    }
    const action = running
      ? '<button type="button" class="btn btn-ghost sm" data-cc-chat-stop title="' + esc(tr('停止本轮执行')) + '">' + esc(tr('停止')) + '</button>'
      : '<button type="button" class="btn btn-ghost sm" data-cc-chat-continue title="' +
        esc(failed ? tr('重试本轮（发送「继续」）') : tr('让会话继续执行（发送「继续」）')) + '">' +
        esc(failed ? tr('重试') : tr('继续')) + '</button>';
    statusHtml = '<div class="chat-status-bar ' + phase + '" data-cc-chat-status>' +
      '<span class="chat-status-text">' + esc(text) + '</span>' + action + '</div>';
  }
  return statusHtml + '<details class="chat-stage-fold" data-stage-bar>' +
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
  /* #239：内置会话没有 dsh 的阶段装配/预算/写回——三段卡与「N 步完成」整段不渲染
   * （不是渲染后隐藏：不留可被读屏/测试抓到的编造执行结构）。 */
  slot.hidden = false;
  if (CHAT.builtin === true) {
    slot.innerHTML = '';
    slot.hidden = true;
    /* 用户可见同步闸锚：内置会话详情页显式标记（不是渲染后靠文案猜）。 */
    if (el && typeof el.setAttribute === 'function') el.setAttribute('data-cc-builtin', '1');
    return;
  }
  if (el && typeof el.removeAttribute === 'function') el.removeAttribute('data-cc-builtin');
  /* #233：状态条数据从真实节点推导（运行/失败/完成 + 停止/继续/重试）。 */
  const nodes = Array.isArray(CHAT.lastNodes) ? CHAT.lastNodes : [];
  const model = stageTabModel({
    ctxReady: CHAT.ctxAssembly != null || CHAT.refsChunks.length > 0,
    running: !!(CHAT.state && CHAT.state.running === true),
    writebacks: CHAT.stageWritebacks,
    chunks: CHAT.refsChunks,
    artifacts: CHAT.refs.docs,
    labels: CHAT.stageLabels || [],
    scheme: CHAT.stageScheme || [],
  });
  const running = !!(CHAT.state && CHAT.state.running === true);
  const steps = stepGroupsOf(nodes);
  const last = steps.length ? steps[steps.length - 1] : null;
  const lastUser = [...nodes].reverse().find((n) => n && n.kind === 'user');
  const errTool = last ? [...last.tools].reverse().find((n) => n && n.state === 'error') : null;
  const failTail = last ? [...last.nodes].reverse().find((n) => n && n.kind === 'turntail' &&
    String(n.reason || '').match(/error|fail|max-tokens|refusal/i)) : null;
  const failed = !running && !!last && last.status === 'failed';
  let reason = '';
  if (failed) {
    if (errTool) reason = String(errTool.title || errTool.name || tr('工具')) + tr(' 失败') +
      (commandLineOf(errTool) ? tr('：') + commandLineOf(errTool) : '');
    else if (failTail) reason = tr('本轮失败（') + String(failTail.reason || '') + tr('）');
    else reason = tr('本轮失败');
  }
  const activeTab = model.find((s) => s.state === 'active');
  const stage = running ? ((activeTab && activeTab.n) || 2)
    : (failed && last ? last.stage : (model.filter((s) => s.state === 'done').length >= 3 ? 3 : ((activeTab && activeTab.n) || 2)));
  const elapsedMs = running && lastUser ? Math.max(0, Date.now() - (Number(lastUser.time) || Date.now())) : 0;
  slot.innerHTML = stageTabsHtml(model, CHAT.stageTab, commandRunSummary(nodes), {
    running, failed, stage, elapsedMs, reason, done: model.filter((s) => s.state === 'done').length,
  });
}
/** ① 回整账现读（缺席=空账；不把读失败当空）。 */
export async function refreshStageTabs(el, ctx) {
  /* #239：内置会话无第三段回整账——不发 dsh 专有读请求，阶段槽保持空。 */
  if (CHAT.builtin === true) { paintStageTabs(el); return; }
  const api = (ctx && ctx.api) || null;
  if (api && typeof api.sessionWritebacks === 'function') {
    try {
      const r = await api.sessionWritebacks(5);
      if (r && r.ok && r.data && Array.isArray(r.data.items)) CHAT.stageWritebacks = r.data.items;
    } catch { /* 读失败保留上一拍，不冒充空账 */ }
  }
  paintStageTabs(el);
}
