/* system.js —— 系统页（issue #432：调度并发面板 + 保存并重启 cored 一体按钮）。
 *
 * 用户裁决（12-09）：「改值要重启 cored 才生效——这个 ok。加上自动重启按钮即可。」
 * 此前 taskScheduler 并发调整只能 SSH 改 scheme-runtime.yaml + 手动重启。本页通路：
 *   ① 调度并发面板：GET /v1/scheme/tunable 三值表单（maxConcurrent/perService/perRepo，
 *      注释行=字段说明）——保存=POST /v1/scheme/tunable 既有写面（只带差异叶子）；
 *   ② 「保存并重启」按钮：GET /v1/system/restart 预读（running run 数+supervisor 词形）
 *      → 二次确认弹窗（展示将中断的 running run 数——破坏性动作不静默）
 *      → 保存配置 → POST /v1/system/restart → 轮询 /v1/version commit 变化确认
 *      新进程就绪 → 重读配置展示新值生效；
 *   ③ admin-only：角色判定复用既有主体词形（X-Core-Subject 同源——
 *      explicitSubjectJson/defaultSubjectJson），roles 含 global/admin 才可见面板；
 *      服务端同闸兜底（403 词形原样呈现，前端判定只是入口可见性）。
 * 数据纪律：零前端自建状态；409 no-supervisor=诚实词形（「需手动拉起」），不冒充能重启。 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { chip, chipGo, screenHead } from '../render/chips.js';
import { confirmModal, toast } from './modal.js';
import { explicitSubjectJson, defaultSubjectJson } from '../core/api.js';

export const SYSTEM_ROUTE = 'system';

/* ---------- admin 角色判定（复用既有主体词形——与 api.js 请求头同源零双源） ---------- */

/** isAdminRoles 纯函数：roles 数组含 global/admin（带 role/ 前缀词形同认）。 */
export function isAdminRoles(roles) {
  return (Array.isArray(roles) ? roles : []).some((r) => String(r).replace(/^role\//, '') === 'global/admin');
}

/** isAdminSubjectJson 纯函数：主体 JSON（显式注入/登录记忆/操作员缺省同词形）→ admin 判定。
 *  解析失败=非 admin（fail-closed 不猜）。 */
export function isAdminSubjectJson(jsonStr) {
  try {
    const s = JSON.parse(String(jsonStr || ''));
    return isAdminRoles(s && s.roles);
  } catch {
    return false;
  }
}

/** currentIsAdmin 当前主体 admin 判定（渲染期入口可见性用）。 */
export function currentIsAdmin() {
  const explicit = typeof explicitSubjectJson === 'function' ? explicitSubjectJson() : '';
  if (explicit) return isAdminSubjectJson(explicit);
  return isAdminSubjectJson(typeof defaultSubjectJson === 'function' ? defaultSubjectJson() : '');
}

/* ---------- 调度并发面板（三值表单+注释行） ---------- */

export const CONCURRENCY_LEAVES = ['maxConcurrent', 'perService', 'perRepo'];

/** 面板 HTML（纯函数，node 直测）。data=GET /v1/scheme/tunable 载荷；opts.error=读取失败词形；
 *  opts.admin=false=非 admin 词形（面板整体不可见——admin-only 纪律）。 */
export function concurrencyPanelHtml(data, opts = {}) {
  if (opts.admin === false) {
    return '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('调度并发')) + '</span></div>' +
      '<div class="card-b small faint" data-sys-nonadmin>' +
      esc(tr('需 admin 角色（当前主体无 global/admin）——面板不可见，服务端同闸兜底。')) +
      '</div></div>';
  }
  const head = '<div class="card-h"><span class="h-title">' + esc(tr('调度并发')) + '</span>' +
    '<span class="small faint">' + esc(tr('spec.runtime.taskScheduler 三值——保存后调度器每拍热读生效')) + '</span></div>';
  if (opts.error) {
    return '<div class="card">' + head + '<div class="card-b"><div class="note error" data-sys-error>' +
      esc(tr('scheme 可调字段读取失败：') + opts.error) + '</div></div></div>';
  }
  if (!data) {
    return '<div class="card">' + head + '<div class="card-b small faint" data-sys-loading>' + esc(tr('现读中…')) + '</div></div>';
  }
  const writable = data.writable !== false;
  const values = (data.values && data.values.taskScheduler) || {};
  const descs = {
    maxConcurrent: tr('全局并发上限——6 个核心开发的并发总闸'),
    perService: tr('同服务并发上限（键=scopeRef 归一）'),
    perRepo: tr('同仓并发上限（键=touches.repos；缺省 1=串行）'),
  };
  const rows = CONCURRENCY_LEAVES.map((leaf) => {
    const v = values[leaf];
    return '<div class="row gap" data-sys-row="' + esc(leaf) + '" style="align-items:center;margin-bottom:6px">' +
      '<label style="min-width:130px" for="sys-' + esc(leaf) + '">' + esc(tr('taskScheduler.') + leaf) + '</label>' +
      '<input class="input" type="number" min="1" step="1" id="sys-' + esc(leaf) + '"' +
      ' data-sys-leaf="' + esc(leaf) + '" value="' + (v == null ? '' : esc(String(v))) + '"' +
      (writable ? '' : ' disabled') + ' />' +
      '<span class="small faint">' + esc(descs[leaf] || '') + '</span>' +
      '</div>';
  }).join('');
  const readOnlyNote = writable ? '' :
    '<div class="note error" data-sys-readonly>' + esc(data.readOnlyReason || tr('只读部署：写面未开启')) + '</div>';
  return '<div class="card">' + head +
    '<div class="card-b">' +
    '<div class="small faint" data-sys-source style="margin-bottom:6px">' + esc(tr('来源：') + (data.source || tr('（内存态，无落盘来源）'))) + '</div>' +
    readOnlyNote +
    '<div class="note" data-sys-note hidden></div>' +
    rows +
    '<label class="small" style="display:block;margin:8px 0" data-sys-designack-row>' +
    '<input type="checkbox" data-sys-designack /> ' +
    esc(tr('design 先行：我已先改/确认设计文档（concepts/scheme.md）——不勾选保存将被 409 design-first 拒绝')) +
    '</label>' +
    '<div class="row gap">' +
    '<button type="button" class="btn btn-secondary" data-sys-save' + (writable ? '' : ' disabled') + '>' + esc(tr('保存')) + '</button>' +
    '<button type="button" class="btn btn-primary" data-sys-restart' + (writable ? '' : ' disabled') + '>' + esc(tr('保存并重启')) + '</button>' +
    '<button type="button" class="btn btn-ghost sm" data-sys-reload>' + esc(tr('重新现读')) + '</button>' +
    '</div>' +
    '<div class="small faint" data-sys-restart-state style="margin-top:8px"></div>' +
    '</div></div>';
}

/** 表单现值收集（DOM → {leaf: Number}；空串=未填不参与 diff）。 */
export function collectConcurrencyForm(root) {
  const now = {};
  (root || document).querySelectorAll('[data-sys-leaf]').forEach((inp) => {
    const v = String(inp.value || '').trim();
    if (v !== '') now[inp.getAttribute('data-sys-leaf')] = Number(v);
  });
  return now;
}

/** diff（纯函数）：只收与 base 不同的三值叶子（save 只 POST 变更字段——#290 同口径）。 */
export function diffConcurrency(base, now) {
  const out = {};
  for (const leaf of CONCURRENCY_LEAVES) {
    const n = now ? now[leaf] : undefined;
    if (!Number.isFinite(Number(n))) continue;
    const b = base ? base[leaf] : undefined;
    if (Number(b) === Number(n)) continue;
    out[leaf] = Number(n);
  }
  return out;
}

/** 二次确认弹窗正文（纯函数——展示将中断的 running run 数与 supervisor 词形）。 */
export function restartConfirmBody(runningRuns, supervised, changes) {
  const changed = Object.keys(changes || {});
  return esc(tr('这是一次破坏性动作：cored 将优雅退出并由 start-cored.sh 拉起，')) + '\n' +
    esc(tr('将中断 ') + String(Number(runningRuns) || 0) + tr(' 个 running run（在途 LLM 调用一并终止）。')) + '\n' +
    esc(tr('重启前已逐 run 落 on=config-restart 留痕（Actor=user）供恢复后对账。')) + '\n' +
    (supervised
      ? esc(tr('外部 supervisor 在场——退出后自动拉起，轮询 /v1/version commit 确认就绪。'))
      : esc(tr('警告：无外部 supervisor——退出后需手动拉起（SSH 跑 start-cored.sh）。'))) +
    (changed.length ? '\n' + esc(tr('将保存：') + changed.map((k) => k + '=' + String(changes[k])).join(', ')) : '');
}

/* ---------- commit 轮询（重启就绪判据） ---------- */

/** pollVersionCommit：轮询 GET /v1/version 直到 commit 与 prev 不同（新进程就绪）。
 *  prev 为空串（版本未注入）=退化为「面恢复可达」判据（连续两次 200 即算就绪——诚实降级，
 *  不冒充 commit 对齐）。超时={ok:false, reason:'timeout'}；opts 可注入 intervalMs/timeoutMs
 *  （测试用小值）。 */
export async function pollVersionCommit(versionFn, prevCommit, opts = {}) {
  const interval = Number(opts.intervalMs) || 2000;
  const timeout = Number(opts.timeoutMs) || 90000;
  const sleep = (ms) => new Promise((res) => setTimeout(res, ms));
  const start = Date.now();
  let seenOK = 0;
  while (Date.now() - start < timeout) {
    await sleep(interval);
    let r = null;
    try { r = await versionFn(); } catch { r = null; }
    if (r && r.ok && r.data) {
      const commit = String(r.data.commit || r.data.shortCommit || '');
      if (prevCommit) {
        if (commit && commit !== prevCommit) return { ok: true, commit };
      } else {
        seenOK++;
        if (seenOK >= 2) return { ok: true, commit };
      }
    }
  }
  return { ok: false, reason: 'timeout' };
}

/* ---------- render 装配 ---------- */

const SYS_WIRED = new WeakSet();

export function render(el, ctx) {
  const admin = currentIsAdmin();
  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('系统'), tr('调度并发与 cored 重启——改值生效的一站式通路'),
      chipGo(tr('对象工作台'), 'obj', 'mute', false)) +
    '<div style="margin-top:12px">' + concurrencyPanelHtml(null, { admin }) + '</div>' +
    '</div>';
  if (!admin) return; // admin-only：面板不可见即零装配（服务端同闸兜底）
  void paint(el, ctx);
  if (SYS_WIRED.has(el)) return;
  SYS_WIRED.add(el);
  el.addEventListener('click', (ev) => {
    const hit = ev.target && ev.target.closest
      ? ev.target.closest('[data-sys-save],[data-sys-restart],[data-sys-reload]') : null;
    if (!hit || !el.contains(hit)) return;
    ev.preventDefault();
    if (hit.hasAttribute('data-sys-reload')) { void paint(el, ctx); return; }
    if (hit.hasAttribute('data-sys-save')) { void saveOnly(el, ctx); return; }
    void saveAndRestart(el, ctx);
  });
}

async function paint(el, ctx, note) {
  const r = await ctx.api.request('v1/scheme/tunable');
  if (!el.isConnected) return;
  const admin = currentIsAdmin();
  if (!r.ok) {
    const box = el.querySelector('[data-sys-note]');
    el.innerHTML = '<div class="view-inner">' +
      screenHead(tr('系统'), tr('调度并发与 cored 重启——改值生效的一站式通路')) +
      '<div style="margin-top:12px">' + concurrencyPanelHtml(null, { admin, error: String(r.status || 0) + (r.error ? ' · ' + String(r.error) : '') }) + '</div>' +
      '</div>';
    if (box && note) { box.hidden = false; box.textContent = note; }
    return;
  }
  const data = r.data || {};
  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('系统'), tr('调度并发与 cored 重启——改值生效的一站式通路'),
      chipGo(tr('对象工作台'), 'obj', 'mute', false)) +
    '<div style="margin-top:12px">' + concurrencyPanelHtml(data, { admin }) + '</div>' +
    '</div>';
  el.__sysBase = (data.values && data.values.taskScheduler) || {}; // diff 基准
  if (note) {
    const box = el.querySelector('[data-sys-note]');
    if (box) { box.hidden = false; box.textContent = note; }
  }
}

function collectChanges(el) {
  const now = collectConcurrencyForm(el);
  return diffConcurrency(el.__sysBase || {}, now);
}

function designAckOf(el) {
  const box = el.querySelector('[data-sys-designack]');
  return !!(box && box.checked);
}

function setNote(el, text, isError) {
  const box = el.querySelector('[data-sys-note]');
  const state = el.querySelector('[data-sys-restart-state]');
  if (box) { box.hidden = !text; if (text) box.textContent = text; box.className = isError ? 'note error' : 'note'; }
  if (state && text) { state.textContent = text; state.style.color = isError ? 'var(--danger)' : ''; }
}

function saveErrWord(r) {
  let msg = tr('保存失败（') + String(r.status) + '）: ' + String(r.error || '');
  if (r.status === 409 && r.data && r.data.reason === 'design-first') {
    const dd = (r.data.designDoc && (r.data.designDoc.repo + '/' + r.data.designDoc.path)) || 'core_design/concepts/scheme.md';
    msg = tr('design 先行：scheme 字段改动默认必须先触发改设计文档——') +
      ' #/designdoc/' + encodeURIComponent(dd.split('/')[0]) + '/' + encodeURIComponent(dd.split('/').slice(1).join('/')) + '/edit' +
      tr(' 落文档后勾选确认重放。');
  }
  return msg;
}

async function saveTunable(el, ctx, changes) {
  const r = await ctx.api.request('v1/scheme/tunable', {
    method: 'POST',
    body: { values: { taskScheduler: changes }, fieldManager: 'console:system-page', reasonRef: 'issue#432', designAck: designAckOf(el) },
  });
  if (!el.isConnected) return { ok: false };
  if (!r.ok) {
    setNote(el, saveErrWord(r), true);
    toast(esc(saveErrWord(r)), 'error');
    return { ok: false };
  }
  return { ok: true, data: r.data || {} };
}

/** 仅保存（不重启）：三值差异 POST。 */
async function saveOnly(el, ctx) {
  const changes = collectChanges(el);
  if (!Object.keys(changes).length) { setNote(el, tr('无变更字段——未发送请求')); return; }
  const r = await saveTunable(el, ctx, changes);
  if (r.ok) await paint(el, ctx, tr('已保存并热生效（') + Object.keys(changes).join(', ') + tr('）——调度器每拍现读，下一拍生效零重启'));
}

/** 保存并重启：预读（running 数）→ 确认弹窗 → 保存 → POST restart → 轮询 commit → 重读展示新值。 */
async function saveAndRestart(el, ctx) {
  const changes = collectChanges(el);
  // 预读：running run 数 + supervisor 词形（面缺席/失败=诚实词形，不冒充零运行）。
  const pre = await ctx.api.systemRestartPreview();
  if (!el.isConnected) return;
  if (!pre.ok) {
    setNote(el, tr('重启预读失败（') + String(pre.status || 0) + '）：' + String(pre.error || '') + tr('——未执行任何动作'), true);
    return;
  }
  const pd = pre.data || {};
  if (pd.supervised === false) {
    // 无 supervisor=诚实报「需手动拉起」——不发重启请求不冒充（服务端同闸 409 兜底）。
    setNote(el, tr('无外部 supervisor（') + 'CORE_SYSTEM_RESTART_SUPERVISED' + tr(' 缺席）——本机退出后无人拉起，需手动重启（SSH 跑 start-cored.sh）'), true);
    return;
  }
  const ok = await confirmModal({
    title: tr('保存并重启 cored'),
    body: restartConfirmBody(pd.runningRuns, pd.supervised === true, changes),
    confirmText: tr('确认重启'),
    danger: true,
  });
  if (!ok) return;
  if (Object.keys(changes).length) {
    const sr = await saveTunable(el, ctx, changes);
    if (!sr.ok) return; // 保存失败=中止重启（错误词已上屏）
  }
  // 记录重启前 commit（轮询判据——缺席=空串走面恢复降级判据）。
  let prevCommit = '';
  try {
    const v = await ctx.api.version();
    if (v && v.ok && v.data) prevCommit = String(v.data.commit || '');
  } catch { /* 读面缺席=空串降级 */ }
  const rr = await ctx.api.systemRestart('console:system-page');
  if (!el.isConnected) return;
  if (!rr.ok) {
    setNote(el, tr('重启受理失败（') + String(rr.status || 0) + '）：' + String(rr.error || ''), true);
    return;
  }
  const rd = rr.data || {};
  setNote(el, tr('已受理——将中断 ') + String(Number(rd.runningRuns) || 0) + tr(' 个 running run（已落 on=config-restart 留痕）；轮询 /v1/version 等新进程就绪…'));
  const done = await pollVersionCommit(() => ctx.api.version(), prevCommit);
  if (!el.isConnected) return;
  if (!done.ok) {
    setNote(el, tr('重启等待超时（90s）——commit 未变化/面未恢复。请检查 start-cored.sh 是否拉起新进程；配置已保存。'), true);
    return;
  }
  const after = await ctx.api.request('v1/scheme/tunable');
  const nowVals = (after.ok && after.data && after.data.values && after.data.values.taskScheduler) || {};
  const lines = CONCURRENCY_LEAVES.map((k) => k + '=' + String(nowVals[k] == null ? '（缺省）' : nowVals[k])).join(', ');
  setNote(el, tr('重启完成（commit ') + String(done.commit || tr('未注入')) + tr('）——新值生效：') + lines);
  await paint(el, ctx, tr('重启完成（commit ') + String(done.commit || tr('未注入')) + tr('）——新值生效：') + lines);
}
