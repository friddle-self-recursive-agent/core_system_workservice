/* home.js —— console 自有首页（#107 用户裁决 2026-11-29）：首屏=品牌问候 + 主线入口 +
 * 会话（dsh）入口 + 部署视图入口 + 左下角 Fio 版本行。DeepSeek 式大 composer 退居
 * #/chat/<agent> 会话屏，不再占据默认首页主体；本屏只把会话作为一个可点入口。
 * heroComposerHtml / bindHeroComposer / submitHome 原样保留（既有复用与机械验收不变）。
 * 版本行读 GET /v1/version（构建注入），缺席诚实显示「版本未注入」——不编造版本号/commit。
 * 组件复用：heroComposerHtml 仍是统一的对话输入版型，首页不再直接内嵌。 */
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { FIO_HI, FIO_SUB, FIO_QUESTIONS, MORE_SAMPLES } from '../core/fio-intro.js';
import { BRAND } from '../core/brand.js';
import { loadYaml } from '../render/md.js';
import { chatFaces } from '../core/core-faces.js';
import { isTerminalRun } from './workflow-parts.js';
/* T-UI-01：待审数=GET /v1/inbox 单源（与侧栏徽标/总览 KPI 同一响应同一函数）。 */
import { pendingCountOf, refreshPendingInbox, cachedPendingInbox } from '../core/pending-counts.js';

/** #125 开始页信息条：三条真实计数（待审/进行中/关注报告），缺省/缺席一律 0，不编造。
 * T-UI-01：待审口径改读 GET /v1/inbox（可选第二参 inbox——模块 30s 缓存内的同一响应）；
 * inbox 缺席时保留旧 store 口径兜底（读面缺席=诚实降级，不冒充）。 */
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
    item(tr('关注报告'), c.reports, 'report') + '</div>';
}

/** T-UI-01：信息条注水——用 /v1/inbox 单源待审数回填 [data-home-info]（首帧缓存值先上屏，
 * 拉取完成且路由未切走=原地重绘，不再永远是「待审 0」）。 */
async function hydrateHomeInfo(el, ctx) {
  const counts = homeInfoCountsOf(ctx && ctx.store, cachedPendingInbox());
  const paint = (inbox) => {
    if (!el.isConnected) return;
    const bar = el.querySelector('[data-home-info]');
    if (bar) bar.outerHTML = homeInfoBarHtml(homeInfoCountsOf(ctx && ctx.store, inbox));
  };
  paint(cachedPendingInbox());
  try {
    const ib = await refreshPendingInbox(ctx && ctx.api);
    if (ib) paint(ib);
  } catch { /* 读面缺席=保留首帧值 */ }
}

function faces() {
  /* issue #236：宿主面缺席时回落 core 内置会话（同一套 create/send 词形）。 */
  return chatFaces();
}

/** rootAgent.defaultTasks scheme 投影（issue #67 ④）：Agent 对象 content(YAML) → 默认问题列表；
 * 对象缺席 / 非字符串数组 / 解析失败=内置缺省三问兜底（诚实降级，不冒充 scheme 命中）。 */
export function defaultTasksOf(content) {
  try {
    const doc = loadYaml(content);
    const spec = (doc && typeof doc === 'object' && doc.spec && typeof doc.spec === 'object') ? doc.spec : null;
    const raw = spec && spec.defaultTasks;
    if (Array.isArray(raw)) {
      const out = raw.map((x) => String(x == null ? '' : x).trim()).filter(Boolean).slice(0, 12);
      if (out.length) return out;
    }
  } catch { /* 缺对象/坏 YAML=内置兜底 */ }
  return FIO_QUESTIONS.slice();
}

/** 示例 chips（issue #61/#67）：默认态放默认三问（scheme 投影或内置兜底）；旧功能示例折叠收起。
 * #391（页面审计 #/home P2 溢出判决）：chips 行可换行（nowrap→wrap；行宽=容器宽），
 * 「更多示例」展开行随流下移——1280 视口零横向溢出（R-UX-11）；示例四项仍真实可发（不丢）。 */
function samplesHtml(tasks) {
  const q = (s) => '<button type="button" class="home-tool" data-home-sample="' + esc(s) + '">' + esc(tr(s)) + '</button>';
  const list = (Array.isArray(tasks) && tasks.length) ? tasks : FIO_QUESTIONS;
  return list.map(q).join('') +
    '<details class="home-more"><summary>' + esc(tr('更多示例')) + '</summary>' +
    MORE_SAMPLES.map(q).join('') + '</details>';
}

/** DeepSeek 式大 composer（home 与总览大屏共用；不含标题）。 */
export function heroComposerHtml(tasks) {
  return '<div class="home-box" data-home-box>' +
    '<textarea class="home-text" data-home-text rows="2" placeholder="' +
    esc(tr('提交需求、找文档、更新文档……')) + '" aria-label="' + esc(tr('对话输入')) + '"></textarea>' +
    '<div class="home-bar">' +
    '<div class="home-tools"><span class="home-samples" data-home-samples>' +
    samplesHtml(tasks) + '</span>' +
    '</div>' +
    '<button type="button" class="home-send" data-home-send aria-label="' + esc(tr('发送')) + '" title="' + esc(tr('发送')) + '">' +
    '<span aria-hidden="true">↑</span></button>' +
    '</div></div>' +
    homeInfoBarHtml() +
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

/** 新会话创建失败 → 原因词形（纯函数，node 直测；#289：405/403 不再裸报数字——
 * 405=只读禁写（token 会话写面关断），403=权限拒绝；建议词形随行）。 */
export function sessionCreateErrorWordOf(status) {
  const s = Number(status) || 0;
  if (s === 405) return tr('新会话创建失败（405）——只读会话禁写：请登录或使用读写凭据后再对话');
  if (s === 403) return tr('新会话创建失败（403）——写面被拒（权限不足/只读会话）：请登录后再对话');
  if (s === 401) return tr('新会话创建失败（401）——需要登录：请先登录再对话');
  return '';
}

/** 发送：create（宿主发 id）→ send（queue）→ 进入会话屏。 */
export async function submitHome(el, ctx) {
  const ta = el.querySelector('[data-home-text]');
  const btn = el.querySelector('[data-home-send]');
  const text = String((ta && ta.value) || '').trim();
  if (!text) return false;
  const f = faces();
  if (!f || typeof f.send !== 'function' || typeof f.create !== 'function') {
    note(el, tr('对话通路未注入，消息未发送'));
    return false;
  }
  if (btn) btn.disabled = true;
  note(el, tr('正在创建会话…'));
  let sid = '';
  let crStatus = 0;
  try {
    const cr = await f.create();
    crStatus = Number((cr && cr.status) || 0);
    if (crStatus === 200 && cr.data && cr.data.sessionId) sid = String(cr.data.sessionId);
  } catch { /* 下方显式失败词形 */ }
  if (!sid) {
    if (btn) btn.disabled = false;
    // #289：失败词形带原因（405=只读禁写等）——不再裸「新会话创建失败（405）」。
    const reason = sessionCreateErrorWordOf(crStatus);
    note(el, reason || (tr('新会话创建失败') + '（' + (crStatus || '—') + '）'));
    return false;
  }
  note(el, tr('正在发送…'));
  let r;
  try {
    r = await f.send(sid, text);
  } catch (e) {
    r = { status: 0, data: { error: String((e && e.message) || e) } };
  }
  if (r && r.status === 200) {
    if (ta) ta.value = '';
    note(el, tr('已送达，正在打开会话…'));
    ctx.go(sessionRoute(sid));
    return true;
  }
  if (btn) btn.disabled = false;
  note(el, tr('发送失败') + '（' + String((r && r.status) || 0) +
    ((r && r.data && r.data.error) ? ' · ' + String(r.data.error) : '') + '）');
  return false;
}

/** 图片附加通路已随 #77 入口收敛退役（composer 只保留文本+示例 chips；会话内图片上传通路 chat 侧不变）。 */

/** 绑定 composer 行为（home 与总览大屏共用）。 */
export function bindHeroComposer(el, ctx) {
  const ta = el.querySelector('[data-home-text]');
  const btn = el.querySelector('[data-home-send]');
  if (!ta || !btn) return;
  ta.addEventListener('input', () => autoGrow(ta));
  ta.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' && !ev.shiftKey) { ev.preventDefault(); submitHome(el, ctx); }
  });
  btn.addEventListener('click', () => submitHome(el, ctx));
  // 事件委托（非逐枚绑定）：scheme 注水会替换 chips 节点，委托保证新 chips 仍真实可发。
  el.addEventListener('click', (ev) => {
    const b = ev.target.closest && ev.target.closest('[data-home-sample]');
    if (!b || !el.contains(b)) return;
    const full = String(b.getAttribute('data-home-sample') || '');
    if (!full) return;
    ta.value = full;
    autoGrow(ta);
    ta.focus();
  });
  autoGrow(ta);
}

/** 首页入口（#107）：四主线 + 会话（dsh）+ 部署视图。全部指向已注册路由，零臆造页面。 */
const HOME_ENTRIES = [
  ['welcome', '总览', '正在跑的任务、待办审批与服务状态一眼可读', '⌂'],
  ['tasks', '工作与流程', '任务与需求提案集中处理', '⊞'],
  ['workflows', '流程运行', '工作流运行记录与下钻', '⟳'],
  ['approvals', 'Agent 辅助', '询问等待与 Workflow 审批', '✓'],
  ['docs', '文档与资产', '文档、对象与设计说明', '▤'],
  ['chat', '会话', '和 Fio 对话', '▦'],
  ['deploy-status', '部署视图', '安装/重启声明、健康探针与版本可见', '⇧'],
];

/** 左下角版本行注水（#107）：读 /v1/version；缺席保留初渲染的「版本未注入」，
 * 不编造版本或 commit。读失败/路由已切走=静默保留诚实缺省。 */
async function hydrateBuild(el, ctx) {
  const verEl = el.querySelector('[data-home-version]');
  const commitEl = el.querySelector('[data-home-commit]');
  if (!verEl) return;
  const api = ctx && ctx.api;
  if (!api || typeof api.version !== 'function') return;
  let r;
  try {
    r = await api.version();
  } catch { return; }
  if (!el.isConnected) return; // 路由已切走=丢弃注水
  if (!(r && r.ok === true && r.data && typeof r.data === 'object')) return;
  const d = r.data;
  const ver = typeof d.version === 'string' ? d.version.trim() : '';
  const commit = typeof d.shortCommit === 'string' && d.shortCommit.trim()
    ? d.shortCommit.trim()
    : (typeof d.commit === 'string' ? d.commit.trim() : '');
  verEl.textContent = ver || tr('版本未注入');
  commitEl.textContent = commit ? 'commit ' + commit : (ver ? tr('commit 未注入') : '');
}

/** #/home —— console 自有业务首页（默认落地；非 dsh chat 外壳）。
 * 2026-12-02 用户裁决（#221 同批）：首页保留对话框且要好看看，对话一开始就进会话详情
 * （create→send→#/session/<id>，与旧 submitHome 同一条通路，零第二套实现）。 */
export function render(el, ctx) {
  const entries = HOME_ENTRIES.map(([route, label, desc, icon]) =>
    '<div class="home-entry" data-go="' + esc(route) + '" role="link" tabindex="0">' +
    '<span class="home-entry-ico" aria-hidden="true">' + icon + '</span>' +
    '<span class="home-entry-main"><b>' + esc(tr(label)) + '</b>' +
    '<span class="small faint">' + esc(tr(desc)) + '</span></span>' +
    '<span class="home-entry-arrow" aria-hidden="true">→</span></div>').join('');
  el.innerHTML = '<div class="home home-console">' +
    '<div class="home-hero">' +
    '<div class="home-glow" aria-hidden="true"></div>' +
    '<h1 class="home-title">' + esc(tr(FIO_HI)) + '</h1>' +
    '<div class="home-sub">' + esc(tr(FIO_SUB)) + '</div>' +
    heroComposerHtml() +
    '</div>' +
    '<div class="home-lower">' +
    '<div class="home-lower-head"><span>' + esc(tr('常用入口')) + '</span></div>' +
    '<div class="home-entries" data-home-entries>' + entries + '</div>' +
    '</div>' +
    '<div class="home-build" data-home-build>' +
    '<span class="home-build-brand">' + esc(BRAND) + '</span> ' +
    '<span class="home-build-ver" data-home-version>' + esc(tr('版本未注入')) + '</span>' +
    '<span class="home-build-commit small faint" data-home-commit></span>' +
    '</div></div>';
  bindHeroComposer(el, ctx);
  hydrateBuild(el, ctx);
  hydrateHomeInfo(el, ctx);
}
