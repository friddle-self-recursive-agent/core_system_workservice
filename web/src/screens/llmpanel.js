/* llmpanel.js —— issue #201 run 节点透明面板（agent/verify 节点弹窗三 tab）：
 * ① Prompt：全文 mono 展示+复制（超长截断=「展开全文」全量读 hash 原文不可得时显式注记截断）；
 * ② 上下文：contextPack 可视化（cacheKey/degraded 徽标+tagSig chips+chunks 锚列表+score——
 *    复用 sessionctx 渲染形态）；
 * ③ Refs：本次引用的规则/文档/会话锚 chips，可深链对象工作台。
 * 透明红线：快照缺席=显式「本次调用未留快照（旧代 run）」；每次调用一行选择器。
 * 纯函数（normalizeLLMSnapshots/promptTabHtml/ctxTabHtml/refsTabHtml/llmPanelHtml）零 DOM
 * 依赖——node 单测机械直测口径；一切动态文本过 esc（UI 红线）。 */

import { esc, trunc, relAge } from '../core/format.js';
import { chip, chipGo, objRoute } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { tabs as kitTabs } from '../ui/kit.js';

/** 快照 kind 形态徽标（judge=批量研判 / inner=内置轻量 agent / service-context=service 派发装配 / service-session=service 会话实录）。 */
const KIND_CHIP = { judge: 'acc', inner: 'ok', 'service-context': 'warn', 'service-session': 'ok' };

/** runs 载荷 llmSnapshots → 视图模型。 */
export function normalizeLLMSnapshots(rows) {
  return (Array.isArray(rows) ? rows : []).map((s, i) => {
    const r = s && typeof s === 'object' ? s : {};
    const pack = r.contextPack && typeof r.contextPack === 'object' ? r.contextPack : null;
    const refOf = (c) => {
      const row = c && typeof c === 'object' ? c : {};
      return { kind: String(row.kind || ''), scope: String(row.scope || ''),
        name: String(row.name || ''), score: Number(row.score) || 0, why: String(row.why || '') };
    };
    const chunksOf = (key) => (Array.isArray(pack && pack[key]) ? pack[key] : []).map(refOf);
    return {
      idx: i,
      node: String(r.node || ''),
      phase: String(r.phase || ''),
      op: String(r.op || ''),
      kind: String(r.kind || ''),
      at: String(r.at || ''),
      prompt: String(r.prompt || ''),
      promptHash: String(r.promptHash || ''),
      promptTruncated: !!r.promptTruncated,
      user: String(r.user || ''),
      userHash: String(r.userHash || ''),
      userTruncated: !!r.userTruncated,
      response: String(r.response || ''),
      responseHash: String(r.responseHash || ''),
      responseTruncated: !!r.responseTruncated,
      responseAbsent: String(r.responseAbsent || ''),
      finishReason: String(r.finishReason || ''),
      usage: r.usage && typeof r.usage === 'object' ? r.usage : null,
      cacheKey: pack ? String(pack.cacheKey || '') : '',
      injectedContext: pack && r.kind === 'connector-agent' ? String(pack.prompt || '') : '',
      degraded: pack ? !!pack.degraded : false,
      tags: (Array.isArray(pack && pack.tags) ? pack.tags : []).map(String).filter(Boolean),
      docTypes: (Array.isArray(pack && pack.docTypes) ? pack.docTypes : []).map(String).filter(Boolean),
      chunks: chunksOf('chunks'),
      concepts: chunksOf('concepts'),
      rules: chunksOf('rules'),
      memories: (Array.isArray(pack && pack.memories) ? pack.memories : []).map((m) => {
        const row = m && typeof m === 'object' ? m : {};
        return { resource: String(row.resource || ''), note: String(row.note || ''), at: String(row.at || '') };
      }),
      refs: (Array.isArray(r.refs) ? r.refs : []).map(String).filter(Boolean),
      model: String(r.model || ''),
      modelSource: String(r.modelSource || ''),
      requestedModel: String(r.requestedModel || ''),
      reasoningEffort: String(r.reasoningEffort || ''),
      requestedReasoningEffort: String(r.requestedReasoningEffort || ''),
      provider: String(r.provider || ''),
      tokens: r.tokens && typeof r.tokens === 'object' ? r.tokens : null,
    };
  });
}

/** prompt 全文块。 */
export function promptBlockHtml(label, text, hash, truncated) {
  const lab = label || tr('Prompt');
  const head = '<div class="d-flex flex-wrap gap-2 align-items-center mb-1">' +
    '<span class="small faint">' + esc(lab) + '</span>' +
    (truncated ? chip(tr('已截断'), 'warn') : '') +
    (hash ? '<span class="small faint mono" title="' + esc(tr('脱敏后全文 sha256')) + '">' + esc(trunc(hash, 12)) + '</span>' : '') +
    '<button type="button" class="btn btn-ghost sm" data-llm-copy="' + esc(lab) + '" title="' +
    esc(tr('复制展示段')) + '">' + esc(tr('复制')) + '</button></div>';
  const note = truncated
    ? '<div class="small faint mt-1">' +
      esc(tr('展示段已截断（全文超长——hash 为全文指纹；完整文本未保存）')) + '</div>'
    : '';
  if (!text) {
    return head + '<div class="small faint">' + esc(tr('该段缺席（本通路未携带或未记录）。')) + '</div>';
  }
  return head + '<pre class="mono small kit-notebox m-0" data-llm-prompt>' +
    esc(text) + '</pre>' + note;
}

/** #353 响应/用量面（Prompt tab 底部三行）：
 * ① 无正文但有 responseAbsent=显式失败原因行（「有 prompt 无下文」不再是无记录哑面）；
 * ② finish_reason 徽标（stop/length/tool_calls…——结束原因在案）；
 * ③ usage token 三元组（prompt/completion/total——真实网关计量，缺席=不冒 0）。 */
export function responseFaceHtml(s) {
  let html = '';
  if (!s.response && s.responseAbsent) {
    html += '<div class="small warn mt-2">' + chip('响应缺席', 'warn') + ' ' +
      '<span>' + esc(s.responseAbsent) + '</span></div>';
  }
  if (s.finishReason) {
    html += '<div class="small faint mt-15">' + esc(tr('结束原因 finish_reason')) + '：' +
      '<span class="chip mute tiny mono">' + esc(s.finishReason) + '</span></div>';
  }
  const u = s.usage;
  if (u && (Number(u.promptTokens) || Number(u.completionTokens) || Number(u.totalTokens))) {
    html += '<div class="small faint mt-15">' + esc(tr('token 用量')) + '：' +
      esc(tr('prompt')) + ' ' + fmtTok(u.promptTokens) + ' · ' + esc(tr('completion')) + ' ' + fmtTok(u.completionTokens) +
      ' · ' + esc(tr('total')) + ' ' + fmtTok(u.totalTokens) +
      (Number(u.cacheReadTokens) ? ' · ' + esc(tr('缓存读')) + ' ' + fmtTok(u.cacheReadTokens) : '') +
      (u.source ? ' <span class="mono tiny faint">(' + esc(String(u.source)) + ')</span>' : '') + '</div>';
  }
  return html;
}

function fmtTok(n) {
  const v = Math.round(Number(n) || 0);
  return String(v).replace(/\B(?=(\d{3})+(?!\d))/g, ',');
}

/** ② 上下文 tab：contextPack 可视化（cacheKey/degraded 徽标 + tagSig chips + chunks 锚+score）。 */
export function ctxTabHtml(s) {
  const actualInput = (s.kind === 'connector-agent' && s.user
    ? '<div data-llm-block>' + promptBlockHtml(tr('实际会话输入'), s.user, s.userHash, s.userTruncated) + '</div>' : '') +
    (s.injectedContext ? '<div data-llm-block>' + promptBlockHtml(tr('注入的检索与记忆正文'), s.injectedContext, '', false) + '</div>' : '');
  if (!s.cacheKey && !s.chunks.length && !s.tags.length && !s.rules.length && !s.concepts.length && !s.memories.length) {
    return actualInput || '<div class="small faint">' + esc(tr('本次调用未携带 contextPack（装配器缺席或旧代 run）。')) + '</div>';
  }
  const tagChips = s.tags.map((tg) => chip(String(tg), 'mute')).join(' ');
  const dtChips = s.docTypes.map((d) => chip('docType:' + d, 'acc')).join(' ');
  const anchorRows = (rows, emptyWord) => rows.length
    ? rows.map((c) => {
      const key = [c.kind, c.scope, c.name].filter(Boolean).join('/');
      const go = c.kind && c.name ? objRoute(c.kind, c.scope || 'global', c.name) : '';
      const titleHtml = go
        ? '<span class="lk mono small" data-go="' + esc(go) + '">' + esc(trunc(key, 64)) + '</span>'
        : '<b class="mono small">' + esc(trunc(key, 64)) + '</b>';
      return '<div class="mini-row"><div class="mr-main"><div>' + titleHtml + ' ' +
        chip(String(Math.round(c.score)), c.score >= 60 ? 'ok' : 'mute') + '</div>' +
        (c.why ? '<div class="mr-sub small">' + esc(trunc(c.why, 90)) + '</div>' : '') + '</div></div>';
    }).join('')
    : '<div class="small faint">' + esc(emptyWord) + '</div>';
  const memRows = s.memories.length
    ? s.memories.map((m) => '<div class="mini-row"><div class="mr-main"><div><b class="mono small">' +
      esc(trunc(m.resource || '—', 48)) + '</b></div>' +
      (m.note ? '<div class="mr-sub small">' + esc(trunc(m.note, 110)) + '</div>' : '') + '</div>' +
      '<span class="small faint mono">' + esc(relAge(m.at) || '') + '</span></div>').join('')
    : '<div class="small faint">' + esc(tr('无记忆召回行。')) + '</div>';
  return actualInput + '<div class="small mb-2 d-flex gap-2 align-items-center flex-wrap">' +
    (s.cacheKey ? '<span class="small faint mono">' + esc(tr('cacheKey')) + '：' + esc(trunc(s.cacheKey, 42)) + '</span>' : '') +
    (s.degraded ? chip(tr('degraded 降级'), 'warn') : chip(tr('装配完整'), 'ok')) + '</div>' +
    (tagChips || dtChips
      ? '<div class="d-flex gap-2 flex-wrap mb-2">' +
        (tagChips ? '<span class="small faint">' + esc(tr('tagSig')) + '</span>' + tagChips : '') +
        (dtChips ? '<span class="small faint">' + esc(tr('docTypes')) + '</span>' + dtChips : '') + '</div>'
      : '') +
    '<div class="panel-h">' + esc(tr('检索命中锚（chunks+score）')) + '</div>' +
    anchorRows(s.chunks, tr('零命中（诚实空态——不编造装配内容）。')) +
    '<div class="panel-h mt-2">' + esc(tr('概念锚（docType 检索）')) + '</div>' +
    anchorRows(s.concepts, tr('无概念锚。')) +
    '<div class="panel-h mt-2">' + esc(tr('规则文档锚')) + '</div>' +
    anchorRows(s.rules, tr('无规则文档锚（规则未随包装配——可回帖 issue 提修复建议）。')) +
    '<div class="panel-h mt-2">' + esc(tr('记忆召回')) + '</div>' + memRows;
}

export function llmModelSummary(s) {
  const parts = [s.provider];
  if (s.modelSource === 'codex-session') {
    parts.push(tr('执行模型') + ' ' + s.model);
    if (s.requestedModel && s.requestedModel !== s.model) parts.push(tr('请求模型') + ' ' + s.requestedModel);
  } else if (s.kind === 'connector-agent') {
    parts.push(s.model ? tr('请求模型') + ' ' + s.model : tr('实际模型未归档'));
  } else if (s.model) {
    parts.push(tr('model') + ' ' + s.model);
  }
  if (s.reasoningEffort) parts.push(tr('推理级别') + ' ' + s.reasoningEffort);
  if (s.requestedReasoningEffort && s.requestedReasoningEffort !== s.reasoningEffort) {
    parts.push(tr('请求推理级别') + ' ' + s.requestedReasoningEffort);
    if (!s.reasoningEffort) parts.push(tr('实际推理级别未归档'));
  }
  return parts.filter(Boolean).join(' · ');
}

/** ref 锚 → 深链 chip（kind/name 形态可点对象工作台；rule/<name> 形态点文档工作台；
 * 不可解析=纯文本 chip ）。 */
export function refChipHtml(ref) {
  const s = String(ref || '').trim();
  if (!s) return '';
  const slash = s.indexOf('/');
  if (slash > 0 && !s.includes('#')) {
    const kind = s.slice(0, slash);
    const rest = s.slice(slash + 1);
    const seg = rest.split('/');
    if (seg.length >= 2 && seg[0]) {
      const name = seg.slice(1).join('/');
      const go = kind === 'rule' ? objRoute('Rule', seg[0], name) : objRoute(kind, seg[0], name);
      if (go) return chipGo(trunc(s, 48), go, kind === 'rule' ? 'acc' : 'mute', true, tr('去对象工作台'));
    }
  }
  return '<span class="chip mute tiny" title="' + esc(tr('溯源锚（不可跳转）')) + '">' + esc(trunc(s, 48)) + '</span>';
}

/** ③ Refs tab：本次引用的规则/文档/会话锚 chips + 声明面对照（声明了但未注入=显式缺口）。 */
export function refsTabHtml(s, declaredRefs) {
  const used = s.refs || [];
  const usedHtml = used.length
    ? '<div class="d-flex gap-2 flex-wrap">' + used.map(refChipHtml).join(' ') + '</div>'
    : '<div class="small faint">' + esc(tr('本次调用无 ref 锚（规则未注入/检索未命中——正是可回帖 issue 提 RAG 修复建议的缺口）。')) + '</div>';
  const declared = Array.isArray(declaredRefs) ? declaredRefs.map(String).filter(Boolean) : [];
  const miss = declared.filter((d) => !used.includes(d));
  const missHtml = miss.length
    ? '<div class="small warn mt-15">' + esc(tr('声明但本次未注入：')) + ' ' +
      miss.map((m) => '<span class="chip warn tiny">' + esc(trunc(m, 48)) + '</span>').join(' ') + '</div>'
    : '';
  return '<div class="small faint mb-1">' + esc(tr('本次实际引用（写侧快照——规则注入/检索命中的留痕）：')) + '</div>' +
    usedHtml + missHtml;
}

/** run 节点透明面板体：快照行选择器（每次调用一行）+ 三 tab。 */
export function llmPanelHtml(snapshots, opts = {}) {
  const list = normalizeLLMSnapshots(snapshots);
  if (!list.length) {
    return '<div class="small faint" data-llm-absent>' + esc(tr('旧版运行未保存本次调用的快照。')) + '</div>';
  }
  const cur = Math.min(Math.max(Number(opts.index) || 0, 0), list.length - 1);
  const s = list[cur];
  const declared = Array.isArray(opts.declaredRefs) ? opts.declaredRefs : [];
  const rows = list.map((x, i) => {
    const on = i === cur;
    return '<button type="button" class="btn ' + (on ? 'btn-primary' : 'btn-ghost') + ' sm" data-llm-snap="' + i + '" aria-pressed="' + on + '" title="' +
      esc(tr('第') + (i + 1) + tr(' 次调用')) + '">' + esc(trunc(x.node || ('#' + (i + 1)), 18)) +
      (x.kind ? ' · ' + esc(x.kind) : '') + '</button>';
  }).join('');
  const tabs = [
    { key: 'prompt', label: tr('Prompt'), html: '<div data-llm-block>' + promptBlockHtml(tr('Prompt'), s.prompt, s.promptHash, s.promptTruncated) + '</div>' +
      (s.user ? '<div class="mt-25" data-llm-block >' + promptBlockHtml(tr('User'), s.user, s.userHash, s.userTruncated) + '</div>' : '') +
      (s.response ? '<div class="mt-25" data-llm-block >' + promptBlockHtml(tr('回复'), s.response, s.responseHash, s.responseTruncated) + '</div>' : '') +
      responseFaceHtml(s) +
      (s.model || s.provider ? '<div class="small faint mt-15">' + esc(llmModelSummary(s)) + '</div>' : '') },
    { key: 'ctx', label: tr('上下文'), html: ctxTabHtml(s) },
    { key: 'refs', label: tr('Refs'), html: refsTabHtml(s, declared) },
  ];
  const tabBtns = kitTabs(
    tabs.map((tb, i) => ({ id: tb.key, label: tb.label,
      attrs: 'data-llm-tab="' + tb.key + '" aria-pressed="' + (i === 0) + '"' })),
    tabs[0] && tabs[0].key
  );
  return '<div data-llm-panel data-llm-cur="' + cur + '">' +
    '<div class="d-flex gap-2 flex-wrap align-items-center mb-2"><span class="small faint">' +
    esc(tr('调用快照') + ' ' + list.length + tr(' 次') + '：') + '</span>' + rows + '</div>' +
    '<div class="d-flex gap-2 flex-wrap mb-2">' + tabBtns + '</div>' +
    '<div data-llm-body>' + tabs[0].html + '</div></div>';
}

/** 面板事件接线（runScreen 抽屉内单点）：快照切换/三 tab 切换/复制——DOM 直绑不走全仓委托。
 * 状态持久化（2026-12-17 用户实测修复）：run 详情事件轮询会整抽屉重渲染并重新 bind——
 * 状态锁 [run节点键 → {cur,tab}]，重 bind 时恢复（否则点开「上下文」又被打回 Prompt）。 */
const LLM_PANEL_STATE = new Map();
export function bindLLMPanel(scopeEl, snapshots, opts = {}) {
  if (!scopeEl) return;
  const panel = scopeEl.querySelector('[data-llm-panel]');
  if (!panel) return;
  const list = normalizeLLMSnapshots(snapshots);
  if (!list.length) return;
  const stateKey = opts.key || '';
  const prev = stateKey ? LLM_PANEL_STATE.get(stateKey) : null;
  const state = {
    cur: Math.min(Math.max(Number(opts.index) || 0, 0), list.length - 1),
    tab: 'prompt',
    ...(prev ? { cur: Math.min(prev.cur, list.length - 1), tab: prev.tab } : {}),
  };
  const declared = Array.isArray(opts.declaredRefs) ? opts.declaredRefs : [];
  const bodyOf = () => {
    const s = list[state.cur];
    if (state.tab === 'ctx') return ctxTabHtml(s);
    if (state.tab === 'refs') return refsTabHtml(s, declared);
    return '<div data-llm-block>' + promptBlockHtml(tr('Prompt'), s.prompt, s.promptHash, s.promptTruncated) + '</div>' +
      (s.user ? '<div class="mt-25" data-llm-block >' + promptBlockHtml(tr('User'), s.user, s.userHash, s.userTruncated) + '</div>' : '') +
      (s.response ? '<div class="mt-25" data-llm-block >' + promptBlockHtml(tr('回复'), s.response, s.responseHash, s.responseTruncated) + '</div>' : '') +
      responseFaceHtml(s) +
      (s.model || s.provider ? '<div class="small faint mt-15">' + esc(llmModelSummary(s)) + '</div>' : '');
  };
  const paint = () => {
    panel.setAttribute('data-llm-cur', state.cur);
    if (stateKey) {
      LLM_PANEL_STATE.delete(stateKey);
      LLM_PANEL_STATE.set(stateKey, { cur: state.cur, tab: state.tab });
      if (LLM_PANEL_STATE.size > 80) LLM_PANEL_STATE.delete(LLM_PANEL_STATE.keys().next().value);
    }
    panel.querySelectorAll('[data-llm-snap]').forEach((b) => {
      const on = Number(b.getAttribute('data-llm-snap')) === state.cur;
      b.className = 'btn ' + (on ? 'btn-primary' : 'btn-ghost') + ' sm';
      b.setAttribute('aria-pressed', on);
    });
    panel.querySelectorAll('[data-llm-tab]').forEach((b) => {
      const on = b.getAttribute('data-llm-tab') === state.tab;
      b.className = 'kit-tab' + (on ? ' on' : '');
      b.setAttribute('aria-pressed', on);
    });
    const body = panel.querySelector('[data-llm-body]');
    if (body) body.innerHTML = bodyOf();
  };
  // 轮询会重建面板。用最新快照恢复页签、选中按钮和正文。
  if (prev) paint();
  panel.addEventListener('click', async (ev) => {
    const snap = ev.target.closest('[data-llm-snap]');
    if (snap) { state.cur = Number(snap.getAttribute('data-llm-snap')) || 0; paint(); return; }
    const tab = ev.target.closest('[data-llm-tab]');
    if (tab) { state.tab = String(tab.getAttribute('data-llm-tab') || 'prompt'); paint(); return; }
    const copy = ev.target.closest('[data-llm-copy]');
    if (copy) {
      const blk = copy.closest('[data-llm-block]');
      const pre = (blk && blk.querySelector('[data-llm-prompt]')) || panel.querySelector('[data-llm-prompt]');
      const text = pre ? pre.textContent : '';
      try {
        if (navigator.clipboard && navigator.clipboard.writeText) await navigator.clipboard.writeText(text);
        else {
          const ta = document.createElement('textarea');
          ta.value = text; document.body.appendChild(ta); ta.select();
          document.execCommand('copy'); ta.remove();
        }
        copy.textContent = tr('已复制');
        setTimeout(() => { copy.textContent = tr('复制'); }, 1500);
      } catch { /* 复制失败=按钮原样 */ }
    }
  });
}
