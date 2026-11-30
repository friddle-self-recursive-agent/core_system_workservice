/* chat.js —— 会话屏 v5 门面（R-ENG-7 #84 零语义拆分，2026-11-29）。
 * 对外导出面与 HEAD 完全一致：所有原导出函数/常量经 chat-state.js / chat-stage.js /
 * chat-dock.js / chat-apply.js / chat-stream.js 原样 re-export；本文件只留屏编排（屏骨架、
 * 统一事件委托、Apply 确认、screen 主体）与旧注释。函数体逐字保留 HEAD。
 * 依赖单向：本门面 → 各模块；任何模块都不 import 本文件（无环）。 */

import { esc } from '../core/format.js';
import { t as tr, getLocale } from '../core/i18n.js';
import { sessBacklinksHtml } from './chat-links.js';
export { sessBacklinksHtml } from './chat-links.js';
import { mountRefs, refTarget } from './chat-refs.js';
import { toast } from './modal.js';
import { faces, CHAT, LAST } from './chat-state.js';
import {
  dockRailHtml, paintDock, ensureDock, ensureCtxBar, refreshCtxChunks, openResourceDrawer,
} from './chat-dock.js';
import { openRefDetail } from './ref-detail.js';
import { paintStageTabs, refreshStageTabs } from './chat-stage.js';
import {
  editTargetFromWindow, setChatView, applySchemeValues, loadEditDoc, paintApply, openSchemeModal,
} from './chat-apply.js';
import {
  refreshSessions, refreshTranscript, bindRetry, pickSession,
} from './chat-stream.js';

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

/* ---------- 屏骨架 ---------- */

function composerHtmlInner(can, running) {
  const mode = running ? 'steer' : 'queue';
  return '<div class="chat-comp">' +
    '<textarea class="chat-text" data-cc-text rows="1" placeholder="' +
    esc(tr('提交需求／找文档／更新文档……')) + '"></textarea>' +
    '<button class="chat-send" data-cc-send data-mode="' + mode + '"' + (can ? '' : ' disabled') +
    ' title="' + esc(running ? tr('停止') : tr('发送')) + '">' +
    '<span class="chat-send-ico">' + (running ? '■' : '↑') + '</span></button>' +
    '</div>' +
    '<div class="chat-foot">' +
    esc(tr('Enter 发送 · Shift+Enter 换行')) +
    '</div>';
}
function screenShell(can, readOnly, editTarget) {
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
    '<div class="chat-meta" data-cc-meta></div></div>' +
    '<div class="chat-top-actions">' +
    '<button class="btn btn-chip sm" data-cc-side-toggle title="' + esc(tr('会话清单开合（默认收起，点开浮出）')) + '">' + esc(tr('会话列表')) + '</button>' +
    '<button class="btn btn-chip sm" data-cc-provider title="' + esc(tr('配置 OpenAIProvider（api-key 引用 / base 地址 / 模型分级）')) + '">Provider</button>' +
    '<span data-cc-state></span>' +
    '<button class="btn btn-chip sm" data-cc-new>' + esc(tr('新会话')) + '</button>' +
    '</div></div>' +
    (can ? '' : '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('会话')) + '</span></div><div class="card-b"><div class="small faint">' +
      esc(tr('对话功能尚未就绪——暂时无法显示转录或发送消息。')) + '</div></div></div>') +
    '<div data-sess-backlinks-slot class="chat-backlinks"></div>' +
    '<div class="chat-main' + (edit ? ' w4chat-edit' : '') + '" data-cc-main>' +
    '<aside class="chat-side">' +
    '<div class="chat-side-head">' + esc(tr('会话')) +
    '<span class="chat-side-new"></span></div>' +
    '<div class="chat-sess-list" data-cc-sessions><div class="chat-sess-day">' + esc(tr('会话现读中…')) + '</div></div>' +
    '</aside>' +
    /* #136：默认收起零占位；左缘把手点开浮出，不挤占转录列（与顶栏 toggle 同状态）。 */
    '<button class="chat-side-handle" data-cc-side-handle title="' + esc(tr('展开会话列表')) +
    '" aria-label="' + esc(tr('展开会话列表')) + '">›</button>' +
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
    '<div class="chat-note" data-cc-note></div>' +
    '</div></div>' +
    /* ② 资源栏：session 页与编辑页同族，常驻右列（ref 摘要 chip 点开细节弹窗）。
     * #136：引用条固定在本列顶部——composer 行不再被引用条挤占；零引用=槽空不占高。 */
    '<aside class="chat-right chat-dockrail" data-cc-right data-sidebar-right-tab data-dockkit-tab>' +
    '<div class="chat-refs-slot" data-cc-refs></div>' +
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
      ' [data-cc-apply-expand], [data-cc-scheme-expand], [data-cc-dock-drawer]') : null;
    if (!hit || !el.contains(hit)) return;
    const take = () => { ev.preventDefault(); ev.stopImmediatePropagation(); };
    const attr = (k) => String(hit.getAttribute(k) || '');
    if (hit.hasAttribute('data-cc-stage-tab')) {
      CHAT.stageTab = Number(attr('data-cc-stage-tab')) || 1; paintStageTabs(el); take(); return;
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
    // #124：右栏「资源 ×N」chip → 玻璃抽屉（#115 modal 口径；默认不占常驻栏）。
    if (hit.hasAttribute('data-cc-dock-drawer')) { openResourceDrawer(el, ctx); take(); return; }
  }, true);
  el.addEventListener('cc:apply-confirm', (ev) => {
    void openApplyView(el, ctx, ev && ev.detail && typeof ev.detail === 'object' ? ev.detail : null);
  });
}
/* ---------- 屏主体 ---------- */

/** 默认左栏开合（#136 用户裁决 2026-11-30：全场景默认收起零占位——具体会话深链与 agent
 * 入口一视同仁；仅 localStorage 记忆为开时展开）。纯函数 node 直测；id 留签名兼容。 */
export function defaultSideOpen(id, stored) {
  void id;
  return stored === true || stored === '1';
}

/** 开合状态落盘（#116 同交互语言：localStorage 记忆；隐私模式缺席=静默不阻断）。 */
function setSideOpen(el, open) {
  paintSideToggle(el, open);
  try { localStorage.setItem('cc.chatSideOpen', open ? '1' : '0'); } catch { /* 存储缺席=静默 */ }
}

function paintSideToggle(el, open) {
  const main = el.querySelector('[data-cc-main]');
  if (main) main.classList.toggle('side-open', !!open);
  const aside = el.querySelector('.chat-side');
  if (aside) aside.setAttribute('aria-hidden', open ? 'false' : 'true');
  const btn = el.querySelector('[data-cc-side-toggle]');
  if (btn) {
    btn.classList.toggle('acc', !!open);
    btn.setAttribute('aria-pressed', open ? 'true' : 'false');
  }
}

/** 会话屏 v5：两段式全高对话面（会话/原文列 + 资源栏；编辑态原文落在会话列顶部）。 */
function dialogScreen(el, ctx, sideOpen) {
  const f = faces();
  const can = !!(f && typeof f.send === 'function');
  CHAT.el = el;
  CHAT.ctx = ctx;
  // ③ 编辑会话目标只认宿主给的真 ref（多入口别名兼容）；缺席=普通 Agent 会话。
  CHAT.editTarget = editTargetFromWindow(typeof window !== 'undefined' ? window : null);
  el.innerHTML = screenShell(can, CHAT.readOnly, CHAT.editTarget);
  el.classList.add('route-chat');
  CHAT.dockTabs = []; CHAT.dockActive = ''; CHAT.stageTab = 1; CHAT.stageWritebacks = [];
  CHAT.apply = null; CHAT.applySeq = 0; setChatView(el, 'chat');
  wireWorkspace(el, ctx);
  ensureDock(el, true);
  paintStageTabs(el);
  if (CHAT.editTarget) void loadEditDoc(el, ctx, CHAT.editTarget);
  paintSideToggle(el, sideOpen !== false);
  const sideToggle = el.querySelector('[data-cc-side-toggle]');
  if (sideToggle) sideToggle.addEventListener('click', () => {
    const main = el.querySelector('[data-cc-main]');
    setSideOpen(el, !(main && main.classList.contains('side-open')));
  });
  const sideHandle = el.querySelector('[data-cc-side-handle]');
  if (sideHandle) sideHandle.addEventListener('click', () => setSideOpen(el, true));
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
    if (slot) slot.innerHTML = sessBacklinksHtml(ctx.store, CHAT.sessionId);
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
      CHAT.sessionId = String(r.data.sessionId);
      CHAT.lastSeq = 0; CHAT.painted = new Set();
      CHAT.lastNodes = []; CHAT.refsChunks = [];
      CHAT.dockTabs = []; CHAT.dockActive = ''; CHAT.apply = null;
      ensureDock(el, true); setChatView(el, 'chat');
      refreshSessions(el, f);
      refreshTranscript(el, f);
      ensureCtxBar(el, CHAT.sessionId);
      refreshCtxChunks(el);
      void refreshStageTabs(el, ctx);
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
    textTa.addEventListener('input', () => autoGrow(textTa));
  }
  // 示例 chips（C-10：点击填 composer 真实可发——不放假对话）
  el.addEventListener('click', (ev) => {
    const s = ev.target.closest('[data-cc-sample]');
    if (!s) return;
    const ta = el.querySelector('[data-cc-text]');
    if (ta) { ta.value = s.textContent.trim(); autoGrow(ta); ta.focus(); }
  });
  // issue #67 ①：详情元数据 uuid 复制锚（剪贴板缺席=静默，不冒充成功）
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
        }).catch(() => { /* 剪贴板缺席=静默（不冒充成功） */ });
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
  void refreshStageTabs(el, ctx);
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

/** #/chat/:agent 与 #/session/:id —— 自有对话界面。 */
export function render(el, ctx) {
  const id = ctx.params && ctx.params.id;
  const agent = ctx.params && ctx.params.agent;
  const paramKey = (id != null && id !== '') ? 'session/' + String(id) : 'chat/' + String(agent || '');
  const fresh = LAST.route !== String(ctx.route || '') || LAST.paramKey !== paramKey || LAST.locale !== getLocale();
  LAST.route = String(ctx.route || ''); LAST.paramKey = paramKey; LAST.locale = getLocale();
  if (fresh) {
    if (id != null && id !== '') CHAT.sessionId = String(id); // #/session/:id 直开
    else CHAT.sessionId = '';
    CHAT.readOnly = false; // 先按进行中渲染；清单到账后 applySessionLife 权威复核归档态
    CHAT.pending = [];
    CHAT.failed = [];
    CHAT.lastSeq = 0;
    CHAT.painted = new Set();
    CHAT.lastNodes = [];
    CHAT.refsChunks = [];
    CHAT.paintRefs = null;
    CHAT.ctx = ctx;
    CHAT.dockTabs = []; CHAT.dockActive = ''; CHAT.stageTab = 1; CHAT.stageWritebacks = [];
    CHAT.apply = null; CHAT.applySeq = 0; CHAT.view = 'chat';
    let storedSide = null;
    try { storedSide = localStorage.getItem('cc.chatSideOpen'); } catch { /* 隐私模式=默认收起 */ }
    dialogScreen(el, ctx, defaultSideOpen(id, storedSide));
    if (id == null && agent) {
      // #/chat/<agent>：清单到账后选最新一条（宿主档案；blank 优先复用）——零手填
      const f = faces();
      if (f) setTimeout(async () => {
        if (CHAT.sessionId) return;
        const r = await f.sessions();
        const items = (r.status === 200 && r.data && Array.isArray(r.data.items)) ? r.data.items : [];
        const pick = items.filter((s) => s && s.sessionId)
          .sort((a, b) => (Number(b.updatedAt) || 0) - (Number(a.updatedAt) || 0))[0];
        if (pick && !CHAT.sessionId && CHAT.el === el) {
          pickSession(el, f, String(pick.sessionId));
        }
      }, 700);
    }
    return;
  }
  const f = faces();
  if (f) refreshTranscript(el, f);
}
