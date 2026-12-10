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
import { esc } from '../core/format.js';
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
  return {
    present: Array.isArray(events) || Array.isArray(runs),
    docHref: String(docHref || ''),
    applied: !!applied,
    appliedAt: String((applied && (applied.ts || applied.Ts || applied.at)) || ''),
    analyzing: !verdict && !!applied,
    verdict,
    loopRun: loop ? String(loop.run || loop.Run || '') : '',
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
    stepHtml(doc + ' · ' + tr('审批→Apply'), x.applied ? 'done' : 'active', x.appliedAt ? x.appliedAt.slice(0, 19).replace('T', ' ') : '') +
    stepHtml(tr('代码影响面分析中'), x.verdict ? 'done' : x.analyzing ? 'active' : 'wait', x.loopRun ? '#' + x.loopRun : '') +
    stepHtml(tr('结论') + (verdict ? '：' + verdict : ''), x.verdict ? 'done' : 'wait', '') +
    (x.verdict === 'needs-code-update'
      ? stepHtml(tr('开发流程跟进'), dev ? 'active' : 'wait', dev)
      : x.verdict === 'no-code-impact' ? stepHtml(tr('归档注记（无需改代码）'), 'done', '') : '') +
    '</div></div>';
}
