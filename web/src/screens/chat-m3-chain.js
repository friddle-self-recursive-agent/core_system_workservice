/* chat-m3-chain.js —— chat M3 编辑界面「下游链进展锚」（#451 default-task-design.md §6.2）。
 *
 * 用户原话（2026-12-10）：「提交即看到：审批态 + DocApplied 后的 CodeDiffReport 进展锚
 * （『代码影响面分析中 → 结论：需要/不需要更新代码 → builtin-devops-core 链接』）
 * ——用户在 chat 里能看到文档改动引发的下游全链」。
 *
 * 数据面：GET /v1/events（DocApplied / CodeDiffReport 归档行）+ GET /v1/runs（doc-update-loop
 * 子链）——本模块只做**已发生事实的投影**，不猜结论不编造链接：缺席段显式「等待」词形；
 * 结论只取事件 Decision 字段的 needs-code-update|no-code-impact 两值；builtin-devops-core
 * 链接只在结论=needs-code-update 且子 run 在册时出现（有 run 号才给深链）。
 *
 * 纯函数零 DOM 直测（与 chat-apply.js / designdoc-edit.js 同风格）；不 import 本屏门面（无环）。
 */
import { esc, trunc } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

/** GET /v1/events + /v1/runs 载荷 → 链锚视图模型。纯函数。 */
export function normalizeChainAnchor(events, runs, docHref) {
  const evs = Array.isArray(events) ? events : [];
  const rs = Array.isArray(runs) ? runs : [];
  const find = (types) => evs.find((e) => e && types.includes(String(e.type || e.Type || ''))) || null;
  const applied = find(['DocApplied']);
  const report = find(['CodeDiffReport']);
  const decision = String((report && (report.decision || report.Decision)) || '').trim();
  const verdict = decision === 'needs-code-update' || decision === 'no-code-impact' ? decision : '';
  const loop = rs.find((r) => r && String(r.workflow || r.Workflow || '') === 'doc-update-loop') || null;
  const devRun = rs.find((r) => r && String(r.workflow || r.Workflow || '') === 'builtin-devops-core') || null;
  const suspended = suspendedRunRowsOf(rs); // #450 G2：挂起/审批行（escalate 非内容审批具名化）
  return {
    present: Array.isArray(events) || Array.isArray(runs),
    docHref: String(docHref || ''),
    applied: !!applied,
    appliedAt: String((applied && (applied.ts || applied.Ts || applied.at)) || ''),
    analyzing: !verdict && !!applied,
    verdict,
    loopRun: loop ? String(loop.run || loop.Run || '') : '',
    suspended, // {escalate:[], gates:[]}——零挂起=双空数组
    devHref: verdict === 'needs-code-update' && devRun
      ? '#/run/' + encodeURIComponent(String(devRun.run || devRun.Run || '')) : '',
  };
}

/** 单步词形（等待/进行中/已完成——不把缺席冒充完成）。 */
function stepHtml(label, state, detail) {
  const cls = state === 'done' ? 'ok' : state === 'active' ? 'warn' : 'mute';
  return '<span class="mini-row"><span class="h-title">' + esc(label) + '</span> ' +
    chip(state === 'done' ? tr('已完成') : state === 'active' ? tr('进行中') : tr('等待'), cls) +
    (detail ? '<span class="small faint" style="margin-left:6px">' + esc(detail) + '</span>' : '') + '</span>';
}

/* ---------- #450 G2：非内容型挂起的 chat 呈现（只投影已发生事实，零动作零旁路） ----------
 * 现象（#450 G2）：escalate 停等（限速/桥断等非闸类升级暂停）的 run 与真审批在审批行里
 * 混排，用户误以为在批文稿。终端审批面已具名化（#318/#454：升级停等卡「批准恢复/驳回
 * 终止」、授权分面）；本段把同一具名词形补进 chat 屏——用户在 chat 里也能分清
 * 「非内容审批——继续=放行派生」与「内容审批」，不再误读。
 *
 * 判据与 approvals-model #318 同口径：escalate=suspended ∧ Paused ∧ suspendWhy=escalate；
 * 挂起标签不编造（r.title 在=任务名，缺席=workflow #run）；终态出队；动作一律
 * 「去审批中心处理」深链（本锚只呈现不发布事件——不旁路 approvals.js 的发布链）。 */

/** 挂起 run 投影（纯函数）：escalate 停等 + 其余闸挂起两族；终态出队。 */
export function suspendedRunRowsOf(runs) {
  const terminal = (st) => ['done', 'converged', 'failed', 'canceled', 'cancelled', 'ok', 'success', 'error']
    .includes(String(st || ''));
  const rows = (Array.isArray(runs) ? runs : []).filter((r) => r &&
    String(r.status || r.state || '') === 'suspended').filter((r) => !terminal(r.status || r.state));
  const labelOf = (r) => String((r && (r.title || r.taskName)) || '').trim() ||
    String((r && r.workflow) || '') + ' #' + String((r && r.run) != null ? r.run : '');
  const esc = rows.filter((r) => String(r.phase || '') === 'Paused' && String(r.suspendWhy || '') === 'escalate')
    .map((r) => ({ kind: 'escalate', label: labelOf(r), run: r.run != null ? String(r.run) : '', workflow: String(r.workflow || '') }));
  const gates = rows.filter((r) => !(String(r.phase || '') === 'Paused' && String(r.suspendWhy || '') === 'escalate'))
    .map((r) => ({ kind: 'gate', label: labelOf(r), run: r.run != null ? String(r.run) : '', workflow: String(r.workflow || '') }));
  return { escalate: esc, gates };
}

/** 挂起/审批行 HTML：escalate=「非内容审批——继续=放行派生」词形（G2 验收锚）；
 * 闸挂起=「内容审批」；零挂起=零行（不占高不冒充）。动作只给审批中心深链。 */
export function suspendRowsHtml(rows) {
  const x = rows && typeof rows === 'object' ? rows : { escalate: [], gates: [] };
  const link = '<span class="lk" data-go="#/approvals">' + esc(tr('去审批中心处理')) + '</span>';
  const escRows = (Array.isArray(x.escalate) ? x.escalate : []).map((r) =>
    '<div class="mini-row" data-chat-m3-chain="escalate"' + (r.run ? ' data-suspend-run="' + esc(r.run) + '"' : '') + '>' +
    '<div class="mr-main"><div>' + chip(tr('非内容审批'), 'esc') + ' <b>' + esc(trunc(r.label, 40)) + '</b></div>' +
    '<div class="mr-sub small">' + esc(tr('限速/升级等非文稿审批——继续 = 放行派生，不批任何内容；')) + link + '</div></div></div>').join('');
  const gateRows = (Array.isArray(x.gates) ? x.gates : []).map((r) =>
    '<div class="mini-row" data-chat-m3-chain="gate"' + (r.run ? ' data-suspend-run="' + esc(r.run) + '"' : '') + '>' +
    '<div class="mr-main"><div>' + chip(tr('内容审批'), 'warn') + ' <b>' + esc(trunc(r.label, 40)) + '</b></div>' +
    '<div class="mr-sub small">' + esc(tr('等人工裁决：')) + link + '</div></div></div>').join('');
  if (!escRows && !gateRows) return '';
  return '<div class="mini-row" data-chat-m3-chain="suspend-rows" style="flex-basis:100%">' +
    '<div class="mr-main">' + escRows + gateRows + '</div></div>';
}

/** 链锚卡 HTML（纯函数）：审批/DocApplied → 分析中 → 结论 → builtin-devops-core 深链。 */
export function chainAnchorHtml(m) {
  const x = m && typeof m === 'object' ? m : { present: false };
  if (!x.present) return '';
  const doc = x.docHref
    ? '<span class="lk" data-go="' + esc(x.docHref) + '">' + esc(tr('文档改动')) + '</span>'
    : esc(tr('文档改动'));
  const verdict = x.verdict === 'needs-code-update'
    ? esc(tr('需要更新代码'))
    : x.verdict === 'no-code-impact' ? esc(tr('不需要更新代码')) : '';
  const dev = x.devHref
    ? '<a class="lk" href="' + esc(x.devHref) + '">' + esc(tr('builtin-devops-core 链接')) + '</a>'
    : '';
  return '<div class="card chat-m3-chain" data-chat-m3-chain>' +
    '<div class="card-h"><span class="h-title">' + esc(tr('下游链进展')) + '</span>' +
    chip(tr('M3'), 'mute') + '</div><div class="card-b">' +
    suspendRowsHtml(x.suspended) + // #450 G2：挂起/审批行（首行——非内容审批与内容审批分族具名）
    stepHtml(doc + ' · ' + tr('审批→Apply'), x.applied ? 'done' : 'active', x.appliedAt ? x.appliedAt.slice(0, 19).replace('T', ' ') : '') +
    stepHtml(tr('代码影响面分析中'), x.verdict ? 'done' : x.analyzing ? 'active' : 'wait', x.loopRun ? '#' + x.loopRun : '') +
    stepHtml(tr('结论') + (verdict ? '：' + verdict : ''), x.verdict ? 'done' : 'wait', '') +
    (x.verdict === 'needs-code-update'
      ? stepHtml(tr('开发流程跟进'), dev ? 'active' : 'wait', dev)
      : x.verdict === 'no-code-impact' ? stepHtml(tr('归档注记（无需改代码）'), 'done', '') : '') +
    '</div></div>';
}
