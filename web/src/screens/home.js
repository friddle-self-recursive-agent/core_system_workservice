import { composerOptions, composerPanelHtml, composerToolsHtml, mountChatComposer } from './chat-composer.js';
import { attachmentSubmission, canSendFiles, fileComposerHtml, lockAttachmentComposer, mountFileComposer } from './chat-files.js';
import { chatDraft } from './chat-drafts.js';
import { authGeneration } from '../core/auth-navigation.js';
import { opening, resumeOpening } from './home-opening.js';
import { ATTENTION_OBJECT_ROUTE } from '../core/object-browse-route.js';
import { composerButton, suggestionButton } from '../ui/kit.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { FIO_HI, FIO_QUESTIONS } from '../core/fio-intro.js';
import { load as loadYaml } from 'js-yaml';
import { chatFaces } from '../core/core-faces.js';
import { isTerminalRunStatus as isTerminalRun } from './run-identity.js';
/* T-UI-01：待审数=GET /v1/inbox 单源（与侧栏徽标/总览 KPI 同一响应同一函数）。 */
import { pendingCountOf } from '../core/pending-counts.js';

/** #125 开始页信息条：三条真实计数（待审/进行中/关注报告），缺省/缺席一律 0，不编造。
 * T-UI-01：待审口径改读 GET /v1/inbox（可选第二参 inbox——模块 30s 缓存内的同一响应）；
 * inbox 缺席时保留旧 store 口径兜底。 */
export function homeInfoCountsOf(store, inbox) {
  const arr = (x) => Array.isArray(x) ? x : [];
  const get = (k) => (store && typeof store[k] === 'function' ? store[k]() : []);
  const pending = inbox
    ? pendingCountOf(inbox)
    : arr(get('drafts')).length +
      arr(get('events')).filter((e) => e && String(e.type) === 'ApprovalNeeded').length;
  const tasks = arr(get('tasks')).filter((x) => ['running', 'verifying'].includes(String(
    (x && x.status && (x.status.phase || x.status)) || (x && x.phase) || ''))).length;
  const runs = arr(get('runs')).filter((r) => {
    const st = String((r && (r.status || r.state)) || '');
    return st && !isTerminalRun(st);
  }).length;
  return { pending, running: tasks + runs, reports: arr(get('attention')).length };
}

/** 可点信息条（路由走 data-go 全局委托，点击直达对应工作区）。 */
export function homeInfoBarHtml(counts) {
  const c = counts || {};
  const item = (label, n, route) => '<span class="home-info-item click" data-go="' + esc(route) + '">' +
    esc(label) + ' <b>' + esc(String(Number(n) || 0)) + '</b></span>';
  return '<div class="home-info-bar" data-home-info>' +
    item(tr('待审'), c.pending, 'approvals') + '<span class="home-info-sep">·</span>' +
    item(tr('进行中'), c.running, 'tasks') + '<span class="home-info-sep">·</span>' +
    item(tr('关注报告'), c.reports, ATTENTION_OBJECT_ROUTE) + '</div>';
}

/** rootAgent.defaultTasks scheme 投影（issue #67 ④）：Agent 对象 content(YAML) → 默认问题列表；
 * 对象缺席 / 非字符串数组 / 解析失败=内置缺省三问兜底。 */
export function defaultTasksOf(content) {
  try {
    const doc = loadYaml(String(content ?? ''), { json: true });
    const spec = (doc && typeof doc === 'object' && doc.spec && typeof doc.spec === 'object') ? doc.spec : null;
    const raw = spec && spec.defaultTasks;
    if (Array.isArray(raw)) {
      const out = raw.map((x) => String(x == null ? '' : x).trim()).filter(Boolean).slice(0, 12);
      if (out.length) return out;
    }
  } catch { /* 缺对象/坏 YAML=内置兜底 */ }
  return FIO_QUESTIONS.slice();
}

function samplesHtml(tasks) {
  const items = Array.isArray(tasks) && tasks.length ? tasks : FIO_QUESTIONS;
  return items.slice(0, 3).map(suggestionButton).join('');
}

/** DeepSeek 式大 composer（home 与总览大屏共用；不含标题）。
 * 附件、引用、执行 Agent 与范围沿用会话输入框。 */
export function heroComposerHtml(tasks, { info = true } = {}) {
  return '<div class="home-box" data-home-box>' +
    '<textarea class="home-text" data-home-text rows="2" placeholder="' +
    esc(tr('输入消息，按 @ 引用对象')) + '" aria-label="' + esc(tr('对话输入')) + '"></textarea>' +
    fileComposerHtml({ actions: false }) + composerPanelHtml() +
    '<div class="home-bar">' + composerToolsHtml() + composerButton({ compact: true }) + '</div></div>' +
    '<div class="home-tools"><span class="home-samples" data-home-samples>' + samplesHtml(tasks) + '</span></div>' +
    (info ? homeInfoBarHtml() : '') +
    '<div class="home-note" data-home-note aria-live="polite"></div>';
}

/** 发送成功后的会话屏路由（会话 id 单段编码——#/session/<id>）。 */
export function sessionRoute(sessionId) {
  return 'session/' + encodeURIComponent(String(sessionId));
}

function note(el, msg) {
  const n = el.querySelector('[data-home-note]');
  if (n) n.textContent = String(msg || '');
}

/** textarea 自增长（2-8 行）。 */
function autoGrow(ta) {
  if (!ta) return;
  ta.style.height = 'auto';
  const max = 24 * 8 + 12;
  ta.style.height = Math.min(ta.scrollHeight, max) + 'px';
}

/** 新会话创建失败 → 原因形态（纯函数，node 直测；#289：405/403 不再裸报数字——
 * 405=只读禁写（token 会话写面关断），403=权限拒绝；建议形态随行）。 */
export function sessionCreateErrorWordOf(status) {
  const s = Number(status) || 0;
  if (s === 405) return tr('新会话创建失败（405）——只读会话禁写：请登录或使用读写凭据后再对话');
  if (s === 403) return tr('新会话创建失败（403）——写面被拒（权限不足/只读会话）：请登录后再对话');
  if (s === 401) return tr('新会话创建失败（401）——需要登录：请先登录再对话');
  return '';
}

/** 发送：create（宿主发 id）→ send（queue）→ 进入会话屏。 */
export async function submitHome(el, ctx) {
  const generation = authGeneration();
  let ta = el.querySelector('[data-home-text]');
  let btn = el.querySelector('[data-home-send]');
  const text = String((ta && ta.value) || '').trim();
  const f = chatFaces('create', 'send');
  const upload = typeof f?.sendFiles === 'function' ? attachmentSubmission(el, text) : null;
  if ((!text && !upload) || btn?.disabled) return false;
  if (!f || typeof f.send !== 'function' || typeof f.create !== 'function') {
    note(el, tr('对话通路未注入，消息未发送'));
    return false;
  }
  if (btn) { btn.disabled = true; btn.setAttribute?.('aria-busy', 'true'); }
  note(el, '');
  const options = composerOptions(el);
  const initial = opening(el, ta, text, upload, ctx);
  const reattach = () => {
    const active = initial.current();
    if (!active) return false;
    ({ el, ta, ctx } = active);
    btn = el.querySelector('[data-home-send]');
    return true;
  };
  lockAttachmentComposer(el, true);
  let sid = initial.sid;
  let crStatus = 0;
  let createError = '';
  try {
    const cr = sid ? { status: 200, data: { sessionId: sid } } : await f.create(options.selection ? { selection: options.selection } : undefined);
    crStatus = Number(cr?.status) || 0;
    createError = String(cr?.data?.error || '');
    if (crStatus === 200 && cr.data?.sessionId) sid = String(cr.data.sessionId);
  } catch (error) {
    createError = String(error?.message || error);
  }
  if (generation !== authGeneration()) return false;
  if (!sid) {
    const visible = reattach();
    initial.fail();
    if (!visible) return false;
    lockAttachmentComposer(el, false);
    if (btn) { btn.removeAttribute?.('aria-busy'); btn.disabled = !String(ta?.value || '').trim() && !canSendFiles(el); }
    // #289：失败形态带原因（405=只读禁写等）——不再裸「新会话创建失败（405）」。
    const reason = sessionCreateErrorWordOf(crStatus);
    note(el, reason || (tr('新会话创建失败') + '（' + (crStatus || tr('网络')) +
      (createError ? ' · ' + createError : '') + '）'));
    return false;
  }
  if (reattach()) note(el, tr('正在发送…'));
  let r;
  try {
    r = upload ? await f.sendFiles(sid, text, upload.files, upload.key, options)
      : await (f.sendInteractive ? f.sendInteractive(sid, text, options) : f.send(sid, text));
  } catch (e) {
    r = { status: 0, data: { error: String((e && e.message) || e) } };
  }
  const visible = reattach();
  if (r?.status === 200 || (r?.status === 202 && r.data?.accepted && r.data?.requestId)) {
    initial.finish(sid, r.data?.requestId || upload?.key);
    if (!visible) return true;
    lockAttachmentComposer(el, false, upload);
    note(el, tr('已送达，正在打开会话…'));
    ctx.go(sessionRoute(sid));
    return true;
  }
  initial.fail(sid);
  if (!visible) return false;
  lockAttachmentComposer(el, false);
  if (btn) { btn.removeAttribute?.('aria-busy'); btn.disabled = !String(ta?.value || '').trim() && !canSendFiles(el); }
  note(el, tr('发送失败') + '（' + String((r && r.status) || 0) +
    ((r && r.data && r.data.error) ? ' · ' + String((r && r.data && r.data.error) || '') : '') + '）');
  return false;
}

/** 绑定 composer 行为（home 与总览大屏共用）。 */
export function bindHeroComposer(el, ctx) {
  const ta = el.querySelector('[data-home-text]');
  const btn = el.querySelector('[data-home-send]');
  if (!ta || !btn) return;
  const updateComposer = () => {
    autoGrow(ta);
    if (!btn.hasAttribute?.('aria-busy')) btn.disabled = !String(ta.value || '').trim() && !canSendFiles(el);
  };
  const draft = chatDraft();
  mountFileComposer(el, ta, { draft, enabled: () => typeof chatFaces('create', 'send')?.sendFiles === 'function',
    changed: updateComposer, dropTarget: ta.parentElement });
  mountChatComposer(el, ta, ctx, draft);
  resumeOpening(el, ta, ctx, () => {
    lockAttachmentComposer(el, true);
    btn.setAttribute('aria-busy', 'true');
    btn.disabled = true;
  });
  ta.addEventListener('input', updateComposer);
  ta.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' && !ev.shiftKey && !ev.isComposing && ev.keyCode !== 229) { ev.preventDefault(); submitHome(el, ctx); }
  });
  btn.addEventListener('click', () => submitHome(el, ctx));
  // 事件委托（非逐枚绑定）：scheme 注水会替换 chips 节点，委托保证新 chips 仍真实可发。
  el.querySelector('[data-home-samples]')?.addEventListener('click', (ev) => {
    const b = ev.target.closest && ev.target.closest('[data-home-sample]');
    if (!b || !el.contains(b)) return;
    const full = String(b.getAttribute('data-home-sample') || '');
    if (!full) return;
    ta.value = full;
    ta.dispatchEvent(new ta.ownerDocument.defaultView.Event('input'));
    ta.focus();
  });
  updateComposer();
}

export function render(el, ctx) {
  el.innerHTML = '<div class="home home-console home-welcome"><section class="home-hero">' +
    '<h1 class="home-title">' + esc(tr(FIO_HI)) + '</h1>' +
    '<div class="home-setup-status" data-home-setup hidden></div>' +
    heroComposerHtml(undefined, { info: false }) +
    '<div class="home-chat-links"><a class="lk" href="#/chatlist">' + esc(tr('会话历史')) + '</a>' +
    '<a class="lk" href="#/report">' + esc(tr('关注报告')) + '</a>' +
    '<a class="lk" href="#/agent-design">' + esc(tr('Agent 设计')) + '</a>' +
    '<a class="lk" href="#/guide">' + esc(tr('使用指南')) + '</a>' +
    '<a class="lk" href="#/setup">' + esc(tr('设置向导')) + '</a></div></section></div>';
  bindHeroComposer(el, ctx);

  const setup = el.querySelector?.('[data-home-setup]');
  if (!setup || typeof ctx?.api?.request !== 'function') return;
  const { signal } = ctx;
  void ctx.api.request('v1/setup/state', { signal }).then((res) => {
    const state = res?.data;
    if (!res?.ok || !state?.needsSetup || signal?.aborted || !setup.isConnected) return;
    const reason = state.why === 'scheme-missing' ? '系统配置尚未就绪'
      : state.why === 'provider-missing' ? '模型接入尚未就绪' : '系统还有配置待完成';
    const setupRoute = 'setup';
    setup.innerHTML = '<span>' + esc(tr(reason)) + '</span> <a class="lk" href="#/' + setupRoute + '">' +
      esc(tr('继续配置')) + '</a>';
    setup.hidden = false;
  }).catch(() => {});
}
