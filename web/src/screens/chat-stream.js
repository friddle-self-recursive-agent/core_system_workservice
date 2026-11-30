/* chat-stream.js —— 转录增量渲染 / 会话清单 / 状态面 / 发送与停止（C 批 + #67 + #68 消费面；
 * R-ENG-7 #84 零语义拆分）。依赖单向：state → stage/apply → dock → 本文件；不 import chat.js。
 * 所有函数体逐字保留 HEAD，仅补 export 关键字。 */

import { esc, trunc, relAge } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { FIO_HI, FIO_SUB, FIO_QUESTIONS, MORE_SAMPLES } from '../core/fio-intro.js';
import { sessionLabel, isArchived, sessionMetaHtml, sessionRowTitle, sessionSummary, sessionDeepLink } from '../core/session-lifecycle.js';
import { copyLinkBtn } from '../core/trace.js';
import { mapTranscript, nodeKey } from './chat-nodes.js';
import { nodeHtml } from './chat-views.js';
import { classifyMentions } from './chat-refs.js';
import { repaintSessionStages } from './session-stages.js';
import { detectApplyIntent, openApplyView, setChatView, mountDocEdits } from './chat-apply.js';
import { paintRefs, ensureDock, ensureCtxBar, refreshCtxChunks } from './chat-dock.js';
import { paintStageTabs, refreshStageTabs } from './chat-stage.js';
import { CHAT } from './chat-state.js';

/* ---------- 纯函数（chat-nodes.js v5 权威——顶部 import+export 已兼容旧测试锚） ---------- */

/** 增量分派（C-04）：nodeKey(seq+kind) 已渲染的不重出；返回真正的新节点尾片。
 * 全量分片词形（firstPaint=true 或 seq 回退）=整列重画（路由切换/重连兜底）。
 * nodeKey 权威在 chat-nodes.js（chat-views 依赖）——此处 re-export 兼容旧测试锚。 */
export function nextBatch(nodes, paintedKeys, firstPaint) {
  const rows = Array.isArray(nodes) ? nodes : [];
  if (firstPaint) return rows;
  const out = rows.filter((n) => !paintedKeys.has(nodeKey(n)));
  return out;
}

/** 发送模式判别（C-01）：state.running=true → steer（立即注入），否则 queue（排队落投）。
 * 纯函数——判别词形单点，测试锚 = 两分支词形。 */
export function modeForState(st) {
  return !!(st && st.running === true) ? 'steer' : 'queue';
}

/** 会话行分组键（C-06）：today / earlier 两词形（宿主 updatedAt 毫秒）。 */
export function dayGroupOf(updatedAt, nowMs) {
  const t = Number(updatedAt) || 0;
  if (!t) return 'earlier';
  const now = Number(nowMs) || Date.now();
  const startOf = new Date(now); startOf.setHours(0, 0, 0, 0);
  return (now - t) < 24 * 3600 * 1000 && startOf.getTime() <= t ? 'today' : 'earlier';
}
/* ---------- 渲染（nodeHtml v5 权威=chat-views.js——import 已在文件头） ---------- */

/** 待达回声 → 渲染节点（无 seq——气泡恒显示，入账即摘）。 */
export function pendingNodes() {
  return CHAT.pending.map((p) => ({ kind: 'user', seq: Number.MAX_SAFE_INTEGER, text: p.text, pending: true, requestId: p.requestId }));
}

/** 活体行（C-03）：running + currentTool → 「正在调用 X…（已 N 秒）」；queueDepth chip。 */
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

export function stateChipsHtml(st) {
  if (!st) return '';
  const running = st.running === true;
  const chips = [running ? chip(tr('运行中'), 'acc') : chip(tr('空闲'), 'mute')];
  const qd = Number(st.queueDepth) || 0;
  if (qd) chips.push(chip(tr('排队 {n}').replace('{n}', String(qd)), 'llm'));
  return chips.join(' ');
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
 * 进行中仍 today/earlier 分组；归档行汇总为折叠「历史会话（N）」，默认不展开。 */
export function sessionsHtml(items, cur, seenSeq) {
  const rows = (Array.isArray(items) ? items : []).filter((s) => s && s.sessionId);
  if (!rows.length) return '<div class="chat-sess-day">' + esc(tr('会话清单为空——点「新会话」由宿主建档。')) + '</div>';
  const active = rows.filter((s) => !isArchived(s));
  const archived = rows.filter(isArchived);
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
      esc(tr('历史会话（{n}）').replace('{n}', String(archived.length))) + '</summary>' +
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
 * 返回 {appended, jumpVisible}——测试锚与浮标词形共用。 */
export function applyIncremental(el, nodes) {
  const box = streamEl(el);
  if (!box) return { appended: 0, jumpVisible: false };
  // 列容器（居中 800px 列——活体行/浮标同列）
  let col = box.querySelector('[data-cc-col]');
  if (!col) {
    box.innerHTML = '<div class="chat-col" data-cc-col></div>';
    col = box.querySelector('[data-cc-col]');
  }
  const wasBottom = nearBottom(box);
  const fresh = nextBatch(nodes, CHAT.painted, CHAT.lastSeq === 0);
  if (CHAT.lastSeq === 0 && !CHAT.painted.size) {
    col.innerHTML = ''; // 首绘清骨架
  }
  /* R-UX-11 §3 同因聚合（D8 运行命令刷屏根修）：连续成功工具行折叠为
   * 「N 步工具执行」一条（点开看逐条成员）；异常行（error/running/stopped）不折叠。 */
  for (const g of groupToolRuns(fresh)) {
    if (g.aggregate && g.items.length > 1) {
      for (const n of g.items) CHAT.painted.add(nodeKey(n));
      const maxSeq = Math.max(...g.items.map((n) => Number(n.seq) || 0));
      if (maxSeq && maxSeq !== Number.MAX_SAFE_INTEGER && maxSeq > CHAT.lastSeq) CHAT.lastSeq = maxSeq;
      col.insertAdjacentHTML('beforeend', toolRunGroupHtml(g));
    } else {
      for (const n of g.items) {
        CHAT.painted.add(nodeKey(n));
        if (Number(n.seq) && Number(n.seq) !== Number.MAX_SAFE_INTEGER && Number(n.seq) > CHAT.lastSeq) CHAT.lastSeq = Number(n.seq);
        col.insertAdjacentHTML('beforeend', nodeHtml(n, null));
      }
    }
  }
  classifyMentions(col); // B3 联动：内联 code 路径词形 → 可点提及 chip
  paintRefs(el); // B2 引用条随转录刷新
  // 待达回声区（无 seq——按 requestId 键渲染在尾）
  const pendBox = box.querySelector('[data-cc-pend]');
  const pendHtml = pendingNodes().map((n) => nodeHtml(n, null)).join('');
  if (pendHtml) {
    if (!pendBox) {
      col.insertAdjacentHTML('beforeend', '<div data-cc-pend>' + pendHtml + '</div>');
    } else {
      pendBox.innerHTML = pendHtml;
    }
  } else if (pendBox) {
    pendBox.remove();
  }
  // 空态（零节点且零回声）
  const empty = box.querySelector('[data-cc-empty]');
  const isEmpty = !nodes.length && !CHAT.pending.length;
  if (isEmpty && !empty) col.insertAdjacentHTML('afterbegin', emptyStateHtml());
  else if (!isEmpty && empty) empty.remove();
  // 滚动锚：贴底跟随；上翻=浮标计数
  const jump = el.querySelector('[data-cc-jump]');
  if (wasBottom) {
    followBottom(box);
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
 * 当前会话若在册且终态 → composer 切只读禁用态。清单读失败=保持现状，不冒充归档。 */
export function applySessionLife(el, items) {
  const list = Array.isArray(items) ? items : [];
  const cur = list.find((s) => String(s && s.sessionId) === CHAT.sessionId) || null;
  const meta = el.querySelector('[data-cc-meta]');
  if (meta) meta.innerHTML = sessionMetaHtml(cur);
  setReadOnly(el, isArchived(cur));
}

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
}

export async function refreshSessions(el, f) {
  const box = el.querySelector('[data-cc-sessions]');
  if (!box) return;
  const r = await f.sessions();
  if (r.status === 200) {
    const items = r.data && r.data.items;
    box.innerHTML = sessionsHtml(items, CHAT.sessionId, CHAT.seenSeq);
    applySessionLife(el, items);
  } else {
    box.innerHTML = '<div class="chat-sess-day">' + esc(tr('会话清单暂不可读（') + String(r.status) + tr('）——不冒充空。')) + '</div>';
  }
  box.querySelectorAll('[data-sess-pick]').forEach((row) => {
    row.addEventListener('click', () => {
      pickSession(el, f, String(row.getAttribute('data-sess-pick') || ''), row.getAttribute('data-archived') === '1');
    });
  });
  // #124：行尾「深链」复制锚——得不阻断选会话（stopPropagation）；剪贴板缺席=静默，不冒充成功。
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
  CHAT.readOnly = archived === true; // 先按点击行词形切态；refreshSessions 清单到账后权威复核
  CHAT.lastSeq = 0;
  CHAT.painted = new Set();
  CHAT.lastNodes = [];
  CHAT.refsChunks = [];
  CHAT.state = null;
  // #68：换会话=资源 tab 与确认视图归零（不把上一场的引用带进新会话）
  CHAT.dockTabs = []; CHAT.dockActive = ''; CHAT.stageTab = 1; CHAT.stageWritebacks = [];
  CHAT.apply = null; CHAT.applySeq = 0; setChatView(el, 'chat');
  setReadOnly(el, CHAT.readOnly);
  ensureDock(el, true);
  refreshSessions(el, f);
  refreshTranscript(el, f);
  ensureCtxBar(el, id);
  refreshCtxChunks(el); // B4 chunks 同源懒拉
  void refreshStageTabs(el, (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__) || null);
}

/** 状态面（顶条 chips + 活体行 + composer 词形随态换 C-01/C-03）。 */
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
    btn.classList.toggle('stop', running);
  }
  // issue #67 ③：只读态覆盖发送按钮（禁用 + 已归档注记），进行中保持原词形。
  if (btn && CHAT.readOnly) { btn.disabled = true; btn.title = tr('已归档（只读）'); }
}

export async function refreshState(el, f) {
  if (!CHAT.sessionId) { CHAT.state = null; paintState(el); return; }
  const r = await f.state(CHAT.sessionId);
  if (r.status !== 200 || !r.data || typeof r.data !== 'object') { return; }
  CHAT.state = r.data;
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
}

export async function refreshTranscript(el, f) {
  const box = streamEl(el);
  if (!box) return;
  if (!CHAT.sessionId) {
    box.innerHTML = '<div class="chat-col" data-cc-col>' + emptyStateHtml() + '</div>';
    return;
  }
  const r = await f.transcript(CHAT.sessionId, 80);
  if (r.status !== 200) {
    box.innerHTML = '<div class="chat-col" data-cc-col><div class="chat-empty"><div class="chat-empty-sub">' +
      esc(tr('转录暂不可读（') + String(r.status) + (r.data && r.data.error ? ' · ' + String(r.data.error) : '') + tr('）——不冒充空。')) +
      '</div></div></div>';
    CHAT.lastSeq = 0; CHAT.painted = new Set();
    return;
  }
  const events = (r.data && Array.isArray(r.data.events)) ? r.data.events : [];
  // C-05 销账：requestId 主匹配 + 同文兜底（重发同文不错销）
  if (CHAT.pending.length) {
    const byReq = new Set(events.map((e) => String((e && e.data && e.data.requestId) || '')));
    const texts = new Set(events.filter((e) => e && e.type === 'user/message').map((e) => String(((e.data && e.data.content) || []).filter((b) => b && b.type === 'text').map((b) => b.text).join('\n'))));
    CHAT.pending = CHAT.pending.filter((p) => !(p.requestId && byReq.has(p.requestId)) && !texts.has(p.text));
  }
  const nodes = mapTranscript(events);
  CHAT.lastNodes = nodes; // B1 引用抽取源随转录更新
  // #68 ④：真记录里出现「确认修改」才切确认视图（按 seq 销账，轮询不重入）
  if (detectApplyIntent(nodes)) void openApplyView(el, CHAT.ctx, null);
  // 未读 highwater：清单侧已见尾 seq（当前会话实时更新）
  const lastEvSeq = events.reduce((m, e) => Math.max(m, Number(e && e.seq) || 0), 0);
  if (lastEvSeq) CHAT.seenSeq.set(CHAT.sessionId, Math.max(CHAT.seenSeq.get(CHAT.sessionId) || 0, lastEvSeq));
  applyIncremental(el, nodes);
  refreshState(el, f);
}
/* ---------- 发送与停止（C-01/C-02/C-05） ---------- */

export async function doSend(el, f, textOverride) {
  // issue #67 ③：已归档会话只读——发送通路硬闸（即便 composer 被强行启用也不落投）。
  if (CHAT.readOnly) {
    const n = el.querySelector('[data-cc-note]');
    if (n) n.textContent = tr('已归档会话不可续聊（只读）');
    return;
  }
  const ta = el.querySelector('[data-cc-text]');
  const text = String(textOverride != null ? textOverride : (ta ? ta.value : '')).trim();
  if (!text) return;
  if (!CHAT.sessionId) {
    const cr = await f.create();
    if (cr.status === 200 && cr.data && cr.data.sessionId) {
      CHAT.sessionId = String(cr.data.sessionId);
      refreshSessions(el, f);
      ensureCtxBar(el, CHAT.sessionId);
      refreshCtxChunks(el);
    } else {
      const note = el.querySelector('[data-cc-note]');
      if (note) note.textContent = tr('新会话失败（') + String(cr.status) + tr('）');
      return;
    }
  }
  if (ta && textOverride == null) ta.value = '';
  autoGrow(ta);
  const mode = modeForState(CHAT.state); // C-01：running→steer，否则 queue
  const requestId = 'cc-' + Date.now().toString(36) + '-' + Math.random().toString(36).slice(2, 8);
  CHAT.pending.push({ text, requestId, at: Date.now() });
  applyIncremental(el, []);
  let r;
  try {
    r = await (mode === 'steer' && typeof f.send === 'function'
      ? f.send(CHAT.sessionId, text, 'steer')
      : f.send(CHAT.sessionId, text));
  } catch (e) {
    r = { status: 0, data: { error: String((e && e.message) || e) } };
  }
  if (!(r && r.status === 200)) {
    failPending(requestId, String(r && r.status) + (r && r.data && r.data.error ? ' · ' + String(r.data.error) : ''));
    applyIncremental(el, []);
  }
  setTimeout(() => refreshTranscript(el, f), 900);
  setTimeout(() => refreshTranscript(el, f), 3000);
}

/** 失败标注（C-05 行内重试）：按 requestId 销账→标记 error。 */
export function failPending(requestId, errText) {
  const p = CHAT.pending.find((x) => x.requestId === requestId);
  if (p) CHAT.pending = CHAT.pending.filter((x) => x !== p);
  CHAT.failed = CHAT.failed || [];
  CHAT.failed.push({ text: p ? p.text : '', requestId, error: errText || '0' });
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
    doSend(el, f, p.text);
  });
}

/** 图片附加（2026-11-27）：选中/粘贴 → f.uploadImage → 把 ![image](url) 追加到 composer。
 * 不拦 doSend —— 图片作为 markdown 文本随原发送流程走（agent prompt 契约不变）。 */
export function bindImageUpload(el, f) {
  if (!f || typeof f.uploadImage !== 'function') return;
  const input = el.querySelector('[data-cc-img]');
  const previews = el.querySelector('[data-cc-img-previews]');
  const ta = el.querySelector('[data-cc-text]');
  if (!input || !ta) return;
  const note = (msg) => { const n = el.querySelector('[data-cc-note]'); if (n) n.textContent = msg; };
  const uploadOne = async (file) => {
    if (!file || !String(file.type || '').startsWith('image/')) return;
    if (file.size > (8 << 20)) { note(tr('图片超过 8MB 上限')); return; }
    note(tr('图片上传中…'));
    try {
      const url = await f.uploadImage(file);
      const tag = '![image](' + url + ')';
      ta.value = ta.value.trimEnd() + (ta.value.trimEnd() ? '\n' : '') + tag;
      autoGrow(ta);
      note(tr('图片已附加（随消息发送）'));
      if (previews) {
        const img = document.createElement('img');
        img.src = url; img.alt = 'preview';
        img.style.cssText = 'width:44px;height:44px;object-fit:cover;border-radius:6px;margin-left:6px';
        previews.appendChild(img);
      }
    } catch (e) { note(tr('图片上传失败（') + String((e && e.message) || e) + tr('）')); }
  };
  input.addEventListener('change', () => {
    Array.from(input.files || []).forEach(uploadOne);
    input.value = '';
  });
  ta.addEventListener('paste', (ev) => {
    const items = Array.from((ev.clipboardData && ev.clipboardData.items) || []);
    const hit = items.find((it) => String(it.type || '').startsWith('image/'));
    if (!hit) return;
    const file = hit.getAsFile();
    if (file) { ev.preventDefault(); uploadOne(file); }
  });
  if (previews) previews.addEventListener('click', (ev) => {
    const img = ev.target.closest('img');
    if (!img) return;
    const src = img.getAttribute('src') || '';
    ta.value = ta.value.split('\n').filter((ln) => ln.trim() !== '![image](' + src + ')').join('\n');
    autoGrow(ta);
    img.remove();
  });
}

export async function doStop(el, f) {
  if (CHAT.readOnly) return; // issue #67 ③：归档只读，停止亦无意义
  const note = el.querySelector('[data-cc-note]');
  if (!CHAT.sessionId) return;
  if (typeof f.stop !== 'function') {
    if (note) note.textContent = tr('停止通路未注入（chatfaces.js.stop 缺席）——显式缺席，不冒充。');
    return;
  }
  let r;
  try {
    r = await f.stop(CHAT.sessionId);
  } catch (e) {
    r = { status: 0, data: { error: String((e && e.message) || e) } };
  }
  if (r && r.status === 200) {
    if (note) note.textContent = tr('已请求停止——会话回到空闲后，对话记录中会显示已停止。');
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
