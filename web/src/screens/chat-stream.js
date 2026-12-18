/* chat-stream.js —— 转录增量渲染 / 会话清单 / 状态面 / 发送与停止（C 批 + #67 + #68 消费面；
 * R-ENG-7 #84 零语义拆分）。依赖单向：state → stage/apply → dock → 本文件；不 import chat.js。
 * 所有函数体逐字保留 HEAD，仅补 export 关键字。 */

import { attachmentSubmission, canSendFiles, lockAttachmentComposer } from './chat-files.js';
import { esc, trunc, relAge } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { FIO_HI, FIO_SUB, FIO_QUESTIONS, MORE_SAMPLES } from '../core/fio-intro.js';
import { sessionLabel, isArchived, sessionMetaHtml, sessionRowTitle, sessionSummary, sessionDeepLink, sessionListRows } from '../core/session-lifecycle.js';
import { copyLinkBtn } from '../core/trace.js';
import { mapTranscript, nodeKey } from './chat-nodes.js';
import { nodeHtml, renderTranscriptBody } from './chat-views.js';
import { classifyMentions } from './chat-refs.js';
import { repaintSessionStages } from './session-stages.js';
import { isApplyCommand } from './design-apply-policy.js';
import { applyCommand, detectApplyIntent, openApplyView, setChatView, mountDocEdits } from './chat-apply.js';
import { paintRefs, paintDock, ensureDock, ensureCtxBar, refreshCtxChunks } from './chat-dock.js';
import { paintStageTabs, refreshStageTabs } from './chat-stage.js';
import { toast } from './modal.js';
import { CHAT, isBuiltinSession } from './chat-state.js';
import { hasHostFaces } from '../core/core-faces.js';
import { loadRace, loadRetryHtml, isLoadTimeout, LOAD_TIMEOUT_MS } from '../core/load-guard.js';
import { targetFromText, bindTarget, hydrateTarget, maybeAutoLand, paintTarget } from './chat-target.js';

/* ---------- 纯函数（chat-nodes.js v5 权威——顶部 import+export 已兼容旧测试锚） ---------- */

/** 增量分派（C-04）：nodeKey(seq+kind) 已渲染的不重出；返回真正的新节点尾片。
 * 全量分片形态（firstPaint=true 或 seq 回退）=整列重画（路由切换/重连兜底）。
 * nodeKey 权威在 chat-nodes.js（chat-views 依赖）——此处 re-export 兼容旧测试锚。 */
export function nextBatch(nodes, paintedKeys, firstPaint) {
  const rows = Array.isArray(nodes) ? nodes : [];
  if (firstPaint) return rows;
  const out = rows.filter((n) => !paintedKeys.has(nodeKey(n)));
  return out;
}

/** 发送模式判别（C-01）：state.running=true → steer（立即注入），否则 queue（排队落投）。
 * 纯函数——判别形态单点，测试锚 = 两分支形态。 */
export function modeForState(st) {
  return !!(st && st.running === true) ? 'steer' : 'queue';
}

/** 会话行分组键（C-06）：today / earlier 两形态（宿主 updatedAt 毫秒）。 */
export function dayGroupOf(updatedAt, nowMs) {
  const t = Number(updatedAt) || 0;
  if (!t) return 'earlier';
  const now = Number(nowMs) || Date.now();
  const startOf = new Date(now); startOf.setHours(0, 0, 0, 0);
  return (now - t) < 24 * 3600 * 1000 && startOf.getTime() <= t ? 'today' : 'earlier';
}
/* ---------- 渲染（nodeHtml v5 权威=chat-views.js——import 已在文件头） ---------- */

/** 待达回声 → 渲染节点（无 seq——气泡恒显示，入账即摘）。
 *  #234：发送失败行也随本轮转录现于会话（系统消息，含 HTTP/错误原因 + 重试）。 */
export function pendingNodes() {
  const rows = CHAT.pending.map((p) => ({ kind: 'user', seq: Number.MAX_SAFE_INTEGER, text: p.text, pending: true, requestId: p.requestId }));
  for (const f of (Array.isArray(CHAT.failed) ? CHAT.failed : [])) {
    rows.push({ kind: 'sendfail', seq: Number.MAX_SAFE_INTEGER, text: f.text, error: f.error, requestId: f.requestId });
  }
  return rows;
}

/** 实际行（C-03）：running + currentTool → 「正在调用 X…（已 N 秒）」；queueDepth chip。 */
export function liveRowHtml(st) {
  if (!st || st.running !== true) return '';
  const tool = String(st.currentTool || '');
  let dur = '';
  if (tool && Number(st.currentToolSince) > 0) {
    const s = Math.max(0, Math.round((Date.now() - Number(st.currentToolSince)) / 1000));
    dur = '（' + esc(tr('已 {n} 秒').replace('{n}', String(s))) + '）';
  }
  const qd = Number(st.queueDepth) || 0;
  const sd = Number(st.steerDepth) || 0;
  const queue = qd ? ' <span class="chip acc tiny">' + esc(tr('排队 {n}').replace('{n}', String(qd))) + '</span>' : '';
  const steer = sd ? ' <span class="chip llm tiny">' + esc(tr('追加 {n}').replace('{n}', String(sd))) + '</span>' : '';
  const body = tool
    ? tr('正在调用') + ' <span class="chat-live-tool">' + esc(tool) + '</span>… ' + dur
    : tr('深度求索中…');
  return '<div class="chat-live"><span class="lamp pulse-ok"></span><span>' + body + '</span>' + queue + steer + '</div>';
}

/** 空态（issue #61）：居中品牌问候 + Fio 三问 chips（自我认知/价值主张/上手路径，
 *  data-cc-sample——点击填 composer 真实可发，由 agent 现答）；旧功能示例移入「更多示例」折叠不丢。 */
export function emptyStateHtml() {
  const q = (s) => '<button class="chat-sample" data-cc-sample>' + esc(tr(s)) + '</button>';
  return '<div class="chat-empty">' +
    '<div class="chat-empty-hi">' + esc(tr(FIO_HI)) + '</div>' +
    '<div class="chat-empty-sub">' + esc(tr(FIO_SUB)) + '</div>' +
    '<div class="chat-samples">' + FIO_QUESTIONS.map(q).join('') + '</div>' +
    '<details class="chat-more"><summary>' + esc(tr('更多示例')) + '</summary>' +
    '<div class="chat-samples">' + MORE_SAMPLES.map(q).join('') + '</div></details>' +
    '</div>';
}

/** 会话运行状态徽章（#9 P1-7 状态语义）：彩色状态徽章（span 非按钮——不谎称可点动作），
 * 语义词人话：运行中（accent 绿点）/空闲（灰点）/排队 N。替换旧「空闲 mute chip」
 * （像按钮又像状态的弱语义形态）。 */
export function stateChipsHtml(st) {
  if (!st) return '';
  const running = st.running === true;
  const badge = '<span class="chat-status-badge ' + (running ? 'run' : 'idle') +
    '" data-cc-run-state="' + (running ? 'running' : 'idle') + '" role="status">' +
    '<span class="chat-status-dot"></span>' + esc(running ? tr('运行中') : tr('空闲')) + '</span>';
  const qd = Number(st.queueDepth) || 0;
  const qdBadge = qd ? '<span class="chat-status-badge queue"><span class="chat-status-dot"></span>' +
    esc(tr('排队 {n}').replace('{n}', String(qd))) + '</span>' : '';
  const route = st.chatMode;
  if (!Array.isArray(route?.modes)) return badge + qdBadge;
  const names = { talk: '问答', direct: '直接交互', task: '提交任务', 'doc-edit': '改文档' };
  const decision = st.modeDecision;
  const chosen = route.fixed || decision?.mode;
  const allowed = route.modes.filter(mode => mode.enabled).map(mode => tr(names[mode.name] || mode.name));
  const provenance = route.fixed || decision?.source === 'fixed' ? tr('固定模式')
    : decision?.source === 'systemone' ? 'System One' : '';
  const modeLabel = chosen ? [tr(names[chosen] || chosen), provenance].filter(Boolean).join(' · ')
    : decision?.source === 'fallback' ? tr('自动选择模式 · 规则回退') : tr('自动选择模式');
  const modeBadge = '<span class="chat-status-badge" data-cc-chat-mode title="' + esc(allowed.join('、')) + '">' + esc(modeLabel) + '</span>';
  const rules = st.chatRules;
  const ruleCount = Array.isArray(rules?.active) ? rules.active.length : 0;
  const rulesBadge = ruleCount ? '<button type="button" class="btn btn-chip sm" data-cc-active-rules>' +
    esc(tr('当前规则') + ' · ' + ruleCount) + '</button>' : '';
  const inputSecrets = Array.isArray(st.inputSecrets) ? st.inputSecrets : [];
  const inputButton = inputSecrets.length > 0
    ? '<button type="button" class="btn btn-chip sm" data-cc-input-secret>' + esc(tr('录入凭据')) + '</button>' : '';
  const reviewButton = st.source === 'core-sessionchat' && !running
    ? '<button type="button" class="btn btn-chip sm" data-cc-review>' + esc(tr('需求复盘')) + '</button>' : '';
  return badge + qdBadge + modeBadge + rulesBadge + inputButton + reviewButton;
}

/** 会话行（C-06：未读点 + 相对时间 + today/earlier 分组；issue #67 ①③：LLM 名、uuid 不裸示、归档只读行；
 *  #124 三栏重排：标题+首句摘要+时间，行尾「深链」复制锚（零匿名行——标题确定性兜底）。 */
export function sessionRowHtml(s, cur, highwater) {
  const id = String(s.sessionId || '');
  const seen = Number(highwater instanceof Map ? highwater.get(id) : 0) || 0;
  const archived = isArchived(s);
  const unread = !s.blank && !archived && Number(s.updatedAt) > seen && id !== cur;
  const live = s.running === true;
  const dot = live ? ' live' : (unread ? ' unread' : '');
  const title = sessionRowTitle(s); // LLM 整理名（缺席=首句确定性兜底，零匿名行）
  const summary = sessionSummary(s); // 首句摘要（缺席=空串，不渲染摘要位）
  const deep = sessionDeepLink(s);
  return '<div class="chat-sess' + (id === cur ? ' active' : '') + '" data-sess-pick="' + esc(id) + '"' +
    (archived ? ' data-archived="1"' : '') + ' role="link">' +
    '<span class="chat-dot' + dot + '"></span>' +
    '<div class="chat-sess-main">' +
    '<div class="chat-sess-id">' + esc(trunc(title, 26)) + '</div>' +
    (summary ? '<div class="chat-sess-sum">' + esc(trunc(summary, 42)) + '</div>' : '') +
    '</div>' +
    '<div class="chat-sess-side">' +
    (archived ? chip(tr('已归档'), 'mute')
      : (live ? chip(tr('运行中'), 'ok') : (s.blank ? chip(tr('空白'), 'mute') : ''))) +
    (s.updatedAt ? '<span class="chat-sess-time">' + esc(relAge(Number(s.updatedAt)) || '') + '</span>' : '') +
    (deep ? '<button type="button" class="chat-sess-link" data-cc-sess-copy="' + esc(deep) +
      '" title="' + esc(tr('复制会话深链')) + '">' + esc(tr('深链')) + '</button>' : '') +
    (id ? copyLinkBtn('session/' + encodeURIComponent(id), tr('复制链接'), 'btn btn-ghost sm copy-link') : '') +
    '</div></div>';
}

/** 会话清单（issue #67 ②：rootAgent 清单保留；历史默认收起进 details 两段式：列表行→只读详情）。
 * 进行中仍 today/earlier 分组；归档行汇总为折叠「已归档会话（N）」，默认不展开（#206 命名）。 */
export function sessionsHtml(items, cur, seenSeq) {
  /* #206：死条目清理（无 id / agentAvailable=false / 同 id 重复取最新）与最近活动倒序
   * 收在 sessionListRows 单点；本函数只负责分组渲染（今天/更早 + 已归档折叠）。 */
  const { active, archived } = sessionListRows(items);
  if (!active.length && !archived.length) return '<div class="chat-sess-day">' + esc(tr('还没有会话——点「新会话」开始。')) + '</div>';
  const out = [];
  const today = active.filter((s) => dayGroupOf(s.updatedAt) === 'today');
  const earlier = active.filter((s) => dayGroupOf(s.updatedAt) !== 'today');
  if (today.length) {
    out.push('<div class="chat-sess-day">' + esc(tr('今天')) + '</div>');
    out.push(today.map((s) => sessionRowHtml(s, cur, seenSeq)).join(''));
  }
  if (earlier.length) {
    out.push('<div class="chat-sess-day">' + esc(tr('更早')) + '</div>');
    out.push(earlier.map((s) => sessionRowHtml(s, cur, seenSeq)).join(''));
  }
  if (archived.length) {
    out.push('<details class="chat-history"><summary>' +
      esc(tr('已归档会话（{n}）').replace('{n}', String(archived.length))) + '</summary>' +
      archived.map((s) => sessionRowHtml(s, cur, seenSeq)).join('') + '</details>');
  }
  return out.join('');
}
/* ---------- 数据面 ---------- */

export function streamEl(el) { return el.querySelector('[data-cc-tr]'); }
/** 贴底判别（C-04 滚动锚）：距底 <48px=贴底。 */
export function nearBottom(box) {
  return box.scrollHeight - box.scrollTop - box.clientHeight < 48;
}


/* ---------- R-UX-11 §3 工具行同因聚合（D8） ---------- */

/** 可折叠工具行判据（纯函数）：kind=tool 且 state=ok（成功工具才收——失败/运行中恒单列）。 */
export function isFoldableTool(n) {
  return !!(n && n.kind === 'tool' && (n.state || 'ok') === 'ok');
}

/** 连续成功工具行分组（纯函数）：相邻连续段聚合；返回 [{aggregate, items}]。 */
export function groupToolRuns(nodes) {
  const list = Array.isArray(nodes) ? nodes : [];
  const out = [];
  let cur = null;
  for (const n of list) {
    if (isFoldableTool(n)) {
      if (!cur) { cur = { aggregate: true, items: [] }; out.push(cur); }
      cur.items.push(n);
    } else {
      cur = null;
      out.push({ aggregate: false, items: [n] });
    }
  }
  return out;
}

/** 聚合壳 HTML：N 步工具执行 + 计数徽标；点开=逐条原样工具行。 */
export function toolRunGroupHtml(group) {
  const items = (group && group.items) || [];
  const n = items.length;
  if (n <= 1) return ''; // 单条不包壳照旧（调用方对 n<=1 自行走逐条平铺）
  const titles = Array.from(new Set(items.map((x) => String(x.title || x.name || '').trim()).filter(Boolean)));
  const head = titles.slice(0, 3).join(' · ');
  return '<details class="ux11-agg chat-tool-agg" data-agg="toolrun">' +
    '<summary class="ux11-agg-sum"><span class="ux11-agg-head">' + esc(tr('{n} 步工具执行').replace('{n}', String(n))) +
    (head ? '<span class="small faint"> · ' + esc(trunc(head, 60)) + (titles.length > 3 ? ' …' : '') + '</span>' : '') + '</span>' +
    '<span class="ux11-agg-count mono">×' + n + '</span>' +
    '<span class="small faint">点开看逐条</span></summary>' +
    '<div class="ux11-agg-items">' + items.map((x) => nodeHtml(x, null)).join('') + '</div></details>';
}

export function followBottom(box) { box.scrollTop = box.scrollHeight; }
/** 增量渲染（C-04）：只 append seq>lastSeq 新节点 + 滚动锚（贴底才跟随）。
 * 返回 {appended, jumpVisible}——测试锚与浮标形态共用。 */
export function applyIncremental(el, nodes) {
  const box = streamEl(el);
  if (!box) return { appended: 0, jumpVisible: false };
  // 列容器（居中 800px 列——实际行/浮标同列）
  let col = box.querySelector('[data-cc-col]');
  if (!col) {
    box.innerHTML = '<div class="chat-col" data-cc-col></div>';
    col = box.querySelector('[data-cc-col]');
  }
  const wasBottom = nearBottom(box);
  const argRows = Array.isArray(nodes) ? nodes : [];
  /* #233：空数组=只刷新发送回声/失败行（doSend 两处调用），转录权威沿用 CHAT.lastNodes；
   * 非空=转录整列按三段式 step 重绘。签名含工具终态，运行中→已结束的聚合才会真的重折。 */
  const rows = argRows.length ? argRows : (Array.isArray(CHAT.lastNodes) ? CHAT.lastNodes : []);
  const fresh = nextBatch(rows, CHAT.painted, CHAT.lastSeq === 0);
  const pendHtml = pendingNodes().map((n) => nodeHtml(n, null)).join('');
  const sig = rows.map((n) => nodeKey(n) + ':' + String(n.state || '') + ':' +
    (n.kind === 'turntail' ? String(n.reason || '') : '')).join('|') +
    '|p:' + CHAT.pending.length + '|f:' + (Array.isArray(CHAT.failed) ? CHAT.failed.length : 0);
  const isEmpty = !rows.length && !CHAT.pending.length && !(Array.isArray(CHAT.failed) && CHAT.failed.length);
  if (CHAT.renderSig !== sig || (CHAT.lastSeq === 0 && !CHAT.painted.size)) {
    // 重绘前记住每个折叠面的开合态与滚动位（轮询重绘不把用户展开/收起的命令又改回去）。
    const openState = [];
    if (typeof col.querySelectorAll === 'function') {
      col.querySelectorAll('details[data-step], details[data-tools], details[data-node]').forEach((d) => {
        const k = d.getAttribute('data-step') || d.getAttribute('data-tools') || d.getAttribute('data-node');
        if (k) openState.push({ k, open: d.open === true });
      });
    }
    const keepTop = box.scrollTop;
    col.innerHTML = isEmpty ? emptyStateHtml() : renderTranscriptBody(rows, { flat: CHAT.builtin === true });
    if (pendHtml) col.insertAdjacentHTML('beforeend', '<div data-cc-pend>' + pendHtml + '</div>');
    if (typeof col.querySelector === 'function') {
      for (const x of openState) {
        const d = col.querySelector('details[data-step="' + x.k + '"]') ||
          col.querySelector('details[data-tools="' + x.k + '"]') ||
          col.querySelector('details[data-node="' + x.k + '"]');
        if (d) d.open = x.open;
      }
    }
    for (const n of rows) {
      CHAT.painted.add(nodeKey(n));
      if (Number(n.seq) && Number(n.seq) !== Number.MAX_SAFE_INTEGER && Number(n.seq) > CHAT.lastSeq) CHAT.lastSeq = Number(n.seq);
    }
    classifyMentions(col); // B3 联动：内联 code 路径形态 → 可点提及 chip
    paintRefs(el); // B2 引用条随转录刷新
    if (wasBottom) followBottom(box);
    else box.scrollTop = keepTop;
    CHAT.renderSig = sig;
  }
  // 滚动锚：贴底跟随；上翻=浮标计数
  const jump = el.querySelector('[data-cc-jump]');
  if (wasBottom) {
    if (jump) { jump.hidden = true; }
    return { appended: fresh.length, jumpVisible: false };
  }
  if (jump && fresh.length) {
    jump.hidden = false;
    const n = jump.querySelector('[data-cc-jump-n]');
    const prev = Number(n && n.textContent) || 0;
    if (n) n.textContent = String(prev + fresh.length);
  }
  return { appended: fresh.length, jumpVisible: !!(jump && !jump.hidden) };
}
/** 详情元数据 + 生命周期两态注水（issue #67 ①③）：uuid 仅在此处现（带复制锚）；
 * 当前会话若在册且终态 → composer 切只读禁用态。清单读失败=保持现状。 */
export function applySessionLife(el, items) {
  const list = Array.isArray(items) ? items : [];
  const cur = list.find((s) => String(s && s.sessionId) === CHAT.sessionId) || null;
  if (cur) applySessionSource(el, cur.source);
  // #9 P1-8 深链上下文：面包屑随清单权威注水（飞书/通知直进详情页知道自己在哪）。
  const crumbs = el.querySelector('[data-cc-crumbs]');
  if (crumbs) crumbs.innerHTML = sessionCrumbsHtml(cur, CHAT.builtin === true);
  const meta = el.querySelector('[data-cc-meta]');
  if (meta) meta.innerHTML = sessionMetaHtml(cur);
  setReadOnly(el, isArchived(cur));
}

/** #9 P1-8 会话面包屑（纯函数 node 直测）：「会话列表 / 归属」两级——归属取会话行的
 * agent 形态（agent/agentName/rootAgent 三字段兜底）；行缺席=宿主面判别词（系统会话/
 * Agent 会话），不编造 agent 名。零新数据面（复用清单行既有字段）。 */
export function sessionCrumbsHtml(row, builtin) {
  const agentFields = ['agent', 'agentName', 'rootAgent'];
  const r = row && typeof row === 'object' ? row : {};
  let agent = '';
  for (const k of agentFields) {
    const v = String(r[k] == null ? '' : r[k]).trim();
    if (v) { agent = v; break; }
  }
  const owner = agent || tr(builtin ? '系统会话' : 'Agent 会话');
  return '<nav class="chat-crumbs-in" data-cc-crumbs-in aria-label="' + esc(tr('位置')) + '">' +
    '<button type="button" class="chat-crumb link" data-cc-back-list>← ' + esc(tr('会话列表')) + '</button>' +
    '<span class="chat-crumb-sep">/</span>' +
    '<span class="chat-crumb here" title="' + esc(tr('当前会话归属')) + '">' + esc(owner) + '</span>' +
    '</nav>';
}

/** #239：清单/state 的 source 权威落值——source=core-sessionchat 的内置会话隐藏 dsh
 * 阶段/预算/步数 chrome；宿主会话 source 非空且非 core=保持原形态（零变化）。
 * 只在判别翻转时重绘一次，不打断轮询中的用户展开态。 */
/** const 箭头=不进 w5chat 80 函数基线。 */
export const applySessionSource = (el, source) => {
  const src = String(source || '').trim();
  if (!src || !el || typeof el.querySelector !== 'function') return;
  CHAT.sessionSource = src;
  const next = isBuiltinSession({ hostFaces: hasHostFaces(), source: src });
  if (next === (CHAT.builtin === true)) return;
  CHAT.builtin = next;
  paintStageTabs(el);
  const panel = el.querySelector('[data-stages-panel]');
  if (panel) { panel.innerHTML = ''; panel.hidden = next; }
  paintDock(el);
};

/** setReadOnly：只读态 composer 禁用 + 「已归档」注记；进行中恢复发送。Meta+复制锚在详情顶栏。 */
export function setReadOnly(el, on) {
  CHAT.readOnly = !!on;
  const ta = el.querySelector('[data-cc-text]');
  const btn = el.querySelector('[data-cc-send]');
  const note = el.querySelector('[data-cc-note]');
  const banner = el.querySelector('[data-cc-archived]');
  if (ta) {
    ta.readOnly = !!on;
    ta.placeholder = on ? tr('已归档会话不可发消息') : tr('提交需求／找文档／更新文档……');
  }
  if (btn) {
    btn.disabled = !!on;
    btn.title = on ? tr('已归档（只读）') : (btn.dataset.mode === 'steer' ? tr('停止') : tr('发送'));
  }
  if (banner) banner.hidden = !on;
  paintState(el);
  if (note && on && !note.textContent) note.textContent = tr('已归档（只读）——转录与产物可查，不可续聊');
  if (note && !on && note.textContent === tr('已归档（只读）——转录与产物可查，不可续聊')) note.textContent = '';
  syncSendState(el);
}

export async function refreshSessions(el, f) {
  const box = el.querySelector('[data-cc-sessions]');
  /* #207：详情页已无清单箱体——但顶栏会话元数据/归档只读两态仍按清单权威复核；
   * 两者都缺席（非会话屏）时直接返回，不白打会话清单读面。 */
  if (!box && !el.querySelector('[data-cc-meta]')) return;
  const r = await f.sessions();
  if (r.status === 200) {
    const items = r.data && r.data.items;
    /* #207：详情页已无清单箱体（清单在 #/chat list 页）——生命周期注水（meta 会话 ID +
     * 归档只读两态）仍须按清单权威复核；箱体在场时（嵌入宿主/旧形态）照常重绘行。 */
    applySessionLife(el, items);
    if (box) box.innerHTML = sessionsHtml(items, CHAT.sessionId, CHAT.seenSeq);
  } else if (box) {
    box.innerHTML = '<div class="chat-sess-day">' + esc(tr('会话暂不可读（') + String(r.status) + tr('）。')) + '</div>';
  }
  if (!box) return; // 无箱体=无行可接线（详情页/嵌入式清单缺席）
  box.querySelectorAll('[data-sess-pick]').forEach((row) => {
    row.addEventListener('click', () => {
      pickSession(el, f, String(row.getAttribute('data-sess-pick') || ''), row.getAttribute('data-archived') === '1');
    });
  });
  // #124：行尾「深链」复制锚——得不阻断选会话（stopPropagation）；剪贴板缺席=静默。
  box.querySelectorAll('[data-cc-sess-copy]').forEach((btn) => {
    btn.addEventListener('click', (ev) => {
      ev.preventDefault(); ev.stopPropagation();
      const deep = String(btn.getAttribute('data-cc-sess-copy') || '');
      if (!deep || !navigator.clipboard || typeof navigator.clipboard.writeText !== 'function') return;
      const abs = (typeof location !== 'undefined' ? location.origin + location.pathname : '') + deep;
      navigator.clipboard.writeText(abs).then(() => {
        btn.textContent = tr('已复制');
        setTimeout(() => { btn.textContent = tr('深链'); }, 1000);
      }).catch(() => { /* 剪贴板缺席=静默 */ });
    });
  });
}

export function pickSession(el, f, id, archived) {
  if (!id || id === CHAT.sessionId) return;
  CHAT.sessionId = id;
  CHAT.sessionSource = '';
  CHAT.builtin = isBuiltinSession({ hostFaces: hasHostFaces() });
  CHAT.readOnly = archived === true; // 先按点击行形态切态；refreshSessions 清单到账后权威复核
  CHAT.pending = [];
  CHAT.failed = [];
  CHAT.sending = false;
  CHAT.lastSeq = 0;
  CHAT.painted = new Set();
  CHAT.lastNodes = [];
  CHAT.refsChunks = [];
  CHAT.state = null;
  // #68：换会话=资源 tab 与确认视图归零（不把上一场的引用带进新会话）
  CHAT.dockTabs = []; CHAT.dockActive = ''; CHAT.stageTab = 1; CHAT.stageWritebacks = [];
  CHAT.apply = null; CHAT.applySeq = 0; CHAT.target = null; CHAT.destinationTurn = null; CHAT.artifact = null; CHAT.landing = false;
  setChatView(el, 'chat');
  setReadOnly(el, CHAT.readOnly);
  ensureDock(el, true);
  refreshSessions(el, f);
  refreshTranscript(el, f);
  void hydrateTarget(el, f);
  ensureCtxBar(el, id);
  refreshCtxChunks(el); // B4 chunks 同源懒拉
  void refreshStageTabs(el, (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__) || null);
}

/** #256 发送面不可用：按钮禁用 + 明确原因（title 与注记同源）——「点了没反应」不再出现。
 * ready-reason 属性让 syncSendState 在输入/轮询重绘时保持同一句原因，不被泛化文案覆盖。 */
export function markChatNotReady(el, reason) {
  const why = String(reason || tr('对话功能未就绪——无法发送'));
  const btn = el && el.querySelector ? el.querySelector('[data-cc-send]') : null;
  const note = el && el.querySelector ? el.querySelector('[data-cc-note]') : null;
  if (btn) {
    btn.setAttribute('data-ready', '0');
    btn.setAttribute('data-ready-reason', why);
    btn.disabled = true;
    btn.title = why;
  }
  if (note) note.textContent = why;
}

/** #256 发送面前置探针：会话读面不可达（404/网络 0）即在输入前禁用发送并说明原因，
 * 不把「宿主未连接」伪装成可发送。401/403=读面在册但需登录，交给发送失败链显式报错。 */
export async function probeChatReady(el, f) {
  if (!f || typeof f.send !== 'function') {
    markChatNotReady(el, tr('对话功能未就绪——宿主未连接（发送面缺席）'));
    return false;
  }
  if (typeof f.sessions !== 'function') return true;
  let r;
  try { r = await f.sessions(); } catch (e) { r = { status: 0 }; }
  const status = Number(r && r.status) || 0;
  if (status === 200 || status === 401 || status === 403) return true;
  markChatNotReady(el, tr('对话功能未就绪——会话面不可达（') + String(status) + tr('）'));
  return false;
}

/** #234 发送按钮态单点：空文本/未就绪=disabled + title 说明；发送中=loading（禁重入）；
 * 运行中=停止形态。只动按钮，草稿去留由 doSend 成功分支决定（失败保留）。 */
export const syncSendState = (el) => {
  const ta = el && el.querySelector ? el.querySelector('[data-cc-text]') : null;
  const btn = el && el.querySelector ? el.querySelector('[data-cc-send]') : null;
  if (!btn) return;
  const sending = CHAT.sending === true;
  const readOnly = CHAT.readOnly === true;
  const ready = btn.getAttribute('data-ready') !== '0';
  const running = btn.dataset.mode === 'steer';
  const text = String(ta ? ta.value : '').trim();
  const hasMessage = !!text || canSendFiles(el);
  lockAttachmentComposer(el, sending || readOnly || !ready);
  btn.classList.toggle('sending', sending);
  btn.setAttribute('aria-busy', sending ? 'true' : 'false');
  const spin = btn.querySelector('[data-cc-send-spin]');
  if (spin) spin.hidden = !sending;
  if (readOnly || !ready) {
    btn.disabled = true;
    btn.title = readOnly ? tr('已归档（只读）')
      : (btn.getAttribute('data-ready-reason') || tr('对话功能未就绪——无法发送'));
    return;
  }
  if (running) {
    btn.disabled = sending;
    btn.title = sending ? tr('停止请求发送中…') : tr('停止');
    return;
  }
  btn.disabled = sending || !hasMessage;
  btn.title = sending ? tr('发送中…') : (!hasMessage ? tr('请输入内容后发送') : tr('发送'));
};

/** 状态面（顶条 chips + 实际行 + composer 形态随态换 C-01/C-03）。 */
export function paintState(el) {
  const slot = el.querySelector('[data-cc-state]');
  if (slot) slot.innerHTML = stateChipsHtml(CHAT.state);
  const live = el.querySelector('[data-cc-live]');
  const st = CHAT.state;
  if (st && st.running === true) {
    const html = liveRowHtml(st);
    if (live) { live.innerHTML = html; }
    else {
      const box = streamEl(el);
      if (box) {
        const col = box.querySelector('[data-cc-col]');
        (col || box).insertAdjacentHTML('afterbegin', '<div data-cc-live>' + html + '</div>');
      }
    }
  } else if (live) {
    live.remove();
  }
  // composer 按钮随态换（发送↔停止——焦点保真：只动按钮；placeholder 恒一，注入机制静默）
  const btn = el.querySelector('[data-cc-send]');
  const running = !!(st && st.running === true);
  if (btn && running !== (btn.dataset.mode === 'steer')) {
    btn.dataset.mode = running ? 'steer' : 'queue';
    btn.title = running ? tr('停止') : tr('发送');
    const ico = btn.querySelector('.chat-send-ico');
    if (ico) ico.textContent = running ? '■' : '↑';
    // #9 P1-7：停止形态随态切（可见文字，不只 title）。
    const word = btn.querySelector('[data-cc-send-word]');
    if (word) { word.textContent = tr('停止'); word.hidden = !running; }
    btn.classList.toggle('stop', running);
  }
  // issue #67 ③：只读态覆盖发送按钮（禁用 + 已归档注记），进行中保持原形态。
  if (btn && CHAT.readOnly) { btn.disabled = true; btn.title = tr('已归档（只读）'); }
  syncSendState(el);
}

export async function refreshState(el, f) {
  if (!CHAT.sessionId) { CHAT.state = null; paintState(el); return; }
  const sid = CHAT.sessionId;
  const api = CHAT.ctx?.api;
  const [r, mode] = await Promise.all([
    f.state(sid),
    typeof api?.request === 'function'
      ? Promise.resolve().then(() => api.request('v1/sessions/' + encodeURIComponent(sid) + '/chat-mode')).catch(() => null)
      : null,
  ]);
  if (CHAT.sessionId !== sid || r.status !== 200 || !r.data || typeof r.data !== 'object') return;
  CHAT.state = { ...r.data, ...(mode?.ok ? mode.data : {}) };
  if (r.data.source) applySessionSource(el, r.data.source);
  // 归档态双源：清单终态行（applySessionLife）之外，state 面显式终态亦切只读
  // （只置真不置假——清单已在册的归档态不被 state 面缺失覆盖）。
  if (isArchived(r.data)) setReadOnly(el, true);
  try {
    window.__CC_CHAT_STATE__ = CHAT.state; // session-stages 三段进度消费面
    repaintSessionStages(el);
    paintStageTabs(el); // #68 ①：running 变化即点亮/熄灭阶段 tab
    if (CHAT.sessionId) void mountDocEdits(el, null, CHAT.sessionId); // 新留痕随转录刷新现读
  } catch { /* 右栏缺席不阻塞主链路 */ }
  paintState(el);
  paintTarget(el);
}

export function mergeTranscriptRead(sessionId, previous, response) {
  const incoming = Array.isArray(response?.events) ? response.events : [];
  const since = response?.transcriptSince;
  const seq = response?.sessionSeq;
  if (!Number.isSafeInteger(since) || !Number.isSafeInteger(seq) || since < 0 || seq < since) {
    return { incoming, events: incoming, cache: null };
  }
  const append = since > 0 && previous?.sessionId === sessionId && since === previous.seq;
  if (append && incoming.length === 0) return { incoming, events: previous.events, cache: previous };
  const events = append ? previous.events.concat(incoming) : incoming;
  return { incoming, events, cache: { sessionId, seq, events } };
}

// An old message or a different request with identical text is not a receipt.
export function reconcileChatReceipts(el, sid, incoming) {
  if (sid !== CHAT.sessionId) return;
  for (const event of incoming) {
    if (event?.type !== 'user/message') continue;
    const id = event.data?.requestId;
    const body = (Array.isArray(event.data?.content) ? event.data.content : []).filter((b) => b?.type === 'text').map((b) => b.text).join('\n');
    const matches = (p) => p.sid === sid && (id ? p.requestId === id
      : !p.upload && Number(event.seq) > p.afterSeq && p.text === body);
    const pending = CHAT.pending.find(matches);
    if (pending) {
      pending.received = true;
      CHAT.pending = CHAT.pending.filter((p) => p !== pending);
      continue;
    }
    const failed = CHAT.failed?.find((p) => p.uncertain && matches(p));
    if (!failed) continue;
    CHAT.failed = CHAT.failed.filter((p) => p !== failed);
    const ta = el.querySelector('[data-cc-text]');
    if (ta && failed.restored && ta.value === failed.text) { ta.value = ''; autoGrow(ta); }
    const note = el.querySelector('[data-cc-note]');
    if (note && note.textContent === failed.note) note.textContent = tr('已送达，处理结果请查看会话。');
    syncSendState(el);
  }
}

export async function refreshTranscript(el, f) {
  const box = streamEl(el);
  if (!box) return;
  if (!CHAT.sessionId) {
    box.innerHTML = '<div class="chat-col" data-cc-col>' + emptyStateHtml() + '</div>';
    return;
  }
  const sid = CHAT.sessionId;
  const previous = CHAT.transcriptCache?.sessionId === sid ? CHAT.transcriptCache : null;
  const request = ++CHAT.transcriptRequest;
  const read = typeof f.transcriptSince === 'function'
    ? loadRace(f.transcriptSince(sid, previous?.seq || 0))
    : loadRace(f.transcript(CHAT.sessionId, 80));
  const r = await read.catch((e) => {
    if (CHAT.sessionId !== sid || request !== CHAT.transcriptRequest) return { status: 0 };
    // #9 P0-2：转录读面挂死=显式超时词 + 重试出口，不再永久卡「转录现读中…」。
    box.innerHTML = '<div class="chat-col" data-cc-col><div class="chat-empty">' +
      loadRetryHtml(tr('转录现读超时或失败——') +
        (isLoadTimeout(e) ? tr('读面 ') + LOAD_TIMEOUT_MS / 1000 + tr(' 秒无回执') : String((e && e.message) || e)), 'transcript') +
      '</div></div>';
    const btn = box.querySelector('[data-cc-retry="transcript"]');
    if (btn) btn.addEventListener('click', () => { btn.disabled = true; void refreshTranscript(el, f); });
    return { status: 0, data: {} };
  });
  if (CHAT.sessionId !== sid || request !== CHAT.transcriptRequest) return;
  if (r.status !== 200) {
    box.innerHTML = '<div class="chat-col" data-cc-col><div class="chat-empty"><div class="chat-empty-sub">' +
      esc(tr('转录暂不可读（') + String(r.status) + (r.data && r.data.error ? ' · ' + String(r.data.error) : '') + tr('）。')) +
      '</div></div></div>';
    CHAT.lastSeq = 0; CHAT.painted = new Set();
    return;
  }
  const { incoming, events, cache } = mergeTranscriptRead(sid, previous, r.data);
  CHAT.transcriptCache = cache;
  if (r.data?.state?.workflowAuthoring !== undefined) {
    CHAT.state = { ...CHAT.state, workflowAuthoring: r.data.state.workflowAuthoring };
  }
  reconcileChatReceipts(el, sid, incoming);
  const nodes = mapTranscript(events);
  CHAT.lastNodes = nodes; // B1 引用抽取源随转录更新
  // #68 ④：真记录里出现「确认修改」才切确认视图（按 seq 销账，轮询不重入）
  if (detectApplyIntent(nodes)) void openApplyView(el, CHAT.ctx, null);
  // 未读 highwater：清单侧已见尾 seq（当前会话实时更新）
  const lastEvSeq = events.reduce((m, e) => Math.max(m, Number(e && e.seq) || 0), 0);
  if (lastEvSeq) CHAT.seenSeq.set(CHAT.sessionId, Math.max(CHAT.seenSeq.get(CHAT.sessionId) || 0, lastEvSeq));
  applyIncremental(el, nodes);
  refreshState(el, f);
  // #235：转录到账后已能取到最后一条 user 文本——带 q 再拉一次上下文候选（本函数不反向触发转录）。
  void refreshCtxChunks(el);
  maybeAutoLand(el); // #232：意图预绑 auto——本轮正常结束（turn/end）后落一次草稿
}
/* ---------- 发送与停止（C-01/C-02/C-05） ---------- */

export async function doSend(el, f, textOverride, retryUpload) {
  // issue #67 ③：已归档会话只读——发送通路硬闸（即便 composer 被强行启用也不落投）。
  if (CHAT.readOnly) {
    const n = el.querySelector('[data-cc-note]');
    if (n) n.textContent = tr('已归档会话不可续聊（只读）');
    return;
  }
  if (!f || typeof f.send !== 'function') {
    // #256：宿主未连接/发送面缺席——显式禁用+原因，不返回「成功」也不静默。
    markChatNotReady(el, tr('对话功能未就绪——宿主未连接（发送面缺席）'));
    return;
  }
  if (CHAT.sending) return; // #234 发送中重入防护（按钮已 loading）
  const ta = el.querySelector('[data-cc-text]');
  const note = el.querySelector('[data-cc-note]');
  const text = String(textOverride != null ? textOverride : (ta ? ta.value : '')).trim();
  const upload = typeof f.sendFiles === 'function'
    ? (textOverride == null ? attachmentSubmission(el, text) : retryUpload)
    : null;
  if (!text && !upload) {
    if (note) note.textContent = tr('请输入内容后再发送。');
    syncSendState(el);
    return;
  }
  if (!upload && isApplyCommand(text) && await applyCommand(el, CHAT, ta, note)) {
    syncSendState(el);
    return;
  }
  const destination = CHAT.target;
  const afterSeq = (CHAT.lastNodes || []).reduce((max, node) => Math.max(max, Number(node.seq) || 0),
    CHAT.transcriptCache?.sessionId === CHAT.sessionId ? CHAT.transcriptCache.seq : 0);
  const requestId = upload?.key || ('cc-' + Date.now().toString(36) + '-' + Math.random().toString(36).slice(2, 8));
  /* #232：未绑定目标时按意图预绑（创建/修改 <Kind>）——只预绑不阻塞发送；auto 在首条
   * 助手回复后定稿成草稿。已有绑定=尊重用户选择，不覆盖。 */
  const guessed = !upload && !CHAT.target && !CHAT.state?.workflowAuthoring ? targetFromText(text) : null;
  // #234：失败=会话内可见系统消息（原因含 HTTP 状态/错误词）+ toast。
  // #509：composer 已在入账时乐观清空——失败即回填草稿（dsh restore 等价），可编辑后重试。
  const fail = (reason, uncertain = false) => {
    const errText = String(reason || tr('网络'));
    const failed = failPending(requestId, errText, uncertain);
    applyIncremental(el, []);
    if (ta && !String(ta.value || '').trim()) { ta.value = text; autoGrow(ta); failed.restored = true; }
    if (note) note.textContent = tr('发送失败（') + errText + tr('）——草稿已回填，可重试。');
    failed.note = note?.textContent;
    try {
      toast(esc(tr('发送失败（') + errText + tr('）——草稿已保留')), 'error');
    } catch { /* 无 toast 宿主（node 测试）不阻断失败账 */ }
  };
  CHAT.sending = true;
  if (note) note.textContent = tr('发送中…');
  syncSendState(el);
  try {
    if (!CHAT.sessionId) {
      let cr;
      try { cr = await f.create(); } catch (e) { cr = { status: 0, data: { error: String((e && e.message) || e) } }; }
      if (!(cr && cr.status === 200 && cr.data && cr.data.sessionId)) {
        fail(String((cr && cr.status) || '') + (cr && cr.data && cr.data.error ? ' · ' + String(cr.data.error) : ''));
        return;
      }
      CHAT.sessionId = String(cr.data.sessionId);
      refreshSessions(el, f);
      ensureCtxBar(el, CHAT.sessionId);
      refreshCtxChunks(el);
      void hydrateTarget(el, f).then(() => { if (guessed) void bindTarget(el, f, guessed); });
    } else if (guessed) {
      void bindTarget(el, f, guessed);
    }
    const sid = CHAT.sessionId;
    const mode = modeForState(CHAT.state); // C-01：running→steer，否则 queue
    CHAT.pending.push({ text, requestId, at: Date.now(), sid, afterSeq, ...(upload ? { upload } : {}) });
    const pending = CHAT.pending.at(-1);
    applyIncremental(el, []);
    // #509 echo-first（dsh 契约）：pending 行已即时展示，composer 此刻即乐观清空——
    // 不再等 HTTP 返回（慢轮次会让草稿残留整轮）。失败路径由 fail 回填。
    if (ta && String(ta.value || '').trim() === text) { ta.value = ''; autoGrow(ta); }
    let r;
    try {
      r = upload ? await f.sendFiles(sid, text, upload.files, upload.key)
        : await f.send(sid, text, mode, requestId);
    } catch (e) {
      r = { status: 0, data: { error: String((e && e.message) || e) } };
    }
    if (CHAT.sessionId !== sid) return;
    if (!(r && r.status === 200)) {
      const uncertain = !r?.status || [502, 503, 504].includes(r.status);
      if (uncertain && pending.received) {
        if (note) note.textContent = tr('已送达，处理结果请查看会话。');
        return;
      }
      fail(String((r && r.status) || '') + (r && r.data && r.data.error ? ' · ' + String(r.data.error) : ''), uncertain);
      return;
    }
    if (upload) lockAttachmentComposer(el, true, upload);
    if (r.data?.channel === 'workflow-authoring') {
      CHAT.destinationTurn = null;
      if (CHAT.target?.auto) CHAT.target = null;
      await refreshState(el, f);
    } else if (!upload && destination && destination === CHAT.target) {
      CHAT.destinationTurn = { text, afterSeq };
    }
    // #509：清空已前移到入账时（乐观），此处只留成功反馈。
    if (note) note.textContent = r.data?.warning || tr('已发送。');
    setTimeout(() => refreshTranscript(el, f), 900);
    setTimeout(() => refreshTranscript(el, f), 3000);
  } finally {
    CHAT.sending = false;
    syncSendState(el);
  }
}

/** 失败标注（C-05 行内重试）：按 requestId 销账→标记 error。 */
export function failPending(requestId, errText, uncertain = false) {
  const p = CHAT.pending.find((x) => x.requestId === requestId);
  if (p) CHAT.pending = CHAT.pending.filter((x) => x !== p);
  CHAT.failed = CHAT.failed || [];
  const failed = { ...p, text: p?.text || '', requestId, error: errText || '0', uncertain };
  CHAT.failed.push(failed);
  return failed;
}

/** 重试绑定（事件委托——失败行 data-cc-retry）。 */
export function bindRetry(el, f) {
  el.addEventListener('click', (ev) => {
    const btn = ev.target.closest('[data-cc-retry]');
    if (!btn) return;
    const requestId = String(btn.getAttribute('data-cc-retry') || '');
    const p = (CHAT.failed || []).find((x) => x.requestId === requestId);
    if (!p) return;
    CHAT.failed = (CHAT.failed || []).filter((x) => x !== p);
    doSend(el, f, p.text, p.upload);
  });
}


export async function doStop(el, f) {
  if (CHAT.readOnly) return; // issue #67 ③：归档只读，停止亦无意义
  const note = el.querySelector('[data-cc-note]');
  if (!CHAT.sessionId) return;
  if (typeof f.stop !== 'function') {
    if (note) note.textContent = tr('停止功能本版未接入。');
    return;
  }
  if (CHAT.sending) return;
  CHAT.sending = true;
  syncSendState(el);
  let r;
  try {
    r = await f.stop(CHAT.sessionId);
  } catch (e) {
    r = { status: 0, data: { error: String((e && e.message) || e) } };
  } finally {
    CHAT.sending = false;
    syncSendState(el);
  }
  if (r && r.status === 200) {
    if (note) note.textContent = tr('已请求停止——会话回到空闲后，对话记录中会显示已结束。');
  } else {
    if (note) note.textContent = tr('停止失败（') + String(r && r.status) + (r && r.data && r.data.error ? ' · ' + String(r.data.error) : '') + tr('）');
  }
  setTimeout(() => refreshState(el, f), 800);
}

/** textarea 自增长（1-8 行——C-08）。 */
export function autoGrow(ta) {
  if (!ta) return;
  ta.style.height = 'auto';
  const lh = 24; // 与 chat.css line-height 1.55×15px≈23.3 取整
  const max = lh * 8 + 8;
  ta.style.height = Math.min(ta.scrollHeight, max) + 'px';
}
