/* approval-detail.js —— #160 审批详情页（#/approval/<id>）：
 * 待批项（草稿/挂起 run/提案/审批事件）整页展开——判据/diff/判决文档/批准驳回动作
 * 与审批中心卡片同源（复用 approvals.itemHtml + bindApprovalActions + hydrateApprovalDetail），
 * 只有版面不同：整页一份、无双栏、深链可复制。run 类条目仍从总览去运行详情（#/wf/:name/r/:n），
 * 本页供其它待批项直达，同时兼容 run id 的深链直达（卡片内批闸照旧可用）。
 * 2026-12-04 需求：/approvals/:id 深链此前落到清单、详情页永远打不开——已改投本屏；
 * 真实待批项命中时先出「①审核什么 ②需要对话什么 ③怎么决定」三块判读区，再出同源卡片。
 * 零自建状态：清单仍读 approvals.pendingItems 单点；失效项给诚实空态。 */

import { esc, relAge, trunc } from '../core/format.js';
import { chip, chipGo, kv, emptyBox, screenHead, docRoute, objRoute, involvedRoute } from '../render/chips.js';
import { copyLinkBtn } from '../core/trace.js';
import { t as tr } from '../core/i18n.js';
import { pendingItems, isProdDraft, ignored, draftKey } from './approvals-model.js';
import {
  itemHtml, bindApprovalActions, hydrateApprovalDetail, isDeadDraftResult,
  approvalDetailRouteOf, apHumanTitleOf, apKindLabelOf, apInternalIdOf, apAgeOf,
  runLinkChipsHtml,
} from './approvals.js';
import { hydrateProposalDiff, proposalFullDiffModal } from './approval-diff379.js';
import {
  adjudicatorHtml, applicantRowOf, applicantTextOf, applicantLineHtml, justificationLineHtml,
} from './approval-parties.js';

/** 待批项定位（id=item.key 整段编码，router 解码后原样比对——不猜近似项）。
 * 纯 run 号深链（#/approvals/492——run 页「去审批」chip 通路）按 run 号唯一命中；
 * 同号多 workflow 时**不猜**（保持诚实空态，由收件箱反查兜底）。 */
export function findApprovalItem(ctx, id) {
  const key = String(id || '');
  if (!key) return null;
  const items = pendingItems(ctx);
  const exact = items.find((it) => String(it.key) === key);
  if (exact) return exact;
  if (/^\d+$/.test(key)) {
    const hits = items.filter((it) => it.kind === 'run' && String((it.run && it.run.run) ?? '') === key);
    if (hits.length === 1) return hits[0];
  }
  return null;
}

/* 收件箱兜底（2026-12-03 用户实证：点进 #/approvals/:id 只剩空态，看不出在审什么）。
 * pendingItems 的 key 口径与收件箱行不一定同形，命中不了就**别直接判空**——
 * 用 GET /v1/inbox 按 link/eventId 反查同一条待批项，把「审什么/对话什么/怎么决定」三块照出来。 */
export async function inboxItemFor(ctx, id) {
  const api = ctx && ctx.api;
  if (!api || typeof api.request !== 'function' || !id) return null;
  try {
    const r = await api.request('v1/inbox');
    if (!r || !r.ok) return null;
    const items = (r.data && (r.data.items || (r.data.inbox && r.data.inbox.items))) || [];
    // 2026-12-04 实证 404：#approval/proposal%7Cglobal%7Copt-15-... 命中不了——
    // 载体里的 link 是**已编码**的（%7C），而路由解出来的是原文（|），直接比字符串必然不等。
    const want = String(id);
    let wantDec = want;
    try { wantDec = decodeURIComponent(want); } catch { /* 原样 */ }
    const norm = (v) => { let t = String(v || ''); try { t = decodeURIComponent(t); } catch { /* 原样 */ } return t; };
    const hit = items.find((x) => {
      const keys = [x.id, x.eventId, x.key, x.anchor].map(norm).filter(Boolean);
      if (keys.includes(want) || keys.includes(wantDec)) return true;
      const link = norm(x.link);
      if (!link) return false;
      return link === want || link === wantDec ||
        link.endsWith('/' + want) || link.endsWith('/' + wantDec) ||
        link.endsWith('#' + want) || link.endsWith('#' + wantDec);
    });
    return hit || null;
  } catch { return null; }
}

/** 收件箱行 → 详情三块（审什么 / 对话什么 / 怎么决定）。纯投影，零编造：缺字段就说缺。 */
export function inboxDetailHtml(it) {
  const x = it && typeof it === 'object' ? it : {};
  const cls = String(x.class || '');
  const kind = String(x.kind || '');
  const name = String(x.name || '');
  const scope = String(x.scope || 'global');
  const digest = String(x.digest || '');
  const at = String(x.at || '');
  const risk = /风险=(\w+)/.exec(digest);
  const riskWord = risk ? risk[1] : '';
  const reviewWhat = [
    '<div class="mini-row"><span class="mr-main"><span class="mr-sub small">' +
      '<span class="faint">待批对象</span> <span class="mono">' + esc(kind + '/' + scope + '/' + name) + '</span></span>' +
      (digest ? '<div class="mr-sub small">' + esc(digest) + '</div>' : '') +
      (at ? '<div class="mr-sub small faint">' + esc(tr('求批时间 ') + at) + '</div>' : '') +
      '</span></div>',
    x.eventId && kind === 'Workflow'
      ? '<div class="small faint">' + esc(tr('这是收件箱通知。请在工作流中核对当前状态，此处不能批准或驳回。')) + '</div>'
      : kind === 'Workflow'
      ? '<div class="small faint">' + esc(tr('这是工作流在审批闸挂起等批复：批准=继续往下跑，驳回=本次 run 终态（本次运行到此结束，可重新发起）。')) + '</div>'
      : '<div class="small faint">' + esc(tr('这是对象变更在等人批：批准=落地生效，驳回=不生效（可改完再提）。')) + '</div>',
  ].join('');
  const notificationOnly = x.eventId && kind === 'Workflow';
  const talkWhat = [
    notificationOnly ? '' : '<div class="small">' + esc(tr('请先和申请人确认原因及风险。')) + '</div>',
    '<div class="d-flex gap-2 flex-wrap mt-15">' +
      (notificationOnly ? '' : chipGo(tr('返回人机协同'), 'approvals', 'mute', true)) +
      (kind === 'Workflow' && name ? ' ' + chipGo(tr('查看工作流'), 'wf/' + encodeURIComponent(name), 'mute', true) : '') +
      (kind && name ? ' ' + chipGo(tr('看对象工作台'), 'obj/' + encodeURIComponent(kind) + '/' + encodeURIComponent(scope) + '/' + encodeURIComponent(name), 'mute', true) : '') +
      '</div>',
  ].join('');
  const decide = [
    riskWord
      ? '<div class="small">' + esc(tr('风险等级：') + riskWord + (riskWord === 'low' ? tr('（低风险：符合 autoCriteria 时可自批）') : tr('（需人判断，别只看摘要批）'))) + '</div>'
      : '',
    '<div class="small faint mt-1">' +
      esc(tr('请核对申请内容和风险。缺少计划或摘要时，请先联系提交人补充。')) +
      '</div>',
  ].join('');
  return '<div class="card"><div class="card-b">' +
    '<div class="small faint">' + esc(cls) + '</div>' +
    '<div class="mt-2"><b>' + esc(tr('① 审核什么')) + '</b></div>' + reviewWhat +
    '<div class="mt-25"><b>' + esc(tr(notificationOnly ? '② 关联对象' : '② 需要对话什么')) + '</b></div>' + talkWhat +
    (notificationOnly ? '' : '<div class="mt-25"><b>' + esc(tr('③ 怎么决定')) + '</b></div>' + decide) +
    '</div></div>';
}

/** 已收口 run 的兜底详情：审批已不在待批清单时，至少给出「这条审批对应的 run 现在怎样」
 * （2026-12-04 用户令：事件详情要能跳到审批详情，落点不能是一片空白）。纯函数。 */
export function runFallbackHtml(run, id) {
  const r = run && typeof run === 'object' ? run : {};
  const n = String(r.run != null ? r.run : id);
  const wf = String(r.workflow || '');
  const phase = String(r.phase || tr('相位未投影'));
  const status = String(r.status || '');
  const cls = /fail/i.test(status) ? 'esc' : /susp/i.test(status) ? 'warn' : /run|trigger/i.test(status) ? 'acc' : 'mute';
  const route = wf ? 'wf/' + encodeURIComponent(wf) + '/r/' + encodeURIComponent(n) : 'workflows';
  const rows = [
    [tr('工作流'), wf ? chipGo(wf, 'wf/' + encodeURIComponent(wf), 'mute', true, tr('打开工作流')) : chip(tr('未声明'), 'mute')],
    [tr('相位'), esc(phase)],
    [tr('状态'), chip(status || tr('未知'), cls)],
    [tr('涉及'), esc(String(r.involved || '—'))],
    [tr('开始'), esc(relAge(r.startedAt) || '—')],
  ];
  return '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('审批 run #') + n) + '</span>' +
    '<span class="h-right">' + chipGo(tr('去运行详情'), route, 'acc', true, tr('打开该 run 的节点与轨迹')) + '</span></div>' +
    '<div class="card-b"><div class="small faint">' +
    esc(tr('该审批已不在待批清单——可能已批准/驳回，或 run 已终态；下面是这条 run 的当前。')) +
    '</div>' + kv(rows) + '</div></div>';
}

/** 按 run 号回读持久投影（只拉 id 附近的 3 条，不整表拉 1.1 万条）。 */
async function runById(ctx, id) {
  if (!/^\d+$/.test(String(id || ''))) return null;
  const n = Number(id);
  try {
    const r = await ctx.api.request('v1/workflows/runs?source=store&since=' + Math.max(0, n - 1) + '&limit=3');
    if (!r || !r.ok) return null;
    const rows = Array.isArray(r.data && r.data.runs) ? r.data.runs : [];
    return rows.find((x) => String(x && x.run) === String(id)) || null;
  } catch { return null; }
}

/* 真实待批项（pendingItems 命中）的三块判读区。审批中心的卡片是「判据 + 动作」的紧凑面，
 * 详情页则必须先把人话讲清：①审什么（对象/改动/触发点）②要对话什么（先问清什么、找谁）
 * ③怎么决定（判据从哪来、批/驳各自后果）。三块只做投影，字段缺席就诚实说缺——不编造摘要。 */
function lineOf(k, vHtml) {
  return '<div class="small mt-1"><span class="faint">' + esc(k) + '</span> ' + vHtml + '</div>';
}

/** #364 多行人读摘要展示：段界 \n 用 pre-line 保留（含 \n\n 段间空行），不折叠成一坨。
 * 不截断——六段【标签】须各自独立成行、一眼分段；esc 后的换行仍是文本节点，由 CSS 还原。 */
function summaryLineOf(k, text) {
  return '<div class="small mt-1"><span class="faint">' + esc(k) + '</span>' +
    '<div class="pre-line lh-155 mt-05">' +
    esc(String(text == null ? '' : text)) + '</div></div>';
}

function blockHeadOf(mark, head, sub) {
  return '<div class="mt-25"><b>' + esc(mark + ' ' + head) + '</b>' +
    ' <span class="small faint">' + esc(sub) + '</span></div>';
}

/** 待批项 → 三块判读卡 HTML（纯投影，可单测；ctx 只用于 run 的会话/任务链接）。 */
export function detailThreeBlocksHtml(it) {
  if (!it || !it.kind) return '';
  const kind = it.kind;
  const what = [];
  const talk = [];
  const decide = [];
  let subject = '';

  if (kind === 'draft') {
    const d = it.draft || {};
    const scope = String(d.scope || 'global');
    const target = String(d.kind || '') + '/' + scope + '/' + String(d.name || '');
    subject = target;
    what.push(lineOf(tr('待批对象'), '<span class="mono">' + esc(target) + '</span>'));
    what.push(d.summary
      ? summaryLineOf(tr('改动说明'), d.summary)
      : lineOf(tr('改动说明'), '<span class="faint">' + esc(tr('没有改动说明——先看下方 diff 再决定')) + '</span>'));
    if (d.fieldManager) what.push(lineOf(tr('改动来源'), '<span class="mono">' + esc(String(d.fieldManager)) + '</span>'));
    what.push('<div class="small faint mt-1">' +
      esc(tr('这里审的是这份改动本身：批准=Apply 到对象并生效；驳回/忽略=不生效（稿仍在，可改完再提）。')) + '</div>');
    talk.push('<div class="small">' + esc(tr('先问清：为什么改、影响哪些对象/流程、有没有更小或更安全的改法。')) + '</div>');
    talk.push('<div class="d-flex gap-2 flex-wrap mt-15">' +
      chipGo(tr('看对象工作台'), objRoute(d.kind, scope, d.name), 'acc', true, tr('对象现值与关联')) + ' ' +
      chipGo(tr('看/改这份草稿'), docRoute(d.kind, scope, d.name), 'mute', true, tr('编辑器里看改动全文')) + ' ' +
      chipGo(tr('复议这份提案'), 'approval-revise/' + encodeURIComponent(it.key), 'acc', true, tr('文档 + LLM 编辑——对提案内容协商修改后再批')) + ' ' +
      chipGo(tr('去会话里问清'), 'chatlist', 'mute', true, tr('和 Agent 把理由/风险聊清楚')) + ' ' +
      chipGo(tr('回审批清单'), 'approvals', 'mute', true) + '</div>');
    decide.push('<div class="small">' + esc(tr('判据=下方 diff（改了什么）+ 对象现值（改成什么样）。')) +
      (d.summary ? '' : esc(tr('摘要缺席时不批——先把改动说清楚。'))) + '</div>');
    decide.push('<div class="small faint mt-1">' +
      esc(tr('批准后果：改动正式生效；驳回后果：本次改动不生效（草稿保留，可修改后重提）。')) + '</div>');
  } else if (kind === 'run') {
    const r = it.run || {};
    const scope = String(r.owner || r.scope || 'global');
    const wf = String(r.workflow || '');
    const no = String(r.run != null ? r.run : '');
    subject = wf + (no ? ' #' + no : '');
    what.push(lineOf(tr('挂起运行'), '<span class="mono">' + esc('Workflow/' + scope + '/' + wf + (no ? ' #' + no : '')) + '</span>'));
    what.push(lineOf(tr('当前状态'), esc(String(r.phase || r.status || tr('等待审批')))));
    if (r.involved || r.route) what.push(lineOf(tr('触发对象'), '<span class="mono">' + esc(trunc(String(r.involved || r.route), 180)) + '</span>'));
    if (r.suspendWhy) what.push(lineOf(tr('挂起原因'), esc(String(r.suspendWhy))));
    what.push('<div class="small faint mt-1">' +
      esc(tr('这里审的是这次运行卡在审批闸时「继续还是终止」：批准=从审批闸继续往下跑；驳回=本次 run 终态（可重新发起）。')) + '</div>');
    talk.push('<div class="small">' + esc(tr('先问清：这次运行已经改了哪些文档、还差哪一步、继续跑会不会碰到高危动作。')) + '</div>');
    talk.push('<div class="d-flex gap-2 flex-wrap mt-15">' +
      chipGo(tr('看运行详情'), 'wf/' + encodeURIComponent(wf) + (no ? '/r/' + encodeURIComponent(no) : ''), 'acc', true, tr('本次运行的节点/文档/判据')) + ' ' +
      runLinkChipsHtml(r) + ' ' +
      chipGo(tr('去会话里问清'), 'chatlist', 'mute', true) + ' ' +
      chipGo(tr('回审批清单'), 'approvals', 'mute', true) + '</div>');
    decide.push('<div class="small">' + esc(tr('判据=下方「窗口内已更新文档 / 待审草稿 / 闸前判断摘要」+ 运行详情。')) + '</div>');
    decide.push('<div class="small faint mt-1">' +
      esc(tr('摘要或判据缺席就不批——「计划摘要缺席」本身就是该停下来补计划的信号。批准=让对应工作流从审批闸继续；驳回=终止本次运行；忽略=只从待办里去掉，不留审批结论。')) +
      '<span class="mono">' + esc(tr('（事件名：ApprovalGranted / ApprovalRejected）')) + '</span></div>');
  } else if (kind === 'proposal') {
    const p = it.proposal || {};
    const scope = String(p.scope || 'global');
    subject = 'Proposal/' + scope + '/' + String(p.name || '');
    what.push(lineOf(tr('待批提案'), '<span class="mono">' + esc(subject) + '</span>'));
    what.push(lineOf(tr('标题'), esc(String(p.title || p.name || tr('（标题缺席）')))));
    if (p.summary) what.push(summaryLineOf(tr('提案说明'), p.summary));
    what.push('<div class="small faint mt-1">' +
      esc(tr('这里审的是这份提案要不要落成：批准=Apply（提案内容生效/落成对象）；驳回=不生效（可改完再提）。')) + '</div>');
    talk.push('<div class="small">' + esc(tr('先问清：提案解决什么问题、影响哪些对象、与现有规则/设计有没有冲突。')) + '</div>');
    talk.push('<div class="d-flex gap-2 flex-wrap mt-15">' +
      chipGo(tr('看提案详情'), 'prop/' + encodeURIComponent(String(p.name || '')), 'acc', true, tr('提案正文与讨论')) + ' ' +
      chipGo(tr('去会话里问清'), 'chatlist', 'mute', true) + ' ' +
      chipGo(tr('回审批清单'), 'approvals', 'mute', true) + '</div>');
    decide.push('<div class="small">' + esc(tr('判据=提案正文 + 与现有规则/设计的冲突检查。')) + '</div>');
    decide.push('<div class="small faint mt-1">' +
      esc(tr('批准后果：走 Apply 落地；驳回后果：提案不生效（审批记录里留驳回结论）。有冲突先改提案，别硬批。')) + '</div>');
  } else if (kind === 'event') {
    const e = it.ev || {};
    const involved = String(e.involved || '');
    const first = involved.split(',')[0].trim();
    const anchor = /^Workflow\/[^/\s]+\/[^/\s]+$/.test(first) ? first : '';
    const wfName = anchor ? String(anchor.split('/')[2] || '') : '';
    subject = String(e.type || 'ApprovalNeeded') + (e.id != null ? ' · ' + String(e.id) : '');
    what.push(lineOf(tr('待批提醒'), '<span class="mono">' + esc(subject) + '</span>'));
    if (e.summary) what.push(lineOf(tr('摘要'), esc(trunc(String(e.summary), 240))));
    if (involved) what.push(lineOf(tr('关联对象'), '<span class="mono">' + esc(trunc(involved, 180)) + '</span>'));
    if (e.level) what.push(lineOf(tr('级别'), esc(String(e.level))));
    what.push('<div class="small faint mt-1">' +
      esc(tr('这里审的是一条待批提醒：先确认它对应的工作流/对象是否仍然有效，再决定继续还是终止。')) + '</div>');
    talk.push('<div class="small">' + esc(tr('先问清：这条提醒为什么现在报、对应的运行做到哪、忽略会不会漏掉风险。')) + '</div>');
    talk.push('<div class="d-flex gap-2 flex-wrap mt-15">' +
      (wfName ? chipGo(tr('看工作流'), 'wf/' + encodeURIComponent(wfName), 'acc', true, tr('审批闸对应的工作流')) + ' ' : '') +
      (!/^Proposal\//.test(first) && involvedRoute(first) ? chipGo(tr('看关联对象'), involvedRoute(first), 'mute', true) + ' ' : '') +
      chipGo(tr('去会话里问清'), 'chatlist', 'mute', true) + ' ' +
      chipGo(tr('回审批清单'), 'approvals', 'mute', true) + '</div>');
    decide.push('<div class="small">' + esc(tr('判据=提醒摘要 + 关联工作流/对象的现状 + 本次事件记录。')) + '</div>');
    decide.push('<div class="small faint mt-1">' +
      (anchor
        ? esc(tr('批准=让对应工作流从审批闸继续；驳回=终止本次运行；忽略=只从待办里去掉，不留审批结论。')) +
          '<span class="mono">' + esc(tr('（事件名：ApprovalGranted / ApprovalRejected）')) + '</span>'
        : esc(tr('这条提醒没有指向具体工作流——只能忽略或核对，别把它当成真正的审批闸。'))) + '</div>');
  } else {
    return '';
  }

  return '<div class="card" data-ap-three-blocks="' + esc(kind) + '"><div class="card-b">' +
    '<div class="small faint">' + esc(tr('判读这张待批项')) +
      (subject ? ' · <span class="mono">' + esc(subject) + '</span>' : '') + '</div>' +
    // #454 permission.md 规则 9：头部信息条——申请方（谁在请求）→ 裁决方（谁在批，当前登录
    // 主体）+ 理由原文。数据缺席=「未见账」诚实形态，不编造申请方。
    adjudicatorHtml(applicantTextOf(applicantRowOf(it))) +
    applicantLineHtml(applicantRowOf(it)) +
    justificationLineHtml(applicantRowOf(it)) +
    blockHeadOf('①', tr('审核什么'), tr('审什么：对象 + 改动/触发点')) + what.join('') +
    blockHeadOf('②', tr('需要对话什么'), tr('对话什么：先问清 / 找谁')) + talk.join('') +
    blockHeadOf('③', tr('怎么决定'), tr('判据 + 批准/驳回后果')) + decide.join('') +
    '</div></div>';
}

// Chat links can arrive before the draft is visible in the next snapshot.
// Verify the scoped draft before displaying any approval actions.
export async function resolveDraftLink(ctx, id) {
  const parts = id.split('|');
  if (parts.length !== 4 || parts[0] !== 'draft' || !parts.slice(1).every(Boolean) || ignored.has(id)) return {};
  const [, kind, scope, name] = parts;
  let result;
  try { result = await ctx.api.draft(kind, name, scope, { signal: ctx.signal }); }
  catch { return { unavailable: true }; }
  if (isDeadDraftResult(result)) return { gone: true };
  if (!result?.ok || !result.data) return { unavailable: true };
  const draft = { kind, scope, name, ...result.data };
  if (draftKey(draft) !== id || ignored.has(id) || !isProdDraft(draft, ctx.store)) return {};
  return { item: { kind: 'draft', key: id, draft } };
}

export function render(el, ctx) {
  const id = String((ctx && ctx.params && ctx.params.id) || '');
  const it = findApprovalItem(ctx, id);
  if (!it && id.startsWith('draft|') && typeof ctx.api?.draft === 'function') {
    el.innerHTML = screenHead(tr('审批详情'), tr('正在加载…'));
    resolveDraftLink(ctx, id).then(({ item, gone, unavailable }) => {
      if (!el.isConnected || ctx.signal?.aborted || ctx.params.id !== id) return;
      if (item) { showApprovalItem(el, ctx, item); return; }
      const message = unavailable ? tr('暂时无法读取草稿，请稍后重试。') :
        (gone ? tr('草稿已处理或已删除，请查看已决记录。') : tr('待批项不在册（可能已处理或尚未提交）'));
      el.innerHTML = screenHead(tr('审批详情'), '') + emptyBox(message, '', chipGo(tr('回人机协同'), 'approvals', 'acc', true));
      el.querySelectorAll('[data-go]').forEach((x) => x.addEventListener('click', () => ctx.go(x.dataset.go)));
    });
    return;
  }
  if (!it) {
    // 兜底：pendingItems 命中不了就去收件箱反查同一行（别把「口径不同」显示成「不在册」）。
    // 无 api（离线/单测）时保持**同步**诚实空态，不引入异步时序（#160 ④ 判据）。
    if (!(ctx && ctx.api && typeof ctx.api.request === 'function')) {
      el.innerHTML = '<div class="view-inner workspace-page approval-detail">' +
        screenHead(tr('审批详情'), tr('深链定位')) +
        emptyBox(tr('待批项不在册（可能已处理或尚未提交）'),
          tr('地址：') + '#/approval/' + esc(id),
          chipGo(tr('回人机协同'), 'approvals', 'acc', true)) +
        '</div>';
      el.querySelectorAll('[data-go]').forEach((x) => x.addEventListener('click', () => ctx.go(x.dataset.go)));
      return;
    }
    el.innerHTML = '<div class="view-inner workspace-page approval-detail">' +
      screenHead(tr('审批详情'), tr('深链定位')) +
      '<div class="small faint" data-ap-inbox-loading>' + esc(tr('正在读取收件箱…')) + '</div></div>';
    inboxItemFor(ctx, id).then(async (row) => {
      if (!el.isConnected || ctx.signal?.aborted) return;
      if (row) {
        el.innerHTML = '<div class="view-inner workspace-page approval-detail">' +
          screenHead(tr('审批详情'), String(row.kind || '') + ' · ' + String(row.name || ''),
            chipGo(tr('回人机协同'), 'approvals', 'mute', true)) +
          inboxDetailHtml(row) + '</div>';
        el.querySelectorAll('[data-go]').forEach((x) => x.addEventListener('click', () => ctx.go(x.dataset.go)));
        return;
      }
      // 收件箱也没有=审批已收口：按 run 号回读持久投影，给出「这条审批现在怎样」，
      // 而不是把落点丢成一片空白（2026-12-04 用户令）。
      const run = await runById(ctx, id);
      if (!el.isConnected || ctx.signal?.aborted) return;
      el.innerHTML = '<div class="view-inner workspace-page approval-detail">' +
        screenHead(tr('审批详情'), run ? (tr('run #') + String(id) + ' · ' + String(run.workflow || '')) : tr('深链定位'),
          chipGo(tr('回人机协同'), 'approvals', 'mute', true)) +
        (run ? runFallbackHtml(run, id)
             : emptyBox(tr('待批项不在册（可能已处理或尚未提交）'),
                 tr('地址：') + '#/approval/' + esc(id),
                 chipGo(tr('回人机协同'), 'approvals', 'acc', true))) +
        '</div>';
      el.querySelectorAll('[data-go]').forEach((x) => x.addEventListener('click', () => ctx.go(x.dataset.go)));
    }).catch(() => { if (el.isConnected) el.innerHTML = ''; });
    return;
  }
  showApprovalItem(el, ctx, it);
}

function showApprovalItem(el, ctx, it) {
  const route = approvalDetailRouteOf(it);
  const age = apAgeOf(it);
  el.innerHTML = '<div class="view-inner workspace-page approval-detail">' +
    screenHead(tr('审批详情'), apHumanTitleOf(it),
      chipGo(tr('回人机协同'), 'approvals', 'mute', true)) +
    '<div class="card"><div class="card-h"><span class="h-title">' + esc(apKindLabelOf(it)) + '</span>' +
    // #221 用户令「复制 icon 放组件右上角，不要写什么复制详情链接」：详情页头卡与审批卡同形。
    '<span class="h-right">' + copyLinkBtn(route, '') + '</span></div><div class="card-b">' +
    '<div class="d-flex gap-2 flex-wrap">' +
    chip(apKindLabelOf(it), 'mute') + (age ? chip(age, 'mute') : '') +
    '</div>' +
    '<div class="small faint mono mt-2">' + esc(apInternalIdOf(it)) + '</div>' +
    '<div class="small faint mt-1">' + esc(tr('深链：')) + esc('#/' + route) + '</div>' +
    '<div class="small faint mt-15" data-ap-detail-note ></div>' +
    '</div></div>' +
    detailThreeBlocksHtml(it) +
    itemHtml(ctx, it, 0, false, true) +
    '</div>';
  bindApprovalActions(ctx, el);
  // 判据注水：草稿 diff/判决文档、run 判决文档与审批中心同一实现；死稿/探针稿只出注记，
  // 不把双栏清单误画进详情屏（apRerender 在 route='approval' 下改走回审批中心）。
  hydrateApprovalDetail(ctx, it, el, () => {
    if (ctx.signal?.aborted || !el.isConnected) return;
    if (it.kind === 'draft') {
      el.innerHTML = screenHead(tr('审批详情'), '') + emptyBox(tr('当前草稿已不在待审清单，请核对已决记录或来源。'), '',
        chipGo(tr('回人机协同'), 'approvals', 'acc', true));
      el.querySelectorAll('[data-go]').forEach((x) => x.addEventListener('click', () => ctx.go(x.dataset.go)));
      return;
    }
    const note = el.querySelector('[data-ap-detail-note]');
    if (note) note.textContent = tr('待批项已失效（草稿不存在或来源核验未过）——返回人机协同查看最新清单。');
  });
  // #379：提案详情页同源 diff 区注水 + 弹窗入口（审批中心卡片同链——详情页逐项 diff 不缺席）。
  if (it.kind === 'proposal') {
    hydrateProposalDiff(ctx, it, el);
    el.querySelectorAll('[data-ap-pdiff-full]').forEach((x) => {
      x.addEventListener('click', () => proposalFullDiffModal(ctx, it));
    });
  }

}
