/* welcome.js —— 总览大屏（2026-11-26 用户裁决：总览=大屏；§19.3 就地批闸+点火接通路）：
 *   统计条 + 当前循环卡 + 三大区（正在跑的 Workflows / 最近需要的审批 / 核心 Agent）。
 *   #/service/:name 复用同布局投影 ServiceDesc 视角（后续 ServiceAgent 登录即此视图）。
 * §19.3 变更：
 *   · 审批区一等行源=挂起 runs（status=suspended ∨ phase=AwaitingApproval）——行尾
 *     「批准继续 / 驳回终止」经 POST /core-console/event-pub 发布 ApprovalGranted /
 *     ApprovalRejected（involved=Workflow/<scope>/<workflow> 三段词形）；批准=run 沿
 *     声明相位序列续行，驳回=run 终态 Failed（confirm 文案写明）。
 *   · 循环卡「触发事件」接 LoopRequested 点火通路（发布中 disabled；成功=chip 词形+3s
 *     后重跑 hydrateLoop；失败=显式错误词形）。
 *   · 核心 Agent 行下注会话活性（GET /v1/sessions，60s 模块级缓存——本文件自持）。
 *   · 收件箱统计卡在快照缺席（null/undefined）时整卡不渲染（不是显示「—」）。
 * 零自建状态——一切来自 store（/v1/snapshot 基线 + patch 增量）；循环卡=GET /v1/loop/current
 * 现读（缺席/失败=诚实降级词形，不冒充无循环）。
 * #94（2026-11-29）：
 *   · 区一在跑判定改非终态闭合集 isTerminalRun（workflow-parts 导出，与后端
 *     terminalRunStatus 同源）——此前裸排 done/failed/canceled 漏 converged，8 条里 7 条
 *     终态幽灵冒充在跑；徽章出真实 status 词（RUN_CLS 色）+相位注记，终态词不再被相位名
 *     冒充；slice 前在途优先排序（suspended→running→其余）——挂死 run 不被挤出名额。
 *   · 区二归档行与审批中心同口径（pendingItems kind=event——Escalate 升级风暴/终态 run
 *     归档行出队，不再把 Escalate 当「最近需要的审批」主行）；挂起卡经 runTerminalIn
 *     现势终态出队（终态 run 不挂不可能决策，#57 案 B 同口径）。
 * #195（2026-11-30 用户裁决「这个界面真的很丑」——普通人视角重排）：
 *   · 空态收敛为单行灰字注记（不再占独立通栏巨卡）；循环空态给「点火下一轮」主按钮，
 *     终端命令只进 hover 提示；
 *   · 统计分两层：主指标（待审/收件箱/进行中任务）非零才进大数字深链行并带 ⓘ 口径，
 *     总量（在册对象/事件归档）收成一行小字，零值降灰退到小字行；
 *   · 挂起/进行中口径解释从正文移到指标卡 ⓘ，正文只留一句人话；
 *   · 「先处理这些」改标题下独立一行三张等宽入口卡（计数角标、基线对齐）；
 *   · 宽屏 top 栅格（主指标 + 循环卡）与待办栅格分栏，窄屏单列退化。 */

import { paintWhenReady } from '../core/paint.js';
import { esc, relAge, fmtNum, trunc } from '../core/format.js';
import { runTitleHtml, runDisplayTitle } from './run-title.js';
import { confirmModal, toast } from './modal.js';
import { runApprovalInfoOf, runApprovalInfoHtml, approvalDetailRouteOf } from './approvals.js';
import { pendingItems as approvalLedgerItems, pendingItemScope, runTerminalIn, runGrantedInLedger, draftKey } from './approvals-model.js';
import { chip, chipGo, emptyBox, objRoute } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { BRAND, BRAND_FULL } from '../core/brand.js';
import { isTerminalRun, RUN_CLS } from './workflow-parts.js';
/* T-UI-01：待处理计数单一事实源——GET /v1/inbox（模块 30s 缓存共享）；
 * 与首页胶囊/侧栏徽标同一响应同一函数（pendingCountOf），不再本页自算另一口径。 */
import { pendingCountOf as inboxPendingCountOf, inboxTotalOf, refreshPendingInbox, cachedPendingInbox } from '../core/pending-counts.js';

/* ── F-05：任务相位读取兼容扁平词形（/v1/tasks 简表 t.phase 与详情 t.status.phase 双词形）── */
function taskPhaseOf(x) {
  const s = x && x.status;
  return String((s && (s.phase || s)) || (x && x.phase) || '');
}

/* ── #195 指标分层：ⓘ 口径提示（hover 可见，正文不复读） ── */
function infoTip(text) {
  return text
    ? '<span class="stat-info" title="' + esc(text) + '" aria-label="' + esc(text) + '">ⓘ</span>'
    : '';
}

/* ── 摘要统计卡（非零主指标：大数字 + 可点深链 + ⓘ；零值降灰） ── */
function statCard(label, num, sub, route, cls, tip) {
  const zero = Number(num) === 0;
  return '<div class="stat ' + esc(cls || '') + (zero ? ' zero' : '') + '" data-go="' + esc(route) + '" role="link">' +
    '<div class="st-num">' + esc(fmtNum(num)) + '</div>' +
    '<div class="st-label">' + esc(label) + infoTip(tip) + '<span class="small faint">' + esc(sub || '') + '</span></div>' +
    '</div>';
}

/* 空态单行灰字注记（不占独立巨卡）。 */
function dashEmpty(text) {
  return '<div class="dash-empty">' + esc(text) + '</div>';
}

/* 总量指标收成一行小字；零值降灰，有值仍可点深链。 */
function totalsLine(items) {
  return '<div class="dash-totals">' + (items || []).map(([label, num, route]) => {
    const zero = Number(num) === 0;
    return '<span class="tot-item' + (zero ? ' zero' : '') + '"' +
      (route ? ' data-go="' + esc(route) + '" role="link"' : '') + '>' +
      esc(label) + ' <b>' + esc(fmtNum(num)) + '</b></span>';
  }).join('<span class="tot-sep"> · </span>') + '</div>';
}

/* #194 卡结构单一词形：全站 card 标准头=card-h + h-title（头高/基线/padding 同源）。
 * #195 重排后仍保留的卡（循环正常态）一律走此头行。 */
function cardHead(title, right) {
  return '<div class="card-h"><span class="h-title">' + esc(tr(title)) + '</span>' +
    (right ? '<span class="h-right">' + right + '</span>' : '') + '</div>';
}

/* ── 当前循环卡（GET /v1/loop/current 现读——字段缺席=不显示不编造；tasks.js 同槽复用） ── */
function loopCardHtml(data) {
  const d = data && typeof data === 'object' ? data : {};
  const fields = [
    [tr('循环'), d.loop != null ? d.loop : d.id],
    [tr('相位'), d.phase || d.state],
    [tr('负责'), d.agent || d.route],
    [tr('开始于'), d.startedAt ? (relAge(d.startedAt) || String(d.startedAt)) : (d.started_at ? (relAge(d.started_at) || String(d.started_at)) : null)],
    [tr('触发'), d.trigger || d.reason],
  ].filter(([, v]) => v != null && v !== '');
  const chips = fields.map(([k, v]) => chip(k + ': ' + v, 'mute')).join('');
  return '<div class="card report-loop">' + cardHead('当前循环') +
    '<div class="card-b">' +
    '<div class="report-loop-top">' + chip(tr('当前循环'), 'acc') + chips +
    '<span class="report-loop-acts"><span data-ignite-note></span>' +
    '<button class="btn btn-secondary sm" data-ignite="1" title="' + esc(tr('事件通路点火（命令：corectl loop）——点按拉起下一轮')) + '">' + esc(tr('触发事件')) + '</button></span>' +
    '</div></div></div>';
}

/* 点火按钮（LoopRequested → 桥接面拉起循环；§19.3 接 eventPub 通路）。 */
function bindIgnite(el, ctx) {
  const btn = el.querySelector('[data-ignite]');
  if (!btn) return;
  btn.addEventListener('click', async () => {
    if (btn.disabled) return;
    const note = el.querySelector('[data-ignite-note]');
    btn.disabled = true;
    btn.textContent = tr('点火中…');
    const r = await ctx.api.eventPub({
      type: 'LoopRequested',
      involved: 'ServiceDesc/core/core_system',
      dedupKey: 'console-ignite-' + Date.now(),
    });
    if (!el.isConnected) return;
    if (r && r.ok) {
      if (note) note.innerHTML = chip(tr('已注入 LoopRequested（queue 语义——桥接面拉起循环）'), 'ok');
      setTimeout(() => { if (el.isConnected) hydrateLoop(el, ctx); }, 3000);
    } else {
      btn.disabled = false;
      btn.textContent = tr('触发事件');
      if (note) note.innerHTML = chip(
        tr('点火失败（') + String((r && r.status) || '—') + ((r && r.error) ? ' ' + String(r.error) : '') + tr('）——可重试'),
        'danger');
    }
  });
}

/* 循环卡注水（现读不缓存——失败=降级词形；tasks.js 报告屏同槽位复用）。 */
export async function hydrateLoop(el, ctx) {
  const box = el.querySelector('[data-loop-box]');
  if (!box) return;
  const r = await ctx.api.loopCurrent();
  if (!el.isConnected || box.getAttribute('data-loop-box') === 'stale') return;
  if (!r.ok) {
    box.innerHTML = dashEmpty(tr('循环状态暂不可达（') + String(r.error || r.status) + tr('）。'));
    return;
  }
  if (!r.data || (!r.data.loop && !r.data.id && !r.data.phase)) {
    /* #195：空态=单行注记 + 卡内主按钮（发 LoopRequested，走既有事件通路）；命令只进提示。 */
    box.innerHTML = '<div class="dash-loop-idle">' + dashEmpty(tr('当前无进行中循环')) +
      '<span class="dash-loop-acts"><span data-ignite-note></span>' +
      '<button class="btn btn-primary sm" data-ignite="1" title="' + esc(tr('事件通路点火（命令：corectl loop）——点按拉起下一轮')) + '">' +
      esc(tr('点火下一轮')) + '</button></span></div>';
    bindIgnite(el, ctx);
    return;
  }
  box.innerHTML = loopCardHtml(r.data);
  bindIgnite(el, ctx);
}

/* #125 行动区在统计之前：审批/收件箱/任务三入口 + 待批行卡，存量统计退为紧凑数字条。
 * 挂起 run 与「进行中」数字同屏时显式解释判定口径（#94 同类矛盾收口）。
 * #195：标题下独立一行三张等宽入口卡（计数角标、基线对齐）——chips 不再挤标题行；
 *       待批预览移入栅格区，避免与栅格内的「最近需要的审批」重复出卡。 */
/* #195 / opt-01 计数单源：待审=审批中心同一份 pendingItems（草稿 ∪ 挂起 run ∪ 待批提案 ∪
 * ApprovalNeeded 活行，终态 run / 已决提案 / 探针稿已在该函数里出队）；收件箱=同一清单（#20）。
 *
 * 2026-12-04 实测（用户截图质疑「已批准怎么还在这里」的同批问题）：旧口径是「全部草稿 + 全部
 * ApprovalNeeded 归档行」——总览显示待审 10，而侧栏徽标与审批页都是 5；多出来的 8 条是已终态
 * run 的死账与已决提案的归档行，点进去一条都批不动。同一屏两个数=用户无法判断要不要动手，
 * 因此收敛到 pendingItems：徽标 / 总览 / 审批页**同一个数**。 */
function pendingCountOf(ctx, scope) {
  /* T-UI-01：单源优先——/v1/inbox 缓存在（系统视角，无 scope 收窄）即用服务端对账数；
   * Service 视角（scope 收窄）或读面缺席 = 回退本页 pendingItems 口径。 */
  const ib = cachedPendingInbox();
  if (ib && !scope) return inboxPendingCountOf(ib);
  try {
    const items = approvalLedgerItems(ctx) || [];
    if (!scope) return items.length;
    return items.filter((it) => pendingItemScope(it) === scope).length;
  } catch { return 0; }
}

function runningTaskCountOf(store, scope) {
  return (store.tasks() || []).filter((x) =>
    ['running', 'verifying'].includes(taskPhaseOf(x)) &&
    (!scope || String((x && (x.scope || (x.raw && x.raw.scope))) || '') === scope)).length;
}

/* #194 同款卡结构：等宽入口卡（主词 + 计数角标），基线对齐。 */
function entryCard(label, count, route, cls) {
  const n = Number(count) || 0;
  return '<div class="dash-entry ' + esc(cls || '') + '" data-go="' + esc(route) + '" role="link">' +
    '<span class="ent-title">' + esc(label) + '</span>' +
    '<span class="ent-badge' + (n > 0 ? '' : ' zero') + '">' + esc(fmtNum(n)) + '</span>' +
    '<span class="ent-arrow" aria-hidden="true">›</span></div>';
}

function actionZoneHtml(ctx, scope) {
  /* T-UI-01：入口卡计数=GET /v1/inbox 单源（refreshAfterPaint 负责拉取后原位重绘）。 */
  return '<div class="dash-action-zone" data-dash-action-zone data-scope="' + esc(scope) + '">' +
    '<div class="zone-h"><span class="zone-t">' + esc(tr('先处理这些')) + '</span></div>' +
    '<div class="dash-entry-row">' +
    entryCard(tr('Agent 辅助'), pendingCountOf(ctx, scope), 'approvals', 'warn') +
    entryCard(tr('收件箱'), inboxCountOf(ctx, scope), 'inbox', 'mute') +
    entryCard(tr('任务中心'), runningTaskCountOf(ctx.store, scope), 'tasks', 'mute') +
    '</div></div>';
}

/* ── 区块标题 ── */
function zoneHead(label, route, note) {
  return '<div class="zone-h"><span class="zone-t">' + esc(label) + '</span>' +
    (note ? '<span class="zone-note">' + esc(note) + '</span>' : '') +
    (route ? chipGo(tr('全部'), route, 'mute', false) : '') + '</div>';
}

/* ── 区一：正在跑的 Workflows（snapshot.runs 活体；空态显式；scope 收窄——F-10） ──
 * #94 终态闭合集过滤（isTerminalRun 单点——不再裸排词表漏 converged）；slice 前在途
 * 优先排序（suspended→running→其余）：8 个名额终态幽灵占满时，挂死 run 仍稳定在前。
 * 导出仅供 w6wel_ 单测直测（既有测试 home.js heroComposerHtml 同风格）。 */
export function runningWorkflowsHtml(ctx, scope) {
  const statusOf = (r) => String((r && (r.status || r.state)) || '');
  const runs = ctx.store.runs().filter((r) => {
    if (scope) {
      let hay = '';
      try { hay = JSON.stringify([r && r.scope, r && r.ownerScope, r && r.involved, r && r.route, r && r.workflow]); } catch { hay = ''; }
      if (!hay.includes(scope)) return false;
    }
    const st = statusOf(r);
    return st && !isTerminalRun(st); // #94：非终态闭合集（converged/failed/done/ok/success/canceled 全排除）
  });
  // opt-44：总览只展示前 8 条，其余用「另有 N 条」交代——避免一屏被历史挂起占满。
  const inflight = runs.sort((a, b) => prioOf(a) - prioOf(b) ||
    String(b.startedAt || '').localeCompare(String(a.startedAt || '')));
  const moreCount = Math.max(0, inflight.length - 8);
  const shown = inflight.slice(0, 8);
  const rows = shown.map((r) => {
    const wf = String(r.workflow || r.wf || '—');
    const phase = String(r.phase || r.state || '—');
    const st = statusOf(r);
    const started = r.startedAt ? (relAge(r.startedAt) || '') : '';
    const route = r.workflow ? 'wf/' + encodeURIComponent(wf) + '/r/' + encodeURIComponent(String(r.run != null ? r.run : '')) : 'workflows';
    /* #339 任务名优先：title 在=主标题为任务名（workflow+#run 降级小字）；缺席=旧词形回退
     * workflow@target 单点（runTitleHtml/runDisplayTitle）。 */
    const rowTitle = runTitleHtml(r, 26) ||
      ('<b class="mono">' + esc(trunc(runDisplayTitle(r), 26)) + '</b>');
    return '<div class="dash-row" data-go="' + esc(route) + '" role="link">' +
      '<div class="dr-main">' + rowTitle + '</div>' +
      /* #94：徽章=真实 status 词（非终态才在本区；RUN_CLS 上色），相位只作注记——
       * 不再拿相位名（Executing/Feedback）冒充运行状态。 */
      '<div class="dr-side">' + chip(st, RUN_CLS[st] || 'mute') +
      (st !== phase && phase !== '—' ? '<span class="small faint">' + esc(trunc(phase, 14)) + '</span>' : '') +
      /* service 节点挂起面（2026-11-27 session 裁决）：suspendWhy=service → service 会话执行中
       * 徽章（非审批挂起——审批一等行不收，workflow.md §1.3）。 */
      (String(r.suspendWhy || '') === 'service' ? chip(tr('service 会话执行中'), 'llm') : '') +
      (started ? '<span class="small faint">' + esc(started) + '</span>' : '') + '</div>' +
      '</div>';
  }).join('');
  if (!rows) return dashEmpty(tr('当前无进行中循环'));
  const more = moreCount > 0
    ? '<div class="small faint" style="padding:8px 12px">' + esc(tr('另有 ') + moreCount + tr(' 条在途（挂起/运行中）——去「流程运行」看全部')) + '</div>'
    : '';
  return '<div class="card">' + rows + more + '</div>';
}

/* #94 在途优先权重：挂起（含审批闸/服务挂死）最高，running 次之，其余在途靠后。 */
function prioOf(r) {
  const st = String((r && (r.status || r.state)) || '');
  if (st === 'suspended') return 0;
  if (st === 'running') return 1;
  return 2;
}

/* ── 区二：最近需要的审批 ──
 * 一等行源=挂起 runs（status=suspended ∨ phase=AwaitingApproval，service 挂起/终态 run
 * 出队）——行尾就地批闸按钮（批准=发布 ApprovalGranted，run 沿声明相位序列续行；驳回=
 * 发布 ApprovalRejected，run 终态 Failed——confirm 文案写明）。其后保留草稿行 ∪ 审批
 * 中心同口径归档/提案行（#94：ApprovalNeeded/Proposal——Escalate 不再当审批主行）。 */

/* run → 审批 involved 的 owner scope（involved 词形 Workflow/<scope>/<name> 优先，缺=global）。 */
function runOwnerScope(r) {
  const inv = String((r && (r.involved || r.route || '')) || '');
  const m = /^Workflow\/([^/\s]+)\//.exec(inv);
  if (m) return m[1];
  return String((r && (r.scope || r.ownerScope)) || '') || 'global';
}

function pendingRunsOf(ctx) {
  /* #146：fanout/service/self-approve 等非闸挂起不是审批对象（批准事件对它们零作用），
   * 不再冒充「待审批」；已批（ApprovalGranted 在册）同拍出队，与审批账一致。 */
  return ctx.store.runs().filter((r) => r && (
    String(r.status || r.state || '') === 'suspended' ||
    String(r.phase || '') === 'AwaitingApproval'))
    .filter((r) => !['fanout', 'service', 'self-approve'].includes(String(r.suspendWhy || '')))
    /* #94：终态 run 不挂不可能决策（#57 案 B 同口径——快照滞后时 join 现势） */
    .filter((r) => !runTerminalIn(ctx.store, r) && !runGrantedInLedger(ctx.store, r));
}

function pendingRunRowHtml(x, infoHtml = '') {
  const btnAttrs = (t) =>
    ' data-appr-' + t + '="1" data-appr-wf="' + esc(x.wf) + '" data-appr-scope="' + esc(x.scope) +
    '" data-appr-run="' + esc(x.run) + '" data-appr-key="' + esc(x.key) + '"';
  /* #160：run 类条目点击仍去运行详情（wf/:name/r/:n）——本行整行可点，批闸按钮由
   * bindApprovalGates stopPropagation 截住，不误触导航。 */
  const runRoute = (x.wf && x.run != null && x.run !== '')
    ? 'wf/' + encodeURIComponent(String(x.wf)) + '/r/' + encodeURIComponent(String(x.run)) : '';
  /* L-02：审批行「上标题+状态、下操作按钮」双行结构——窄列（1100px）不再硬塞
   * 5 个横向元素（core-workflow 断词/2h 折行/徽章挤压收口）。
   * 审批信息面（2026-11-27 三次裁决）：待批行带已更新文档/待批稿/闸前判断摘要——批准不再盲点。 */
    /* #339 审批行任务名优先（title 在=主文案为任务名；wf+#run 降级小字；右键可重命名）。 */
    const rowTitle = x.title
      ? '<b data-run-title="1" data-run="' + esc(x.run) + '" title="' + esc(tr('右键可重命名')) + '">' + esc(trunc(x.title, 22)) + '</b>' +
        (x.titleSource === 'manual' ? ' <span class="chip mute tiny">' + esc(tr('已手动重命名')) + '</span>' : '') +
        '<span class="small faint mono">' + esc(trunc(x.wf, 20)) + ' #' + esc(x.run) + '</span>'
      : '<b class="mono">' + esc(trunc(x.wf, 22)) + '</b>' +
        '<span class="small faint">#' + esc(x.run) + '</span>';
    return '<div class="dash-row appr-row" data-appr-row' + (runRoute ? ' data-go="' + esc(runRoute) + '" role="link"' : '') + '>' +
    '<div class="dr-main">' + chip(tr('待批'), 'warn') + rowTitle +
    chip(x.phase, 'warn') +
    (x.started ? '<span class="small faint">' + esc(x.started) + '</span>' : '') +
    (infoHtml ? '<div class="small" style="flex-basis:100%;margin-top:4px">' + infoHtml + '</div>' : '') +
    '</div>' +
    '<div class="appr-acts">' +
    /* V-04（2026-11-26 概念可见性批）：待批行加「运行详情」→ wf/:name/r/:n（此前泛链 absent——
     * 人批准前看不到 run 全貌）。#160：run 类行仍只去运行详情，不进审批详情页。 */
    (runRoute
      ? '<button class="btn btn-ghost sm" data-go="' + esc(runRoute) + '">' + esc(tr('运行详情')) + '</button>' : '') +
    '<button class="btn btn-chip sm"' + btnAttrs('grant') + '>' + esc(tr('批准继续')) + '</button>' +
    '<button class="btn btn-ghost btn-danger sm"' + btnAttrs('reject') + '>' + esc(tr('驳回终止')) + '</button>' +
    '</div></div>';
}

/* 就地批闸（confirmModal→eventPub→行消隐+快照重基；失败=toast 显式词形——2026-11-28 弹窗裁决，
 * style.md §3.3：原生 confirm/alert 禁用）。 */
function bindApprovalGates(el, ctx) {
  const act = async (btn, type) => {
    if (btn.disabled) return;
    const wf = btn.getAttribute('data-appr-wf') || '';
    const scope = btn.getAttribute('data-appr-scope') || 'global';
    const run = btn.getAttribute('data-appr-run') || '';
    const key = btn.getAttribute('data-appr-key') || run;
    const grant = type === 'ApprovalGranted';
    const ok = await confirmModal({
      title: grant ? tr('批准继续') : tr('驳回终止'),
      body: esc(grant
        ? tr('确认批准继续？这条运行会从当前等待点继续往下执行：')
        : tr('确认驳回终止？这条运行会立即终止并标记为失败，不能恢复：')) +
        ' <b class="mono">' + esc(wf) + ' #' + esc(run) + '</b>',
      confirmText: grant ? tr('批准') : tr('驳回'),
      danger: !grant,
    });
    if (!ok) return;
    btn.disabled = true;
    const runNo = Number(run) || 0;
    const r = await ctx.api.eventPub({
      type,
      involved: 'Workflow/' + (scope || 'global') + '/' + wf,
      dedupKey: 'console-' + key,
      ...(runNo > 0 ? { run: runNo } : {}),
    });
    if (r && r.ok) {
      const row = btn.closest('[data-appr-row]');
      // V-15：就地批闸后显示结果与已决台账指引（不静默消失）
      if (row) {
        row.innerHTML = '<div class="dr-main">' +
          chip(grant ? tr('已批准（ApprovalGranted 已发布）') : tr('已驳回（ApprovalRejected 已发布）'), 'ok') +
          '<span class="small faint">' + esc(tr('判定已落审批台账——快照重基后行集刷新。')) + '</span></div>' +
          '<div class="dr-side">' + chipGo(tr('查看已决台账 →'), 'approvals', 'acc', true, tr('审批页已决台账')) + '</div>';
      }
      ctx.api.snapshot().then((s) => { if (s && s.ok) ctx.store.init(s.data); });
    } else {
      btn.disabled = false;
      const verb = type === 'ApprovalGranted' ? tr('批准失败') : tr('驳回失败');
      toast(esc(verb + tr('（') + String((r && r.status) || '—') +
        ((r && r.error) ? ' ' + String(r.error) : '') + tr('）——run 仍在等审批，可重试。')), 'error');
    }
  };
  el.querySelectorAll('[data-appr-grant]').forEach((btn) =>
    btn.addEventListener('click', (ev) => { ev.stopPropagation(); act(btn, 'ApprovalGranted'); }));
  el.querySelectorAll('[data-appr-reject]').forEach((btn) =>
    btn.addEventListener('click', (ev) => { ev.stopPropagation(); act(btn, 'ApprovalRejected'); }));
}

/** #20 审批信息草稿行同样只认在账草稿（与 pendingItems 同一账本）——
 * 死稿/已忽略稿不再以「待审草稿 N 份」的名义留在总览 run 卡上。 */
function approvalInfoInLedger(ctx, wf, scope, run, startedAt) {
  const info = runApprovalInfoOf(ctx.store, wf, scope, run, startedAt);
  const live = new Set(approvalLedgerItems(ctx).filter((it) => it.kind === 'draft').map((it) => draftKey(it.draft)));
  info.drafts = (info.drafts || []).filter((s) => {
    const [kind, sc, name] = String(s).split('/');
    return kind && name && live.has(draftKey({ kind, scope: sc, name }));
  });
  return info;
}

/* #94 导出仅供 w6wel_ 单测直测。 */
export function pendingApprovalsHtml(ctx, scope) {
  const runRows = pendingRunsOf(ctx).slice(0, 8).map((r) => {
    const wf = String(r.workflow || r.wf || '');
    if (!wf) return '';
    if (scope) {
      const sc = runOwnerScope(r);
      if (sc !== scope) return '';
    }
    const run = String(r.run != null ? r.run : '');
    const key = (r.eventId != null && r.eventId !== '') ? String(r.eventId) : run;
    return pendingRunRowHtml({
      wf, run, key,
      scope: runOwnerScope(r),
      phase: String(r.phase || r.state || 'AwaitingApproval'),
      started: r.startedAt ? (relAge(r.startedAt) || '') : '',
      title: String(r.title || ''), titleSource: String(r.titleSource || ''),
    }, runApprovalInfoHtml(approvalInfoInLedger(ctx, wf, runOwnerScope(r), run, String(r.startedAt || ''))));
  }).filter(Boolean);
  // L-03 修复随行：pendingRunRowHtml 原模板尾部多余 '</div></div>' 已在行内闭合——无残留标签。
  /* #20：审批区草稿行同读 pendingItems（与收件箱计数、审批中心清单同一过滤单点）——
   * 已忽略/已 apply/正文不存在的死稿不再在总览露出「草稿不存在」行。 */
  const ledger = approvalLedgerItems(ctx);
  const drafts = ledger
    .filter((it) => it.kind === 'draft')
    .map((it) => it.draft)
    .filter((d) => d && d.kind && d.name)
    .filter((d) => !scope || String(d.scope || 'global') === scope)
    .map((d) => ({ src: 'draft', t: d.updatedAt || d.ts || null,
      /* #160：待批项点击直达独立审批详情页（key 整段编码——深链可复制）。 */
      go: approvalDetailRouteOf({ key: draftKey(d) }),
      title: d.kind + '/' + (d.scope || 'global') + '/' + d.name, tag: tr('草稿') }));
  /* #94：归档行与审批中心同口径（pendingItems kind=event）——只出 ApprovalNeeded 行
   *（Escalate 升级是会话/事件页的事，不再当「最近需要的审批」主行；#88 升级风暴不再
   * 挤占审批区）；终态 run 关联的归档行 join 现势出队（eventRunTerminal 同款过滤）。
   * Proposal 行从审批中心投影（runs/drafts 已在上面一等行/草稿行出过，防双行）。 */
  const ledgerEvs = ledger.filter((it) => it.kind === 'event');
  const ledgerProps = ledger.filter((it) => it.kind === 'proposal');
  /* #160：归档/提案待批条目同样直达审批详情页（item.key 单点——与审批中心卡片同源）。 */
  const ledgerGo = (it) => approvalDetailRouteOf(it);
  const ledgerTitle = (it) => (it.kind === 'event'
    ? String((it.ev && it.ev.type) || '') + ' · ' + String((it.ev && it.ev.involved) || '')
    : 'Proposal/' + String((it.proposal && it.proposal.scope) || 'global') + '/' + String(it.proposal && it.proposal.name || ''));
  const evs = ledgerEvs.concat(ledgerProps)
    .filter((it) => !scope || pendingItemScope(it) === scope)
    .slice(0, 8)
    .map((it) => ({ src: 'ledger', t: (it.kind === 'event' ? (it.ev && (it.ev.ts || it.ev.at)) : (it.proposal && (it.proposal.updatedAt || it.proposal.ts))) || null,
      go: ledgerGo(it), title: ledgerTitle(it),
      tag: it.kind === 'event' ? tr('待审') : tr('提案') }));
  const rest = drafts.concat(evs)
    .sort((a, b) => String(b.t || '').localeCompare(String(a.t || '')))
    .slice(0, 8)
    .map((x) => '<div class="dash-row" data-go="' + esc(x.go) + '" role="link">' +
      '<div class="dr-main">' + chip(x.tag, x.src === 'draft' ? 'warn' : 'acc') +
      '<b class="mono">' + esc(trunc(x.title, 34)) + '</b></div>' +
      (x.t ? '<div class="dr-side"><span class="small faint">' + esc(relAge(x.t) || '') + '</span></div>' : '') +
      '</div>').join('');
  const rows = runRows.join('') + rest;
  if (!rows) return dashEmpty(tr('待审区为空'));
  return '<div class="card">' + rows + '</div>';
}

/* ── 区三：核心 Agent（kind=Agent 在册对象 ∪ 会话活性——GET /v1/sessions 60s 缓存注水） ── */
let AG_SESS = { list: null, at: 0 };
const AG_SESS_TTL_MS = 60000;

/* 会话行集缓存（60s；失败不缓存失败态——返回 null，下一拍重读）。 */
async function sessionsCached(ctx) {
  if (AG_SESS.list && Date.now() - AG_SESS.at < AG_SESS_TTL_MS) return AG_SESS.list;
  const r = await ctx.api.sessions();
  if (r && r.ok && Array.isArray(r.data && r.data.sessions)) {
    AG_SESS = { list: r.data.sessions, at: Date.now() };
    return AG_SESS.list;
  }
  return null;
}

/* state → chip 色（escalated=esc；running=acc；suspected-stall=warn；其余 mute）。 */
function sessStateCls(st) {
  return st === 'escalated' ? 'esc' : (st === 'running' ? 'acc' : (st === 'suspected-stall' ? 'warn' : 'mute'));
}

/* 命中判据：sessionId 含 agent 名，或 involved/route/agent 词形含名。 */
function sessHitOf(list, name) {
  const byId = list.find((s) => String((s && s.sessionId) || '').includes(name));
  if (byId) return byId;
  return list.find((s) => {
    try { return JSON.stringify([s && s.involved, s && s.route, s && s.agent]).includes(name); } catch { return false; }
  });
}

function sessLiveHtml(hit) {
  if (!hit) return chip(tr('无会话'), 'mute');
  const st = String(hit.state || '');
  const sid = String(hit.sessionId || hit.id || '');
  const sub = [
    String(hit.phase || ''),
    trunc(String(hit.lastAction || ''), 18),
    (hit.lastBeat ? (relAge(hit.lastBeat) || '') : ''),
  ].filter(Boolean).join(' · ');
  const stChip = st
    ? (sid ? chipGo(st, 'session/' + encodeURIComponent(sid), sessStateCls(st), true, tr('会话详情——活性账现读')) : chip(st, sessStateCls(st)))
    : '';
  return stChip +
    (sub ? '<span class="small faint">' + esc(sub) + '</span>' : '');
}

/* Agent 行会话活性注水（现读缓存；失败=诚实降级词形）。 */
async function hydrateAgentLive(el, ctx) {
  const slots = el.querySelectorAll('[data-agent-live]');
  if (!slots.length) return;
  const list = await sessionsCached(ctx);
  if (!el.isConnected) return;
  if (!list) {
    slots.forEach((slot) => { slot.innerHTML = chip(tr('会话活性暂不可读'), 'mute'); });
    return;
  }
  slots.forEach((slot) => {
    const name = String(slot.getAttribute('data-agent-live') || '');
    if (!name) return;
    slot.innerHTML = sessLiveHtml(sessHitOf(list, name));
  });
}

function agentsHtml(ctx, filterAgents) {
  const objs = ctx.store.objects();
  let agents = objs.filter((o) => o.kind === 'Agent')
    .map((o) => ({ name: o.name, scope: o.scope || 'global', route: objRoute('Agent', o.scope || 'global', o.name) }));
  if (filterAgents && filterAgents.length) agents = agents.filter((a) => filterAgents.includes(a.name));
  const sessions = ctx.store.sessions();
  const rows = agents.map((a) => {
    const sess = sessions.find((s) => String((s && (s.agent || s.route)) || '').includes(a.name)) ||
      sessions.find((s) => String((s && s.id) || '') === a.name);
    const state = sess ? String(sess.state || sess.status || '') : '';
    const sid = sess ? String(sess.sessionId || sess.id || '') : '';
    const liveChip = state
      ? (sid ? chipGo(state, 'session/' + encodeURIComponent(sid), state === 'escalated' || state === 'suspected-stall' ? 'esc' : 'acc', true, tr('会话详情')) : chip(state, state === 'escalated' || state === 'suspected-stall' ? 'esc' : 'acc'))
      : chip(tr('无会话'), 'mute');
    return '<div class="dash-row" data-go="' + esc('chat/' + encodeURIComponent(a.name)) + '" role="link">' +
      '<div class="dr-main"><b class="mono">' + esc(trunc(a.name, 30)) + '</b>' +
      '<span class="small faint">' + esc(a.scope) + '</span></div>' +
      '<div class="dr-side" data-agent-live="' + esc(a.name) + '">' + liveChip +
      '</div>' +
      '</div>';
  }).join('');
  if (!rows) return dashEmpty(tr('暂无对象'));
  return '<div class="card">' + rows + '</div>';
}

/* ── 大屏骨架（系统视角与 Service 视角共用布局——同构换数据源） ── */
/** #20 收件箱计数单一口径：=审批中心清单（pendingItems）经 scope 过滤后的长度。
 * welcome 大屏与 approvals 清单同读一个过滤函数——数字与卡片永远同源、可截图对照。
 * T-UI-01：系统视角（无 scope）优先用 GET /v1/inbox 的 count（与首页/徽标同一响应）。 */
export function inboxCountOf(ctx, scope = '') {
  const ib = cachedPendingInbox();
  if (ib && !scope) return inboxTotalOf(ib);
  return approvalLedgerItems(ctx)
    .filter((it) => !scope || !pendingItemScope(it) || pendingItemScope(it) === scope).length;
}

function dashLayout(ctx, opts) {
  const store = ctx.store;
  const scope = opts.scope || ''; // F-10：Service 视角 scope 收窄（空=系统视角全量）
  const inScope = (o) => !scope || String((o && (o.scope || (o.raw && o.raw.scope))) || '') === scope;
  /* #195 统计分两层：主指标（有行动含义）非零才占大数字深链卡；总量收成一行小字；
   * 零值降灰退到小字行，不占主行。数字与入口角标同源（pendingCountOf / inboxCountOf）。 */
  const inbox = store.inbox();
  const pendingN = pendingCountOf(ctx, scope);
  const inboxN = inbox ? inboxCountOf(ctx, scope) : 0;
  const taskN = runningTaskCountOf(store, scope);
  const objN = (store.objects() || []).filter(inScope).length;
  const evtN = (store.events() || []).filter((e) => !scope || String(e.involved || '').includes(scope)).length;

  const primary = [];
  if (pendingN > 0) primary.push(statCard(tr('待审'), pendingN, tr('待你处理'), 'approvals', 'warn',
    tr('待你处理的审批项（含挂起的工作流、草稿、提案与审批事件）。')));
  if (inbox && inboxN > 0) primary.push(statCard(tr('收件箱'), inboxN, tr('待你处理'), 'inbox', '',
    tr('与 Agent 辅助清单同源——点开可逐条处理。')));
  if (taskN > 0) primary.push(statCard(tr('进行中任务'), taskN, tr('任务中心'), 'tasks', '',
    tr('只统计正在执行与核验阶段的任务；挂起=已暂停，等待批准或续行，不计入进行中。')));

  const totals = [[tr('在册对象'), objN, 'obj'], [tr('事件归档'), evtN, 'events']];
  if (pendingN === 0) totals.push([tr('待审'), 0, 'approvals']);
  if (inbox && inboxN === 0) totals.push([tr('收件箱'), 0, 'inbox']);
  if (taskN === 0) totals.push([tr('进行中任务'), 0, 'tasks']);

  /* 本机资源不在总览：它属 builtin-deploy-metric，挂在 devops 工作台的 #/devops-sre
   * 「资源占用」区（2026-12-04 用户令）。总览只留行动面（待审/在跑/Agent）。 */

  /* R-UX-11 §2 各屏高优声明：总览行动区（最近需要的审批）前置到首行，正在跑的 Workflows 次之。 */
  return '<div class="view-inner dash-view">' + (opts.head || '') +
    actionZoneHtml(ctx, scope) +
    '<div class="dash-top-grid">' +
      '<div class="dash-top-stats">' +
        '<div class="dash-stats compact">' + (primary.length ? primary.join('') : dashEmpty(tr('暂无待处理事项'))) + '</div>' +
        totalsLine(totals) +
        '<div class="dash-status-note">' + esc(tr('挂起的工作流等你处理后才继续。')) + '</div>' +
      '</div>' +
      '<div class="dash-loop-col" data-loop-box>' + dashEmpty(tr('循环状态现读中…')) + '</div>' +
    '</div>' +
    '<div class="dash-grid dash-grid-prio">' +
      '<div class="dash-zone prio-first">' + zoneHead(tr('最近需要的审批'), 'approvals') + pendingApprovalsHtml(ctx, scope) + '</div>' +
      '<div class="dash-zone">' + zoneHead(tr('正在跑的 Workflows'), 'workflows') +
      runningWorkflowsHtml(ctx, scope) + '</div>' +
      '<div class="dash-zone">' + zoneHead(tr('核心 Agent'), 'tree') + agentsHtml(ctx, opts.coreAgents) + '</div>' +
    '</div>' +
    '<div data-wf-metrics-box><div class="card" data-wf-metrics-card><div class="card-b small faint">' +
      esc(tr('运行指标按 Workflow 日汇总现读中…')) + '</div></div></div>' +
    (opts.foot || '') +
    '</div>';
}

/* ── #/（总览大屏·系统视角） ── */

/** T-UI-01：/v1/inbox 拉取完成后原位重绘入口卡计数（与首页/侧栏徽标同一响应）。 */
function refreshActionCounts(el, ctx) {
  void refreshPendingInbox(ctx && ctx.api).then((ib) => {
    if (!ib || !el.isConnected) return;
    const zone = el.querySelector('[data-dash-action-zone]');
    if (zone) zone.outerHTML = actionZoneHtml(ctx, zone.getAttribute('data-scope') || '');
  });
}

export function render(el, ctx) {
  // store 异步注水：首帧可能还没有任何对象 → 总览会渲染成全 0（2026-12-04 opt-43 实测）。
  // 在数据未到时订阅一次变更并重绘，展示与服务端真实一致的数字。
  paintWhenReady(el, ctx, () => (ctx.store.objects() || []), () => {
    el.innerHTML = dashLayout(ctx, {
    head: '<div class="dash-head"><h2 class="page-title">' + esc(BRAND + ' · ' + tr('总览')) + '</h2>' +
      '<span class="small faint">' + esc(BRAND_FULL + ' · ' + tr('系统视角大屏——正在跑的任务、最近需要的审批、核心 Agent 一眼可读')) + '</span></div>',
    });
    hydrateLoop(el, ctx);
    bindApprovalGates(el, ctx);
    hydrateAgentLive(el, ctx);
    refreshActionCounts(el, ctx);
    hydrateWorkflowMetrics(el, ctx);
  });
}

export function renderService(el, ctx) {
  const name = String(ctx.params.name || '');
  const sd = ctx.store.objects().find((o) => o.kind === 'ServiceDesc' && o.name === name);
  el.innerHTML = dashLayout(ctx, {
    scope: name,
    head: '<div class="dash-head"><h2 class="page-title">' + esc(BRAND + ' · ' + tr('Service')) + ' · ' + esc(name) + '</h2>' +
      '<span class="small faint">' + esc(tr('Service 视角大屏（scope=' + name + ' 收窄投影——与系统大屏同构布局）')) + '</span></div>',
    coreAgents: null,
    foot: '<div class="card"><div class="card-b"><div class="small faint" data-sd-note>' +
      esc(tr('ServiceDesc 正文加载中…（声明 agents=agent://<name> 格式解析）')) +
      '</div></div></div>',
  });
  hydrateLoop(el, ctx);
  bindApprovalGates(el, ctx);
  hydrateAgentLive(el, ctx);
  refreshActionCounts(el, ctx);
  hydrateWorkflowMetrics(el, ctx);
  // ServiceDesc 正文现读（缓存命中=零请求；rv 缓存语义与对象工作台同源）。
  (async () => {
    const note = el.querySelector('[data-sd-note]');
    if (!note) return;
    let content = '';
    const cached = sd && ctx.store.cachedDoc ? ctx.store.cachedDoc('ServiceDesc', (sd && sd.scope) || 'global', name, sd && sd.rv) : null;
    if (cached && typeof cached.content === 'string') {
      content = cached.content;
    } else if (ctx.api && typeof ctx.api.object === 'function') {
      const r = await ctx.api.object('ServiceDesc', (sd && sd.scope) || 'global', name);
      if (!el.isConnected) return;
      if (r && r.ok) {
        const data = r.data && typeof r.data === 'object' ? r.data : {};
        content = data.content != null ? String(data.content) : '';
        if (sd && ctx.store.cacheDoc) ctx.store.cacheDoc('ServiceDesc', (sd && sd.scope) || 'global', name, sd && sd.rv, content);
      }
    }
    const agents = [...content.matchAll(/agent:\/\/([A-Za-z0-9_.-]+)/g)].map((m) => m[1]);
    note.textContent = sd
      ? (content
        ? tr('ServiceDesc 在册——agents=') + (agents.join(', ') || '—')
        : tr('ServiceDesc 在册——正文暂不可读（agents 解析缺席）'))
      : tr('ServiceDesc 不在快照中');
  })().catch(() => { /* 注记词形保持现读中——失败不装成功 */ });
}

/* ── #354 per-workflow 日汇总卡（GET /v1/metrics/workflows 现读；失败=显式降级词形）── */
/** 纯投影：聚合载荷 → 日汇总行 HTML（可 node 直测；缺席字段一律「无记录」不是 0）。 */
export function workflowMetricsCardHtml(payload, tr0) {
  const t = tr0 || tr;
  const rows = Array.isArray(payload && payload.workflows) ? payload.workflows : [];
  const head = '<div class="card" data-wf-metrics-card style="margin-top:14px">' +
    cardHead(tr('运行指标 · 按 Workflow 日汇总')) + '<div class="card-b">';
  if (!rows.length) {
    return head + '<div class="small faint">' + esc(t('窗口内无可聚合的运行（不是 0）')) + '</div></div></div>';
  }
  const body = rows.map((w) => {
    const name = String(w.workflow || '—');
    const days = Array.isArray(w.days) ? w.days : [];
    const dayRows = days.slice(-7).map((d) =>
      '<div style="display:flex;gap:10px;flex-wrap:wrap;margin-top:3px">' +
      '<span class="small mono">' + esc(String(d.day || '—')) + '</span>' +
      '<span class="small">' + esc(t('运行 ') + (d.runs != null ? d.runs : '—')) + '</span>' +
      '<span class="small">' + esc(t('token ') + (d.totalTokens != null ? fmtNum(d.totalTokens) : '—')) + '</span>' +
      '<span class="small">' + esc(t('耗时 ') + (d.avgDurationMs != null ? fmtNum(Math.round(d.avgDurationMs)) + 'ms' : '—')) + '</span>' +
      '<span class="small">' + esc(t('上下文 ') + (d.contextBytes != null ? fmtNum(d.contextBytes) + 'B' : '—')) + '</span>' +
      '<span class="small faint">' + esc(t('低相关 ') + (d.lowShare != null ? Math.round(Number(d.lowShare) * 100) + '%' : '—')) + '</span>' +
      '</div>').join('');
    return '<div style="margin-bottom:10px"><div class="mono">' + esc(name) +
      ' <span class="small faint">' + esc(t('运行 ') + (w.runs != null ? w.runs : '—') +
        ' · token ' + (w.totalTokens != null ? fmtNum(w.totalTokens) : '—') +
        ' · P50 ' + (w.p50Tokens != null ? fmtNum(w.p50Tokens) : '—') +
        ' · P95 ' + (w.p95Tokens != null ? fmtNum(w.p95Tokens) : '—')) + '</span></div>' +
      (dayRows || '<div class="small faint">' + esc(t('无日曲线')) + '</div>') + '</div>';
  }).join('');
  return head + body + '</div></div>';
}

/** 现读注水：api.workflowMetrics() → 原位替换；无 api/失败=显式降级不装成功。 */
export function hydrateWorkflowMetrics(el, ctx) {
  const box = el && el.querySelector && el.querySelector('[data-wf-metrics-box]');
  if (!box || !ctx || !ctx.api || typeof ctx.api.workflowMetrics !== 'function') return;
  const today = new Date().toISOString().slice(0, 10);
  ctx.api.workflowMetrics('', today).then((res) => {
    if (!el.isConnected) return;
    box.innerHTML = res && res.ok
      ? workflowMetricsCardHtml(res.data)
      : '<div class="card" data-wf-metrics-card><div class="card-b small faint">' +
        esc(tr('运行指标现读失败——不冒充零值')) + '</div></div>';
  }).catch(() => {
    if (el.isConnected) box.innerHTML = '<div class="card" data-wf-metrics-card><div class="card-b small faint">' +
      esc(tr('运行指标现读失败——不冒充零值')) + '</div></div>';
  });
}
