/* chat.js —— 会话屏门面（#207 两级路由：list 全屏页 + 详情页；R-ENG-7 #84 零语义拆分）。
 *
 * 两屏同门面（同一份 faces 数据源、同一屏事件语言）：
 *   #/chat（默认）/ #/chat/<agent 词形> = 会话 list 全屏页（listScreen，条目点击=路由跳详情）；
 *   #/session/<id> / #/chat/<会话 uuid>   = 详情页（对话转录 + composer 全宽）。
 * 用户裁决（2026-12-01）：旧「侧栏清单 + 右侧详情同屏」形态退场——详情页左侧清单栏删除，
 * 清单一律回 list 页（浏览器回退=回 list）。拆分面（chat-state/stage/dock/apply/stream）
 * 与 #84 一致；依赖单向：本门面 → 各模块，任何模块都不 import 本文件（无环）。 */

import { esc, trunc, relAge } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr, getLocale } from '../core/i18n.js';
import { openProviderDrawer } from './workflow-config.js';
import { isUuid, isArchived, sessionRowTitle, sessionSummary, sessionListRows, pruneDeadSessions } from '../core/session-lifecycle.js';
import { reviewIssueURL, sessBacklinksHtml } from './chat-links.js';
import { loadRace, loadRetryHtml, isLoadTimeout, LOAD_TIMEOUT_MS } from '../core/load-guard.js';
import {
  paintTarget, hydrateTarget, openTargetPicker,
} from './chat-target.js';
export { sessBacklinksHtml } from './chat-links.js';
import { mountRefs, refTarget } from './chat-refs.js';
import { confirmModal, htmlModal, toast } from './modal.js';
import { copyLinkBtn } from '../core/trace.js';
import { faces, CHAT, LAST, isBuiltinSession } from './chat-state.js';
import { hasHostFaces } from '../core/core-faces.js';
import {
  dockRailHtml, paintDock, ensureDock, ensureCtxBar, refreshCtxChunks, openResourceDrawer,
} from './chat-dock.js';
import { openRefDetail } from './ref-detail.js';
import { paintStageTabs, refreshStageTabs } from './chat-stage.js';
import { stageComposerOf } from './session-stages.js';
import {
  editTargetFromWindow, setChatView, applySchemeValues, loadEditDoc, paintApply, openSchemeModal, openApplyView,
} from './chat-apply.js';
import {
  refreshSessions, refreshTranscript, bindRetry, doSend, doStop, refreshState,
} from './chat-stream.js';
import { syncSendState } from './chat-stream.js';
import { probeChatReady } from './chat-stream.js';
import { mountRawSessionList } from './session-log-list.js';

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

/* ---------- #207 两级路由·第一级：会话 list 全屏页（#/chat 默认落点） ----------
 * list 是主界面（2026-12-01 用户裁决：点进条目才进会话详情页——旧「侧栏清单+右侧详情
 * 同屏」形态退场）。条目=name+时间+运行徽标+最后一条摘要（沿用 #206 命名/清理/置顶
 * 规则的同一份清单数据源）；点击=路由跳详情页；「新会话」=本页主按钮（建档后进详情）。
 * core-headless 产出的运行会话同样进 list（运行中徽标）——同一套两级形态，点击进
 * 详情页看实时转录，不再单开 headless 形态的第三栏。 */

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

/** 会话条目点击深链：#/session/:id（id 整段编码——与 sessionDeepLink 同词形）。 */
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
    '<span class="chat-li-title">' + esc(trunc(title, 40)) + '</span>' +
    (summary ? '<span class="chat-li-sum">' + esc(trunc(summary, 80)) + '</span>' : '') +
    '</span>' +
    '<span class="chat-li-side">' +
    (archived ? chip(tr('已归档'), 'mute') : (live ? chip(tr('运行中'), 'ok') : '')) +
    (s.updatedAt ? '<span class="chat-li-time">' + esc(relAge(Number(s.updatedAt)) || '') + '</span>' : '') +
    '</span>' +
    copyLinkBtn('session/' + encodeURIComponent(id), '', 'btn btn-ghost sm copy-link chat-li-copy') +
    '</div>';
}

/** list 全屏页骨架：顶部「会话」+「新会话」主按钮；正文=条目列表（空=诚实空态+主按钮在场）。
 * 纯函数 node 直测；不加侧栏、不加转录列——详情归详情页（#207 形态退场纪律）。 */
export function chatListShellHtml(agent) {
  const a = String(agent == null ? '' : agent).trim();
  /* #207 追补（用户 2026-12-02）：agent 词形入口（#/chatlist/core-headless）落 list 时，
   * 页头显式写清「这是谁的会话 + 回到全部」——不把 agent 名当会话名展示。 */
  const sub = a
    ? tr('{a} 的会话（点条目进详情）').replace('{a}', a)
    : tr('选择一个会话继续，或开一个新会话');
  return '<div class="chat-screen chat-list">' +
    '<div class="chat-top">' +
    '<div class="chat-top-title"><h1 class="chat-h1">' + esc(tr('会话')) +
    (a ? '<span class="chat-h1-scope mono small faint"> · ' + esc(a) + '</span>' : '') + '</h1>' +
    '<div class="dh-sub">' + esc(sub) +
    (a ? ' <button type="button" class="btn btn-chip sm" data-go="chatlist">' + esc(tr('全部会话')) + '</button>' : '') +
    '</div></div>' +
    '<div class="chat-top-actions">' +
    '<button class="btn btn-chip sm" data-cc-provider title="' + esc(tr('配置 OpenAIProvider（api-key 引用 / base 地址 / 模型分级）')) + '">Provider</button>' +
    '<button class="btn btn-primary sm" data-cc-new>' + esc(tr('新会话')) + '</button>' +
    '</div></div>' +
    '<div class="chat-list-body" data-cc-list>' +
    '<div class="chat-list-loading small faint">' + esc(tr('会话现读中…')) + '</div>' +
    '</div>' +
    '<div class="chat-raw-sessions-slot" data-cc-raw-sessions></div></div>';
}

/** 会话 list 数据注水。 */
export async function paintSessionList(el, f, opts) {
  const box = el.querySelector('[data-cc-list]');
  if (!box) return;
  if (!f || typeof f.sessions !== 'function') {
    box.innerHTML = '<div class="chat-list-empty"><div class="chat-empty-sub">' +
      esc(tr('对话功能尚未就绪——暂时无法读取会话。')) + '</div></div>';
    return;
  }
  const r = await loadRace(f.sessions()).catch((e) => {
    // #9 P0-2：读面挂死/异常=显式超时词 + 重试出口，不再永久卡「会话现读中…」。
    box.innerHTML = loadRetryHtml(tr('会话现读超时或失败——') +
      (isLoadTimeout(e) ? tr('读面 ') + LOAD_TIMEOUT_MS / 1000 + tr(' 秒无回执') : String((e && e.message) || e)), 'list');
    const btn = box.querySelector('[data-cc-retry="list"]');
    if (btn) btn.addEventListener('click', () => { btn.disabled = true; void paintSessionList(el, f, opts); });
    return { status: 0, data: {} };
  });
  if (!el.isConnected) return; // 路由已切走=丢弃注水
  if (r.status !== 200) {
    box.innerHTML = '<div class="chat-list-empty"><div class="chat-empty-sub">' +
      esc(tr('会话暂不可读（') + String(r.status) + tr('）。')) + '</div></div>';
    return;
  }
  const rawItems = (r.data && Array.isArray(r.data.items)) ? r.data.items : [];
  const picked = filterByAgent(rawItems, opts && opts.agent); // #207 追补：agent 入口的过滤口径
  const items = picked.items;
  // #206：存量死条目（非运行中且超 24h）清理 + 无 id/agent 不可用/重复行与分组口径
  // 收在 pruneDeadSessions / sessionListRows 单点（运行中置顶）。
  const { active, archived } = sessionListRows(pruneDeadSessions(items, Date.now()));
  const out = [];
  if (active.length) {
    out.push(active.map((s) => sessionListRowHtml(s, '')).join(''));
  } else {
    out.push('<div class="chat-list-empty"><div class="chat-empty-hi">' + esc(tr('还没有会话')) + '</div>' +
      '<div class="chat-empty-sub">' + esc(tr('点右上「新会话」开始')) + '</div></div>');
  }
  if (archived.length) {
    out.push('<details class="chat-history"><summary>' +
      esc(tr('已归档会话（{n}）').replace('{n}', String(archived.length))) + '</summary>' +
      archived.map((s) => sessionListRowHtml(s, '')).join('') + '</details>');
  }
  box.innerHTML = out.join('');
  box.querySelectorAll('[data-cc-sess-open]').forEach((row) => {
    const openRow = () => {
      const ctx = CHAT.ctx;
      const route = sessionOpenRoute(row.getAttribute('data-cc-sess-open'));
      if (route && ctx && typeof ctx.go === 'function') ctx.go(route);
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
  if (CHAT.timer) { clearInterval(CHAT.timer); CHAT.timer = 0; } // 详情屏轮询退场
  CHAT.el = el;
  CHAT.ctx = ctx;
  CHAT.sessionId = '';
  LIST_PAINT_AT = Date.now();
  el.innerHTML = chatListShellHtml(agent);
  el.classList.add('route-chat', 'route-chat-list');
  wireListWorkspace(el, ctx);
  void paintSessionList(el, faces(), { agent });
  mountRawSessionList(el, ctx);
}

/** list 屏事件委托：Provider 抽屉 + 「新会话」（建档后路由进详情页——详情页才是对话位）。 */
const LIST_WIRED = new WeakSet();
function wireListWorkspace(el, ctx) {
  if (!el || LIST_WIRED.has(el)) return;
  LIST_WIRED.add(el);
  el.addEventListener('click', async (ev) => {
    // 视图元素跨路由复用：只在 list 屏挂载时接管（详情屏的 Provider/新会话有屏内接线，不重复触发）。
    if (!el.querySelector('[data-cc-list]')) return;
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
  return '<div data-cc-composer><div class="chat-comp">' +
    '<textarea class="chat-text" data-cc-text rows="1" placeholder="' +
    esc(tr('提交需求／找文档／更新文档……')) + '"></textarea>' +
    '<button class="chat-send" data-cc-send data-ready="' + (can ? '1' : '0') + '" data-mode="' + mode + '"' +
    ((can && running) ? '' : ' disabled') +
    ' title="' + esc(title) + '">' +
    '<span class="chat-send-ico">' + (running ? '■' : '↑') + '</span>' +
    /* #9 P1-7：停止语义出可见文字（旧版只在 title 里——icon-only 停止按钮语义弱）。 */
    '<span class="chat-send-word" data-cc-send-word' + (running ? '' : ' hidden') + '>' + esc(tr('停止')) + '</span>' +
    '<span class="chat-send-spin" data-cc-send-spin hidden></span></button>' +
    '</div>' +
    '<div class="chat-foot">' +
    esc(tr('Enter 发送 · Shift+Enter 换行')) +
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
      const label = (st && st.label) || (stage === 1 ? tr('背景装配') : tr('整理复盘'));
      off.textContent = tr('本段禁插对话（') + label + tr('）——看过程/产物，提交请切到「任务执行」。');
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
  return '<div class="chat-screen">' +
    '<div class="chat-top">' +
    '<div class="chat-top-title"><h1 class="chat-h1">' + esc(tr('会话')) + '</h1>' +
    /* #9 P1-8 深链面包屑槽：清单权威注水（applySessionLife→sessionCrumbsHtml）——
     * 飞书/通知直进详情页知道自己在哪个 agent/系统下。 */
    '<div class="chat-crumbs" data-cc-crumbs></div>' +
    '<div class="chat-meta" data-cc-meta></div></div>' +
    '<div class="chat-top-actions">' +
    /* #207 两级路由 + #206 命名单一化：详情页顶栏「← 会话」——浏览器回退同落点（hash 真回退）。 */
    '<button class="btn btn-chip sm" data-cc-back-list title="' + esc(tr('返回会话列表')) + '">← ' + esc(tr('会话列表')) + '</button>' +
    (sessionId ? copyLinkBtn('session/' + encodeURIComponent(sessionId)) : '') +
    (sessionId ? '<button class="btn btn-chip sm" type="button" data-cc-visual-check>' + esc(tr('页面自检')) + '</button>' : '') +
    '<button class="btn btn-chip sm" data-cc-provider title="' + esc(tr('配置 OpenAIProvider（api-key 引用 / base 地址 / 模型分级）')) + '">Provider</button>' +
    '<span data-cc-state></span>' +
    '<button class="btn btn-chip sm" data-cc-new>' + esc(tr('新会话')) + '</button>' +
    '</div></div>' +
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
    '<div class="chat-target-bar" data-cc-target-bar></div>' +
    '<div class="chat-note small faint" data-cc-composer-off hidden></div>' +
    '<div class="chat-note" data-cc-note></div>' +
    '</div></div>' +
    /* ② 资源栏：session 页与编辑页同族，常驻右列（ref 摘要 chip 点开细节弹窗）。
     * #136：引用条固定在本列顶部——composer 行不再被引用条挤占；零引用=槽空不占高。 */
    '<aside class="chat-right chat-dockrail" data-cc-right data-sidebar-right-tab data-dockkit-tab>' +
    '<div class="chat-refs-slot" data-cc-refs></div>' +
    '<div data-stages-panel></div>' +
    dockRailHtml() + '<div data-provider-drawer></div></aside>' +
    /* ④ 确认视图：文档列+会话列由 .w4chat-view-apply 收起，本列接管中间。 */
    '<section class="w4chat-apply-slot" data-cc-apply-slot hidden></section>' +
    '</div></div>';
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
  const failed = [];
  let ok = 0;
  for (const f of files) {
    const d = a.diffs[f.key];
    try {
      const r = await api.request('v1/design-docs/apply', {
        method: 'POST',
        body: {
          repo: f.repo, path: f.path,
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
  CHAT.apply = null;
  setChatView(el, 'chat');
  const f2 = faces();
  if (f2) refreshTranscript(el, f2);
  if (CHAT.editTarget) void loadEditDoc(el, ctx, CHAT.editTarget);
}
async function startChatVisualCheck(el, ctx) {
  const sid = CHAT.sessionId;
  if (!sid || typeof ctx.api?.triggerWorkflow !== 'function') return;
  const accepted = await confirmModal({
    title: tr('开始页面自检'),
    body: esc(tr('检查配置中的页面并生成视觉报告。结果会关联到当前会话。')),
    confirmText: tr('开始'),
  });
  if (!accepted || CHAT.sessionId !== sid) return;
  let res;
  try {
    res = await ctx.api.triggerWorkflow('chat-page-self-check', { involved: 'Session/cored/' + sid });
  } catch { /* Report a failed request below. */ }
  const run = Number(res?.data?.run);
  if (!res?.ok || run <= 0 || !Number.isFinite(run)) {
    toast(esc(res?.status === 404 ? tr('页面自检工作流未安装。') :
      tr('页面自检未启动。') + ' ' + String(res?.data?.error || '')), 'error');
    return;
  }
  const slot = el.querySelector('[data-cc-note]');
  if (slot && CHAT.sessionId === sid) {
    slot.innerHTML = '<a href="#/wf/chat-page-self-check/r/' + encodeURIComponent(run) +
      '">' + esc(tr('查看本次页面自检')) + ' #' + esc(run) + '</a>';
  }
}

async function openChatReview(ctx) {
  const sid = CHAT.sessionId;
  if (!sid || typeof ctx.api?.request !== 'function') return;
  const panel = document.createElement('div');
  panel.textContent = tr('正在分析会话记录…');
  void htmlModal({ title: tr('需求复盘'), node: panel });
  if (!panel.isConnected) return;
  let response;
  try {
    response = await ctx.api.request('v1/chat/sessions/' + encodeURIComponent(sid) + '/review', {
      method: 'POST', timeout: 125000,
    });
  } catch { /* Show the retry message below. */ }
  if (!panel.isConnected || CHAT.sessionId !== sid) return;
  if (!response?.ok || !Array.isArray(response.data?.items)) {
    panel.textContent = response?.data?.error || tr('复盘未完成，请稍后重试。');
    return;
  }
  const statusNames = { met: '已满足', gap: '有缺口', unverified: '待核实' };
  const rows = response.data.items;
  panel.innerHTML = rows.length ? '<ol>' + rows.map((row) =>
    '<li><b>' + esc(tr(statusNames[row.status] || '待核实')) + ' · ' + esc(row.requirement) +
    '</b><p>' + esc(row.evidence) + '</p></li>').join('') + '</ol>' : '<p>' + esc(tr('会话中没有明确的交付需求。')) + '</p>';
  const open = rows.filter((row) => row.status !== 'met');
  if (open.length && navigator.clipboard?.writeText) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'btn btn-secondary sm';
    button.textContent = tr('复制提单草稿');
    button.addEventListener('click', () => {
      const text = open.map((row) => '- ' + row.requirement + '\n  ' + row.evidence).join('\n');
      navigator.clipboard.writeText(text).then(() => toast(esc(tr('已复制')), 'accent'))
        .catch(() => toast(esc(tr('复制失败，请手动选取文字。')), 'error'));
    });
    panel.appendChild(button);
  }
  if (open.length) {
    const issue = document.createElement('div');
    issue.className = 'small';
    issue.innerHTML = '<label>' + esc(tr('目标仓库')) +
      ' <input class="inp" data-review-repo placeholder="owner/repo" autocomplete="off"></label> ' +
      '<a class="lk" target="_blank" rel="noopener noreferrer" aria-disabled="true">' +
      esc(tr('在 GitHub 打开提单草稿')) + '</a>';
    const repo = issue.querySelector('[data-review-repo]');
    const link = issue.querySelector('a');
    repo.addEventListener('input', () => {
      const href = reviewIssueURL(repo.value, open);
      if (href) link.setAttribute('href', href);
      else link.removeAttribute('href');
      link.setAttribute('aria-disabled', String(!href));
    });
    panel.appendChild(issue);
  }
}

function openChatSecretInput(el, ctx) {
  const choices = CHAT.state?.inputSecrets;
  const sid = CHAT.sessionId;
  if (!sid || !Array.isArray(choices) || !choices.length || typeof ctx.api?.request !== 'function') return;
  const form = document.createElement('form');
  const options = choices.map((choice, i) => '<option value="' + i + '">' +
    esc(choice.name + ' · #' + choice.run) + '</option>').join('');
  form.innerHTML = '<label>' + esc(tr('凭据')) + ' <select class="inp" name="choice">' + options + '</select></label>' +
    '<label>' + esc(tr('凭据值')) + ' <input class="inp" name="value" type="password" required autocomplete="off"></label>' +
    '<p class="small" role="status"></p><button class="btn btn-primary sm" type="submit">' + esc(tr('保存')) + '</button>';
  const secret = form.elements.namedItem('value');
  const submit = form.querySelector('button[type="submit"]');
  const status = form.querySelector('[role="status"]');
  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    if (submit.disabled || CHAT.sessionId !== sid) return;
    const choice = choices[Number(form.elements.namedItem('choice').value)];
    const value = secret.value;
    if (!choice || !value.trim()) return;
    secret.value = '';
    submit.disabled = true;
    try {
      const response = await ctx.api.request('v1/sessions/' + encodeURIComponent(sid) + '/input-secret', {
        method: 'POST', body: { run: choice.run, secretRef: choice.secretRef, value },
      });
      if (response?.ok) {
        form.closest('.chat-modal')?.querySelector('[data-cc-modal-x]')?.click();
        toast(esc(tr('凭据已保存，等待运行自动恢复。')), 'accent');
        const f = faces();
        if (f && CHAT.sessionId === sid) void refreshState(el, f);
        return;
      }
      status.textContent = tr('凭据未保存，请确认运行状态和权限后重试。');
    } catch {
      status.textContent = tr('凭据未保存，请检查连接后重试。');
    } finally {
      submit.disabled = false;
    }
  });
  void htmlModal({ title: tr('录入运行凭据'), node: form });
  if (form.isConnected) secret.focus();
}

/** ②/③/④ 统一事件委托（capture——先于 chat-refs / session-stages 的弹窗接管）。 */
const WORK_WIRED = new WeakSet();
function wireWorkspace(el, ctx) {
  if (!el || WORK_WIRED.has(el)) return;
  WORK_WIRED.add(el);
  el.addEventListener('click', (ev) => {
    const hit = ev.target && ev.target.closest ? ev.target.closest(
      '[data-cc-stage-tab], [data-cc-dock-closeall], [data-cc-dock-close], [data-cc-dock-tab],' +
      ' [data-cc-dock-open], [data-cc-ref-g], [data-cc-stage-doc], [data-cc-stage-ref], [data-cc-doc-ref],' +
      ' [data-cc-mention], [data-cc-apply-file], [data-cc-apply-back], [data-cc-apply-ok],' +
      ' [data-cc-apply-expand], [data-cc-scheme-expand], [data-cc-dock-drawer],' +
      ' [data-cc-target-open], [data-cc-active-rules], [data-cc-input-secret], [data-cc-review], [data-cc-visual-check],' +
      ' [data-cc-chat-stop], [data-cc-chat-continue]') : null;
    if (!hit || !el.contains(hit)) return;
    const take = () => { ev.preventDefault(); ev.stopImmediatePropagation(); };
    const attr = (k) => String(hit.getAttribute(k) || '');
    if (hit.hasAttribute('data-cc-stage-tab')) {
      CHAT.stageTab = Number(attr('data-cc-stage-tab')) || 1; paintStageTabs(el); applyComposerPolicy(el); take(); return;
    }
    if (hit.hasAttribute('data-cc-dock-closeall')) {
      CHAT.dockTabs = []; CHAT.dockActive = ''; paintDock(el); take(); return;
    }
    if (hit.hasAttribute('data-cc-dock-close')) {
      const key = attr('data-cc-dock-close');
      CHAT.dockTabs = CHAT.dockTabs.filter((x) => x.key !== key);
      if (CHAT.dockActive === key) CHAT.dockActive = CHAT.dockTabs.length ? CHAT.dockTabs[0].key : '';
      paintDock(el); take(); return;
    }
    if (hit.hasAttribute('data-cc-dock-tab')) {
      CHAT.dockActive = attr('data-cc-dock-tab'); paintDock(el); take(); return;
    }
    if (hit.hasAttribute('data-cc-dock-open')) {
      const rows = [].concat(
        (Array.isArray(CHAT.refs.docs) ? CHAT.refs.docs : []),
        (Array.isArray(CHAT.refs.files) ? CHAT.refs.files : []),
        (Array.isArray(CHAT.refs.chunks) ? CHAT.refs.chunks : []),
      );
      const ref = rows[Number(attr('data-cc-dock-open'))];
      if (ref) void openRefDetail(ctx, ref);
      take(); return;
    }
    if (hit.hasAttribute('data-cc-ref-g')) {
      const ref = refTarget(CHAT.refs, attr('data-cc-ref-g'), attr('data-cc-ref-i'));
      if (ref) void openRefDetail(ctx, ref);
      take(); return;
    }
    if (hit.hasAttribute('data-cc-stage-doc')) {
      void openRefDetail(ctx, { type: 'obj', kind: attr('data-cc-doc-kind') || 'Doc',
        scope: attr('data-cc-doc-scope') || 'global', name: attr('data-cc-doc-name'),
        label: attr('title') || attr('data-cc-doc-name') });
      take(); return;
    }
    if (hit.hasAttribute('data-cc-doc-ref')) {
      const file = attr('data-cc-doc-ref') === 'file';
      void openRefDetail(ctx, file
        ? { type: 'file', path: attr('data-cc-doc-path'), label: attr('data-cc-doc-path') }
        : { type: 'obj', kind: attr('data-cc-doc-kind') || 'Doc', scope: attr('data-cc-doc-scope') || 'global',
          name: attr('data-cc-doc-name'), label: attr('data-cc-doc-name') });
      take(); return;
    }
    if (hit.hasAttribute('data-cc-mention')) {
      const p = attr('data-cc-mention');
      void openRefDetail(ctx, { type: 'file', path: p, label: p });
      take(); return;
    }
    if (hit.hasAttribute('data-cc-apply-file')) {
      if (CHAT.apply) { CHAT.apply.activeKey = attr('data-cc-apply-file'); paintApply(el); }
      take(); return;
    }
    if (hit.hasAttribute('data-cc-apply-back')) { setChatView(el, 'chat'); take(); return; }
    if (hit.hasAttribute('data-cc-apply-ok')) { void confirmApply(el, ctx); take(); return; }
    if (hit.hasAttribute('data-cc-apply-expand')) {
      const a = CHAT.apply;
      const f = a && (a.model.files.find((x) => x.key === a.activeKey) || a.model.files[0]);
      const d = f && a.diffs[f.key];
      if (f && d && !d.error) {
        void openRefDetail(ctx, { type: 'file', repo: f.repo, path: f.path, label: f.path }, d.next);
      }
      take(); return;
    }
    if (hit.hasAttribute('data-cc-scheme-expand')) { openSchemeModal(el); take(); return; }
    // #233 统一状态条：停止/继续（重试）按钮——走既有发送/停止通路，不另造状态机。
    if (hit.hasAttribute('data-cc-chat-stop')) { const f = faces(); if (f) void doStop(el, f); take(); return; }
    if (hit.hasAttribute('data-cc-chat-continue')) { const f = faces(); if (f) void doSend(el, f, tr('继续')); take(); return; }
    if (hit.hasAttribute('data-cc-visual-check')) {
      void startChatVisualCheck(el, ctx); take(); return;
    }
    if (hit.hasAttribute('data-cc-review')) {
      void openChatReview(ctx); take(); return;
    }
    if (hit.hasAttribute('data-cc-input-secret')) {
      openChatSecretInput(el, ctx); take(); return;
    }
    if (hit.hasAttribute('data-cc-active-rules')) {
      const rules = CHAT.state?.chatRules;
      const active = Array.isArray(rules?.active) ? rules.active : [];
      const list = active.map((rule) => '<li>' + esc(rule.scope === 'builtin' ? rule.name :
        'Rule/' + rule.scope + '/' + rule.name) + '</li>').join('');
      const note = [rules?.truncated && tr('部分规则超出装配上限'), rules?.unloaded && tr('部分规则读取失败')]
        .filter(Boolean).map((message) => '<p>' + esc(message) + '</p>').join('');
      void htmlModal({ title: tr('当前生效规则'), html: '<ul>' + list + '</ul>' + note });
      take(); return;
    }
    if (hit.hasAttribute('data-cc-target-open')) {
      openTargetPicker(el, ctx); take(); return;
    }
    // #124：右栏「资源 ×N」chip → 玻璃抽屉（#115 modal 口径；默认不占常驻栏）。
    if (hit.hasAttribute('data-cc-dock-drawer')) { openResourceDrawer(el, ctx); take(); return; }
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
  // ③ 编辑会话目标只认宿主给的真 ref（多入口别名兼容）；缺席=普通 Agent 会话。
  CHAT.editTarget = editTargetFromWindow(typeof window !== 'undefined' ? window : null);
  el.innerHTML = screenShell(can, CHAT.readOnly, CHAT.editTarget, CHAT.sessionId);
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
  const backList = el.querySelector('[data-cc-back-list]');
  if (backList) backList.addEventListener('click', (ev) => {
    ev.preventDefault();
    const ctx2 = CHAT.ctx;
    if (ctx2 && typeof ctx2.go === 'function') ctx2.go('chat');
  });
  // R-UX-10 二次收紧（2026-11-28）：对话修改主通路预填——他屏（wf/obj）「对话修改」按钮置
  // __CC_CHAT_PREFILL__ 后跳转本屏，composer 预填一次即清（人审后发送——不自动发）。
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

  const sendBtn = el.querySelector('[data-cc-send]');
  const textTa = el.querySelector('[data-cc-text]');
  if (sendBtn && textTa) {
    sendBtn.addEventListener('click', () => {
      if (sendBtn.dataset.mode === 'steer' && CHAT.state && CHAT.state.running === true) {
        // 运行中=同位「停止」（C-02；插话走 Enter——同位双词形不互斥）
        doStop(el, f);
      } else {
        doSend(el, f);
      }
    });
    textTa.addEventListener('keydown', (ev) => {
      if (ev.key === 'Enter' && !ev.shiftKey) { ev.preventDefault(); doSend(el, f); }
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
  CHAT.timer = setInterval(() => {
    const root = CHAT.el && CHAT.el.isConnected ? CHAT.el : document.querySelector('.route-chat');
    if (!root || !root.isConnected) { clearInterval(CHAT.timer); CHAT.timer = 0; return; }
    const f2 = faces();
    if (!f2) return;
    refreshTranscript(root, f2);
    refreshSessionsSoon(root, f2);
  }, 3500);
}

/* 会话清单节流刷新（轮询侧 1/4 拍刷一次——行侧不每拍全量重绘）。 */
let sessTick = 0;
function refreshSessionsSoon(el, f) {
  sessTick++;
  if (sessTick % 4 !== 1) return;
  refreshSessions(el, f);
}

/** #/chat（list 全屏）与 #/chat/:agent、#/session/:id（详情页）—— #207 两级路由单入口分派。
 * 判别：只有会话 id 词形（uuid，含 session- 前缀）或 #/session/:id 才进详情；其余
 * （默认入口 + agent 词形如 core-headless + 旧深链）一律落 list——「默认 chat / core-headless
 * 页先展示 list」，不直接跳某条会话。 */
export function render(el, ctx) {
  /* #207 追补（用户 2026-12-02）：#/chatlist[/:agent] 是 list 的一等词形——
   * 点「会话 core-headless」要落在 /chatlist/core-headless 的清单页，而不是详情页。 */
  const routeName = String(ctx.route || '');
  const listAgent = listAgentOf(routeName, ctx.params);
  if (routeName === 'chatlist') {
    if (LAST.paramKey !== 'chat/list' || LAST.locale !== getLocale() || LAST.agent !== listAgent) {
      LAST.route = routeName; LAST.paramKey = 'chat/list'; LAST.locale = getLocale(); LAST.agent = listAgent;
      listScreen(el, ctx, listAgent);
      return;
    }
    if (Date.now() - LIST_PAINT_AT >= 1500) {
      LIST_PAINT_AT = Date.now();
      void paintSessionList(el, faces(), { agent: listAgent });
    }
    return;
  }
  const id = ctx.params && ctx.params.id;       // #/session/:id
  const agent = ctx.params && ctx.params.agent; // #/chat/:agent | #/chat/:id
  const chatParam = String(agent == null ? '' : agent);
  const rawId = (id != null && id !== '') ? String(id) : (isUuid(chatParam) ? chatParam : '');
  if (!rawId) {
    /* 第一级：会话 list 全屏页（默认落点；agent 入口同落 list）。LAST 留键供切回详情时判 fresh。 */
    if (LAST.paramKey !== 'chat/list' || LAST.locale !== getLocale()) {
      LAST.route = String(ctx.route || ''); LAST.paramKey = 'chat/list'; LAST.locale = getLocale();
      listScreen(el, ctx);
      return;
    }
    // store 每帧重绘：清单拉取 1.5s 节流（运行徽标/时间仍随帧推进，不叠并发请求）。
    if (Date.now() - LIST_PAINT_AT >= 1500) {
      LIST_PAINT_AT = Date.now();
      void paintSessionList(el, faces());
    }
    return;
  }
  const paramKey = 'session/' + rawId;
  const fresh = LAST.route !== String(ctx.route || '') || LAST.paramKey !== paramKey || LAST.locale !== getLocale();
  LAST.route = String(ctx.route || ''); LAST.paramKey = paramKey; LAST.locale = getLocale();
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
