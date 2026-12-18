import { takeOpeningDraft } from './home-opening.js';
import { composerButton } from '../ui/kit.js';
/* Chat Session and Workflow Agent Session lists share a route. Session details use /session/:id. */

import { approveDesign } from './design-apply-policy.js';
import { esc, trunc, relAge } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr, getLocale } from '../core/i18n.js';
import { openProviderDrawer } from './workflow-config.js';
import { isUuid, isArchived, sessionRowTitle, sessionSummary, sessionListRows, pruneDeadSessions } from '../core/session-lifecycle.js';
import { workspaceAction } from './chat-workspace-action.js';
import { sessBacklinksHtml } from './chat-links.js';
import { openActiveChatRules, openChatReview, openChatSecretInput, startChatVisualCheck } from './chat-session-actions.js';
import { loadRace, loadRetryHtml, isLoadTimeout, LOAD_TIMEOUT_MS } from '../core/load-guard.js';
import { paintTarget, hydrateTarget, openTargetPicker } from './chat-target.js';
export { sessBacklinksHtml } from './chat-links.js';
import { mountRefs, refTarget } from './chat-refs.js';
import { toast } from './modal.js';
import { chatModeDesignButtonHtml, openChatModeDesign } from './chat-mode-design.js';
import { copyLinkBtn } from '../core/trace.js';
import { faces, CHAT, LAST, isBuiltinSession } from './chat-state.js';
import { hasHostFaces } from '../core/core-faces.js';
import { listPagerHtml, listRoute, listStateOf } from '../core/paged-list.js';
import {
  dockRailHtml, paintDock, ensureDock, ensureCtxBar, refreshCtxChunks, openResourceDrawer,
} from './chat-dock.js';
import { openRefDetail } from './ref-detail.js';
import { paintStageTabs, refreshStageTabs } from './chat-stage.js';
import { stageComposerOf } from './session-stages.js';
import {
  editTargetFromWindow, stagedEditTargetOf, editPaneButtonsHtml, wireEditPanes, terminalButtonHtml, wireTerminalJump,
  installPromptFromSession, prefillInstallPrompt, setChatView, applySchemeValues, loadEditDoc, paintApply, openSchemeModal, openApplyView,
} from './chat-apply.js';
import { refreshSessions, refreshTranscript, bindRetry, doSend, doStop, autoGrow, syncSendState, probeChatReady } from './chat-stream.js';
import { mountRawSessionList } from './session-log-list.js';
import { bindMessageFiles, fileComposerHtml, mountFileComposer } from './chat-files.js';

/* ---- 原导出面原样保留（main.js / events.js / 既有测试仍从本文件 import） ---- */
export { blocksOf, mapTranscript, nodeKey } from './chat-nodes.js';
export { nextBatch, modeForState, dayGroupOf } from './chat-stream.js';
export { RESOURCE_TAB_KEY, dockKeyOf, dockLabelOf, dockTabsHtml, resourceListHtml, dockBodyHtml } from './chat-dock.js';
export { stageTabModel, stageTabsHtml } from './chat-stage.js';
export {
  editTargetOf, editTargetFromWindow, editDocBodyHtml, schemePathOf, applyModelOf, schemeFieldsOf,
  applySchemeValues, schemeDiffHtml, applyViewHtml, normalizeDocEdits, docEditsHtml, mountDocEdits,
  detectApplyIntent,
} from './chat-apply.js';
export { liveRowHtml, emptyStateHtml, sessionRowHtml, sessionsHtml, applyIncremental } from './chat-stream.js';
/** listAgentOf：list 路由的 agent 过滤词（#/chatlist/:agent → agent；其它路由/缺参=空串）。
 * 纯函数——route 真源是 router 给 ctx.route（不是 hash 硬解析），node 直测。 */
export function listAgentOf(route, params) {
  if (String(route == null ? '' : route) !== 'chatlist') return '';
  const a = params && params.agent;
  return a == null ? '' : String(a);
}
/** filterByAgent：按 agent 过滤会话清单（#/chatlist/:agent）。
 * 数据面无 agent 字段时**不过滤也不谎报**（scoped=false，页面照常列全部）——
 * 宁可显示全部，也不给一张假空清单。 */
export function filterByAgent(items, agent) {
  const list = Array.isArray(items) ? items : [];
  const a = String(agent == null ? '' : agent).trim();
  if (!a) return { items: list, scoped: false };
  const field = (s) => String((s && (s.agent || s.agentName || s.rootAgent)) || '');
  const scoped = list.some((s) => field(s));
  if (!scoped) return { items: list, scoped: false };
  return { items: list.filter((s) => field(s) === a), scoped: true };
}
/** 会话条目点击深链：#/session/:id（id 整段编码——与 sessionDeepLink 同形态）。 */
export function sessionOpenRoute(id) {
  const v = String(id == null ? '' : id).trim();
  return v ? 'session/' + encodeURIComponent(v) : '';
}

/** list 条目行（#207）：状态点+名+最后一条摘要+相对时间+运行徽标。
 * 数据源与旧侧栏完全同源（faces.sessions → sessionRowTitle/sessionSummary），
 * 零新数据面；无 id=跳过。
 * #234：行右上角加「复制链接」纯图标（⧉，规范同 #221）；行容器改 div
 * （button 内不能再嵌 button；键盘 Enter/Space 仍可打开）。 */
export function sessionListRowHtml(s, cur) {
  const id = String((s && s.sessionId) || '');
  if (!id) return '';
  const archived = isArchived(s);
  const live = s.running === true;
  const title = sessionRowTitle(s);
  const summary = sessionSummary(s);
  return '<div class="chat-li' + (id === cur ? ' active' : '') +
    (archived ? ' archived' : '') + '" data-cc-sess-open="' + esc(id) +
    '" role="link" tabindex="0" title="' + esc(tr('打开会话')) + '">' +
    '<span class="chat-dot' + (live ? ' live' : '') + '"></span>' +
    '<span class="chat-li-main">' +
    '<span class="chat-li-title" title="' + esc(title) + '">' + esc(title) + '</span>' +
    (summary ? '<span class="chat-li-sum">' + esc(trunc(summary, 80)) + '</span>' : '') +
    '</span>' +
    '<span class="chat-li-side">' +
    (archived ? chip(tr('已归档'), 'mute') : (live ? chip(tr('运行中'), 'ok') : '')) +
    (s.updatedAt ? '<span class="chat-li-time">' + esc(relAge(Number(s.updatedAt)) || '') + '</span>' : '') +
    '</span>' +
    copyLinkBtn('session/' + encodeURIComponent(id), '', 'btn btn-ghost sm copy-link chat-li-copy') +
    '</div>';
}

function sessionListTab(state) {
  if (state.tab === 'chat') return 'chat';
  return state.tab === 'workflow' || state.rawRun || state.rawNode || state.rawQ || state.rawCursor ? 'workflow' : 'chat';
}

export function chatListShellHtml(agent, q = '', state = {}) {
  const a = String(agent == null ? '' : agent).trim();
  const selected = sessionListTab(state);
  const workflow = selected === 'workflow';
  const path = a ? 'chatlist/' + encodeURIComponent(a) : 'chatlist';
  const tabs = [['chat', 'Chat Session'], ['workflow', 'Workflow Agent Session']].map(([tab, label]) =>
    '<a class="btn btn-chip sm' + (tab === selected ? ' active' : '') + '" href="#/' +
    esc(listRoute(path, { ...state, tab })) + '"' + (tab === selected ? ' aria-current="page"' : '') + '>' +
    esc(tr(label)) + '</a>').join('');
  const sub = a
    ? tr('{a} 的会话（点条目进详情）').replace('{a}', a)
    : tr('选择一个会话继续，或开一个新会话');
  return '<div class="chat-screen chat-list workspace-page">' +
    '<div class="chat-top">' +
    '<div class="chat-top-title"><h1 class="chat-h1">' + esc(tr('会话')) +
    (a ? '<span class="chat-h1-scope mono small faint"> · ' + esc(a) + '</span>' : '') + '</h1>' +
    '<div class="dh-sub">' + esc(sub) +
    (a ? ' <button type="button" class="btn btn-chip sm" data-go="chatlist">' + esc(tr('全部会话')) + '</button>' : '') +
    '</div></div>' +
    (workflow ? '' : '<form class="row gap" data-cc-list-search><input class="inp" name="q" value="' + esc(q) +
    '" placeholder="' + esc(tr('搜索会话')) + '" aria-label="' + esc(tr('搜索会话')) + '">' +
    '<button class="btn btn-chip sm" type="submit">' + esc(tr('搜索')) + '</button></form>' +
    '<div class="chat-top-actions"><a class="btn btn-chip sm" href="#/agent-design?tab=chat">' + esc(tr('Agent 设计')) + '</a>' +
    '<button class="btn btn-chip sm" data-cc-provider title="' + esc(tr('配置 OpenAIProvider（api-key 引用 / base 地址 / 模型分级）')) + '">Provider</button>' +
    '<button class="btn btn-primary sm" data-cc-new>' + esc(tr('新会话')) + '</button></div>') + '</div>' +
    '<nav class="chat-list-tabs" aria-label="' + esc(tr('会话类型')) + '" data-cc-list-tabs>' + tabs + '</nav>' +
    (workflow ? '<div class="chat-raw-sessions-slot" data-cc-raw-sessions></div>'
      : '<div class="chat-list-body" data-cc-list><div class="chat-list-loading small faint">' +
        esc(tr('会话现读中…')) + '</div></div>') + '</div>';
}

/** 会话 list 数据注水。 */
export async function paintSessionList(el, f, opts) {
  const box = el.querySelector('[data-cc-list]');
  if (!box) return;
  const hash = globalThis.location?.hash;
  const state = listStateOf(hash);
  const { q = '', cursor = '' } = state;
  const { agent, signal } = opts || {};
  const route = agent ? 'chatlist/' + encodeURIComponent(agent) : 'chatlist';
  const onPage = () => el.isConnected !== false && box.isConnected !== false && !signal?.aborted && hash === globalThis.location?.hash;
  if (!f || typeof f.sessions !== 'function') {
    box.innerHTML = '<div class="chat-list-empty"><div class="chat-empty-sub">' +
      esc(tr('对话功能尚未就绪——暂时无法读取会话。')) + '</div></div>';
    return;
  }
  const paged = typeof f.sessionsPage === 'function';
  const request = paged ? loadRace(f.sessionsPage({ q, cursor, agent }, signal)) : loadRace(f.sessions());
  const r = await request.catch((e) => {
    // #9 P0-2：读面挂死/异常=显式超时词 + 重试出口，不再永久卡「会话现读中…」。
    if (!onPage()) return null;
    box.innerHTML = loadRetryHtml(tr('会话现读超时或失败——') +
      (isLoadTimeout(e) ? tr('读面 ') + LOAD_TIMEOUT_MS / 1000 + tr(' 秒无回执') : String((e && e.message) || e)), 'list');
    const btn = box.querySelector('[data-cc-retry="list"]');
    if (btn) btn.addEventListener('click', () => { btn.disabled = true; void paintSessionList(el, f, opts); });
    return null;
  });
  if (!r || !onPage()) return;
  if (r.status !== 200) {
    box.innerHTML = '<div class="chat-list-empty"><div class="chat-empty-sub">' +
      esc(tr('会话暂不可读（') + String(r.status) + tr('）。')) + '</div></div>';
    return;
  }
  const rawItems = (r.data && Array.isArray(r.data.items)) ? r.data.items : [];
  const picked = filterByAgent(rawItems, agent); // #207 追补：agent 入口的过滤口径
  const candidates = paged || !q ? picked.items : picked.items.filter((s) =>
    [s.title, s.name, s.lastMessage, s.sessionId].some((v) => String(v || '').toLowerCase().includes(q.toLowerCase())));
  const offset = paged ? 0 : Number(/^local-(\d+)$/.exec(cursor)?.[1]) || 0;
  const items = paged ? candidates : candidates.slice(offset, offset + 20);
  // #206：存量死条目清理+无 id/agent 不可用/重复行与分组口径，收在 pruneDeadSessions/sessionListRows 单点
  const { active, archived } = sessionListRows(pruneDeadSessions(items, Date.now()));
  const out = [];
  if (active.length) {
    out.push(active.map((s) => sessionListRowHtml(s, '')).join(''));
  } else {
    if (!archived.length) out.push('<div class="chat-list-empty"><div class="chat-empty-hi">' +
      esc(tr(q ? '没有匹配的会话' : '还没有会话')) + '</div>' +
      '<div class="chat-empty-sub">' + esc(tr(q ? '可以试试其他关键词' : '点右上「新会话」开始')) + '</div></div>');
  }
  if (archived.length) {
    out.push('<details class="chat-history"><summary>' +
      esc(tr('已归档会话（{n}）').replace('{n}', String(archived.length))) + '</summary>' +
      archived.map((s) => sessionListRowHtml(s, '')).join('') + '</details>');
  }
  const page = paged ? r.data : { hasMore: offset + 20 < candidates.length, nextCursor: 'local-' + (offset + 20) };
  box.innerHTML = out.join('') + listPagerHtml(route, state, page);
  box.querySelectorAll('[data-cc-sess-open]').forEach((row) => {
    const openRow = () => {
      const ctx = CHAT.ctx;
      const detail = sessionOpenRoute(row.getAttribute('data-cc-sess-open'));
      if (detail && ctx && typeof ctx.go === 'function') ctx.go(listRoute(detail, { from: listRoute(route, state) }));
    };
    row.addEventListener('click', openRow);
    // #234：行容器由 button 改 div（右上角复制图标不能嵌 button）——键盘 Enter/Space 保真。
    row.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' || ev.key === ' ') { ev.preventDefault(); openRow(); }
    });
  });
}

/** list 屏主体：挂骨架+首绘。行刷新随 store 快照（main.js 的 store.subscribe→router.render
 * 已把每帧重绘路由到本屏 fresh=false 分支，无需另起订阅——避免每次进 list 叠一个订阅泄漏）。 */
let LIST_PAINT_AT = 0;
function listScreen(el, ctx, agent) {
  CHAT.watch?.close(); CHAT.watch = null;
  if (CHAT.timer) { clearInterval(CHAT.timer); CHAT.timer = 0; } // 详情屏轮询退场
  CHAT.el = el;
  CHAT.ctx = ctx;
  CHAT.sessionId = '';
  LIST_PAINT_AT = Date.now();
  const state = listStateOf();
  const path = agent ? 'chatlist/' + encodeURIComponent(agent) : 'chatlist';
  el.innerHTML = chatListShellHtml(agent, state.q || '', state);
  el.querySelector('[data-cc-list-search]')?.addEventListener('submit', (event) => {
    event.preventDefault();
    const q = String(new FormData(event.currentTarget).get('q') || '').trim();
    ctx.go(listRoute(path, { ...state, q, cursor: '' }));
  });
  el.classList.add('route-chat', 'route-chat-list');
  wireListWorkspace(el, ctx);
  if (sessionListTab(state) === 'workflow') mountRawSessionList(el, ctx);
  else void paintSessionList(el, faces(), { agent, signal: ctx.signal });
}

/** list 屏事件委托：Provider 抽屉 + 「新会话」（建档后路由进详情页——详情页才是对话位）。 */
const LIST_WIRED = new WeakSet();
function wireListWorkspace(el, ctx) {
  if (!el || LIST_WIRED.has(el)) return;
  LIST_WIRED.add(el);
  el.addEventListener('click', async (ev) => {
    // 视图元素跨路由复用：只在 list 屏挂载时接管（详情屏的 Provider/新会话有屏内接线，不重复触发）。
    if (!el.querySelector('[data-cc-list-tabs]')) return;
    const newBtn = ev.target && ev.target.closest ? ev.target.closest('[data-cc-new]') : null;
    if (newBtn && el.contains(newBtn)) {
      ev.preventDefault();
      newBtn.disabled = true;
      const f = faces();
      const r = f && typeof f.create === 'function' ? await f.create() : { status: 503, data: {} };
      newBtn.disabled = false;
      if (r && r.status === 200 && r.data && r.data.sessionId) {
        CHAT.sessionId = '';
        ctx.go('session/' + encodeURIComponent(String(r.data.sessionId)));
      } else {
        toast(esc(tr('新会话失败（')) + String((r && r.status) || '') + tr('）'), 'error');
      }
      return;
    }
    const pv = ev.target && ev.target.closest ? ev.target.closest('[data-cc-provider]') : null;
    if (pv && el.contains(pv)) {
      ev.preventDefault();
      const host = el.querySelector('[data-provider-drawer]') || pv.closest('.chat-top-actions') || el;
      if (host && !host.querySelector('[data-provider-drawer]')) {
        host.insertAdjacentHTML('beforeend', '<div data-provider-drawer></div>');
      }
      void openProviderDrawer(el, ctx);
      return;
    }
  });
}

/* ---------- 屏骨架 ---------- */

function composerHtmlInner(can, running) {
  const mode = running ? 'steer' : 'queue';
  const title = running ? tr('停止') : (can ? tr('请输入内容后发送') : tr('对话功能未就绪——无法发送'));
  /* #234：空文本/未就绪=disabled（title 说明）；发送中=loading 圈（syncSendState 单点切态）。 */
  return '<div class="chat-comp" data-cc-composer>' +
    '<textarea class="chat-text" data-cc-text rows="2" aria-label="' + esc(tr('消息')) + '" placeholder="' +
    esc(tr('输入消息，或询问文档和流程…')) + '"></textarea>' +
    fileComposerHtml({ actions: false }) +
    '<div class="chat-comp-actions"><div class="chat-target-bar" data-cc-target-bar></div>' +
    chatModeDesignButtonHtml() +
    '<button type="button" class="btn btn-secondary sm" data-cc-review-drafts hidden>Apply</button>' +
    '<span class="chat-foot">' + esc(tr('Enter 发送 · Shift+Enter 换行')) + '</span>' +
    composerButton({ can, running, mode, title }) +
    '</div></div>';
}

/** #137 scheme 驱动的 composer 显隐（S1/S3 禁插对话；S2 可插）。零硬编码。
 * 以 const 箭头函数承载：不改变 chat 拆分面的 80 函数逐字基线。 */
const applyComposerPolicy = (el) => {
  if (!el || !el.querySelector) return;
  const stage = Number(CHAT.stageTab) || 2;
  /* #239：内置会话没有三段，composer 恒在场（不按 dsh 阶段禁插规则藏输入框）。 */
  const show = CHAT.builtin === true ? true : stageComposerOf(CHAT.stageScheme, stage);
  const box = el.querySelector('[data-cc-composer]');
  if (box) box.hidden = !show;
  const off = el.querySelector('[data-cc-composer-off]');
  if (off) {
    off.hidden = show;
    if (!show) {
      const st = (CHAT.stageScheme || [])[stage - 1];
      const label = (st && st.label) || (stage === 1 ? tr('背景装配') : tr('属性回整'));
      off.textContent = tr('本段禁插对话（') + label + tr('）——看过程/产物，提交请切到「预更新草稿」。');
    }
  }
};
function screenShell(can, readOnly, editTarget, sessionId) {
  const edit = !!editTarget;
  /* #115：编辑会话屏与 session 屏同族两段式——原文（第一段）落在会话列顶部，
   * 右栏仍是资源；不再单起第三栏。原文只展示不改写 Apply/草稿/事件链。 */
  const docBody = '<section class="chat-docbody" data-cc-docbody' + (edit ? '' : ' hidden') + '>' +
    '<div class="chat-docbody-head"><span class="h-title">' + esc(tr('原文')) + '</span>' +
    '<span class="mono small faint" data-cc-docbody-name>' + esc(editTarget ? editTarget.label : '') + '</span></div>' +
    '<div class="chat-docbody-box" data-cc-docbody-box><div class="small faint">' + esc(tr('文档现读中…')) + '</div></div>' +
    '</section>';
  return '<div class="chat-screen chat-detail workspace-page">' +
    '<div class="chat-top">' +
    '<div class="chat-top-title"><h1 class="chat-h1">' + esc(tr('会话')) + '</h1>' +
    /* #9 P1-8 深链面包屑槽：清单权威注水（applySessionLife→sessionCrumbsHtml）——
     * 飞书/通知直进详情页知道自己在哪个 agent/系统下。 */
    '<div class="chat-crumbs" data-cc-crumbs>' +
    '<button type="button" class="chat-crumb link" data-cc-back-list>← ' + esc(tr('会话列表')) + '</button></div>' +
    '<div class="chat-meta" data-cc-meta></div></div>' +
    '<div class="chat-top-actions">' +
    '<details class="chat-more"><summary class="btn btn-chip sm">' + esc(tr('更多')) + '</summary><div class="chat-more-actions">' +
    (sessionId ? copyLinkBtn('session/' + encodeURIComponent(sessionId)) : '') +
    (sessionId ? '<button class="btn btn-chip sm" type="button" data-cc-visual-check>' + esc(tr('页面自检')) + '</button>' : '') +
    '<button class="btn btn-chip sm" data-cc-provider>' + esc(tr('模型接入')) + '</button>' +
    (edit ? editPaneButtonsHtml() : '') +
    '</div></details><button class="btn btn-secondary sm" data-cc-new>' + esc(tr('新会话')) + '</button>' +
    '<button type="button" class="chat-context-toggle" data-cc-context-toggle aria-controls="chat-context-panel" aria-expanded="false">' +
    esc(tr('上下文')) + ' <span data-cc-context-count></span><span class="chat-context-chevron" aria-hidden="true"></span></button>' +
    '</div></div><div class="chat-state-bar" data-cc-state></div>' +
    (can ? '' : '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('会话')) + '</span></div><div class="card-b"><div class="small faint">' +
      esc(tr('对话功能尚未就绪——暂时无法显示转录或发送消息。')) + '</div></div></div>') +
    '<div data-sess-backlinks-slot class="chat-backlinks"></div>' +
    /* #207 侧栏形态退场：旧 chat 屏左侧清单栏整段删除——详情页全宽利用（清单在 list 页）。 */
    '<div class="chat-main' + (edit ? ' w4chat-edit' : '') + '" data-cc-main>' +
    '<div class="chat-stream-wrap" data-cc-streamwrap>' +
    docBody +
    '<div class="chat-stage-slot" data-cc-stage-slot>' +
    '<div class="chat-stage-tabs"><div class="small faint">' + esc(tr('Agent 流程现读中…')) + '</div></div></div>' +
    '<div class="chat-stream-area">' +
    '<div class="chat-stream" data-cc-tr><div class="chat-sess-day">' + esc(tr('转录现读中…')) + '</div></div>' +
    '<button class="chat-jump" data-cc-jump hidden>↓ <span data-cc-jump-n></span></button>' +
    '</div>' +
    /* #63: composer+note 与转录列同轴，沉底于 stream-wrap 列内；#64/#67: 归档只读。
     * #136: 引用条移出 composer 区，常驻右侧第三栏（见下方 chat-dockrail）。 */
    '<div class="chat-dock">' +
    (readOnly ? '<div class="chat-archived" data-cc-archived>' +
      esc(tr('已归档（只读）——转录与产物可查，不可续聊')) + '</div>' : '') +
    composerHtmlInner(can && !readOnly, false) +
    '<div class="chat-saved-draft" data-cc-saved-draft></div>' +
    '<div class="chat-note small faint" data-cc-composer-off hidden></div>' +
    '<div class="chat-note" data-cc-note></div>' +
    '</div></div>' +
    /* ② 普通和编辑会话共用按需展开的上下文栏。
     * #136：引用条固定在本列顶部——composer 行不再被引用条挤占；零引用=槽空不占高。 */
    '<div class="chat-context-scrim" data-cc-context-close></div>' +
    '<aside id="chat-context-panel" class="chat-right chat-dockrail" hidden data-cc-right data-sidebar-right-tab data-dockkit-tab aria-label="' + esc(tr('会话上下文')) + '">' +
    '<div class="chat-context-mobile-head"><strong>' + esc(tr('会话上下文')) + '</strong>' +
    '<button type="button" class="chat-context-toggle" data-cc-context-close aria-label="' + esc(tr('收起上下文')) + '">×</button></div>' +
    '<div data-turn-sources></div><div class="chat-refs-slot" data-cc-refs></div>' +
    '<div data-stages-panel></div>' +
    dockRailHtml() + '<div data-provider-drawer></div></aside>' +
    /* ④ 确认视图：文档列+会话列由 .w4chat-view-apply 收起，本列接管中间。 */
    '<section class="w4chat-apply-slot" data-cc-apply-slot hidden></section>' +
    '</div></div>';
}

function mountContextRail(el) {
  const toggle = el.querySelector('[data-cc-context-toggle]');
  const detail = toggle.closest('.chat-detail');
  const panel = detail.querySelector('[data-cc-right]');
  const close = panel.querySelector('button[data-cc-context-close]');
  const setExpanded = (expanded) => {
    panel.hidden = !expanded;
    detail.classList.toggle('context-expanded', expanded);
    toggle.setAttribute('aria-expanded', String(expanded));
    (expanded ? close : toggle).focus({ preventScroll: true });
  };
  toggle.addEventListener('click', () => setExpanded(toggle.getAttribute('aria-expanded') !== 'true'));
  detail.querySelectorAll('[data-cc-context-close]').forEach((control) => {
    control.addEventListener('click', () => setExpanded(false));
  });
  detail.addEventListener('keydown', (event) => {
    if (event.key === 'Escape' && toggle.getAttribute('aria-expanded') === 'true') {
      event.preventDefault();
      setExpanded(false);
    }
  });
}
/* ========== #68 挂载与交互（浏览器侧；事件委托常驻，innerHTML 重绘不丢接线） ========== */
async function confirmApply(el, ctx) {
  const a = CHAT.apply;
  const api = (ctx && ctx.api) || null;
  if (!a || !api || typeof api.request !== 'function') {
    toast(esc(tr('写入面未注入——确认无法保存。')), 'error');
    return;
  }
  const files = a.model.files.filter((f) => {
    const d = a.diffs[f.key];
    return d && !d.error && d.next;
  });
  if (!files.length) { toast(esc(tr('没有可确认的草稿正文——未发起保存。')), 'error'); return; }
  const sessionId=CHAT.sessionId;
  const confirmation=await approveDesign(ctx,files.map((f)=>({path:f.repo+'/'+f.path,old:a.diffs[f.key].old,next:applySchemeValues(a.diffs[f.key].next,(a.edits||{})[f.key]||{})})),CHAT.state?.policy);
  if(!confirmation||CHAT.apply!==a||sessionId!==CHAT.sessionId)return;
  const failed = [];
  let ok = 0;
  for (const f of files) {
    const d = a.diffs[f.key];
    try {
      const r = await api.request('v1/design-docs/apply', {
        method: 'POST',
        body: {
          repo: f.repo, path: f.path, sessionId, ...confirmation, expectedDraftAt:d.updatedAt,
          baseSha: d.head && d.head.sha != null ? String(d.head.sha) : '',
          content: applySchemeValues(d.next, (a.edits || {})[f.key] || {}),
          fieldManager: 'console:chat', reasonRef: 'chat:' + CHAT.sessionId,
        },
      });
      if (r && r.ok) ok += 1;
      else failed.push(f.path + ':' + String((r && (r.error || r.status)) || tr('网络')));
    } catch (e) { failed.push(f.path + ':' + String((e && e.message) || e)); }
  }
  if (failed.length) toast(esc(tr('部分文件保存失败：')) + esc(trunc(failed.join('; '), 180)), 'error');
  else toast(esc(tr('已确认 ')) + ok + esc(tr(' 份文件修改')), 'accent');
  if(failed.length)return;
  const review = el.querySelector('[data-cc-review-drafts]');
  if (review) review.hidden = true;
  CHAT.apply = null;
  setChatView(el, 'chat');
  const f2 = faces();
  if (f2) refreshTranscript(el, f2);
  if (CHAT.editTarget) void loadEditDoc(el, ctx, CHAT.editTarget);
}
/** ②/③/④ 统一事件委托（capture——先于 chat-refs / session-stages 的弹窗接管）。 */
const WORK_WIRED = new WeakSet();
function wireWorkspace(el, ctx) {
  wireEditPanes(el); wireTerminalJump(el); // 三段式折叠 + 终端跳转（单源 chat-apply）
  if (!el || WORK_WIRED.has(el)) return;
  WORK_WIRED.add(el);
  el.addEventListener('click', (ev) => {
    const target = workspaceAction(el, ev.target);
    if (!target) return;
    const { action, value, hit } = target;
    const attr = key => hit.getAttribute(key) || '';
    switch (action) {
      case 'stage-tab':
        CHAT.stageTab = Number(value) || 1;
        paintStageTabs(el);
        applyComposerPolicy(el);
        break;
      case 'dock-closeall':
        CHAT.dockTabs = [];
        CHAT.dockActive = '';
        paintDock(el);
        break;
      case 'dock-close':
        CHAT.dockTabs = CHAT.dockTabs.filter(tab => tab.key !== value);
        if (CHAT.dockActive === value) CHAT.dockActive = CHAT.dockTabs[0]?.key || '';
        paintDock(el);
        break;
      case 'dock-tab':
        CHAT.dockActive = value;
        paintDock(el);
        break;
      case 'dock-open': {
        const rows = [CHAT.refs.docs, CHAT.refs.files, CHAT.refs.chunks].filter(Array.isArray).flat();
        const ref = rows[Number(value)];
        if (ref) void openRefDetail(ctx, ref);
        break;
      }
      case 'ref-g': {
        const ref = refTarget(CHAT.refs, value, attr('data-cc-ref-i'));
        if (ref) void openRefDetail(ctx, ref);
        break;
      }
      case 'stage-doc':
      case 'doc-ref': {
        const name = attr('data-cc-doc-name');
        const path = attr('data-cc-doc-path');
        void openRefDetail(ctx, action === 'doc-ref' && value === 'file'
          ? { type: 'file', path, label: path }
          : { type: 'obj', kind: attr('data-cc-doc-kind') || 'Doc', scope: attr('data-cc-doc-scope') || 'global',
            name, label: action === 'stage-doc' ? attr('title') || name : name });
        break;
      }
      case 'mention': void openRefDetail(ctx, { type: 'file', path: value, label: value }); break;
      case 'apply-file':
        if (CHAT.apply) { CHAT.apply.activeKey = value; paintApply(el); }
        break;
      case 'apply-back': setChatView(el, 'chat'); break;
      case 'apply-ok': void confirmApply(el, ctx); break;
      case 'apply-expand': {
        const a = CHAT.apply;
        const f = a && (a.model.files.find(x => x.key === a.activeKey) || a.model.files[0]);
        const diff = f && a.diffs[f.key];
        if (diff && !diff.error) void openRefDetail(ctx, { type: 'file', repo: f.repo, path: f.path, label: f.path }, diff.next);
        break;
      }
      case 'scheme-expand': openSchemeModal(el); break;
      case 'chat-stop':
      case 'chat-continue': {
        const f = faces();
        if (f && action === 'chat-stop') void doStop(el, f);
        else if (f) void doSend(el, f, tr('继续'));
        break;
      }
      case 'visual-check': void startChatVisualCheck(el, ctx); break;
      case 'review': void openChatReview(ctx); break;
      case 'input-secret': openChatSecretInput(el, ctx); break;
      case 'active-rules': openActiveChatRules(); break;
      case 'target-open': openTargetPicker(el, ctx); break;
      // data-cc-dock-drawer opens the shared resource drawer.
      case 'dock-drawer': openResourceDrawer(el, ctx); break;
      default: return;
    }
    ev.preventDefault();
    ev.stopImmediatePropagation();
  }, true);
  el.addEventListener('cc:apply-confirm', (ev) => {
    void openApplyView(el, ctx, ev && ev.detail && typeof ev.detail === 'object' ? ev.detail : null);
  });
}
/* ---------- 屏主体 ---------- */

/* #207 侧栏形态退场：旧 chat 屏左清单开合（defaultSideOpen/setSideOpen/paintSideToggle）整段
 * 删除——清单一律在 #/chat list 页，详情页无侧栏可开合（不再写 localStorage 开合记忆）。 */

/** 会话屏 v5：全宽对话面（转录列 + 资源栏；编辑态原文落在对话列顶部）。
 * #207：左侧清单栏已退场——详情页全宽利用，清单在 list 页。 */
function dialogScreen(el, ctx) {
  const f = faces();
  const can = !!(f && typeof f.send === 'function');
  CHAT.el = el;
  CHAT.ctx = ctx;
  /* #239：入口先按宿主面判别（独立部署无 __CC.chatFaces=core 内置会话）；清单/state
   * 到账后以 source=core-sessionchat 权威复核（宿主里拿 core 会话也隐藏 dsh chrome）。 */
  CHAT.builtin = isBuiltinSession({ hostFaces: hasHostFaces() });
  // ③ 编辑会话目标：宿主注入 或 Scheme 组件一次性投递（sessionStorage 读完即清）；缺席=普通会话。
  CHAT.editTarget = editTargetFromWindow(typeof window !== 'undefined' ? window : null) || stagedEditTargetOf();
  el.innerHTML = screenShell(can, CHAT.readOnly, CHAT.editTarget, CHAT.sessionId);
  if (CHAT.installPrompt) { prefillInstallPrompt(el, CHAT.installPrompt); CHAT.installPrompt = ''; }
  mountContextRail(el);
  el.querySelector('[data-cc-review-drafts]').addEventListener('click', () => {
    // Review always opens the diff. Only the existing confirmation flow writes documents.
    void openApplyView(el, ctx, null);
  });
  el.classList.add('route-chat');
  el.classList.remove('route-chat-list');
  CHAT.dockTabs = []; CHAT.dockActive = ''; CHAT.stageTab = 2; CHAT.stageWritebacks = [];
  CHAT.apply = null; CHAT.applySeq = 0; setChatView(el, 'chat');
  CHAT.target = null; CHAT.artifact = null; CHAT.landing = false; CHAT.destinationTurn = null;
  wireWorkspace(el, ctx);
  ensureDock(el, true);
  paintStageTabs(el);
  paintTarget(el);
  applyComposerPolicy(el);
  void hydrateTarget(el, f);
  if (CHAT.editTarget) void loadEditDoc(el, ctx, CHAT.editTarget);
  el.querySelector('[data-cc-crumbs]')?.addEventListener('click', (ev) => {
    if (!ev.target.closest('[data-cc-back-list]')) return;
    ev.preventDefault();
    const ctx2 = CHAT.ctx;
    const from = String(listStateOf().from || '');
    const back = /^chatlist(?:\?|$|\/[^/?]+(?:\?|$))/.test(from) ? from : 'chat';
    if (ctx2 && typeof ctx2.go === 'function') ctx2.go(back);
  });
  // R-UX-10：他屏「对话修改」置 __CC_CHAT_PREFILL__ 跳本屏，composer 预填一次即清（人审后发送）
  try {
    const pre = String((typeof window !== 'undefined' && window.__CC_CHAT_PREFILL__) || '');
    if (pre) {
      const ta = el.querySelector('[data-cc-text]');
      if (ta && !ta.value) { ta.value = pre; ta.dispatchEvent(new Event('input', { bubbles: true })); ta.focus(); }
      delete window.__CC_CHAT_PREFILL__;
    }
  } catch { /* 预填失败不阻断会话屏 */ }
  // V-10：回链块随会话切换重绘（快照在 WS 到账后也比初渲染丰富——订阅重绘兜底）
  const paintLinks = () => {
    const slot = el.querySelector('[data-sess-backlinks-slot]');
    if (slot) slot.innerHTML = sessBacklinksHtml(ctx.store, CHAT.sessionId, { unbound: false });
    slot && slot.querySelectorAll('[data-go]').forEach((n) => {
      n.addEventListener('click', () => ctx.go(n.getAttribute('data-go')));
    });
  };
  paintLinks();
  const unsubLinks = ctx.store.subscribe(() => { paintLinks(); refreshSessionsSoon(el, f); });
  el.addEventListener('disconnected', () => {
    try { unsubLinks(); } catch { /* no-op */ }
    CHAT.el = null;
  }, { once: true });

  const newBtn = el.querySelector('[data-cc-new]');
  if (newBtn) newBtn.addEventListener('click', async () => {
    newBtn.disabled = true;
    const r = await f.create();
    newBtn.disabled = false;
    if (r.status === 200 && r.data && r.data.sessionId) {
      /* #207 两级路由：建档=路由进新会话详情页（路由驱动状态重置，替代原地换场）。 */
      ctx.go('session/' + encodeURIComponent(String(r.data.sessionId)));
    } else {
      const note = el.querySelector('[data-cc-note]');
      if (note) note.textContent = tr('新会话失败（') + String(r.status) + tr('）');
    }
  });

  const modeDesign = el.querySelector('[data-cc-mode-design]');
  modeDesign?.addEventListener('click', () => void openChatModeDesign(ctx, modeDesign, {
    sessionId: CHAT.sessionId, initialMode: CHAT.state?.modeDecision?.mode,
  }));
  const sendBtn = el.querySelector('[data-cc-send]');
  const textTa = el.querySelector('[data-cc-text]');
  mountFileComposer(el, textTa, {
    enabled: () => typeof f?.sendFiles === 'function' && !CHAT.readOnly,
    changed: () => syncSendState(el),
    dropTarget: el.querySelector('[data-cc-composer]'),
  });
  bindMessageFiles(el);
  if (sendBtn && textTa) {
    const openingDraft = takeOpeningDraft(CHAT.sessionId);
    if (openingDraft) { textTa.value = openingDraft; autoGrow(textTa); textTa.focus(); }
    sendBtn.addEventListener('click', () => {
      if (sendBtn.dataset.mode === 'steer' && CHAT.state && CHAT.state.running === true) {
        // 运行中=同位「停止」（C-02；插话走 Enter——同位双形态不互斥）
        doStop(el, f);
      } else {
        doSend(el, f);
      }
    });
    textTa.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' && !ev.shiftKey && !ev.isComposing) { ev.preventDefault(); doSend(el, f); }
    });
    // #234：空文本/未就绪 disabled 与 title 说明随输入实时更新。
    textTa.addEventListener('input', () => { autoGrow(textTa); syncSendState(el); });
  }
  syncSendState(el);
  // #256：发送面前置探活——会话读面不可达时输入前就禁用并说明原因（不再「点了没反应」）。
  void probeChatReady(el, f);
  // 示例 chips（C-10：点击填 composer 真实可发——不放假对话）
  el.addEventListener('click', (ev) => {
    const s = ev.target.closest('[data-cc-sample]');
    if (!s) return;
    const ta = el.querySelector('[data-cc-text]');
    if (ta) { ta.value = s.textContent.trim(); autoGrow(ta); ta.focus(); }
  });
  // issue #67 ①：详情元数据 uuid 复制锚
  el.addEventListener('click', (ev) => {
    const cp = ev.target.closest('[data-cc-copy-id]');
    if (!cp) return;
    const box = cp.closest('[data-cc-meta-id]');
    const id = String((box && box.getAttribute('data-cc-meta-id')) || '');
    if (id && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      navigator.clipboard.writeText(id).then(() => {
        cp.textContent = tr('已复制');
        setTimeout(() => { cp.textContent = tr('复制'); }, 1000);
      }).catch(() => { /* 剪贴板缺席=静默 */ });
    }
  });
  // 浮标（C-04）：点击回底并清计数
  const jump = el.querySelector('[data-cc-jump]');
  if (jump) jump.addEventListener('click', () => {
    const box = streamEl(el);
    if (box) followBottom(box);
    jump.hidden = true;
    const n = jump.querySelector('[data-cc-jump-n]');
    if (n) n.textContent = '';
  });

  bindRetry(el, f);
  // B 批：引用条+详情弹窗挂载（ctxc=console 全局 ctx 的 api 面；go 优先路由 ctx）
  const cc = (typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__) || null;
  if (cc && cc.api) {
    CHAT.paintRefs = mountRefs(el, { api: cc.api, go: (x) => ctx.go(x) });
  }
  // D11 代码块头横幅：复制（成功闪词 1s）+自动换行切换（类名驱动——零 data:* 面）
  el.addEventListener('click', (ev) => {
    const copy = ev.target.closest('.md-code-copy');
    if (copy) {
      const block = copy.closest('.md-code-block');
      const code = block ? block.querySelector('pre code') : null;
      const text = code ? String(code.textContent || '') : '';
      if (text && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
        navigator.clipboard.writeText(text).then(() => {
          copy.textContent = tr('复制成功');
          copy.classList.add('ok');
          setTimeout(() => { copy.textContent = tr('复制'); copy.classList.remove('ok'); }, 1000);
        }).catch(() => { /* 剪贴板缺席=静默 */ });
      }
      return;
    }
    const wrap = ev.target.closest('.md-code-wrap');
    if (wrap) {
      const block = wrap.closest('.md-code-block');
      if (block) {
        const on = block.classList.toggle('wrap');
        wrap.textContent = on ? tr('自动换行') : tr('取消自动换行');
      }
    }
  });
  ensureCtxBar(el, CHAT.sessionId);
  refreshCtxChunks(el);
  void refreshStageTabs(el, ctx).then(() => applyComposerPolicy(el));
  refreshSessions(el, f);
  refreshTranscript(el, f);
  if (CHAT.timer) clearInterval(CHAT.timer);
  CHAT.watch?.close();
  const sid = CHAT.sessionId;
  CHAT.watch = f?.watchTranscript?.(sid,
    () => CHAT.transcriptCache?.sessionId === sid ? CHAT.transcriptCache.seq : null,
    () => { if (el.isConnected && sid === CHAT.sessionId) void refreshTranscript(el, f); });
  CHAT.timer = setInterval(() => {
    const root = CHAT.el && CHAT.el.isConnected ? CHAT.el : document.querySelector('.route-chat');
    if (!root || !root.isConnected || !root.querySelector('[data-cc-tr]')) { CHAT.watch?.close(); CHAT.watch = null; clearInterval(CHAT.timer); CHAT.timer = 0; return; }
    const f2 = faces();
    if (!f2) return;
    if (CHAT.watch && CHAT.watch.sid !== CHAT.sessionId) { CHAT.watch.close(); CHAT.watch = null; }
    if (!CHAT.watch || CHAT.watch.needsPoll()) refreshTranscript(root, f2);
    refreshSessionsSoon(root, f2);
  }, 3500);
}

/* 会话清单节流刷新（轮询侧 1/4 轮刷一次——行侧不每轮全量重绘）。 */
let sessTick = 0;
function refreshSessionsSoon(el, f) {
  sessTick++;
  if (sessTick % 4 !== 1) return;
  refreshSessions(el, f);
}

/** #/chat（list 全屏）与 #/chat/:agent、#/session/:id（详情页）—— #207 两级路由单入口分派。
 * 判别：只有会话 id 形态（uuid，含 session- 前缀）或 #/session/:id 才进详情；其余
 * （默认入口 + agent 形态如 core-headless + 旧深链）一律落 list——「默认 chat / core-headless
 * 页先展示 list」，不直接跳某条会话。 */
export function render(el, ctx) {
  /* #207：#/chatlist[/:agent]=list 一等形态（点会话名落清单页，不落详情页）。 */
  const routeName = String(ctx.route || '');
  const listAgent = listAgentOf(routeName, ctx.params);
  if (routeName === 'chat' && sessionStorage?.getItem('__CC_CHAT_EDIT_TARGET__')) { dialogScreen(el, ctx); return; } /* 「在会话中编辑」落点：staged 目标直开编辑会话 */
  if (routeName === 'chatlist') {
    const listKey = 'chat/list:' + (globalThis.location?.hash || '');
    if (LAST.paramKey !== listKey || LAST.locale !== getLocale() || LAST.agent !== listAgent || !el.querySelector('[data-cc-list-tabs]')) {
      LAST.route = routeName; LAST.paramKey = listKey; LAST.locale = getLocale(); LAST.agent = listAgent;
      listScreen(el, ctx, listAgent);
      return;
    }
    if (Date.now() - LIST_PAINT_AT >= 1500) {
      LIST_PAINT_AT = Date.now();
      void paintSessionList(el, faces(), { agent: listAgent, signal: ctx.signal });
    }
    return;
  }
  const id = ctx.params && ctx.params.id;       // #/session/:id
  const agent = ctx.params && ctx.params.agent; // #/chat/:agent | #/chat/:id
  const chatParam = String(agent == null ? '' : agent);
  const rawId = (id != null && id !== '') ? String(id) : (isUuid(chatParam) ? chatParam : '');
  if (!rawId) {
    /* 第一级：会话 list 全屏页（默认落点；agent 入口同落 list）。LAST 留键供切回详情时判 fresh。 */
    const listKey = 'chat/list:' + (globalThis.location?.hash || '');
    if (LAST.paramKey !== listKey || LAST.locale !== getLocale() || !el.querySelector('[data-cc-list-tabs]')) {
      LAST.route = String(ctx.route || ''); LAST.paramKey = listKey; LAST.locale = getLocale();
      listScreen(el, ctx);
      return;
    }
    // store 每帧重绘：清单拉取 1.5s 节流（运行徽标/时间仍随帧推进，不叠并发请求）。
    if (Date.now() - LIST_PAINT_AT >= 1500) {
      LIST_PAINT_AT = Date.now();
      void paintSessionList(el, faces(), { signal: ctx.signal });
    }
    return;
  }
  const paramKey = 'session/' + rawId;
  const fresh = LAST.route !== String(ctx.route || '') || LAST.paramKey !== paramKey || LAST.locale !== getLocale();
  LAST.route = String(ctx.route || ''); LAST.paramKey = paramKey; LAST.locale = getLocale();
  CHAT.installPrompt = installPromptFromSession(rawId);
  if (fresh) {
    CHAT.sessionId = rawId; // #/session/:id 与 #/chat/<uuid> 同归详情
    CHAT.readOnly = false; // 先按进行中渲染；清单到账后 applySessionLife 权威复核归档态
    CHAT.pending = [];
    CHAT.failed = [];
    CHAT.sending = false;
    CHAT.lastSeq = 0;
    CHAT.painted = new Set();
    CHAT.lastNodes = [];
    CHAT.refsChunks = [];
    CHAT.paintRefs = null;
    CHAT.ctx = ctx;
    CHAT.dockTabs = []; CHAT.dockActive = ''; CHAT.stageTab = 2; CHAT.stageWritebacks = [];
    CHAT.apply = null; CHAT.applySeq = 0; CHAT.view = 'chat';
    CHAT.target = null; CHAT.destinationTurn = null; CHAT.artifact = null; CHAT.landing = false;
    dialogScreen(el, ctx);
    return;
  }
  const f = faces();
  if (f) refreshTranscript(el, f);
}
