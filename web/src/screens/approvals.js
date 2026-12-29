import { listStateOf } from '../core/paged-list.js';
import { approvalRecordHtml, recordActor, workflowReceipts } from './approval-record.js';
import { reviewForRun, reviewHtml, authorizationHtml } from './approval-review.js';
import { batchConfirmation, reviewedDraftFiles, applyDocumentSet } from './document-batch.js';
/* approvals.js —— 审批 + 收件箱。待审区=草稿缓存（store.drafts——DocReview 类同源）
 * ∪ ApprovalNeeded 归档事件行（已批的不出现）。批准=两步（dry-run 预检 → 确认 Apply，
 * fieldManager=console:approve）；驳回=本地忽略（弃稿通路待后端形态，显式注记不装假）。
 * diff 注水=稿 content（GET /v1/drafts/{kind}/{name}）vs 面现值（GET /v1/objects）现读。
 * 已决记录=GET /v1/approvals 现读不缓存（缺席=诚实降级注记，零 4xx 假装成功）。
 * 收件箱=快照 inbox 投影（四类汇总+计数+深链）；「待你处理」计数与清单同读 pendingItems
 * 单点（#20——welcome 大屏不再另数 inbox.items）。
 * #57 两案：①Proposal 判定 fromDraft 草稿缺席→当前直写降级（status 翻转不依赖草稿）；
 * ②run 已终态（converged/failed 等）的挂起卡/归档行 join 当前出队，不再挂不可能决策；
 * 判定死路同错超 2 次转 NeedsHuman 上报（不静默 toast 完事）。 */

import { esc, trunc, relAge, stripHtml } from '../core/format.js';
import { inboxDetailRoute, pendingCountOf } from '../core/pending-counts.js';
import { invalidatePendingCounts, refreshPendingInbox } from '../core/pending-counts.js'; // #477 徽标同源强刷
import { explicitSubjectJson } from '../core/api.js';
import { renderMarkdown, splitFrontmatter } from '../render/md.js';
import { confirmModal, toast, htmlModal } from './modal.js';
import { createDialog, showDialog } from '../library/dialog.js';
import { chip, chipGo, kv, emptyBox, screenHead, kindBadge, docRoute, involvedRoute, objRoute, sessionTargetOf } from '../render/chips.js';
import { diffLines, renderDiff, diffStats } from '../render/diff.js';
import { t as tr } from '../core/i18n.js';
import { copyLinkBtn } from '../core/trace.js';
import { parseDocument, isScalar, isMap } from 'yaml';
import { aggregateBy, aggregateGroupHtml } from '../core/ux11.js';
import {
  questionState, questionCount, loadPendingQuestions, loadConnectorQuestions, replaceConnectorQuestions,
  agentQuestionsPanelHtml, bindQuestionActions,
} from './agent-questions.js';

import {
  draftKey, dequeueDeadDraft, probeEvidenceOf, probeMarkOf, isProbeDraft, probeHintOf,
  probeEvidenceTextOf, draftRunAnchorOf, draftRunAnchorInLedger, draftProdExcludeReason,
  draftPathWordFormBad, isProdDraft, verdictBodyOf, isTerminalRunStatus, runTerminalIn, eventRunTerminal,
  runGrantedInLedger, attentionItems, pendingItems, pendingItemScope, groupKeyOf, approvalGroupsOf, approvalDecisionKey,
  bindItemsOf, isBindItem, bindDecisionDedupKey, domainOf,
  proposalFpOf, proposalDupGroupsOf, proposalDupPrimaryOf,
  ignored, deadDrafts, probeDrafts, deadEndCounts, needsHumanReported,
} from './approvals-model.js';
import { proposalDupBarHtml, proposalDupDecision } from './approvals-dedup380.js';
import { remarkConfirmModal, approveReasonRefOf } from './approval-remark.js'; // #8 批注必填+LLM 生成
/* #379 审批项逐项 diff 域（拆分件 approval-diff379.js——提案卡强制 diff 区/新增全文预览/
 * 全文+diff 弹窗；本屏消费同形态 re-export）。 */
import { proposalRef, proposalReviewOf, proposalReviewHtml } from './proposal-review.js';
import { proposalDiffHtml, hydrateProposalDiff, proposalFullDiffModal, proposalDraftTargetsOf } from './approval-diff379.js';
/* #454 申请方/裁决方/授权分面（permission.md 规则 9——申请方标注 + 规则 7 授权独立弹窗）。 */
import {
  adjudicatorHtml, applicantRowOf, applicantTextOf, resolveApprovalApplicant,
  applicantLineHtml, justificationLineHtml,
  runApprovalTargetHtml,
} from './approval-parties.js';

export {
  draftKey, dequeueDeadDraft, probeEvidenceOf, probeMarkOf, isProbeDraft, probeHintOf,
  probeEvidenceTextOf, draftRunAnchorOf, draftRunAnchorInLedger, draftProdExcludeReason,
  draftPathWordFormBad, isProdDraft, verdictBodyOf, isTerminalRunStatus, runTerminalIn, eventRunTerminal,
  runGrantedInLedger, pendingItems, pendingItemScope, groupKeyOf, approvalGroupsOf,
  bindItemsOf, isBindItem, bindDecisionDedupKey, domainOf,
  proposalFpOf, proposalDupGroupsOf, proposalDupPrimaryOf,
} from './approvals-model.js';

/* #380 同类提案 UI 域（R-ENG-7 拆分件——approvals-dedup380.js；本屏消费同形态 re-export）。 */
export { proposalDupBarHtml, proposalDupDecision } from './approvals-dedup380.js';
/* #379 逐项 diff 域（拆分件 approval-diff379.js——同款 re-export 纪律）。 */
export { proposalDiffHtml, hydrateProposalDiff, proposalFullDiffModal,
  proposalKeyOf, proposalTargetsOf, proposalDraftTargetsOf, proposalTargetLabel } from './approval-diff379.js';


function apKeyOf(d) {
  return (d.kind + '/' + (d.scope || 'global') + '/' + d.name).replace(/[^A-Za-z0-9]/g, '_');
}

/* ── #283 会话写权如实呈现 ──
 * 病根（2026-12-05 实测）：token 只读会话下审批屏照常渲染「批准/驳回」假按钮——点击一律
 * 403 空 body 静默失败，卡片停留 submitted。修法：审批屏按会话真实权限呈现——先探针
 * （dry-run apply 一次，403/405=写面拒绝），只读会话不再渲染可点击按钮，改出明确
 * 「只读会话无批准权」提示。探针失败（网络/超时）=unknown 保留按钮（错误形态可见，不装死）。 */

/** 会话写权态（模块级——探针一次，本会话内复用；unknown=未探/探失败）。 */
export const sessionWriteCap = { state: 'unknown', reason: '' };

/** 探针回执 → 写权态（纯函数，node 直测）：403=权限不足/只读会话；405=写面关断；
 * 401 分形态（#307）：凭据在账=「权限不足」，无凭据=「未登录」；其余（ok/400/404/409=闸门
 * 放行到校验层）=可写。 */
export function writeCapOf(res, hasCredential = false) {
  const s = Number((res && res.status) != null ? res.status : ((res && res.ok) ? 200 : 0));
  if (s === 403) return { state: 'readonly', reason: '写面被拒（403）——当前会话无批准写权' };
  if (s === 405) return { state: 'readonly', reason: '写面未开启（405）——cored 缺 --allow-apply，缺省只读' };
  if (s === 401) {
    return hasCredential
      ? { state: 'readonly', reason: '凭据在账仍被拒（401）——token 权限不足或只读会话，非未登录' }
      : { state: 'readonly', reason: '会话未登录（401）——只读浏览，无判定写权' };
  }
  if (s === 0) return { state: 'unknown', reason: '网络异常，暂时无法核对写入权限' };
  return { state: 'ok', reason: '' };
}

/** 当前是否只读会话（unknown 不拦——错误形态兜底，不因探针失败禁用可用面）。 */
export function sessionReadonly() { return sessionWriteCap.state === 'readonly'; }

/** 只读会话操作区替代形态（替换批准/驳回按钮——不给假按钮）。 */
export function readonlyGateHtml() {
  return '<div class="dh-actions mt-25">' +
    chip(tr('只读会话无批准权'), 'warn') +
    '<span class="small faint">' + esc(tr('当前会话为只读（token 浏览/未登录写权）——批准/驳回不可用；请登录或使用读写凭据后再判定。')) + '</span></div>';
}

/** 写权探针（每会话一次；dry-run apply 不落任何对象——400/404 校验形态即证明写通路在）。
 * 探完原位重绘；Node（无 document）只探不绘。
 * #307：凭据在账（主体头来源）时 401 走「权限不足」形态——不再一律咬定「未登录」。 */
let writeCapProbed = false;
export function probeWriteCap(ctx) {
  if (writeCapProbed || !ctx || !ctx.api || typeof ctx.api.apply !== 'function') return;
  writeCapProbed = true;
  Promise.resolve(ctx.api.apply({
    kind: '__write-cap-probe', scope: 'global', name: '__probe', dryRun: true,
    fieldManager: 'console:cap-probe', reasonRef: 'console:capability-probe',
  })).then((res) => {
    const cap = writeCapOf(res, !!explicitSubjectJson());
    sessionWriteCap.state = cap.state;
    sessionWriteCap.reason = cap.reason;
    if (cap.state === 'readonly' && !['ledger','questions'].includes(apTab)) repaintApprovals(ctx);
  }).catch(() => { sessionWriteCap.state = 'unknown'; });
}

/** #307：登录成功后重置写权探针（下一轮 approvals 渲染即带新凭据重探）——
 * 登录前的 401 只读黄条不再残留整个 SPA 会话。 */
export function resetWriteCapProbe() {
  writeCapProbed = false;
  sessionWriteCap.state = 'unknown';
  sessionWriteCap.reason = '';
}

/* ── #121 审批中心双栏：人话标题词典 + 次级徽章 + 挂起时长 ──
 * 标题只说人话；内部 kind / ID 退到次级徽章与脚注（R-UX-3）。未登记的词原样回退——
 * 不编造人话名。词典本体=#118 收敛的少量内部名映射，新增词只改此处一处。 */

/** 内部工作流/对象 ID → 人话标题（未登记=原词回退）。 */
export const AP_HUMAN_NAMES = {
  'gh-issue-trigger': 'Issue 触发器',
  'dev-delivery': '开发交付',
  'core-workflow': '核心工作流',
  'self-approve': '自审流程',
  'issue-trigger': 'Issue 触发器',
};

/** 内部 kind / 事件类型 → 人话类型徽标（未登记=原词回退）。 */
export const AP_HUMAN_KINDS = {
  Workflow: '工作流',
  DocReview: '文档审阅',
  DocumentDiff: '判决文档',
  Proposal: '提案',
  Task: '任务',
  Goal: '目标',
  Runbook: '运行手册',
  ApprovalNeeded: '待批提醒',
  AgentAuthReq: '授权申请',
};

// 同一类待审项的标题、类型徽标和内部 ID 共用一个分派点。
function approvalSummary(it) {
  if (it?.kind === 'attention') {
    const a = it.attention;
    return {title:a.title || a.name || a.workflow || it.key, label:tr('待核对'), id:it.key};
  }
  const label = raw => AP_HUMAN_KINDS[raw] || raw || tr('待审');
  switch (it?.kind) {
    case 'draft': {
      const d = it.draft || {};
      return {
        title: d.kind === 'DesignDoc' && String(d.summary || '').startsWith(tr('对话修改草稿：'))
          ? tr('审阅设计文档变更') + ' · ' + d.name
          : AP_HUMAN_NAMES[d.name] || String(d.summary || '').trim() || String(d.name || ''),
        label: label(String(d.kind || '')),
        id: [d.kind || '', d.scope || 'global', d.name || ''].join('/'),
      };
    }
    case 'run': {
      const r = it.run || {};
      const name = String(r.title || '').trim() || AP_HUMAN_NAMES[r.workflow] || String(r.workflow || tr('工作流'));
      const no = r.run != null && String(r.run) !== '' ? ' #' + String(r.run) : '';
      const escalated = r.phase === 'Paused' && r.suspendWhy === 'escalate';
      const review = reviewForRun(r);
      if (review) return {
        title: [review.action, review.target].filter(Boolean).join(' · ') + no,
        label: tr('流程审批'), id: review.workflow + no,
      };
      return {
        title: (escalated ? tr('升级停等 · ') : '') + name + no,
        label: escalated ? tr('升级停等') : label('Workflow'),
        id: String(r.workflow || '') + no,
      };
    }
    case 'proposal': {
      const p = it.proposal || {};
      return {
        title: String(p.title || '').trim() || AP_HUMAN_NAMES[p.name] || String(p.name || tr('提案')),
        label: label('Proposal'),
        id: 'Proposal/' + (p.scope || 'global') + '/' + (p.name || ''),
      };
    }
    case 'authreq': {
      const a = it.authreq || {};
      const who = [a.applicant, a.grantee].filter(Boolean).join(' → ');
      const head = tr('授权申请') + (who ? ' · ' + who : '') + (a.permission ? ' · ' + String(a.permission) : '');
      return {
        title: head !== tr('授权申请') ? head : String(a.title || '').trim() || String(a.name || tr('授权申请')),
        label: label('AgentAuthReq'),
        id: 'AgentAuthReq/' + (a.scope || 'global') + '/' + (a.name || ''),
      };
    }
    case 'event': {
      const e = it.ev || {};
      const type = String(e.type || '');
      return {
        title: e.note || e.summary || e.involved || AP_HUMAN_KINDS[type] || type || tr('待批提醒'),
        label: label(type),
        id: [type, e.involved, e.eventId || e.id].filter(Boolean).join(' · '),
      };
    }
    case 'bind': {
      const b = it.bind || {};
      return {
        title: tr('bind 裁决 · #') + String(b.issue || '') + (b.title ? ' ' + String(b.title) : ''),
        label: label('bind'),
        id: 'WorkflowPlan/' + (b.plan || '') + '#' + (b.issue || ''),
      };
    }
    default: return { title: '', label: it ? tr('待审') : '', id: '' };
  }
}

export function apHumanTitleOf(it) { return approvalSummary(it).title; }
export function apKindLabelOf(it) { return approvalSummary(it).label; }
export function apInternalIdOf(it) { return approvalSummary(it).id; }

/** 挂起时长（字段缺席=空串，不编造"刚刚"）。 */
export function apAgeOf(it) {
  if (!it) return '';
  let ts = '';
  if (it.kind === 'run') ts = (it.run && (it.run.suspendedAt || it.run.startedAt || it.run.ts)) || '';
  else if (it.kind === 'draft') ts = (it.draft && (it.draft.ts || it.draft.updatedAt)) || '';
  else if (it.kind === 'proposal') ts = (it.proposal && (it.proposal.ts || it.proposal.updatedAt)) || '';
  else if (it.kind === 'event') ts = (it.ev && (it.ev.ts || it.ev.at)) || '';
  return relAge(ts);
}

/** 左栏紧凑行：一行一待审（人话标题 + 类型徽章 + 挂起时长；无操作按钮）。 */
export function apRowHtml(it, selected = false) {
  if (!it) return '';
  const age = apAgeOf(it);
  const summary = approvalSummary(it);
  // #462：路径格式不正确的坏草稿在待审行即标注，不再让用户批准后才见裸错误。
  const badPath = it.kind === 'draft' && draftPathWordFormBad(it.draft);
  return '<button type="button" class="ap-row' + (selected ? ' active' : '') + '" data-ap-sel="' + esc(it.key) + '"' +
    (selected ? ' aria-current="true"' : '') + '>' +
    '<span class="ap-row-title">' + esc(trunc(summary.title, 48)) + '</span>' +
    '<span class="ap-row-meta">' + chip(summary.label, 'mute') +
    (badPath ? chip(tr('路径格式不正确'), 'warn') : '') +
    (age ? '<span class="ap-row-age small faint">' + esc(age) + '</span>' : '') + '</span></button>';
}

/* ── 审批信息面（2026-11-27 三次裁决「批准啥？approve 至少要展示更新了哪些文档」）──
 * 待批行/卡不得只有裸按钮：①本 run 窗口内已更新文档（SystemChannel 事件归集）②待 apply
 * 文档稿（草稿缓存——批准将落哪些文档）③闸前判断摘要（ApprovalNeeded 事件 summary=
 * agent 判定形态——LLM 整理的信息随事件形态携带；缺席=诚实注记不编造）。 */

export function runApprovalInfoOf(store, wf, scope, run, startedAt) {
  const anchor = 'Workflow/' + String(scope || 'global') + '/' + String(wf || '');
  const events = store.events() || [];
  // #168 run 一等锚优先：同锚多 run 时按 run 号精确取本 run 的 ApprovalNeeded（引擎挂起同轮
  // 自产、involved=Workflow 锚、run=<N>），缺席才退化为 Workflow 锚匹配（兼容老事件）——
  // 不再因同锚旧 run（如 #484）先入而把判断摘要错配到当前 run（#492）。
  const no = String(run == null ? '' : run);
  const peers = typeof store.runs === 'function' ? store.runs().filter((r) => r.workflow === wf) : [];
  const ev = (no && events.find((e) => e && e.type === 'ApprovalNeeded' && String(e.run || '') === no)) ||
    (peers.length === 1 && events.find((e) => e && e.type === 'ApprovalNeeded' &&
      !Number(e.run) && e.involved === anchor && (!startedAt || String(e.ts || e.at || '') >= String(startedAt))));
  const docs = events
    .filter((e) => e && e.type === 'SystemChannel')
    .filter((e) => no && String(e.run || '') === no)
    .slice(0, 5)
    .map((e) => String(e.involved || '').split(',')[0].trim())
    .filter(Boolean);
  const drAll = (store.drafts() || [])
    .filter((d) => d && d.kind && d.name && !draftProdExcludeReason(d, store)); // #85 同生产清单口径
  /* #307：本 run 相关稿对象（锚显式指向本 run 的优先；无锚稿=既有首5口径保留——welcome
   * 紧凑面共用本形态，不翻行为）。 */
  const drObjs = drAll
    .filter((d) => {
      const a = draftRunAnchorOf(d);
      if (!a || !no || String(a.run || '') !== no) return false;
      if (a.workflow && wf && String(a.workflow) !== String(wf)) return false;
      return true;
    })
    .slice(0, 5);
  const drs = drObjs.map((d) => d.kind + '/' + (d.scope || 'global') + '/' + d.name);
  return { judge: ev ? String(ev.summary || ev.note || '') : '', docs, drafts: drs, draftObjs: drObjs };
}

/** 紧凑信息面形态（welcome 总览卡共用——只出 chips/判断摘要，不带内联文稿区）。 */
export function runApprovalInfoHtml(info) {
  const parts = [];
  if (info.docs && info.docs.length) {
    parts.push('<span class="chip ok tiny">' + esc(tr('已更新') + ' ' + info.docs.length + tr(' 篇')) + '</span> <span class="mono small">' +
      esc(info.docs.map((d) => trunc(d, 30)).join('、')) + '</span>');
  }
  if (info.drafts && info.drafts.length) {
    parts.push('<span class="chip warn tiny">' + esc(tr('待审草稿') + ' ' + info.drafts.length + tr(' 份')) + '</span> <span class="mono small">' +
      esc(info.drafts.map((d) => trunc(d, 30)).join('、')) + '</span>');
  }
  if (info.judge) {
    parts.push('<span class="small">' + esc(tr('判断：')) + esc(trunc(info.judge, 110)) + '</span>');
  }
  if (!parts.length) return '<span class="small faint">' + esc(tr('本次运行暂无已归档的审批依据，详情请看运行记录。')) + '</span>';
  return parts.join(' <span class="faint">·</span> ');
}

/** #307 文稿区容器键（per-run 唯一——同一 Workflow 多 run 挂起时互不串台）。 */
export function apDocsKeyOf(r) {
  return 'apdocs-' + apVerdictKeyOf(r, verdictAnchorOf(r));
}

/** #307 审批文稿区形态（内容在上、动作在下）：待批稿全文（Markdown 渲染）内联展示——
 * 审批人不跳转即可读到要批的东西；「已更新」篇=已入库文档 chips（点开只读编辑器）。
 * 无待批稿=诚实说明（不编造文稿）。hydrateRunDocs 负责正文注水。 */
export function runDocsSectionHtml(info, key) {
  const head = [];
  if (info.docs && info.docs.length) {
    head.push('<span class="chip ok tiny click" data-ap-docs-toggle="' + esc(key) + '" title="' +
      esc(tr('点开/收起：本 run 窗口内已更新文档')) + '">' + esc(tr('已更新') + ' ' + info.docs.length + tr(' 篇') + ' ▾') + '</span>' +
      ' <span class="mono small">' + esc(info.docs.map((d) => trunc(d, 30)).join('、')) + '</span>');
  }
  if (info.drafts && info.drafts.length) {
    head.push('<span class="chip warn tiny click" data-ap-docs-toggle="' + esc(key) + '" title="' +
      esc(tr('点开/收起：待批草稿全文')) + '">' + esc(tr('待审草稿') + ' ' + info.drafts.length + tr(' 份') + ' ▾') + '</span>' +
      ' <span class="mono small">' + esc(info.drafts.map((d) => trunc(d, 30)).join('、')) + '</span>');
  }
  if (!head.length) {
    return '<span class="small faint">' + esc(tr('窗口内暂无文档更新（暂无待审草稿）——批准前详情请看「运行详情」。')) + '</span>';
  }
  const hasDrafts = !!(info.drafts && info.drafts.length);
  return head.join(' <span class="faint">·</span> ') +
    '<div class="kit-divided" data-ap-docs="' + esc(key) + '">' +
    (hasDrafts
      ? '<div class="small faint">' + esc(tr('正在读取待审批的草稿…')) + '</div>'
      : '<div class="small faint">' + esc(tr('本 run 无待批草稿（已更新文档点上方 chip 展开链接）——判定依据见下方判决文档。')) + '</div>') +
    '</div>';
}

/** #371 草稿全文弹窗：点对象名/「查看全文」→ htmlModal 渲染草稿全文（Markdown），
 * 不跳详情页——审批人批前不离开审批卡上下文。正文不可读=诚实形态（不作审批依据）。 */
export async function openDraftFullModal(ctx, d) {
  const scope = (d && (d.scope || 'global')) || 'global';
  const name = String((d && d.name) || '');
  const kind = String((d && d.kind) || '');
  const label = kind + '/' + scope + '/' + name;
  const host = document.createElement('div');
  host.innerHTML = '<div class="small faint">' + esc(tr('草稿正文读取中…')) + '</div>';
  const modal = htmlModal({ title: tr('草稿全文 · ') + label, node: host, wide: true });
  let bodyHtml = '';
  try {
    const r = ctx && ctx.api && typeof ctx.api.draft === 'function' ? await ctx.api.draft(kind, name, scope) : null;
    if (isDeadDraftResult(r)) {
      bodyHtml = '<div class="small faint">' + esc(tr('这份草稿已处理或删除，不能用于审批。')) + '</div>';
    } else if (r && r.ok && r.data && typeof r.data.content === 'string' && r.data.content.trim()) {
      bodyHtml = approvalMarkdownBox(r.data.content, { scroll: false });
    } else {
      bodyHtml = '<div class="small faint">' + esc(tr('草稿正文暂不可读（') + esc(String((r && (r.error || r.status)) || '?')) +
        tr('）——不作审批依据。')) + '</div>';
    }
  } catch {
    bodyHtml = '<div class="small faint">' + esc(tr('草稿正文读取失败——不作审批依据。')) + '</div>';
  }
  if (host.isConnected) host.innerHTML = bodyHtml;
  return modal;
}

/** #371 草稿行内嵌简介形态：对象名 chip（点开=全文弹窗）+ 行内简介（draft.summary，
 * 五段人读结构折叠进弹窗）+「查看全文」主链接 +「在编辑器打开」保留为次要小字。 */
export function draftRowInlineHtml(d) {
  const o = d || {};
  const scope = o.scope || 'global';
  const key = o.kind + '/' + scope + '/' + o.name;
  const summary = String(o.summary || '').trim();
  return '<span class="chip warn tiny lk" data-ap-draft-view="' + esc(key) + '" title="' +
    esc(tr('点开弹窗查看草稿全文')) + '">' + esc(key) + '</span>' +
    (summary ? ' <span class="small faint pre-line">' + esc(trunc(summary, 120)) + '</span>' : '') +
    ' <span class="lk small" data-ap-draft-view="' + esc(key) + '">' + esc(tr('查看全文')) + '</span>' +
    ' <span class="lk small faint" data-go="' + esc(docRoute(o.kind, scope, o.name)) + '" title="' +
    esc(tr('深查场景：编辑器打开（只读）')) + '">' + esc(tr('在编辑器打开')) + '</span>';
}

/** #307 审批卡待批行词条（简介行内可见——#371：行内显示简介，弹窗看全文，不跳详情页）。 */
function draftObjsMapOf(info) {
  const map = new Map();
  const objs = Array.isArray(info && info.draftObjs) ? info.draftObjs : [];
  for (const d of objs) {
    if (d && d.kind && d.name) map.set(d.kind + '/' + (d.scope || 'global') + '/' + d.name, d);
  }
  return map;
}

/** #307 文稿区注水：待批稿全文（GET /v1/drafts/... → Markdown 渲染）与已更新文档
 * （GET /v1/objects/... 只读渲染）逐份展示。稿缺席/不可读=「不作审批依据」展开说明——
 * 零响应死点不再出现。 */
export async function hydrateRunDocs(ctx, key, info, root = document) {
  if (!ctx || !ctx.api || typeof root.querySelector !== 'function') return;
  const box = root.querySelector('[data-ap-docs="' + CSS.escape(key) + '"]');
  if (!box) return;
  const byKey = draftObjsMapOf(info); // #371 行内简介取自草稿缓存行
  const blocks = [];
  const objs = Array.isArray(info && info.draftObjs) ? info.draftObjs : [];
  for (const d of objs) {
    const scope = d.scope || 'global';
    /* #371：对象名点开=弹窗全文（不跳页）；简介行内直显；编辑器入口降为次要小字。 */
    const title = '<span class="chip warn tiny lk" data-ap-draft-view="' +
      esc(String(d.kind)) + '/' + esc(scope) + '/' + esc(String(d.name)) + '" title="' +
      esc(tr('点开弹窗查看草稿全文')) + '">' + esc(String(d.kind)) + '/' + esc(scope) + '/' + esc(String(d.name)) + '</span> ' +
      (String(d.summary || '').trim()
        ? '<span class="small faint pre-line">' + esc(trunc(String(d.summary), 120)) + '</span> ' : '') +
      '<span class="lk small" data-ap-draft-view="' + esc(String(d.kind)) + '/' + esc(scope) + '/' + esc(String(d.name)) + '">' +
      esc(tr('查看全文')) + '</span> ' +
      '<span class="lk small faint" data-go="' + esc(docRoute(d.kind, scope, d.name)) + '" title="' +
      esc(tr('深查场景：编辑器打开（只读查看）')) + '">' + esc(tr('在编辑器打开')) + '</span>';
    let bodyHtml = '';
    try {
      const r = await ctx.api.draft(d.kind, d.name, scope);
      if (isDeadDraftResult(r)) {
        bodyHtml = '<div class="small faint">' + esc(tr('这份草稿已处理或删除，不能用于审批。')) + '</div>';
      } else if (r && r.ok && r.data && typeof r.data.content === 'string' && r.data.content.trim()) {
        bodyHtml = approvalMarkdownBox(r.data.content, { marginTop: true });
      } else {
        bodyHtml = '<div class="small faint">' + esc(tr('草稿正文暂不可读（') + esc(String((r && (r.error || r.status)) || '?')) +
          tr('）——不作审批依据；重进即恢复。')) + '</div>';
      }
    } catch (e) {
      bodyHtml = '<div class="small faint">' + esc(tr('草稿正文读取失败——不作审批依据。')) + '</div>';
    }
    blocks.push('<div class="mt-15">' + title + bodyHtml + '</div>');
  }
  const docs = Array.isArray(info && info.docs) ? info.docs : [];
  const docLinks = [];
  for (const ref of docs.slice(0, 8)) {
    const route = involvedRoute(String(ref));
    if (route) docLinks.push('<span class="lk small" data-go="' + esc(route) + '">' + esc(trunc(String(ref), 44)) + '</span>');
    else docLinks.push('<span class="mono small">' + esc(trunc(String(ref), 44)) + '</span>');
  }
  if (docs.length) {
    blocks.push('<div class="mt-2"><span class="chip ok tiny">已更新 ' + docs.length + tr(' 篇（已入库，只读查看）</span> ') +
      docLinks.join('、') + '</div>');
  }
  if (!blocks.length) {
    box.innerHTML = '<div class="small faint">' + esc(tr('本 run 无待批草稿——判定依据见判决文档与运行详情。')) + '</div>';
    return;
  }
  box.innerHTML = blocks.join('');
  /* #371：弹窗入口事件绑定（innerHTML 注水后节点才在——就地绑，不依赖屏级 bind 时机；
   * node 直测注入的假容器无 querySelectorAll=跳过绑定）。 */
  if (typeof box.querySelectorAll === 'function') box.querySelectorAll('[data-ap-draft-view]').forEach((x) => {
    x.addEventListener('click', () => {
      const d = byKey.get(String(x.getAttribute('data-ap-draft-view') || ''));
      if (d) openDraftFullModal(ctx, d);
    });
  });
}

/** 事件行→Workflow 锚（§19 R3 批闸语义：run 恢复唯一人工通路=对 Workflow 锚发
 * ApprovalGranted/ApprovalRejected——involved 首段非 Workflow 形态=无锚，按钮置灰诚实注记）。 */
function wfAnchorOf(ev) {
  const first = String((ev && ev.involved) || '').split(',')[0].trim();
  return /^Workflow\/[^/\s]+\/[^/\s]+$/.test(first) ? first : '';
}

/** V-13/V-14/F-09 定位匹配：draft 按对象键/name/apKey；run 按 workflow/run 号；proposal 按
 * name/scope；ApprovalNeeded 事件按 involved/summary/dedupKey。 */
export function matchesApprovalFocus(it, focus) {
  const f = String(focus || '').trim();
  if (!f || !it) return false;
  switch (it.kind) {
    case 'draft': {
      if (!it.draft) return false;
      const d = it.draft;
      const key = d.kind + '/' + (d.scope || 'global') + '/' + d.name;
      return apKeyOf(d) === f || key === f || String(d.name) === f;
    }
    case 'run': {
      if (!it.run) return false;
      const r = it.run;
      // #168 定位词三态：纯 run 号（approvals/492——run 页 chip 通路）、Workflow 锚、锚#号复合词。
      return String(r.workflow || '') === f || ('Workflow/' + String(r.owner || 'global') + '/' + String(r.workflow || '')) === f ||
        String(r.run) === f;
    }
    case 'proposal': {
      if (!it.proposal) return false;
      const p = it.proposal;
      return String(p.name) === f || ('Proposal/' + String(p.scope || 'global') + '/' + String(p.name)) === f;
    }
    case 'event': {
      if (!it.ev) return false;
      const e = it.ev;
      return String(e.involved || '').includes(f) || String(e.summary || '').includes(f) || String(e.dedupKey || '').includes(f);
    }
    case 'bind': {
      if (!it.bind) return false;
      // #284：定位词=issue 号 / 计划名 / bind|plan|key 复合键（审批深链可达 bind 判决项）。
      const b = it.bind;
      return String(b.issue || '') === f || String(b.plan || '') === f || String(it.key || '') === f;
    }
    default: return false;
  }
}

/** run 审批卡的任务/会话直达（R-UX-9 §3 + console-ui §16）：只认 run 真有的字段——
 *  agentSession（真 sessionId→#/session/:id；任务键 hint→#/task/:id）与 involved 中的
 *  Task/<scope>/<name>（经 involvedRoute 验形→#/task/scope%2Fname）。缺失=空串不渲染
 *  （绝不伪造链接）；路由与 chipGo 复用 render/chips.js 形态。 */
export function runLinkChipsHtml(run) {
  if (!run || typeof run !== 'object') return '';
  const seen = new Set();
  const out = [];
  const add = (route, label, title) => {
    if (!route || seen.has(route)) return;
    seen.add(route);
    out.push(chipGo(label, route, 'acc', true, title));
  };
  const sess = String((run.agentSession || run.sessionId || run.session ||
    (run.status && (run.status.agentSession || run.status.sessionId))) || '').trim();
  const sessRoute = sessionTargetOf(sess);
  if (sessRoute) {
    const asTask = sessRoute.startsWith('task/');
    add(sessRoute, asTask ? tr('看任务') : tr('看会话'), asTask ? tr('任务键会话提示——链任务详情') : tr('查看执行会话'));
  }
  String(run.involved || '').split(',').forEach((part) => {
    const ref = String(part || '').trim().replace(/^"+|"+$/g, '');
    const obj = involvedRoute(ref);
    if (!obj) return;
    const segs = obj.split('/');
    if (segs.length !== 4 || segs[0] !== 'obj' || segs[1] !== 'Task') return;
    add('task/' + segs[2] + '%2F' + segs[3], tr('看任务'), tr('打开关联任务详情'));
  });
  return out.join(' ');
}


/* ── R-UX-11 §3 同因聚合（审批中心）：同 kind 同来源的待审项合为「标题+计数」一条 ── */

/** 同因键：kind + 主词（草稿=kind+fieldManager；run=workflow；proposal=标题；event=type+level）。 */
export function sameCauseKeyOf(it) {
  if (!it || !it.kind) return '';
  if (it.kind === 'draft') return 'draft|' + String((it.draft && it.draft.kind) || '') + '|' + String((it.draft && it.draft.fieldManager) || '');
  if (it.kind === 'run') return 'run|' + String((it.run && it.run.workflow) || '');
  if (it.kind === 'proposal') return 'proposal|' + String((it.proposal && (it.proposal.title || it.proposal.name)) || '');
  if (it.kind === 'event') return 'event|' + String((it.ev && it.ev.type) || '') + '|' + String((it.ev && it.ev.level) || '');
  return it.kind;
}

/** 组头主词（人话——kind/来源已由卡片自身渲染，这里给组级主词）。 */
function aggHeadWord(g) {
  const first = g && g.items && g.items[0];
  if (!first) return tr('同类待审项');
  if (first.kind === 'draft') return tr('待批草稿') + ' · ' + String((first.draft && first.draft.kind) || '');
  if (first.kind === 'run') return tr('挂起运行') + ' · ' + String((first.run && first.run.workflow) || '');
  if (first.kind === 'proposal') return tr('待批提案');
  if (first.kind === 'event') return tr('待审事件');
  return tr('同类待审项');
}

/** 聚合组渲染（count>1 才出折叠条）：左栏只出紧凑行（#121 主按钮唯一性），成员逐条可点开。 */
function aggGroupHtml(ctx, groups, selIt) {
  return (groups || []).filter((g) => g && g.count > 1).map((g) =>
    aggregateGroupHtml(g,
      (grp) => esc(aggHeadWord(grp)),
      (it) => apRowHtml(it, it === selIt))
  ).join('');
}

/* ── #318 批量判定（issue 期望 5）：同批待审项成组出「按组批准/驳回」──
 * bar=组头一行（同批 N 件 · 组锚 + 按组批准/驳回按钮）；组批准逐成员走单卡同一条发布链
 * （pubGateDecision 同形态 ApprovalGranted/Rejected + run 号定向，dedupKey 逐成员稳定键——
 * 幂等，部分成员已决时自动跳过），结果逐成员 toast 汇总；零新写路径（事件账同源）。 */

/** 组批准条（count≥2 才出；members=组员 key 列表，'||' 连接——key 自身含 '|'）。 */
export function batchBarHtml(groups) {
  return (groups || []).map((g) => {
    if (!g || !Array.isArray(g.items) || g.items.length < 2) return '';
    const members = batchMemberKeysOf(g.items);
    const head = String(g.key || '');
    const no = g.items.length;
    if (g.items[0]?.draft?.kind === 'DesignDoc') {
      const first = g.items[0];
      return '<button type="button" class="ap-doc-set" data-ap-doc-group data-ap-sel="' + esc(first.key) + '">' +
        '<strong>' + esc(first.draft.scope) + ' · ' + no + ' ' + esc(tr('份文档')) + '</strong>' +
        '<small>' + esc(first.draft.fieldManager) + '</small>' +
        '<span>' + esc(g.items.slice(0,3).map(it => it.draft.name.split('/').pop()).join(' · ')) + (no > 3 ? ' …' : '') + '</span></button>';
    }
    if (g.items[0].kind === 'draft') {
      const docs = g.items.map(({draft}) => '<li>' + esc([draft.kind, draft.scope || 'global', draft.name].join('/')) +
        (draft.summary ? ' · ' + esc(stripHtml(draft.summary)) : '') + '</li>').join('');
      const grant = sessionReadonly() ? '' : '<button class="btn btn-secondary sm" data-ap-doc-batch="' +
        esc(members) + '">' + esc(tr('批准整组') + ' · ' + no) + '</button>';
      return '<section class="ap-batch" data-ap-doc-group><details><summary>' + esc(head) +
        ' · ' + no + ' ' + esc(tr('份文档')) + '</summary><ul>' + docs + '</ul></details>' + grant + '</section>';
    }
    const grantBtn = sessionReadonly() ? '' :
      '<button class="btn btn-secondary sm" data-ap-batch-grant="' + esc(members) + '" title="' +
      esc(tr('组批准：对本批每件运行发布批准，已处理的自动跳过')) + '">' + esc(tr('按组批准 ') + no + tr(' 件')) + '</button> ';
    const rejectBtn = sessionReadonly() ? '' :
      '<button class="btn btn-ghost btn-danger sm" data-ap-batch-reject="' + esc(members) + '" title="' +
      esc(tr('组驳回：对本批每件运行发布驳回（驳回后运行终止，不能恢复；已处理的自动跳过）')) + '">' + esc(tr('按组驳回')) + '</button>';
    return '<div class="ap-batch mb-2 d-flex align-items-center gap-2 flex-wrap" data-ap-batch >' +
      chip(tr('同批 ') + no + tr(' 件'), 'warn') +
      '<span class="mono small faint">' + esc(trunc(head, 60)) + '</span>' +
      grantBtn + rejectBtn + '</div>';
  }).join('');
}

/** 批量判定动作（#318）：逐成员解析 pendingItems → 单卡同链发布；成员已批/已终态跳过并计数。
 * members=组员 key 列表（'|' 连接；key 自身含 '|'——故用 '||' 连接/切分）。 */
export function batchMemberKeysOf(items) {
  return (Array.isArray(items) ? items : []).map((it) => String(it.key || '')).join('||');
}
export function batchMembersOf(memberKeys) {
  return String(memberKeys || '').split('||').filter(Boolean);
}


/** 逐成员发布（单卡同链同形态）；返回 {granted, rejected, skipped, failed}——toast 汇总一次。
 * #8 批注必填：组判定共用同一批注（note 随每件 run 的判定载荷入审批账）。 */
export async function batchDecision(ctx, memberKeys, grant, note) {
  const keys = batchMembersOf(memberKeys);
  const byKey = new Map(pendingItems(ctx).map((it) => [String(it.key || ''), it]));
  const out = { granted: 0, rejected: 0, skipped: 0, failed: 0 };
  for (const k of keys) {
    const it = byKey.get(k);
    if (!it || it.kind !== 'run' || !it.run) { out.skipped++; continue; }
    const r = it.run;
    const anchor = 'Workflow/' + String(r.owner || 'global') + '/' + String(r.workflow || '');
    const no = Number(r.run != null ? r.run : 0) || 0;
    if (runTerminalIn(ctx.store, r) || runGrantedInLedger(ctx.store, r)) { out.skipped++; continue; }
    const payload = { type: grant ? 'ApprovalGranted' : 'ApprovalRejected', involved: anchor };
    if (note) payload.note = String(note); // #8 组判定批注同源入账
    if (no > 0) { payload.run = no; payload.dedupKey = approvalDecisionKey(r, grant); }
    else { out.skipped++; continue; } // 无 run 号=（逐条批）
    try {
      const res = await ctx.api.eventPub(payload);
      if (res && res.ok) { if (grant) out.granted++; else out.rejected++; ignored.add(k); }
      else out.failed++;
    } catch { out.failed++; }
  }
  return out;
}

/** 单条平铺（聚合组之外、以及 focus 命中行——matched 置顶语义照旧）。
 * #380：同类提案（同指纹）只平铺首个成员（主卡）——其余成员由组条「点开看 N 条明细」
 * 与 badge 承载，不再逐条刷屏（N 张 identical 卡占屏=盲批根因，列表层先收敛）。 */
function singlesHtml(ctx, items, focus, selIt) {
  const dupSeen = new Set();
  return (items || []).map((it) => {
    const fp = proposalFpOf(it);
    if (fp) {
      if (dupSeen.has(fp)) return ''; // 同指纹成员已出主卡——不再平铺
      dupSeen.add(fp);
    }
    return apRowHtml(it, it === selIt);
  }).join('');
}

/** #160 审批详情深链路径（item.key 整段编码——router 解码回原键，单参数段可分享）。 */
export function approvalDetailRouteOf(it) {
  return it && it.key ? 'approval/' + encodeURIComponent(String(it.key)) : '';
}

/** 复制保留独立详情深链。当前卡片已经是详情，标题不再导航。 */
export function approvalDetailLinkHtml(it) {
  const route = approvalDetailRouteOf(it);
  return route ? copyLinkBtn(route, '') : '';
}

function apTitleHtml(title) {
  return '<span class="h-title">' + esc(String(title || '')) + '</span>';
}

/** 右栏判读面板（#121）：人话标题 + 次级徽章/内部 ID 脚注 + 判据（diff/判决/证据）
 * + 操作区。只有当前判读对象（selected）持主按钮，其余动作一律 ghost/secondary。
 * #160：同一卡片渲染函数供审批详情屏复用——卡片语义两处同源，只有版面不同。 */
export function itemHtml(ctx, it, idx, focused = false, selected = true) {
  // Never offer a decision until the matching document/run has loaded.
  if (proposalRef(it.key) && !it.reviewLoaded && ctx.api?.proposal) {
    return '<div class="card"><div class="card-b" data-proposal-reader role="status">' + esc(tr('正在读取提案…')) + '</div></div>';
  }
  if (it.kind === 'attention') {
    const a = it.attention;
    const run = Number(a.run);
    const path = run > 0 && a.workflow ? 'wf/' + encodeURIComponent(a.workflow) + '/r/' + run : '';
    const object = [a.kind, a.scope, a.name || a.workflow].filter(Boolean).join('/');
    return '<div class="card"><div class="card-b" data-ap-attention>' + apTitleHtml(apHumanTitleOf(it)) +
      '<p class="small faint">' + esc(object) + (run ? ' #' + run : '') + '</p>' +
      '<p>' + esc(tr('尚未核实当前状态，仅显示通知。')) + '</p>' +
      (path ? '<a href="#/' + esc(path) + '">' + esc(tr('运行详情')) + '</a>' : '') + '</div></div>';
  }
  const approveCls = selected ? 'btn btn-primary sm' : 'btn btn-secondary sm';
  const hl = focused ? ' data-ap-focused="1" class="kit-focus"' : '';
  const subId = (extra = '') => '<div class="small faint mono mt-1">' +
    esc(apInternalIdOf(it)) + extra + '</div>';
  if (it.kind === 'run') {
    // F-09 ①：挂起 Workflow run 行（总览审批区同源——批准/驳回=对 Workflow 锚发布
    // ApprovalGranted/ApprovalRejected；锚形态与 §19 R3 批闸语义同源）。
    // 审批信息面（三次裁决）：批准前展示已更新文档/待批稿/闸前判断摘要——不再裸按钮。
    const r = it.run;
    const a0 = verdictAnchorOf(r);
    const anchor = 'Workflow/' + String(r.owner || 'global') + '/' + String(r.workflow || '');
    const no = String(r.run != null ? r.run : '');
    // #57 案 B 兜底：终态 run 的审批动作无意义——即使被外部直调渲染也置灰无按钮，
    // 不挂「待批」（pendingItems 已先出队，此处防绕过）。
    if (runTerminalIn(ctx.store, r)) {
      return '<div class="card ap-item kx-opacity-55" ' + hl + '><div class="card-h">' +
        apTitleHtml(apHumanTitleOf(it)) +
        '<span class="h-right">' + chip(tr('已失效（run 终态）'), 'mute') + ' ' + approvalDetailLinkHtml(it) + '</span></div>' +
        '<div class="card-b">' + subId() +
        '<div class="small faint">' + esc(tr('关联 run 已终态（converged/failed）——审批动作无意义，卡片不再挂待批。')) + '</div>' +
        '<div class="dh-actions mt-25">' +
        chipGo(tr('运行详情 ') + anchor, 'wf/' + encodeURIComponent(String(r.workflow || '')) + (no ? '/r/' + encodeURIComponent(no) : ''), 'mute', true, tr('运行详情')) +
        copyLinkBtn('wf/' + encodeURIComponent(String(r.workflow || '')) + (no ? '/r/' + encodeURIComponent(no) : '')) +
        '</div></div></div>';
    }
    // #318 escalate-pause 停等卡：相位=Paused（侧轨）+ suspendWhy=escalate——升级原因随卡展示
    // （history 尾行 escalate-pause note=引擎上报形态；缺席=诚实「原因未见账」不编造）。
    // 批准=ApprovalGranted（引擎 EscalateResume 还原 PausedFrom 相位续行）；驳回=ApprovalRejected
    // 落失败终态（terminate_face 形态族）。动作按钮与闸锚 run 同链（data-ap-grant/reject）。
    if (String(r.phase || '') === 'Paused' && String(r.suspendWhy || '') === 'escalate') {
      const hist = Array.isArray(r.history) ? r.history : [];
      let escNote = '';
      for (let i = hist.length - 1; i >= 0; i--) {
        const h = hist[i] || {};
        if (/escalate/i.test(String(h.on || ''))) { escNote = String(h.note || ''); break; }
      }
      const route = 'wf/' + encodeURIComponent(String(r.workflow || '')) + (no ? '/r/' + encodeURIComponent(no) : '');
      return '<div class="card ap-item"' + hl + '><div class="card-h">' +
        apTitleHtml(apHumanTitleOf(it)) +
        '<span class="h-right">' + chip(tr('升级停等'), 'esc') + ' ' + chip(tr('Paused'), 'warn') + ' ' + approvalDetailLinkHtml(it) + '</span></div>' +
        '<div class="card-b">' + subId() +
        '<div class="small">' + esc(trunc(String(anchor) + (no ? ' #' + no : ''), 160)) + '</div>' +
        // #454 规则 9：申请方→裁决方信息条 + 理由原文（升级请求也是一次申请——谁在申请恢复、谁在批）。
        adjudicatorHtml(applicantTextOf(applicantRowOf(it))) +
        applicantLineHtml(applicantRowOf(it)) +
        justificationLineHtml(applicantRowOf(it)) +
        '<div class="small kit-divided">' +
        esc(tr('升级原因：')) + (escNote
          ? '<span class="small">' + esc(trunc(escNote, 220)) + '</span>'
          : '<span class="small faint">' + esc(tr('轨迹行未见升级原因（历史窗缺席）——详情见运行视图。')) + '</span>') +
        '</div>' +
        '<div class="mt-2 d-flex gap-2 flex-wrap">' +
        chipGo(tr('运行详情'), route, 'acc', true, tr('运行详情——升级停等锚')) +
        runLinkChipsHtml(r) +
        copyLinkBtn(route) +
        '</div>' +
        '<div class="small faint kit-divided-tight">' +
          esc(tr('批准后：这条运行从升级暂停点恢复，回到暂停前的相位继续执行。')) +
        '</div>' +
        '<div class="small faint">' +
          esc(tr('驳回后：这条运行立即终止并标记为失败，不能恢复；要重来只能重新发起一次新的运行。')) +
        '</div>' +
        (sessionReadonly() ? readonlyGateHtml() :
        '<div class="dh-actions mt-25">' +
        '<button class="' + approveCls + '" data-ap-grant="' + esc(it.key) + '" data-ap-anchor="' + esc(anchor) + '" data-ap-run="' + esc(no) + '">' + esc(tr('批准恢复')) + '</button> ' +
        '<button class="btn btn-ghost btn-danger sm" data-ap-reject="' + esc(it.key) + '" data-ap-anchor="' + esc(anchor) + '" data-ap-run="' + esc(no) + '">' + esc(tr('驳回终止')) + '</button>' +
        '</div>') + '</div></div></div>';
    }
    /* #307：审批文稿区（内容在上、动作在下）——待批稿全文内联渲染，chip 可点开/收起。 */
    const infoRaw = runApprovalInfoOf(ctx.store, String(r.workflow || ''), String(r.owner || 'global'), no, String(r.startedAt || ''));
    const docsKey = apDocsKeyOf(r);
    const info = (infoRaw.judge
      ? '<span class="small">' + esc(tr('判断：')) + esc(trunc(infoRaw.judge, 110)) + '</span> '
      : '') + runDocsSectionHtml(infoRaw, docsKey);
    const review = reviewForRun(r);
    const decided = no && runGrantedInLedger(ctx.store, r);
    const evidence = adjudicatorHtml(applicantTextOf(applicantRowOf(it))) +
      applicantLineHtml(applicantRowOf(it)) + justificationLineHtml(applicantRowOf(it)) +
      (review?.complete && !infoRaw.judge && !infoRaw.docs?.length && !infoRaw.drafts?.length
        ? '' : '<div class="small kit-divided">' + info + '</div>') +
      '<div data-apverdict="' + esc(apVerdictKeyOf(r, a0)) + '">' +
      (review?.complete ? '' : '<div class="small faint mt-2">' + esc(tr('正在读取审核依据…')) + '</div>') + '</div>' +
      '<div class="mt-2 d-flex gap-2 flex-wrap">' +
      chipGo(tr('运行详情'), 'wf/' + encodeURIComponent(String(r.workflow || '')) + (no ? '/r/' + encodeURIComponent(no) : ''), 'mute', true) +
      runLinkChipsHtml(r) + '</div>';
    return '<div class="card ap-item"' + hl + '><div class="card-h">' +
      apTitleHtml(apHumanTitleOf(it)) + '<span class="h-right">' + approvalDetailLinkHtml(it) + '</span></div>' +
      '<div class="card-b">' + (review ? reviewHtml(review, evidence) :
        subId() + '<div class="small">' + esc(trunc(String(r.involved || r.route || tr('等待审批')), 160)) + '</div>' + evidence) +
      // opt-32：闸锚批准的后果与不可回滚性必须写清（驳回=进终态，没有后悔药）。
      (review ? '' : '<div class="small faint kit-divided-tight">' +
        esc(tr('批准后：这条工作流会从当前等待点继续往下执行——可能派发任务、启动会话或触发下一轮。')) +
      '</div>' +
      '<div class="small faint">' +
        esc(tr('驳回后：这条运行会立即终止并标记为失败，不能恢复；要重来只能重新发起一次新的运行。')) +
      '</div>') +
      // #283 只读会话如实呈现：无写权不出可点击假按钮，改出明确提示（不再 403 静默失败）。
      (sessionReadonly() ? readonlyGateHtml() :
      '<div class="dh-actions mt-25">' +
      (decided
        ? '<button class="btn btn-secondary sm" disabled title="' + esc(tr('已批准（ApprovalGranted 在账）——不重复发布')) + '">' + esc(tr('已批准')) + '</button>'
        : '<button class="' + approveCls + '" data-ap-grant="' + esc(it.key) + '" data-ap-anchor="' + esc(anchor) + '" data-ap-run="' + esc(no) + '">' + esc(tr('批准继续')) + '</button>') + ' ' +
      '<button class="btn btn-ghost btn-danger sm" data-ap-reject="' + esc(it.key) + '" data-ap-anchor="' + esc(anchor) + '" data-ap-run="' + esc(no) + '">' + esc(tr('驳回终止')) + '</button>' +
      '</div>') + '</div></div></div>';
  }
  if (it.kind === 'proposal') {
    const p = it.proposal;
    const anchor = 'Proposal/' + (p.scope || 'global') + '/' + p.name;
    const status = { draft: '草稿', submitted: '待审批', pending: '待审批', approved: '已批准', rejected: '已驳回', landed: '已落地' };
    const canDecide = p.status === 'submitted' && !ignored.has(it.key);
    // #380 同类 badge：同指纹待审成员数 >1 时随卡可见（N 张 identical 卡收敛为一张主卡
    // 后，同类规模仍在主卡一眼可见——点开组条明细可查各成员对象键与指纹）。
    const dupN = (function () {
      const fp = proposalFpOf(it);
      if (!fp) return 0;
      const g = proposalDupGroupsOf(pendingItems(ctx)).find((x) => x.fingerprint === fp);
      return g ? g.items.length : 0;
    })();
    const dupBadge = dupN > 1 ? ' ' + chip(tr('同类 ') + dupN + tr(' 条'), 'warn') : '';
    return '<article class="card ap-item text-break"><div class="card-h">' +
      '<h2 class="h-title">' + apTitleHtml(p.title || p.name) + '</h2>' +
      '<span class="h-right">' + chip(tr(status[p.status] || '状态未知'), canDecide ? 'warn' : 'mute') + dupBadge + ' ' + approvalDetailLinkHtml(it) + '</span></div>' +
      '<div class="card-b">' +
      '<div class="small faint mb-2">' + esc(tr('所属系统')) + ' ' + esc(p.scope || 'global') +
      (p.proposer ? ' · ' + esc(tr('提案人')) + ' ' + esc(p.proposer) : '') + '</div>' +
      (proposalReviewHtml(p) || '<p>' + esc(tr('提案缺少摘要、正文和验收要求。')) + '</p>') +
      (proposalDraftTargetsOf(ctx, it).length ? proposalDiffHtml(it) : '') +
      (canDecide ? adjudicatorHtml(applicantTextOf(applicantRowOf(it))) : '') +
      (canDecide ? '<div class="kit-divided-tight">' +
        esc(tr('批准会将提案标记为已批准，供后续流程受理。驳回会记录本次提案未通过。')) +
        (sessionReadonly() ? readonlyGateHtml() :
          '<div class="dh-actions mt-25"><button class="' + approveCls + '" data-ap-prop="' + esc(it.key) +
          '" data-ap-prop-anchor="' + esc(anchor) + '" data-ap-prop-decision="approve">' + esc(tr('批准提案')) + '</button> ' +
          '<button class="btn btn-ghost btn-danger sm" data-ap-prop="' + esc(it.key) +
          '" data-ap-prop-anchor="' + esc(anchor) + '" data-ap-prop-decision="reject">' + esc(tr('驳回提案')) + '</button></div>') + '</div>' : '') +
      '<div class="mt-2"><a href="#/prop/' + esc(encodeURIComponent(p.name)) + '?scope=' +
      esc(encodeURIComponent(p.scope || 'global')) + '">' + esc(tr('查看提案记录')) + '</a></div></div></article>';
  }
  if (it.kind === 'event') {
    const e = it.ev;
    const involved = String(e.involved || '');
    const anchor = wfAnchorOf(e);
    const wfName = anchor ? String(anchor.split('/')[2] || '') : '';
    const route = involvedRoute(involved.split(',')[0] || '');
    const gateBtns = sessionReadonly() ? readonlyGateHtml() : (anchor
      ? '<button class="' + approveCls + '" data-ap-grant="' + esc(it.key) + '" data-ap-ev="' + esc(String(e.id == null ? '' : e.id)) + '" data-ap-anchor="' + esc(anchor) + '">' + esc(tr('批准继续')) + '</button> ' +
        '<button class="btn btn-ghost btn-danger sm" data-ap-reject="' + esc(it.key) + '" data-ap-ev="' + esc(String(e.id == null ? '' : e.id)) + '" data-ap-anchor="' + esc(anchor) + '">' + esc(tr('驳回终止')) + '</button> '
      : '<button class="btn btn-secondary sm" disabled title="' + esc(tr('事件未携带 Workflow 锚')) + '">' + esc(tr('批准继续')) + '</button> ' +
        '<button class="btn btn-ghost btn-danger sm" disabled title="' + esc(tr('事件未携带 Workflow 锚')) + '">' + esc(tr('驳回终止')) + '</button> ');
    return '<div class="card ap-item"' + hl + '><div class="card-h">' + apTitleHtml(apHumanTitleOf(it)) +
      '<span class="h-right">' + chip(apKindLabelOf(it), 'mute') + ' ' + chip(String(e.level || 'warn'), 'warn') + ' ' + approvalDetailLinkHtml(it) + '</span></div>' +
      '<div class="card-b">' + subId() +
      '<div class="small">' + esc(trunc(String(e.summary || e.involved || ''), 160)) + '</div>' +
      // #454 规则 9：申请方（ApprovalNeeded 事件 source 来源 + involved 锚）→ 裁决方。
      adjudicatorHtml(applicantTextOf(applicantRowOf(it))) +
      applicantLineHtml(applicantRowOf(it)) +
      '<div class="mt-2 d-flex gap-2 flex-wrap">' +
      (route ? chipGo(tr('查看原对象'), route, 'mute', true) : chip(involved || '—', 'mute')) +
      (wfName ? chipGo(tr('锚 ') + anchor, 'wf/' + encodeURIComponent(wfName), 'acc', true, tr('Workflow 详情——批闸锚')) : '') +
      '</div>' +
      '<div class="dh-actions mt-25">' + gateBtns +
      '<button class="btn btn-ghost sm" data-ap-ignore="' + esc(it.key) + '">' + esc(tr('忽略')) + '</button></div></div></div>';
  }
  if (it.kind === 'authreq') {
    // 授权申请卡（2026-12-17 二次澄清：AgentAuthReq=agent 对 agent 的申请——**独立判定链**，
    // 与文档 proposal 不复用：卡面显示申请方 agent → 被授权方 agent + 权限键 + 理由；
    // 批准/驳回=apply kind AgentAuthReq + fieldManager console:approve|console:reject
    // （apiserver 审批账同款入库形态），失败显式 toast，无静默降级。
    const a = it.authreq || {};
    return '<div class="card ap-item"' + hl + '><div class="card-h">' +
      apTitleHtml(a.title || tr('授权申请')) +
      '<span class="h-right">' + approvalDetailLinkHtml(it) + '</span></div>' +
      '<div class="card-b">' + authorizationHtml(a) +
      (sessionReadonly() ? readonlyGateHtml() :
      '<div class="dh-actions mt-2">' +
      '<button class="' + approveCls + '" data-ap-authreq="' + esc(it.key) + '" data-ap-authreq-decision="approve">' + esc(tr('批准授权')) + '</button> ' +
      '<button class="btn btn-ghost btn-danger sm" data-ap-authreq="' + esc(it.key) + '" data-ap-authreq-decision="reject">' + esc(tr('驳回')) + '</button>' +
      '</div>') +
      '</div></div></div>';
  }
  if (it.kind === 'bind') {
    // #284 bind 判决项卡（needs-friddle 人工裁决入口——批准下发/驳回走既有审批信号形态
    // ResumeSignal：ApprovalGranted/ApprovalRejected + run 号定向，dedupKey 留痕防重复）。
    const b = it.bind || {};
    return '<div class="card ap-item"' + hl + '><div class="card-h">' +
      apTitleHtml(apHumanTitleOf(it)) +
      '<span class="h-right">' + chip('bind · needs-friddle', 'warn') + ' ' + approvalDetailLinkHtml(it) + '</span></div>' +
      '<div class="card-b">' + subId() +
      '<div class="small">' + esc(trunc(String(b.reason || ''), 300)) + '</div>' +
      // #454 规则 9：bind 裁决请求也是申请——申请方（judge:bind）→ 裁决方 + 理由原文。
      adjudicatorHtml(applicantTextOf(applicantRowOf(it))) +
      applicantLineHtml(applicantRowOf(it)) +
      justificationLineHtml(applicantRowOf(it)) +
      '<div class="small faint kit-divided-tight">' +
        esc(tr('批准下发：这条运行会继续执行，由下一轮裁决按判定下发修复。')) +
      '</div>' +
      (Array.isArray(b.options) && b.options.length > 1
        ? '<div class="small mt-15">' + esc(tr('裁决选项：')) +
          '<select data-ap-bind-option="' + esc(it.key || '') + '">' +
          b.options.map((o, i) => '<option value="' + esc(o) + '">' + esc(String(i + 1) + '. ' + o) + '</option>').join('') +
          '</select></div>'
        : '') +
      '<div class="small faint">' +
        esc(tr('驳回：判定留痕入账，自动化面继续不做动作。')) +
      '</div>' +
      (sessionReadonly() ? readonlyGateHtml() :
      '<div class="dh-actions mt-25">' +
      '<button class="' + approveCls + '" data-ap-bind="' + esc(it.key) + '" data-ap-bind-decision="approve">' + esc(tr('批准下发')) + '</button> ' +
      '<button class="btn btn-ghost btn-danger sm" data-ap-bind="' + esc(it.key) + '" data-ap-bind-decision="reject">' + esc(tr('驳回')) + '</button>' +
      '</div>') +
      '</div></div></div>';
  }
  const d = it.draft;
  const scope = d.scope || 'global';
  const route = d.kind === 'DesignDoc'
    ? (draftPathWordFormBad(d) ? '' : 'designdoc/' + [scope, d.name].map(encodeURIComponent).join('/'))
    : docRoute(d.kind, scope, d.name);
  return '<div class="card ap-item" data-ap-item="' + esc(apKeyOf(d)) + '"' + hl + '>' +
    '<div class="card-h">' + apTitleHtml(apHumanTitleOf(it)) +
    '<span class="h-right">' + chip(apKindLabelOf(it), 'mute') + ' ' + kindBadge(d.kind) +
    (draftPathWordFormBad(d) ? chip(tr('路径格式不正确'), 'warn') : '') + ' ' +
    chip(tr('来源：') + String(d.fieldManager || '—').split(':').pop() + '（' + String(d.fieldManager || '—') + '）', 'mute') + ' ' + approvalDetailLinkHtml(it) + '</span></div>' +
    '<div class="card-b">' +
    '<div class="small faint mono">' + esc(apInternalIdOf(it)) +
    (route ? ' <a href="#/' + esc(route) + '">' + esc(tr('查看原对象')) + '</a>' : '') + '</div>' +
    // #454 规则 9：申请方（fieldManager=来源形态）→ 裁决方（当前登录主体）+ 理由/摘要原文。
    adjudicatorHtml(applicantTextOf(applicantRowOf(it))) +
    applicantLineHtml(applicantRowOf(it)) +
    justificationLineHtml(applicantRowOf(it)) +
    '<div data-apdiff="' + esc(apKeyOf(d)) + '"><div class="small faint">diff 现读中…</div></div>' +
    // #283 只读会话：草稿批准按钮同样不出假面（批准=Apply 写面，只读必 403）。
    // #357（2026-12-08 用户裁决）：审批卡三按钮 批准（=Apply）/忽略/复议——「编辑器」形态退役；
    // 复议=文档 + LLM 编辑界面（对提案内容协商修改——修改-再判），不是通用编辑器。
    (sessionReadonly() ? readonlyGateHtml() :
    '<div class="dh-actions mt-25">' +
    (draftPathWordFormBad(d) ? '' : '<button class="' + approveCls + '" data-ap-approve="' + esc(apKeyOf(d)) + '"' +
      (d.kind === 'DesignDoc' ? ' disabled' : '') + '>' + esc(tr('批准')) + '</button> ') +
    '<button class="btn btn-ghost sm" data-ap-ignore="' + esc(it.key) + '">' + esc(tr('忽略')) + '</button> ' +
    '<button class="btn btn-secondary sm" data-ap-revise="' + esc(it.key) + '" data-ap-revise-key="' + esc(encodeURIComponent(it.key)) + '" title="' +
    esc(tr('文档 + LLM 编辑——对提案内容协商修改后再批')) + '">' + esc(tr('复议')) + '</button>' +
    '</div>') +
    '</div></div></div>';
}

/** 页面计数即时回填（死稿出队/本地忽略后——数字与清单同步，无残留旧值）。 */
export function refreshPendingCount(ctx) {
  const el = document.querySelector('[data-ap-count]');
  if (!el) return;
  el.querySelector('b').textContent = String(pendingItems(ctx).length);
}

/** 草稿正文 404（=草稿不存在）判据：只认 404 或后端 ErrNoDraft 形态——网络/5xx 。 */
export function isDeadDraftResult(r) {
  return !!r && !r.ok && (Number(r.status) === 404 || String(r.error || '').includes('草稿不存在'));
}

// Resolve the path, then replace only the scalar's source span. Parsing and
// re-serializing the whole object would change comments, JSON and Markdown.
function statusField(content) {
  if (typeof content !== 'string' || !content) return null;
  const fenced = /^(?:[ \t]*(?:#[^\n]*)?\r?\n)*[ \t]*---[ \t]*\r?\n([\s\S]*?)^[ \t]*---[ \t]*\r?$/m;
  const match = fenced.exec(content);
  const source = match?.index === 0 ? match[1] : content;
  const offset = content.indexOf(source);
  const doc = parseDocument(source, { schema: 'core', logLevel: 'silent' });
  if (doc.errors.length || !isMap(doc.contents) || !isMap(doc.get('spec', true))) return null;
  const node = doc.getIn(['spec', 'status'], true);
  if (!isScalar(node) || typeof node.value !== 'string' || node.anchor || !node.range) return null;
  return { value: node.value, start: offset + node.range[0], end: offset + node.range[1] };
}
export function flipProposalStatus(content, from, to) {
  if (from === to || !['approved', 'rejected'].includes(to)) return null;
  const field = statusField(content);
  if (!field || field.value !== from) return null;
  const quote = ['"', "'"].includes(content[field.start]) ? content[field.start] : '';
  const out = content.slice(0, field.start) + quote + to + quote + content.slice(field.end);
  return proposalStatusOf(out) === to ? out : null;
}
export function proposalStatusOf(content) {
  return statusField(content)?.value || '';
}

/** Proposal 判定终态（闭合集的子集——submitted/draft 不是已决；status 缺席=非已决）。 */
const PROPOSAL_TERMINAL = ['approved', 'rejected', 'landed'];

/** 案 A 降级（#57）：fromDraft 草稿缺席→对象当前直写——GET 现读 content+rv，机械翻转
 * spec.status，带 console:approve|reject 直写 apply（本例人工通路）。现读失败/形态漂移
 * =诚实失败，不盲写、不谎称成功。
 * 已决幂等（2026-12-16）：对象已是目标终态→noop 成功（零写入、零新判定账）；已是别的
 * 终态→显式冲突（禁止反向翻转）；只有非终态且形态吻合才机械翻转落写。 */
export async function applyDecisionDirect(ctx, target, decision) {
  const fm = decision === 'approve' ? 'console:approve' : 'console:reject';
  const want = decision === 'approve' ? 'approved' : 'rejected';
  const scope = String((target && target.scope) || 'global');
  const name = String((target && target.name) || '');
  const kind = String((target && target.kind) || 'Proposal');
  const cur = await ctx.api.object(kind, scope, name);
  if (!cur || !cur.ok || !cur.data) {
    return { ok: false, status: cur && cur.status,
      error: tr('对象当前暂不可读（') + String((cur && (cur.error || cur.status)) || tr('网络')) + tr('）——无法降级判定') };
  }
  const data = cur.data;
  const content = String(data.content || '');
  const rv = Number(data.resourceVersion != null ? data.resourceVersion : (data.rv != null ? data.rv : 0)) || 0;
  const status = proposalStatusOf(content);
  if (status === want) {
    return { ok: true, noop: true, rv, status,
      note: tr('提案已判定为 ') + want + tr('（在账）——幂等跳过，未重复写入') };
  }
  if (PROPOSAL_TERMINAL.includes(status)) {
    return { ok: false, terminal: true, rv, status,
      error: tr('提案已判定为 ') + status + tr('（终态）——不能反向判定为 ') + want + tr('，拒绝盲写') };
  }
  const flipped = flipProposalStatus(content, 'submitted', want);
  if (flipped == null || rv <= 0) {
    return { ok: false, invalid: true, error: status && status !== 'submitted'
      ? tr('当前提案状态为 ') + status + tr('，仅可判定待审提案，拒绝盲写')
      : tr('无法确认提案状态或版本，请检查对象原文，拒绝盲写') };
  }
  return ctx.api.apply({
    kind, scope, name, content: flipped, resourceVersion: rv,
    fieldManager: fm, reasonRef: 'console:' + decision + ':' + name + ':fallback',
    decisionFallback: true, // 显式判定降级标记——服务端据此落 approval_log + 判定事件
  });
}

/** 判定死路同错计数（#57——不静默 toast 完事）：同锚同错第 3 次（超 2 次）自动转
 * NeedsHuman 事件上报（involved=判定锚、dedupKey 同错防风暴）；发布失败
 * 下一轮同错再试。成功即清计数——不跨成功累计。返回 true=已触发/已上报。 */
export function noteDecisionDeadEnd(ctx, anchor, errText) {
  const a = String(anchor || 'unknown');
  const err = String(errText || 'unknown');
  const k = a + '|' + err;
  const n = (deadEndCounts.get(k) || 0) + 1;
  deadEndCounts.set(k, n);
  if (n <= 2) return false;
  if (needsHumanReported.has(k)) return true;
  needsHumanReported.add(k); // 同步置位=同错不重复风暴（发布失败回退，下一轮再试）
  const api = ctx && ctx.api;
  if (!api || typeof api.eventPub !== 'function') return true;
  try {
    api.eventPub({ type: 'NeedsHuman', involved: a, dedupKey: 'console-deadend:' + k })
      .then((res) => { if (!res || !res.ok) needsHumanReported.delete(k); })
      .catch(() => { needsHumanReported.delete(k); });
  } catch { needsHumanReported.delete(k); /* 同步抛错同缺陷窄：不挡判定主链 */ }
  return true;
}

/** 判定成功——清该锚全部同错计数与上报标记（历史错误不拖到下一次判定）。 */
export function clearDecisionDeadEnd(anchor) {
  const prefix = String(anchor || 'unknown') + '|';
  for (const k of Array.from(deadEndCounts.keys())) {
    if (k.startsWith(prefix)) deadEndCounts.delete(k);
  }
  for (const k of Array.from(needsHumanReported)) {
    if (k.startsWith(prefix)) needsHumanReported.delete(k);
  }
}

/** diff 注水：稿 content + 面现值现读（不缓存——判定窗口最小化）。
 * #20：稿已不存在（apply/弃稿后快照残留死稿）即出队——整卡移除，pendingItems 与 welcome
 * 计数同除名；不再挂「正文暂不可读（draft: 草稿不存在）——重进即恢复」无人能懂的死卡。 */
async function hydrateDiff(ctx, d, root = document, onGone = null) {
  const invalidPath = draftPathWordFormBad(d);
  const isDesign = d.kind === 'DesignDoc';
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const [draftR, faceR] = await Promise.all([
    ctx.api.draft(d.kind, d.name, d.scope || 'global'),
    isDesign ? (invalidPath ? null : ctx.api.designDoc(d.scope || 'global', d.name))
      : ctx.api.object(d.kind, d.scope || 'global', d.name),
  ]);
  if (ctx.signal?.aborted || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
  const rerender = onGone || (() => apRerender(ctx));
  if (isDeadDraftResult(draftR)) {
    dequeueDeadDraft(d);
    rerender(); // 出队即整屏重绘：左栏行+右栏判读+计数同步减一（详情屏传自己的收口号）
    return;
  }
  const dr = draftR.data && typeof draftR.data === 'object' ? draftR.data : {};
  const working = String(dr.content || '');
  // #85 正文级来源核验（#146 结构化）：快照层无标记、GET 现读才暴露的 writer/fieldManager/
  // label 探针来源字段现读即出队；正文形态只做提示，不再凭「探针自述」字样把真稿出队。
  if (draftR.ok && probeEvidenceOf({ ...d, ...dr })) {
    probeDrafts.add(draftKey(d));
    rerender(); // 正文级核验未过即整屏重绘（清单+判读+计数同出队；详情屏传自己的收口号）
    return;
  }
  const box = root.querySelector('[data-apdiff="' + apKeyOf(d) + '"]');
  if (!box) return;
  if (!draftR.ok) {
    box.innerHTML = '<p role="alert">' + esc(tr('草稿暂不可读')) + '</p>' +
      '<button type="button" class="btn btn-secondary sm">' + esc(tr('重试')) + '</button>';
    box.querySelector?.('button')?.addEventListener('click', () => hydrateDiff(ctx, d, root, onGone), { once: true });
    hydrateVerdict(ctx, d, root); // 判决文档独立注水（稿消费后 diff 缺席——判决恰是此时最有用）
    return;
  }
  if (invalidPath) {
    // A chat title is not a repository path. Keep the draft visible, without
    // inventing a matching filename or offering an unsafe create operation.
    const session = /^chat:([\w.-]+)$/.exec(String(dr.reasonRef || d.reasonRef || ''))?.[1];
    box.innerHTML = '<p role="status">' + esc(tr('这份草稿没有关联仓库文件，无法对比原文。需要先指定仓库和文件路径才能批准。')) + '</p>' +
      (session ? chipGo(tr('查看来源对话'), sessionTargetOf(session), 'acc') : '') +
      approvalText(tr('草稿全文'), working, true, isDesign);
    return;
  }
  const creatingDesign = isDesign && !faceR.ok && Number(faceR.status) === 404 && Object.prototype.hasOwnProperty.call(dr, 'baseSha') && dr.baseSha === '';
  let base = tr('（对象尚未保存——批准即创建）');
  let baseNote = tr('基准=r?');
  if (faceR.ok && typeof faceR.data?.content === 'string') {
    const data = faceR.data && typeof faceR.data === 'object' ? faceR.data : {};
    base = data.content != null ? String(data.content) : '';
    baseNote = tr('基准=r') + (dr.baseResourceVersion != null ? dr.baseResourceVersion : (data.resourceVersion != null ? data.resourceVersion : '?'));
    if (isDesign) baseNote = data.sha ? tr('原文版本') + ' ' + String(data.sha).slice(0, 12) : tr('原文版本未知');
  } else if (isDesign && !creatingDesign) {
    box.innerHTML = '<p role="alert">' + esc(tr('原文暂不可读，无法核对差异')) + '</p>' +
      '<button type="button" class="btn btn-secondary sm">' + esc(tr('重试')) + '</button>';
    box.innerHTML += approvalText(tr('草稿全文'), working, true, isDesign);
    box.querySelector('button').addEventListener('click', () => hydrateDiff(ctx, d, root, onGone), { once: true });
    return;
  } else if (creatingDesign) {
    baseNote = tr('新增文档');
  } else if (faceR.status !== 404) {
    base = tr('（当前值暂不可读：') + String(faceR.error || faceR.status) + '）';
  }
  const canApproveDesign = creatingDesign ? !dr.readOnly : !!(faceR.data?.sha && !faceR.data.readOnly);
  if (isDesign && dr.updatedAt && working && canApproveDesign) {
    const approve = root.querySelector('[data-ap-approve="' + apKeyOf(d) + '"]');
    if (approve) {
      reviewedDesign.set(approve, { repo: d.scope || 'global', path: d.name,
        baseSha: creatingDesign ? '' : faceR.data.sha, expectedDraftAt: dr.updatedAt });
      approve.disabled = false;
    }
  }
  const lines = diffLines(base, working);
  const stats = diffStats(lines);
  const saveNote = draftLastSaveNoteOf(d); // #357：复议留痕回读——谁/何时改的，摘要+来源
  const updAt = d.updatedAt || d.ts || '';
  box.innerHTML = renderDiff(lines, 26) +
    (faceR.ok && typeof faceR.data?.content === 'string' ? approvalText(tr('原文全文'), base, false, isDesign) : '') +
    approvalText(tr('草稿全文'), working, false, isDesign) +
    '<div class="small faint mt-1">' + esc(baseNote) + tr(' · 草稿 ') + working.length + tr('B vs 已保存值 ') + base.length + tr('B（现读，不缓存） · ') +
    '<span class="chip ok tiny">+' + stats.add + '</span> <span class="chip esc tiny">-' + stats.del + '</span></div>' +
    (saveNote ? '<div class="small faint mt-05 pre-line">' + esc(saveNote + (updAt ? tr(' · ') + String(updAt) : '')) + '</div>' : '') +
    '<div data-apverdict="' + esc(apKeyOf(d)) + '"><div class="small faint">' + esc(tr('正在读取审核依据…')) + '</div></div>';
  hydrateVerdict(ctx, d, root);
}

/** 判决文档注水（2026-11-28 用户裁定 ops_core_inner_agent：审批裁定走小内置 agent 整理
 * DocumentDiff 生成 Diff 文档——引擎人审挂起即生成）。名字解析：d.run 携带=per-run 名
 * docdiff-<kind>-<name>-run<N> 优先（每次挂起各自一份——幂等域=run），旧名不带 run 后缀
 * 回退（历史档）；在册=渲染判决正文；全缺席=诚实形态（生成中/未生成，不编造）。 */
export function verdictDocNames(d) {
  const base = 'docdiff-' + String(d.kind + '-' + d.name).toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');
  return (d.run != null && d.run !== '' && Number(d.run) > 0 ? [base + '-run' + Number(d.run), base] : [base]);
}

/** 判决锚=run.Involved（后端 Generator.OnApprovalSuspended 消费的权威键——勿用卡头 r.workflow：
 * 编排器 core-workflow ≠ 挂起对象 gh-issue-trigger，用错=判决名必然 404）。involved 形
 * `Workflow/global/gh-issue-trigger`（可带后续逗号段），解析三段对象键；非 Workflow 形态
 * 回退卡头 r.workflow。 */
export function verdictAnchorOf(r) {
  const inv = String((r && r.involved) || '').split(',')[0].trim();
  const m = /^(Workflow)\/([^/\s]+)\/([^/\s]+)$/.exec(inv);
  if (m) return { kind: m[1], scope: m[2], name: m[3] };
  return { kind: 'Workflow', scope: String((r && r.owner) || 'global'), name: String((r && r.workflow) || '') };
}

/** 判决容器键（per-run 唯一——同一 Workflow 多 run 挂起时避免 querySelector 只命中首卡）。
 * 稿批准卡无 run 号=退化为 apKeyOf(d)（单容器）。 */
export function apVerdictKeyOf(r, anchor) {
  const base = apKeyOf(anchor || verdictAnchorOf(r));
  const no = String((r && r.run != null) ? r.run : '');
  return no ? base + '-run' + no : base;
}

async function hydrateVerdict(ctx, d, root = document) {
  try {
    const candidates = verdictDocNames(d);
    let hit = null;
    for (const nm of candidates) {
      const r = await ctx.api.object('DocumentDiff', 'global', nm);
      if (r && r.ok && r.data && r.data.content) { hit = { name: nm, content: String(r.data.content), data: r.data }; break; }
    }
    const vkey = d.apVerdictKey || apKeyOf(d);
    const vbox = root.querySelector('[data-apverdict="' + CSS.escape(vkey) + '"]');
    if (!vbox) return;
    if (hit) {
      // #146：结构化来源判据（writer/fieldManager/label）；正文引用探针字样不再隔离。
      const checked = verdictBodyOf(hit.data);
      if (checked.isolated) {
        // #146：被隔离必须给出具体字段证据，而非只给「已隔离」结论。
        vbox.innerHTML = '<div class="mt-2">' + chip(tr('已隔离'), 'mute') +
          ' <span class="small faint mono">' + esc(checked.evidence || tr('来源结构字段非生产')) + '</span></div>';
        return;
      }
      const raw = checked.body;
      const vm = raw.match(/verdict:\s*\|\n([\s\S]*?)(?:\n  [a-zA-Z]|\n\w|$)/);
      const cm = raw.match(/changed:\s*"?([^"\n]+)"?/);
      const verdict = vm ? vm[1].trim() : raw;
      // #146：正文形态只做加分提示——真实判决引用「探针自述」做核对说明照常展示。
      const bodyHint = probeHintOf(hit.data);
      vbox.innerHTML = '<div class="card kx-border-1px-solid-var-ds-accent kx-margin-top-8px"><div class="card-h"><span class="h-title">' +
        esc(tr('变更分析')) + '</span><span class="h-right">' + esc(cm ? cm[1] : '') + '</span></div>' +
        '<div class="card-b"><div class="small kx-white-space-pre-wrap">' + esc(verdict) + '</div>' +
        '<div class="small faint mt-15">' + esc(tr('对象 DocumentDiff/global/')) + esc(hit.name) +
        (bodyHint ? ' <span class="chip tiny mute" title="' + esc(tr('正文含探针类表述——仅提示，来源结构字段为生产，判决照常显示')) + '">' +
          esc(tr('正文表述提示：') + bodyHint) + '</span>' : '') + '</div></div></div>';
    } else if (!d.optionalVerdict) {
      // #288 P1：括号闭合 + 不再直出内部对象路径——改为人话说明缺席原因。
      vbox.innerHTML = '<div class="small faint mt-2">' + esc(tr('判决文档尚未生成——引擎人审挂起时会自动生成；现在还没到生成窗口，先如实留空（不编造）。')) + '</div>';
    }
  } catch (e) { /* 判决注水失败不挡 diff 主面 */ }
}

/** #160 判据注水单点（审批中心右栏与审批详情整页同一入口——diff/判决文档同源）。
 * onGone=详情屏的失效注记回呼（不重绘双栏）；审批中心沿用默认整屏重绘。 */
export function hydrateApprovalDetail(ctx, it, root = document, onGone = null) {
  if (!it || !root) return;
  hydrateApprovalApplicant(ctx, root, it);
  if (it.kind === 'draft') { hydrateDiff(ctx, it.draft, root, onGone); return; }
  if (it.kind === 'run') {
    // #318 escalate 停等 run：判决文档/待批文稿注水不适用（升级不是稿审）——跳过，避免
    // 「判决文档尚未生成」的误导形态挂在升级卡上。
    const isEsc = String(it.run.phase || '') === 'Paused' && String(it.run.suspendWhy || '') === 'escalate';
    if (isEsc) return;
    const a = verdictAnchorOf(it.run);
    hydrateVerdict(ctx, {
      kind: a.kind, scope: a.scope, name: a.name, run: it.run.run,
      apVerdictKey: apVerdictKeyOf(it.run, a), optionalVerdict: reviewForRun(it.run)?.complete,
    }, root);
    /* #307：待批文稿全文注水（内联 Markdown——审批人不用跳转即可读到要批的东西）。 */
    const r = it.run;
    const infoRaw = runApprovalInfoOf(ctx.store, String(r.workflow || ''), String(r.owner || 'global'),
      String(r.run != null ? r.run : ''), String(r.startedAt || ''));
    hydrateRunDocs(ctx, apDocsKeyOf(r), infoRaw, root);
  }
}

/** 审批全文的 Markdown 展示框（原文/草稿共用——frontmatter 属性不入正文，与提案预览同口径）。 */
function approvalMarkdownBox(content, { scroll = true, marginTop = false } = {}) {
  const cls = 'ap-doc-body' + (marginTop ? ' kx-margin-top-6px' : '') +
    (scroll ? ' kx-max-height-420px kx-overflow-auto' : '') +
    ' kx-border-1px-solid-var-border kx-border-radius-6px kx-padding-8px';
  return '<div class="' + cls + '" data-md-render="1">' +
    renderMarkdown(splitFrontmatter(String(content == null ? '' : content)).body) + '</div>';
}

function approvalText(title, text, open = false, markdown = false) {
  const body = markdown ? approvalMarkdownBox(text) : '<pre class="pre-line">' + esc(text) + '</pre>';
  return '<details data-approval-text' + (open ? ' open' : '') + '><summary>' + esc(title) +
    '</summary>' + body + '</details>';
}

// Bind the reviewed file and draft versions to this card, never to another
// document with the same display name or a newly mounted approval.
const reviewedDesign = new WeakMap();
function applyReviewed(ctx, d, btn, body) {
  if (d.kind !== 'DesignDoc') return ctx.api.apply(body);
  const review = reviewedDesign.get(btn);
  if (!review || review.repo !== (d.scope || 'global') || review.path !== d.name) {
    return { ok: false, status: 409 };
  }
  return ctx.api.request('v1/design-docs/apply', {
    method: 'POST', body: { ...review, fromDraft: true, dryRun: !!body.dryRun,
      fieldManager: body.fieldManager, reasonRef: body.reasonRef },
  });
}

/** 批准（两步：dry-run 预检 → 人确认 → fromDraft 入库，fieldManager=console:approve）。 */
async function approve(ctx, d, btn) {
  const anchor = String(d.kind) + '/' + String(d.scope || 'global') + '/' + String(d.name);
  btn.disabled = true;
  btn.textContent = tr('预检中…');
  const dry = await applyReviewed(ctx, d, btn, {
    kind: d.kind, scope: d.scope || 'global', name: d.name, fromDraft: true, dryRun: true,
    fieldManager: 'console:approve', reasonRef: 'console:approve-dry',
  });
  btn.disabled = false;
  btn.textContent = tr('批准');
  if (!dry.ok) {
    noteDecisionDeadEnd(ctx, anchor, String(dry.error || dry.status)); // #57 死路超 2 次上报
    toast(esc(tr('批准前自检未通过（') + String(dry.error || dry.status) + tr('）——未作任何更改，草稿已保留。')), 'error');
    return;
  }
  // #357：起草稿后的修改回执要在「批准=Apply」动作面可读——dry-run 通过即附 lastSave 形态。
  const lastSave = draftLastSaveNoteOf(d);
  const cur = dry.data && dry.data.rv != null ? Number(dry.data.rv) : null;
  const expect = d.baseResourceVersion != null ? Number(d.baseResourceVersion) : null;
  const lockNote = cur != null && expect != null ? (cur === expect ? tr('版本对齐 r') + cur : tr('版本已变化（现 r') + cur + tr(' vs 编辑基线 r') + expect + tr('——保存前请先刷新）')) : '';
  // #384（R-UX-15）：五段人读摘要进确认弹窗=多段块（每段【标签】独立成行、段间空行、
  // 附注段明示可忽略）——不拼进单行连排句；单行事实（对象/rv/版本对齐）收进弹窗标题下的事实行。
  // #8 批注必填：批准确认弹窗带批注块（LLM 生成/手写均可）——批注入 reasonRef 落审批账。
  const remarkRes = await remarkConfirmModal({
    title: tr('批准'),
    decision: 'approve',
    contextText: d.kind + '/' + d.name + (lastSave ? '\n' + lastSave : ''),
    body: '<div class="small faint mb-2">' + esc(tr('确认批准（Apply）') + d.kind + '/' + d.name +
      (d.kind === 'DesignDoc' ? ' · ' + tr('原文版本') + ' ' + (reviewedDesign.get(btn).baseSha ? reviewedDesign.get(btn).baseSha.slice(0, 12) : tr('新增')) :
        tr('？dry-run 已过（rv=') + String(cur) + '）' + (lockNote ? '；' + lockNote : ''))) + '。</div>' +
      (lastSave
        ? '<div class="lh-155">' + esc(lastSave) + '</div>'
        : '<div class="small faint">' + esc(tr('（无改动说明——请看审批卡 diff 再决定）')) + '</div>'),
    confirmText: tr('批准'),
  });
  if (!remarkRes || !remarkRes.ok) return;
  const approved = true;
  btn.disabled = true;
  btn.textContent = tr('保存中…');
  const r = await applyReviewed(ctx, d, btn, {
    kind: d.kind, scope: d.scope || 'global', name: d.name, fromDraft: true,
    fieldManager: 'console:approve', reasonRef: approveReasonRefOf(remarkRes.note), // #8 批注落审批账
  });
  btn.disabled = false;
  btn.textContent = tr('批准');
  if (!r.ok) {
    noteDecisionDeadEnd(ctx, anchor, String(r.error || r.status)); // #57 死路超 2 次上报
    toast(esc(tr('Apply 失败（') + String(r.error || r.status) + tr('）——草稿已保留，未保存。')), 'error');
    return;
  }
  clearDecisionDeadEnd(anchor); // 成功即清同错计数
  ignored.add(draftKey(d));
  dequeueDeadDraft(d); // apply 已消费稿——快照残留引用不再占「待你处理」账
  const cardEl = document.querySelector('[data-ap-item="' + apKeyOf(d) + '"]');
  if (cardEl) cardEl.remove();
  const savedNote = draftLastSaveNoteOf(d); // #357：清稿前取走——落地回执带「谁改的」
  ctx.api.snapshot().then((s) => { if (s.ok) ctx.store.init(s.data); apRerender(ctx); });
  if (savedNote) toast(esc(tr('已保存生效：') + savedNote), 'ok');
}

function designGroupDetail(group) {
  const first = group.items[0].draft;
  return '<section class="ap-doc-review"><h3>' + esc(first.scope) + ' · ' + group.items.length + ' ' + esc(tr('份文档')) +
    '</h3><p>' + esc(first.fieldManager) + ' · ' + esc(first.reasonRef.slice(-12)) + '</p>' +
    '<ul>' + group.items.map(({draft}) => '<li>' + esc(draft.name) + '</li>').join('') + '</ul>' +
    '<p>' + esc(tr('仅允许本批所列版本。下一批需要重新确认。')) + '</p>' +
    (sessionReadonly() ? '' : '<button type="button" class="btn btn-primary" data-ap-doc-batch="' +
      esc(batchMemberKeysOf(group.items)) + '">' + esc(tr('核对全部差异')) + '</button>') + '</section>';
}

async function approveDesignGroup(ctx, button, drafts) {
  const repo = drafts[0].scope;
  button.disabled = true;
  let saved = 0;
  try {
    const changes = await reviewedDraftFiles(ctx, drafts);
    if (ctx.signal?.aborted || !button.isConnected) return;
    const decision = await remarkConfirmModal({...batchConfirmation(repo, changes), decision:'approve',
      contextText:drafts.map(d => d.name).join('、')});
    if (!decision?.ok || ctx.signal?.aborted) return;
    await applyDocumentSet(ctx, repo, changes, '', () => { saved++; }, {
      fieldManager:'console:approve', reasonRef:approveReasonRefOf(drafts[0].reasonRef + ' ' + decision.note),
    });
    toast(esc(tr('已允许并保存本批文件') + ' · ' + saved),'ok');
  } catch (e) {
    toast(esc(tr('已保存 ') + saved + '/' + drafts.length + ' · ' + e.message),'error');
  } finally {
    button.disabled = false;
    if (saved && !ctx.signal?.aborted) {
      const snapshot = await ctx.api.snapshot();
      if (snapshot.ok) { ctx.store.init(snapshot.data); apRerender(ctx); }
    }
  }
}

async function approveDocumentGroup(ctx, button) {
  const members = batchMembersOf(button.getAttribute('data-ap-doc-batch'));
  const pending = new Map(pendingItems(ctx).map((item) => [item.key, item]));
  const group = approvalGroupsOf([...pending.values()])
    .find((value) => value.items.length === members.length && value.items[0]?.kind === 'draft' &&
      value.items.every(item => members.includes(item.key)));
  if (!group) { toast(esc(tr('文档组已变化，请刷新后重新确认')), 'error'); return; }
  const drafts = group.items.map((item) => item.draft);
  if (drafts.every(draft => draft.kind === 'DesignDoc')) return approveDesignGroup(ctx, button, drafts);
  const applyDraft = (draft, dryRun, reasonRef) => ctx.api.apply({
    kind: draft.kind, scope: draft.scope || 'global', name: draft.name, fromDraft: true,
    expectedDraftUpdatedAt: draft.updatedAt, dryRun, fieldManager: 'console:approve', reasonRef,
  });
  button.disabled = true;
  try {
    for (const draft of drafts) {
      const result = await applyDraft(draft, true, group.key);
      if (!result.ok || Number(result.data?.rv) !== Number(draft.baseResourceVersion)) {
        toast(esc(tr('文档组预检失败，尚未应用任何文档') + ' · ' + draft.name), 'error');
        return;
      }
    }
    const decision = await remarkConfirmModal({
      title: tr('批准整组'), decision: 'approve',
      contextText: drafts.map((draft) => draft.name).join('、'),
      body: '<ul>' + drafts.map((draft) => '<li>' + esc(draft.name) + '</li>').join('') + '</ul>',
      confirmText: tr('批准整组'),
    });
    if (!decision?.ok) return;
    let applied = 0;
    for (const draft of drafts) {
      const result = await applyDraft(draft, false, approveReasonRefOf(group.key + ' ' + decision.note));
      if (!result.ok) {
        toast(esc(tr('文档组应用中断') + ' ' + applied + '/' + drafts.length + ' · ' + draft.name), 'error');
        break;
      }
      applied++;
      ignored.add(draftKey(draft));
    }
    if (applied === drafts.length) toast(esc(tr('整组已批准') + ' · ' + applied), 'ok');
    const snapshot = await ctx.api.snapshot();
    if (snapshot.ok) { ctx.store.init(snapshot.data); apRerender(ctx); }
  } finally {
    button.disabled = false;
  }
}

/** #357 复议留痕回读形态（纯函数，node 直测）：草稿摘要缺席=空串（不编造）；
 * 摘要在=「摘要：…（fieldManager=xxx）」——批准回执/确认框与审批卡「上次修改」同源。 */
export function draftLastSaveNoteOf(d) {
  const s = stripHtml(String((d && d.summary) || '').trim()); // #478：上游摘要可能带富文本 HTML——纯文本化再入弹窗/回执
  if (!s) return '';
  const fm = String((d && d.fieldManager) || '');
  // #384（R-UX-15）：五段摘要按生成面形态整块透传（\n\n 段间空行保留）——不在回执形态里
  // 把多段折叠成一行；审批详情「上次修改」注脚容器已 pre-line（#364 同轮）。
  return tr('摘要：') + s + (fm ? tr('（fieldManager=') + fm + '）' : '');
}

/** 批闸事件发布（§19 R3——run 在 AwaitingApproval 闸锚挂起后恢复的唯一人工通路：
 * 发布 ApprovalGranted（run 沿声明相位序列续行）/ ApprovalRejected（run 终态 Failed）。
 * involved=事件携带的 Workflow 锚；dedupKey=console-<eventId>；失败=显式 toast
 * （2026-11-28 弹窗裁决——style.md §3.3）。 */
/** rejectWithEdit 驳回前编辑具体内容（2026-12-02 用户令「拒绝前端要可以编辑具体内容」）：
 * 摊开被批对象正文为可编辑 textarea——可「存草稿并驳回」（改动落草稿，后续仍能 Apply）或
 * 原样驳回。返回所选动作及编辑内容。anchor 形态=Kind/scope/name。 */
async function rejectWithEdit(ctx, anchor, runNo) {
  const parts = String(anchor || '').split('/');
  if (parts.length < 3) return { action: 'reject' }; // 锚不完整=没有可编辑对象，交回原驳回路径
  const [kind, scope, name] = parts;
  let content = '';
  try {
    const r = await ctx.api.object(kind, scope, name);
    if (r && r.ok && r.data) content = String(r.data.content || '');
  } catch { /* 读失败=只给原样驳回 */ }
  const modal = createDialog({
    title: tr('驳回前编辑内容'),
    wide: true,
    body: '<div class="small faint">' + esc(tr('被批对象：')) +
      '<b class="mono">' + esc(kind + '/' + scope + '/' + name) + '</b>' +
      (runNo ? ' · run <b class="mono">' + esc(String(runNo)) + '</b>' : '') + '</div>' +
      (content
        ? '<textarea class="form-control mono" data-rje-text rows="14" aria-label="' + esc(tr('被批对象')) + '"></textarea>'
        : '<div class="small kit-warn">' + esc(tr('对象正文读取失败（或为空）——只能原样驳回。')) + '</div>'),
    footer: '<button type="button" class="btn btn-secondary" data-rje="cancel">' + esc(tr('取消')) + '</button>' +
      '<button type="button" class="btn btn-ghost btn-danger" data-rje="reject">' + esc(tr('原样驳回')) + '</button>' +
      (content ? '<button type="button" class="btn btn-ghost btn-danger" data-rje="save">' + esc(tr('存草稿并驳回')) + '</button>' : ''),
  });
  const textarea = modal.querySelector('[data-rje-text]');
  if (textarea) textarea.value = content;
  let action = 'cancel';
  let finish;
  const result = new Promise((resolve) => { finish = resolve; });
  const close = await showDialog(modal, {
    initialFocus: textarea ? '[data-rje-text]' : '[data-rje="cancel"]',
    onClose: () => finish({ action, content: textarea?.value || '' }),
  });
  if (!close) return { action: 'cancel' };
  modal.querySelectorAll('[data-rje]').forEach((button) => button.addEventListener('click', () => {
    action = button.dataset.rje;
    close();
  }));
  return result;
}

async function pubGateDecision(ctx, btn, grant) {
  const anchor = btn.getAttribute('data-ap-anchor') || '';
  const key = btn.getAttribute(grant ? 'data-ap-grant' : 'data-ap-reject') || '';
  const evId = btn.getAttribute('data-ap-ev') || '';
  if (!anchor || !key) return;
  if (!grant) {
    // 用户令（2026-12-02）：拒绝前可编辑具体内容——编辑面里选「原样驳回」= 直接走下面的
    // 发布逻辑；选「存草稿并驳回」= 先落草稿再发布。
    const edit = await rejectWithEdit(ctx, anchor, Number(btn.getAttribute('data-ap-run') || 0) || 0);
    if (edit.action === 'cancel') return;
    if (edit.action === 'save') {
      const parts = String(anchor || '').split('/');
      const sr = await ctx.api.saveDraft({
        kind: parts[0], scope: parts[1], name: parts[2],
        content: edit.content,
        fieldManager: 'console:approve', summary: tr('驳回前人工编辑'),
      });
      if (!sr || !sr.ok) {
        toast(esc(tr('草稿保存失败（') + String((sr && (sr.error || sr.status)) || '?') + tr('）——已取消驳回。')), 'error');
        return;
      }
      toast(esc(tr('已存草稿（可稍后 Apply）——继续驳回该 run。')), 'accent');
    }
  }
  // #318 escalate 停等 run 的确认形态二分：批准=「恢复执行」（引擎 EscalateResume 还原
  // PausedFrom 相位），与闸锚挂起的「继续往下执行」语义分开——人批前知道自己批的是什么。
  const isEscRun = (() => {
    const runNo0 = Number(btn.getAttribute('data-ap-run') || 0) || 0;
    if (!(runNo0 > 0) || !ctx.store || typeof ctx.store.runs !== 'function') return false;
    const rr = (ctx.store.runs() || []).find((x) => x && String(x.run) === String(runNo0));
    return !!rr && String(rr.phase || '') === 'Paused' && String(rr.suspendWhy || '') === 'escalate';
  })();
  const runNo = Number(btn.getAttribute('data-ap-run') || 0) || 0;
  const item = pendingItems(ctx).find((entry) => entry?.key === key);
  const review = reviewForRun(item?.run);
  // #8 批注必填：判定确认弹窗带批注块（驳回恒必填、批准默认必填）+「LLM 生成」；
  // 空批注确认不关闭（内联提示），批注随判定载荷 note 上行落审批账。
  const confirmed = await remarkConfirmModal({
    title: grant ? (isEscRun ? tr('批准恢复') : tr('批准继续')) : tr('驳回终止'),
    decision: grant ? 'approve' : 'reject',
    contextText: review?.text || anchor,
    body: review ? reviewHtml(review) : (grant
      ? runApprovalTargetHtml(anchor, runNo, isEscRun, applicantRowOf(item))
      : esc(tr('确认驳回终止？')) + ' <b class="mono">' + esc(anchor) + '</b>' +
        esc(tr('：驳回后这条运行会立即终止并标记为失败，不能恢复。'))),
    confirmText: grant && review?.complete ? tr('批准') + ' · ' + review.action : (grant ? tr('批准') : tr('驳回')),
    danger: !grant,
  });
  if (!confirmed || !confirmed.ok) return;
  const decisionNote = String(confirmed.note || '');
  // #168(4) 二次复核：已批准/已终态的 run 不再重复发事件（按钮禁用只是首层防御，
  // 快照滞后/外部直调仍被本闸拦住；重挂后最新判定=ApprovalNeeded 则放行新一轮）。
  let rr;
  if (runNo > 0) {
    rr = ((ctx.store && typeof ctx.store.runs === 'function') ? (ctx.store.runs() || []) : [])
      .find((x) => x && String(x.run) === String(runNo));
    if (rr && (runGrantedInLedger(ctx.store, rr) || runTerminalIn(ctx.store, rr))) {
      toast(esc(tr('这条运行已处理（已批准或已终态）——不重复发布。')), 'accent');
      return;
    }
  }
  btn.disabled = true;
  btn.textContent = tr('发布中…');
  const payload = { type: grant ? 'ApprovalGranted' : 'ApprovalRejected', involved: anchor, ...(runNo > 0 ? { run: runNo } : {}) };
  if (decisionNote) payload.note = decisionNote; // #8 批注随判定入审批账（#276 note 透传）
  if (evId) payload.dedupKey = 'console-' + evId;
  // #168(4) 重复 approve 幂等：run 卡以 run 号+判定词为稳定键（已 granted/rejected 同窗口
  // 不重复发）；无 run 锚的行（proposal/草稿）仍用会话内唯一键。
  else if (runNo > 0) payload.dedupKey = approvalDecisionKey(rr || { run: runNo }, grant);
  else payload.dedupKey = 'console-appr-' + key + '-' + Date.now(); // 无事件/run 锚——会话内唯一 dedup 键
  const r = await ctx.api.eventPub(payload);
  if (!r.ok) {
    btn.disabled = false;
    btn.textContent = grant ? tr('批准继续') : tr('驳回终止');
    toast(esc(tr('事件发布失败（') + String(r.error || r.status) + tr('）——run 仍挂原相位，未装成功。')), 'error');
    return;
  }
  ignored.add(key);
  if (grant) toast(esc(tr(isEscRun ? '已提交本次恢复批准' : '已提交本次继续批准')), 'accent');
  const card = btn.closest('.ap-item');
  if (card) card.remove();
  ctx.api.snapshot().then((s) => { if (s.ok) ctx.store.init(s.data); apRerender(ctx); });
}

/** Proposal 判定动作（F-09 ②批闸闭环——批准/驳回=Apply 判定通路：
 * fieldManager=console:approve|console:reject（apiserver 落 approval_log + 随行发布
 * ApprovalGranted/Rejected——与草稿批准同一条 Apply 链零旁路；失败=alert 显式）。
 * #57 案 A：fromDraft 草稿缺席=通路选型死路（判定不该以草稿缓存为前置）——自动降级为
 * 对象当前直写（content 全文+rv+翻转 spec.status，本例人工通路同款）。 */
/** 提案 Apply 判定核（#380 单点；approvals-dedup380.js 同类组判定共用——拆分件经本出口
 * 复用同一条链，判定通路/降级/死路计数/出队零复制）。返回 true=入库成功。 */
export async function proposalDecisionApply(ctx, p, decision) {
  const isApprove = decision === 'approve';
  const fm = isApprove ? 'console:approve' : 'console:reject';
  // 2026-12-17 二次澄清：本链只服务文档提案（Proposal）——AgentAuthReq 走独立
  // authreqDecisionApply（见下），两链不复用。
  const key = 'proposal|' + String(p.scope || 'global') + '|' + String(p.name || '');
  const anchor = 'Proposal/' + String(p.scope || 'global') + '/' + String(p.name || '');
  const target = { kind: 'Proposal', scope: p.scope || 'global', name: p.name };
  let r = await ctx.api.apply({
    ...target, fromDraft: true,
    fieldManager: fm, reasonRef: 'console:' + decision + ':' + String(p.name || ''),
  });
  // 草稿缺席降级：fromDraft 失败且形态含「草稿不存在」→当前直写（不依赖草稿缓存）。
  if ((!r || !r.ok) && isDeadDraftResult(r)) {
    toast(esc(tr('草稿缺席——转对象当前直写判定（不依赖草稿缓存）。')), 'accent');
    r = await applyDecisionDirect(ctx, target, decision);
  }
  if (!r || !r.ok) {
    const err = String((r && (r.error || r.status)) || tr('网络'));
    // 已决异词=终态冲突（不可重试）——不喂死路计数，避免误转 NeedsHuman 风暴。
    if (!r?.terminal && !r?.invalid) noteDecisionDeadEnd(ctx, anchor, err);
    toast(esc(tr('提案判定失败（') + err + tr('）——') +
      (r?.terminal ? tr('终态不翻转。') : r?.invalid ? tr('请刷新提案后核对。') : tr('提案状态未翻转，可重试。'))), 'error');
    return false;
  }
  clearDecisionDeadEnd(anchor); // 判定入库（含幂等 noop）即清同错计数
  ignored.add(key);
  if (r && r.noop) toast(esc(String(r.note || tr('提案已判定——幂等跳过，未重复写入'))), 'accent');
  ctx.api.snapshot().then((s) => { if (s.ok) ctx.store.init(s.data); apRerender(ctx); });
  return true;
}

async function proposalDecision(ctx, p, decision, btn) {
  const isApprove = decision === 'approve';
  const confirmed = await confirmModal({
    title: isApprove ? tr('批准提案') : tr('驳回提案'),
    body: esc(p.title || p.name) + ' · ' + esc(p.scope || 'global') + '<p>' +
      esc(tr(isApprove ? '确认将这份提案标记为已批准？' : '确认将这份提案标记为已驳回？')) + '</p>',
    confirmText: isApprove ? tr('批准') : tr('驳回'),
    danger: !isApprove,
  });
  if (!confirmed) return false;
  btn.disabled = true;
  btn.textContent = tr('判定中…');
  const ok = await proposalDecisionApply(ctx, p, decision);
  btn.disabled = false;
  btn.textContent = isApprove ? tr('批准') : tr('驳回');
  if (!ok) return false;
  const card = btn.closest('.ap-item');
  if (card) card.remove();
  return true; // #380 同类判定链消费成功形态（单卡调用方零翻转——返回值被忽略）
}

/* ── 授权申请判定链（2026-12-17 二次澄清：AgentAuthReq=agent 对 agent 的申请——
 * 独立函数独立通路，**不与文档 proposal 链复用**：对象 kind 恒 AgentAuthReq、卡面/确认词
 * /失败词全部自述「授权」，判定只关于权限不推进任何工作流。写面仍走 Apply 闸
 * （fieldManager=console:approve|reject——审批账入库同款形态），这是机械通路不是链复用）。 */

/** 授权申请判定核：返回 true=入库成功。fromDraft 优先；草稿缺席=显式失败（不静默降级——
 * 授权判定宁可失败重来，不做内容盲写）。 */
export async function authreqDecisionApply(ctx, a, decision) {
  const isApprove = decision === 'approve';
  const fm = isApprove ? 'console:approve' : 'console:reject';
  const key = 'authreq|' + String(a.scope || 'global') + '|' + String(a.name || '');
  const r = await ctx.api.apply({
    kind: 'AgentAuthReq', scope: a.scope || 'global', name: a.name, fromDraft: true,
    fieldManager: fm, reasonRef: 'authreq:' + decision + ':' + String(a.name || ''),
  });
  if (!r || !r.ok) {
    const err = String((r && (r.error || r.status)) || tr('网络'));
    toast(esc(tr('授权申请判定失败（') + err + tr('）——') +
      (String(err).indexOf('草稿') >= 0 ? tr('草稿不可读：请去对象工作台核对 AgentAuthReq 对象后重试。') : tr('授权未生效，可重试。'))), 'error');
    return false;
  }
  ignored.add(key);
  toast(esc(isApprove ? tr('已批准授权并保存权限记录') : tr('已驳回授权申请——不授权，判定入账')), 'accent');
  ctx.api.snapshot().then((st) => { if (st.ok) ctx.store.init(st.data); apRerender(ctx); });
  return true;
}

/** 授权申请判定（确认弹层——形态完全自述「授权」，与提案判定弹层分开）。 */
async function authreqDecision(ctx, a, decision, btn) {
  const isApprove = decision === 'approve';
  const confirmed = await confirmModal({
    title: isApprove ? tr('批准授权申请') : tr('驳回授权申请'),
    body: authorizationHtml(a) + '<p>' + esc(isApprove ? tr('批准后授予上述权限。') : tr('驳回后不授予权限。')) + '</p>',
    confirmText: isApprove ? tr('批准授权') : tr('驳回'),
    danger: !isApprove,
  });
  if (!confirmed) return;
  btn.disabled = true;
  btn.textContent = tr('判定中…');
  const ok = await authreqDecisionApply(ctx, a, decision);
  btn.disabled = false;
  btn.textContent = isApprove ? tr('批准授权') : tr('驳回');
  if (ok) {
    const card = btn.closest('.ap-item');
    if (card) card.remove();
  }
}

/** #345 bind-friddle 裁决：批准=fromDraft apply status=approved；驳回=翻 status=rejected +
 * decisionReason 后 apply。后端 SystemChannel×Proposal 消费闭环（派修复/回帖原因）。 */
export async function bindFriddleDecision(ctx, b, name, decision, btn, chosenOption) {
  const isApprove = decision === 'approve';
  const dr = await ctx.api.draft('Proposal', name, 'global');
  if (!dr || !dr.ok || !dr.data || !String(dr.data.content || '')) {
    toast(esc(tr('bind-friddle 审批草稿暂不可读（') + String((dr && (dr.error || dr.status)) || tr('网络')) + tr('）——未作裁决，可重试。')), 'error');
    return;
  }
  let source = String(dr.data.content || '');
  const rv = Number(dr.data.baseResourceVersion || 0) || 0;
  // #345：用户在审批卡上选定的方案写回草稿 selectedOption（批准时随 fromDraft apply 入库，
  // 后端 bindWatcher 按所选方案派发修复链；未选=沿用草稿首个可选项）。
  const choice = String(chosenOption || '').trim();
  if (isApprove && choice) {
    const marked = setBindFriddleOption(source, choice);
    if (marked && typeof ctx.api.saveDraft === 'function') {
      const staged = await ctx.api.saveDraft({
        kind: 'Proposal', scope: 'global', name,
        content: marked, fieldManager: String(dr.data.fieldManager || 'judge:bind-friddle'),
        reasonRef: String(dr.data.reasonRef || ''), summary: String(dr.data.summary || ''),
        anchor: String(dr.data.anchor || ''), baseResourceVersion: rv,
      });
      if (!staged || !staged.ok) {
        toast(esc(tr('所选方案写入草稿失败（') + String((staged && (staged.error || staged.status)) || tr('网络')) + tr('）——未作裁决，可重试。')), 'error');
        return;
      }
      source = marked;
    }
  }
  let reasonText = '';
  if (!isApprove) {
    reasonText = String((b && b.rejectReason) || tr('人工驳回：本 issue 无需自动修复，详见审批说明。'));
  }
  const flipped = flipBindFriddleStatus(source, isApprove ? 'approved' : 'rejected', reasonText);
  if (!flipped) {
    toast(esc(tr('草稿状态已改变，请刷新后再试。')), 'error');
    return;
  }
  const confirmed = await confirmModal({
    title: isApprove ? tr('批准 bind-friddle 裁决') : tr('驳回 bind-friddle 裁决'),
    body: esc((isApprove ? tr('确认按所选方案批准并派发修复链？') : tr('确认驳回该裁决点？驳回原因将回帖到来源 issue。')) +
      ' <b class="mono">' + esc(name) + '</b>'),
    confirmText: isApprove ? tr('批准') : tr('驳回'),
    danger: !isApprove,
  });
  if (!confirmed) return;
  btn.disabled = true;
  btn.textContent = tr('裁决中…');
  let r;
  if (isApprove) {
    r = await ctx.api.apply({
      kind: 'Proposal', scope: 'global', name, fromDraft: true,
      fieldManager: 'console:approve', reasonRef: 'console:approve:' + name,
    });
  } else {
    r = await ctx.api.apply({
      kind: 'Proposal', scope: 'global', name, resourceVersion: rv, content: flipped,
      fieldManager: 'console:reject', reasonRef: 'console:reject:' + name,
    });
    if (r && r.ok) await ctx.api.request('v1/drafts/Proposal/' + encodeURIComponent(name) + '?scope=global', { method: 'DELETE' });
  }
  btn.disabled = false;
  btn.textContent = isApprove ? tr('批准下发') : tr('驳回');
  if (!r || !r.ok) {
    toast(esc(tr('裁决保存失败（') + String((r && (r.error || r.status)) || tr('网络')) + tr('）——提案未生效，可重试。')), 'error');
    return;
  }
  ignored.add(String((b && b.key) || ('bind|' + name)));
  ctx.api.snapshot().then((s) => { if (s.ok) ctx.store.init(s.data); apRerender(ctx); });
}

/** 写回 bind-friddle 审批草稿的 selectedOption（行锚定，形态漂移=原样返回 null）。 */
export function setBindFriddleOption(content, option) {
  const safe = String(option || '').replace(/[\r\n]/g, ' ').slice(0, 80).replace(/"/g, "'");
  if (!safe) return null;
  const src = String(content || '');
  const out = src.replace(/^(\s+selectedOption:\s*).*$/m, '$1"' + safe + '"');
  return out === src ? null : out;
}

/** 行锚定翻转 bind-friddle 草稿 spec.status 与 decisionReason（与后端 proposal.FlipStatus 同纪律）。 */
export function flipBindFriddleStatus(content, to, reason) {
  const src = String(content || '');
  const out = src.replace(/^(\s+status:\s*)(?:approved|submitted|rejected)(\s*)$/m, '$1' + to + '$2');
  if (out === src) return null;
  if (!reason) return out;
  const safe = String(reason).replace(/[\r\n]/g, ' ').slice(0, 300).replace(/"/g, "'");
  if (/^(\s+decisionReason:\s*).*$/m.test(out)) {
    return out.replace(/^(\s+decisionReason:\s*).*$/m, '$1"' + safe + '"');
  }
  return out.replace(/^(\s+selectedOption:\s*.*)$/m, '$1\n    decisionReason: "' + safe + '"');
}

/* #284 bind 判决动作：批准下发/驳回=既有审批信号形态（ApprovalGranted/ApprovalRejected，
 * ResumeSignal 同源——involved=计划项 involved（Repository 锚）∧ run 号定向到产生该 bind
 * 的工作流 run；dedupKey=bindDecisionDedupKey（事件账留痕——防重复发布，下世代 judge/人
 * 经事件账读裁决）。失败=显式 toast 带原因形态（#283 同口径）。 */
async function bindDecision(ctx, it, decision, btn, chosenOption) {
  const b = (it && it.bind) || {};
  const isApprove = decision === 'approve';
  const anchor = String(b.anchor || '');
  const involved = String(b.involved || anchor || ('Repository/global/gh-issue-trigger#' + String(b.issue || '')));
  const no = Number(b.run) || 0;
  // #345：bind-friddle 审批项走 Proposal 草稿 apply 通路（批准=fromDraft apply status=approved，
  // 驳回=翻 status=rejected + decisionReason 后 apply——后端 bindWatcher 按裁决派修复/回帖原因）。
  const propAnchor = String(b.proposal || '');
  const propName = propAnchor.startsWith('draft:Proposal/global/')
    ? propAnchor.slice('draft:Proposal/global/'.length)
    : propAnchor.startsWith('Proposal/global/') ? propAnchor.slice('Proposal/global/'.length) : '';
  if (propName && propName.startsWith('bind-friddle-')) {
    return bindFriddleDecision(ctx, b, propName, decision, btn, chosenOption);
  }
  const confirmed = await confirmModal({
    title: isApprove ? tr('批准下发 bind 项') : tr('驳回 bind 项'),
    body: esc((isApprove ? tr('确认批准下发') : tr('确认驳回')) + ' #' + String(b.issue || '') + '？') +
      ' <b class="mono">' + esc(String(b.plan || '')) + '</b>' +
      esc(isApprove
        ? tr('：批准后这条运行继续执行，下一轮裁决按判定下发修复。')
        : tr('：驳回后判定留痕入账，自动化面继续不做动作。')),
    confirmText: isApprove ? tr('批准') : tr('驳回'),
    danger: !isApprove,
  });
  if (!confirmed) return;
  btn.disabled = true;
  btn.textContent = tr('发布中…');
  const payload = { type: isApprove ? 'ApprovalGranted' : 'ApprovalRejected', involved,
    dedupKey: bindDecisionDedupKey(String(b.plan || ''), String(b.issue || ''), decision) };
  if (no > 0) payload.run = no; // ResumeSignal 定向：run 号在账=按号精确命中挂起 run
  const r = await ctx.api.eventPub(payload);
  btn.disabled = false;
  btn.textContent = isApprove ? tr('批准下发') : tr('驳回');
  if (!r || !r.ok) {
    toast(esc(tr('bind 裁决发布失败（') + String((r && (r.error || r.status)) || tr('网络')) + tr('）——未装成功，可重试。')), 'error');
    return;
  }
  ignored.add(String(it.key)); // 本地出队（服务端留痕=dedupKey 已在账，bindItemsOf 同轮除名）
  const card = btn.closest('.ap-item');
  if (card) card.remove();
  apRerender(ctx);
}

/* ---------- #180 已决记录：过滤/翻页/只读详情 纯逻辑（node 直测） ---------- */

/** 已决记录页大小（翻页窗口）。 */
export const LEDGER_PAGE_SIZE = 20;

/** 状态过滤形态集合（闭合集；''=全部）。 */
export function ledgerDecisions() { return ['', 'granted', 'rejected']; }

/** 过滤形态归一（闭合集外回落 ''=全部——不发明第四态）。 */
export function ledgerDecisionOf(v) {
  const s = String(v == null ? '' : v);
  return ledgerDecisions().includes(s) ? s : '';
}

/* ── #477 词 tab 过滤：已决记录分 type 过滤（2026-12-17 用户令「已决也要分 type：文档审批 /
 * 权限 / 智能体提问」——与待批面同款分型，同形态不同面）── */

/** 词 tab 闭合集（''=全部；形态=人话，与待批面同款分型）。工作流决策=run 闸批；
 * 其他=兜底（闭合集封闭，不发明第八词）。 */
export function ledgerWords() { return ['', '文档审批', '权限', '智能体提问', '工作流决策', '其他']; }

/** 行→type 归一（纯函数）：文档审批=Proposal/DesignDoc；权限=授权账行+权限授予行；
 * 智能体提问=AgentAuthReq（agent 对 agent 申请/提问独立判定链）；工作流决策=run 闸批；
 * 其余→其他（闭合集兜底）。 */
export function ledgerWordOf(x) {
  const r = (x && typeof x === 'object') ? x : {};
  if (r.auth) return '权限'; // #515：GrantStore 授权行（auth 标记位——授权=权限分型）
  const kind = String(r.obj || '').split('/')[0] || '';
  const fm = String(r.fieldManager || '') + ' ' + String(r.reasonRef || '');
  if (kind === 'AgentAuthReq') return '智能体提问'; // agent 对 agent 的申请/提问——独立判定链
  if (kind === 'Proposal' || kind === 'DesignDoc' || kind === 'DesignDocBatch') return '文档审批';
  if (kind === 'Role' || kind === 'Repository' || kind === 'Scheme' || kind === 'MemoryScheme') return '权限'; // 权限授予/授权记忆行
  if (kind === 'Workflow' || kind === 'ConnectorOps' || /run|approve|resume/i.test(fm)) return '工作流决策';
  return '其他';
}

/** 词过滤行集（纯函数；word 在闭合集外=全部）。 */
export function ledgerWordFilterRows(rows, word) {
  const w = String(word == null ? '' : word);
  const arr = Array.isArray(rows) ? rows : [];
  if (!ledgerWords().includes(w) || w === '') return arr.slice();
  return arr.filter((x) => ledgerWordOf(x) === w);
}

/* ── #515 授权账 → 已决记录行投影（纯函数）：授权记录与提案判定分型分列——
 * 授权行=简单描述卡（谁→什么 system scope/数据流权限→因为哪个 workflow/session），
 * 提案行=完整 diff+涉及文档；两型不共卡不混词。 */
/** GET /v1/authorizations 数据 → 授权 ledger 行集（缺席/非数组=空集——不假造）。 */
export function authLedgerRowsOf(data) {
  const grants = (data && Array.isArray(data.grants)) ? data.grants : [];
  return grants.map((g) => ({
    auth: true,               // 形态归一标记（ledgerWordOf → '授权'）
    decision: 'granted',      // 授权账只记放行行（驳回的 ask 不入库——诚实缺席）
    ts: g.grantedAt || '',
    judgedBy: g.grantedBy || 'anonymous',
    reviewText: g.reviewText || '',
    workflow: g.workflow || '',
    action: g.action || '',
    scope: g.scope || '',
    system: g.system || '',
    grantedAt: g.grantedAt || '',
    expiresAt: (g.expiresAt && String(g.expiresAt)) || '',
    status: g.status || '',
    session: g.session || '',
  }));
}

/* ── #515b 每型不同的询问（为每个类型展示不同的询问——2026-12-17 用户令「为了人」）：
 * 已决行不再统一 kv 形态——授权问「谁想要什么权限、因为哪条流程」；提案问「改动落不落」；
 * run 批问「闸口放不放行」；设计稿问「照不照稿生效」。ask=这句话在问你什么，effect=判定后果。 */
export function ledgerAskOf(x) {
  const r = (x && typeof x === 'object') ? x : {};
  if (r.obj?.startsWith('DesignDocBatch/')) return {ask:tr('本批文档写入'), effect:tr('仅本批有效，保存结果见各文档历史')};
  const ok = String(r.decision || '') === 'granted';
  if (r.auth) {
    const sys = String(r.system || r.scope || '—');
    const ses = String(r.session || '');
    return {
      ask: tr('授权范围') + ' · ' + sys + ' · ' +
        String(r.action || '') + tr(' 权限（工作流 ') + String(r.workflow || '—') +
        (ses ? tr('，session ') + ses : '') + tr('）'),
      effect: ok
        ? tr('已放行——该键在有效期内免审，可随时撤销。')
        : tr('未放行——agent 需重新申请或由人工代办。'),
    };
  }
  const obj = String(r.obj || '');
  const kind = obj.split('/')[0] || '';
  const name = obj.split('/').pop() || obj;
  if (kind === 'Proposal') {
    return {
      ask: tr('文档提案') + ' · ' + name,
      effect: ok
        ? tr('已批准——提案内容生效（文档按草稿更新）；详情里有完整 diff 与涉及文档。')
        : tr('已驳回——提案不生效，文档保持原样；改动意见可以重新发起提案。'),
    };
  }
  if (kind === 'Workflow' || /run|approve-resume/i.test(String(r.fieldManager || '') + ' ' + String(r.reasonRef || ''))) {
    return {
      ask: tr('工作流放行申请') + ' · ' + name,
      effect: ok
        ? tr('已放行——运行按原相位继续执行。')
        : tr('已驳回——运行终止，不会自动重新申请权限；需要的话手动重新触发。'),
    };
  }
  if (kind === 'DesignDoc') {
    return {
      ask: tr('确认设计草稿 ') + name + tr(' 是否按此草稿生效'),
      effect: ok
        ? tr('已批准，草稿已生效。')
        : tr('已驳回，原文保持不变。'),
    };
  }
  return {
    ask: tr('审批对象') + ' · ' + (obj || '—'),
    effect: ok ? tr('已批准——判定生效。') : tr('已驳回——不生效，留痕可回看。'),
  };
}

/** 行集过滤（decision 形态见 ledgerDecisionOf；ts 降序假设由服务端保证——本面不再排序）。 */
export function ledgerFilterRows(rows, decision) {
  const d = ledgerDecisionOf(decision);
  const arr = Array.isArray(rows) ? rows : [];
  return d ? arr.filter((x) => String((x && x.decision) || '') === d) : arr.slice();
}

/** 翻页窗口（page 0 起；越界=空页——诚实空态，不回卷）。 */
export function ledgerPageRows(rows, page, size) {
  const sz = Math.max(1, Number(size) || LEDGER_PAGE_SIZE);
  const pg = Math.max(0, Number(page) || 0);
  return (Array.isArray(rows) ? rows : []).slice(pg * sz, (pg + 1) * sz);
}

/** 页数（0 行=1 页——恒有「第 1 页」可栖）。 */
export function ledgerPageCount(rows, size) {
  const sz = Math.max(1, Number(size) || LEDGER_PAGE_SIZE);
  const n = Array.isArray(rows) ? rows.length : 0;
  return Math.max(1, Math.ceil(n / sz));
}

/** 过滤统计投影（服务端 stats 全量口径 + 当前行集——chips 计数可机械对账）。 */
export function ledgerStatsOf(serverStats, rows, decision) {
  const sv = (serverStats && typeof serverStats === 'object') ? serverStats : {};
  const arr = Array.isArray(rows) ? rows : [];
  return {
    granted: Number(sv.granted) || arr.filter((x) => x && x.decision === 'granted').length,
    rejected: Number(sv.rejected) || arr.filter((x) => x && x.decision === 'rejected').length,
    shown: ledgerFilterRows(arr, decision).length,
  };
}

/** 只读详情字段清单（判定账全字段——行点击展开只读栅格，无审批按钮）。 */
/** 判定账三要素投影（2026-12-04 用户令：主题不能是裸对象键，要写「审什么/判断什么/结果」）。 */
function batchNote(row) {
  try {
    const note = JSON.parse(row.reasonRef);
    if (Array.isArray(note.files) && note.files.every(f => typeof f === 'string')) return note;
  } catch { /* Older rows can carry a plain reason. */ }
  return {files:[], reason:row.reasonRef};
}
export function ledgerJudgementOf(x) {
  const r = (x && typeof x === 'object') ? x : {};
  /* #515 授权行三分量：谁（grantedBy/申请主体）→ 要什么（system scope + action）→ 因为哪个 workflow/session。 */
  if (r.auth) {
    const wf = String(r.workflow || '');
    const scope = String(r.scope || '');
    const name = wf.split('/').pop() || wf;
    const sys = String(r.system || '');
    const what = String(r.action || '');
    const statusWord = ({ recorded: tr('生效中'), expired: tr('已过期'), stale: tr('对象已改版·失效'), legacy: tr('旧记录·待重新授权'), unverified: tr('未核') })[String(r.status || '')] || String(r.status || '');
    let result = statusWord;
    if (r.expiresAt) result += '·' + tr('至 ') + String(r.expiresAt).replace('T', ' ').slice(0, 19);
    else result += '·' + tr('永久（仅撤销/改版失效）');
    return {
      topic: tr('授权·') + name,
      what,
      result,
      obj: 'Workflow/' + [scope, name].filter(Boolean).join('/'),
      auth: true,
      scope,
      system: sys,
    };
  }
  const obj = String(r.obj || '');
  const seg = obj.split('/');
  const kind = seg[0] || '';
  if (kind === 'DesignDocBatch') {
    return {topic:seg[1] + ' · ' + batchNote(r).files.length + ' ' + tr('份文档'), what:tr('本批文档写入'),
      result:r.decision === 'granted' ? tr('允许本批全部文件') : tr('未允许'), obj};
  }
  const name = seg[seg.length - 1] || '';
  const kindWord = ({ConnectorOps:'连接器', Provider:'提供方', Workflow:'工作流', Proposal:'提案',
    Agent:'代理', Task:'任务', Skill:'技能'})[kind] || kind || '对象';
  const topic = name ? kindWord + '·' + name : (obj || '—');
  const fm = String(r.fieldManager || '');
  const reason = String(r.reasonRef || '');
  let what = '';
  if (/reject/i.test(fm) || /reject/i.test(reason)) what = tr('驳回申请');
  else if (/approve/i.test(fm) || /approve/i.test(reason)) what = tr('批准并落地');
  else if (/auto/i.test(fm)) what = tr('自动批准');
  else what = fm || tr('未声明判据');
  const decision = String(r.decision || '');
  const result = decision === 'granted'
    ? tr('已批准·生效') + (r.rv ? '（r' + r.rv + '）' : '')
    : decision === 'rejected' ? tr('已驳回·未生效') : (decision || tr('结果未知'));
  return {topic, what, result, obj};
}

export function ledgerDetailFields(x) {
  const r = (x && typeof x === 'object') ? x : {};
  if (r.obj?.startsWith('DesignDocBatch/')) {
    const {files,reason} = batchNote(r);
    return [['判定主体',r.judgedBy],['批次',r.approvalId],['依据',reason],...files.map(f => ['文件',f])];
  }
  /* #515 授权行详情=授权键全字段（谁→什么 system/scope/action→因为哪个 workflow/session→有效期）。 */
  if (r.auth) {
    return [
      ['授权键', String(r.workflow || '') + ' × ' + String(r.action || '')],
      ['判定主体', recordActor(r)],
      ['system / scope', String(r.system || '—') + ' / ' + String(r.scope || '—')],
      ['所属 workflow', r.workflow || '—'],
      ['因为 session', r.session || '—（未声明）'],
      ['授予时刻', String(r.grantedAt || '').replace('T', ' ').slice(0, 19) || '—'],
      ['有效期至', r.expiresAt ? String(r.expiresAt).replace('T', ' ').slice(0, 19) : tr('永久（仅撤销/rv 改版失效）')],
      ['状态', r.status || '—'],
    ];
  }
  return [
    ['判定流水', r.approvalId || '—'],
    ['时刻', String(r.ts || '').replace('T', ' ').slice(0, 19) || '—'],
    ['对象', r.obj || '—'],
    ['判定', r.decision || '—'],
    ['判定主体', recordActor(r)],
    ['fieldManager', r.fieldManager || '—'],
    ['rv', r.rv ? 'r' + r.rv : '—'],
    ['reasonRef', r.reasonRef || '—'],
  ];
}

function initialLedgerView(query = {}) {
  return {system: query.system || '', q: query.q || '', decision: ledgerDecisionOf(query.decision), who: '', word: '', page: 0};
}
let ledgerView = initialLedgerView();

export function ledgerEmptyHtml() {
  return emptyBox(tr('已决记录按时刻倒序'), tr('暂无已决记录（批准/驳回后此处显示）。'));
}

function ledgerRow(x) {
  const jd = ledgerJudgementOf(x);
  const ask = ledgerAskOf(x);
  const fields = ledgerDetailFields(x).map(([label,value]) =>
    '<div class="small"><span class="faint">' + esc(tr(label)) + '</span> ' + esc(String(value || '—')) + '</div>').join('');
  const proposal = x.obj?.startsWith('Proposal/');
  const diff = proposal ? '<div data-ap-ledger-pdiff>' + esc(tr('改动内容（diff）现读中…')) + '</div>' : '';
  const audit = x.obj?.startsWith('DesignDocBatch/') ? fields
    : '<details class="small"><summary>' + esc(tr('原始记录')) + '</summary>' + fields + '</details>';
  return approvalRecordHtml(x, {title: jd.topic, description: x.reviewText || ask.ask, extra: diff + audit});
}

// Load once per visit to the history tab. Opening a receipt never rebuilds
// the list, reroutes the user, or issues a second decision-history query.
async function hydrateLedger(ctx, host) {
  const slot = host.querySelector('[data-ap-ledger]');
  if (!slot) return;
  const {system, q} = ledgerView;
  const params = {system, q};
  const read = async fn => { try { return await fn(); } catch { return {ok:false}; } };
  const [r, ar, ...events] = await Promise.all([
    read(() => ctx.api.approvals(500, params)),
    ctx.api.authorizations && read(() => ctx.api.authorizations()),
    ...['ApprovalGranted','ApprovalRejected'].map(type => ctx.api.events && read(() =>
      ctx.api.events(500, system ? {...params, type, view:'catalog', sort:'time-desc'} : {type}))),
  ]);
  if (!slot.isConnected || ctx.signal?.aborted) return;
  const approvals = r?.ok && Array.isArray(r.data?.approvals) ? r.data.approvals : [];
  const matches = x => !q || [x.obj,x.approvalId,x.workflow,x.action,x.scope,x.system,x.judgedBy,x.reasonRef,x.run]
    .some(value => String(value || '').toLowerCase().includes(q.toLowerCase()));
  const auth = authLedgerRowsOf(ar?.ok ? ar.data : null).filter(x => (!system || x.system === system) && matches(x));
  const receipts = workflowReceipts(approvals, events.flatMap(res => res?.ok ? res.data?.events || [] : [])).filter(matches);
  const all = [...approvals, ...auth, ...receipts].sort((a,b) => (Date.parse(b.ts) || 0) - (Date.parse(a.ts) || 0));
  const partial = !r?.ok || ar?.ok === false || events.some(res => res?.ok === false);
  const ledgerTotal = host.querySelector('[data-ap-ledger-count]');
  if (ledgerTotal) {
    ledgerTotal.textContent = String(all.length);
    ledgerTotal.hidden = partial;
    ledgerTotal.title = tr('已加载的记录数');
  }
  const stats = ledgerStatsOf(null, all, '');
  const actors = new Map();
  for (const row of all) actors.set(recordActor(row), (actors.get(recordActor(row)) || 0) + 1);
  const option = (key, text, selected) => '<option value="' + esc(key) + '"' + (selected ? ' selected' : '') + '>' + esc(text) + '</option>';
  const select = (name,label,options) => '<select class="inp" name="' + name + '" aria-label="' + esc(tr(label)) + '">' +
    option('',tr(label),false) + options + '</select>';
  slot.innerHTML = '<form class="resource-tools ap-ledger-filters">' +
    select('system','全部系统',system ? option(system,system,true) : '') +
    '<input class="inp" type="search" name="q" aria-label="' + esc(tr('搜索')) + '" placeholder="' + esc(tr('搜索审批记录')) + '" value="' + esc(q) + '">' +
    '<button class="btn btn-secondary sm">' + esc(tr('筛选')) + '</button>' +
    '<button type="reset" class="btn btn-ghost sm">' + esc(tr('重置')) + '</button></form>' +
    (partial ? '<div role="status" class="kit-warn">' + esc(tr('部分审批记录读取失败，请重试。')) + '</div>' : '') +
    '<div data-ap-results></div>';
  const form = slot.querySelector('form');
  const systems = form.elements.namedItem('system');
  if (ctx.api.systemFacets) void read(() => ctx.api.systemFacets()).then(res => {
    if (!slot.isConnected || !res?.ok) return;
    systems.insertAdjacentHTML('beforeend', systemTreeOrder(res.data?.systems || {})
      .filter(row => row.name !== system).map(row => option(row.name, systemTreeLabel(row), false)).join(''));
  });
  const search = reset => {
    ledgerView = reset ? initialLedgerView() : {...ledgerView, q:form.elements.namedItem('q').value.trim(), system:systems.value, who:'', page:0};
    // Replace only the history content. In-flight responses target detached slots.
    const panel = slot.parentElement;
    panel.innerHTML = ledgerPanelHtml();
    void hydrateLedger(ctx,host);
  };
  form.onsubmit = e => { e.preventDefault(); search(false); };
  form.onreset = e => { e.preventDefault(); search(true); };
  systems.onchange = () => search(false);
  const results = slot.querySelector('[data-ap-results]');
  function draw() {
    const {decision, who, word, page} = ledgerView;
    const baseRows = ledgerFilterRows(all,decision).filter(x => !who || recordActor(x) === who);
    const rows = ledgerWordFilterRows(baseRows, word);
    const pages = ledgerPageCount(rows);
    const pageRows = ledgerPageRows(rows,page);
    const filters = ledgerDecisions().map(d => {
      const label = d === 'granted' ? tr('批准') : d === 'rejected' ? tr('驳回') : tr('全部');
      return '<button type="button" class="btn btn-secondary sm' + (decision === d ? ' active' : '') +
        '" aria-pressed="' + (decision === d) + '" data-ap-dec="' + d + '">' + esc(label) + ' ' + (d ? stats[d] : all.length) + '</button>';
    }).join('');
    const words = select('word','全部类型',ledgerWords().filter(Boolean).map(w => option(w,tr(w),word === w)).join(''));
    const people = select('who','全部审批人',[...actors].sort((a,b) => b[1]-a[1]).map(([key,n]) => option(key,key+' ('+n+')',who === key)).join(''));
    const pager = pages <= 1 ? '' : '<div class="ap-pager">' +
      '<button type="button" class="btn btn-secondary sm" data-ap-page="prev"' + (!page ? ' disabled' : '') + '>' + esc(tr('上一页')) + '</button>' +
      '<span>' + (page+1) + ' / ' + pages + '</span>' +
      '<button type="button" class="btn btn-secondary sm" data-ap-page="next"' + (page >= pages-1 ? ' disabled' : '') + '>' + esc(tr('下一页')) + '</button></div>';
    results.innerHTML = '<div class="resource-tools ap-ledger-filters">' + filters + words + people + pager + '</div>' +
      '<div class="small faint">' + esc(tr('最新在前，当前筛选结果')) + ' ' + rows.length + ' / ' + all.length + ' ' + esc(tr('条已加载记录')) + '</div>' +
      (pageRows.length ? pageRows.map(ledgerRow).join('') : partial ? '' : all.length || q || system ? emptyBox(tr('没有匹配的审批记录')) : ledgerEmptyHtml());
    const update = changes => { ledgerView = {...ledgerView,page:0,...changes}; draw(); };
    results.querySelectorAll('[data-ap-dec]').forEach(b => { b.onclick = () => update({decision:b.dataset.apDec}); });
    results.querySelectorAll('select').forEach(s => { s.onchange = () => update({[s.name]:s.value}); });
    results.querySelectorAll('[data-ap-page]').forEach(b => { b.onclick = () => update({page:page + (b.dataset.apPage === 'next' ? 1 : -1)}); });
    results.querySelectorAll('[data-ap-detail]').forEach((record,i) => {
      const box = record.querySelector('[data-ap-ledger-pdiff], [data-ap-history-review]');
      if (!box) return;
      record.addEventListener('toggle', () => {
        if (!record.open || box.dataset.loaded) return;
        box.dataset.loaded = '1';
        const row = pageRows[i];
        if (!row.eventId) {
          void hydrateLedgerProposalDiff(ctx,row,box);
          return;
        }
        if (!ctx.api.approvalText) return;
        void read(() => ctx.api.approvalText(row.run)).then(res => {
          if (!box.isConnected || ctx.signal?.aborted) return;
          const run = res?.data;
          if (res?.ok && run?.run === row.run && run.workflow === row.obj.split('/')[2] && run.text) {
            box.textContent = run.text;
          } else if (!res?.ok) {
            delete box.dataset.loaded;
          }
        });
      });
    });
  }
  draw();
}

function ledgerPanelHtml() {
  return '<div data-ap-ledger role="status" class="kx-padding-top-4px"><div class="small faint">' +
    esc(tr('已决记录按时刻倒序')) + ' · ' + esc(tr('正在加载…')) + '</div></div>';
}

/** #515 已决提案 diff 注水（现读提案对象→#379 同一读法：关联稿 vs 面现值 ±对照/正文预览半边）。
 * 挂在 [data-ap-ledger-pdiff] 槽位；对象读缺口=注记降级，不空白不假造。 */
async function hydrateLedgerProposalDiff(ctx, x, box) {
  const seg = String(x.obj || '').split('/');
  if (seg.length < 3) return;
  const scope = seg[seg.length - 2];
  const name = seg[seg.length - 1];
  if (!box) return;
  try {
    const o = await ctx.api.object('Proposal', scope, name);
    if (!box.isConnected) return;
    const p = (o && o.ok && o.data && typeof o.data === 'object') ? o.data : null;
    if (!p) {
      box.innerHTML = '<div class="small faint">' + esc(tr('提案对象暂不可读——diff 留空，不假造。')) + '</div>';
      return;
    }
    box.innerHTML = proposalDiffHtml({ proposal: p });
    await hydrateProposalDiff(ctx, { proposal: p }, box);
  } catch {
    if (box.isConnected) box.innerHTML = '<div class="small faint">' + esc(tr('diff 现读失败——留空不假造（重试即恢复）。')) + '</div>';
  }
}



// Keep notifications outside the decision model. A missing run must never
// generate an approval button, nor should its notification lead back to this list.
export function inboxNoticeHtml(inbox, actionable) {
  const pending = pendingCountOf(inbox);
  if (!pending || pending === actionable) return '';
  const items = Array.isArray(inbox?.items) ? inbox.items : [];
  const rows = items.filter((item) => item && (!item.class || ['ApprovalNeeded', 'DocReview'].includes(item.class))).map((item) => {
    const route = inboxDetailRoute(item);
    const text = item.digest || item.title || item.name || item.kind || tr('待核对记录');
    const at = item.at ? '<time title="' + esc(item.at) + '">' + esc(relAge(item.at)) + '</time>' : '';
    return '<li class="mini-row"><div class="mr-main">' + esc(text) +
      '<div class="mr-sub">' + esc(item.name || '') + ' ' + at + '</div></div>' +
      (route && !['inbox', 'approvals'].includes(route) ? '<a class="btn btn-secondary sm" href="#/' +
        esc(route) + '">' + esc(tr('查看详情')) + '</a>' : '') + '</li>';
  }).join('');
  return '<details class="inbox-notice" data-inbox-notice><summary>' +
    esc(tr('收件箱')) + ' ' + pending + ' · ' + esc(tr('审批列表')) + ' ' + actionable +
    '</summary><p class="small faint">' + esc(tr('收件箱包含历史通知。找不到对应运行或草稿时，只能查看记录。')) +
    '</p>' + (rows ? '<ul class="list-unstyled">' + rows + '</ul>' : '') + '</details>';
}

/** #121 当前审批屏容器 / 当前判读对象（左栏选中；会话内记忆）。 */
let apRoot = null;
let apSelectedKey = '';

/** 原位重绘（选中切换 / 出队 / 判定完成后——不导航、不丢屏）。
 * #160：审批详情屏 route='approval' 与主屏共享同一 view 容器——判定完成后回审批中心，
 * 不把双栏审批内容误画回详情屏（深链页动作与主屏同一条事件发布链）。
 * #477：判定动作后审批徽标同源强刷（失效 30s 缓存现读 inbox）——侧栏徽标与页内计数
 * 不再「快照未刷新」劈叉。 */
function apRerender(ctx) {
  if (ctx?.signal?.aborted) return;
  const oldRoot = apRoot;
  invalidatePendingCounts();
  // The HTTP verdict need not produce a WS frame. Repaint both views
  // after the same refresh finishes, never from a cleared cache.
  void refreshPendingInbox(ctx?.api).then(() => {
    if (ctx?.signal?.aborted || apRoot !== oldRoot) return;
    repaintApprovals(ctx);
  });
}

function repaintApprovals(ctx) {
  try {
    const tree = (typeof document !== 'undefined') ? document.querySelector('[data-nav-tree]') : null;
    if (tree && typeof window !== 'undefined' && window.__CC_SIDEBAR_REPAINT__) window.__CC_SIDEBAR_REPAINT__(tree);
  } catch { /* 重绘钩子缺席=下次状态帧兜底 */ }
  const route = String((ctx && ctx.route) || '');
  if (ctx?.signal?.aborted) return;
  if (route && route !== 'approvals' && route !== 'inbox' && !(route === 'activity' && ctx.params?.dimension === 'approvals')) {
    if (route === 'approval' && ctx.go) ctx.go('approvals');
    return;
  }
  if (apRoot && apRoot.isConnected) approvalsScreen(apRoot, ctx);
}

/** #168 run 号定位兜底：快照 runs.recent 旧窗口可能没有目标 run（#492）——按号现读
 * /v1/workflows/runs 取真行，命中且确为闸锚挂起才补一张 run 卡（不伪造审批对象）；
 * 读失败/已终态/已批=零动作，诚实空态由 approvalsScreen 既有 banner 承载。 */
let focusRunProbe = { focus: '', item: null, pending: false };
function probeFocusRun(ctx, focus, rawItems) {
  if (!/^\d+$/.test(focus) || !ctx || !ctx.api || typeof ctx.api.workflowRuns !== 'function') return null;
  if (rawItems.some((it) => it && it.kind === 'run' && String(it.run && it.run.run) === focus)) return null;
  if (focusRunProbe.focus === focus) return focusRunProbe.item;
  focusRunProbe = { focus, item: null, pending: true };
  /* #338 按号下推现读：run=<focus> 行级瘦词面（不再全量窗口拉回前端自滤）。 */
  Promise.resolve(typeof ctx.api.workflowRunsPage === 'function'
    ? ctx.api.workflowRunsPage({ run: Number(focus) || 0, limit: 5 })
    : ctx.api.workflowRuns()).then((res) => {
    if (focusRunProbe.focus !== focus || !res || !res.ok) return;
    const data = res.data && typeof res.data === 'object' ? res.data : {};
    const rows = Array.isArray(data.runs) ? data.runs : [];
    const hit = rows.find((r) => r && String(r.run) === focus && String(r.status || r.state || '') === 'suspended' &&
      String(r.phase || '') === 'AwaitingApproval');
    if (hit && !runGrantedInLedger(ctx.store, hit) && !runTerminalIn(ctx.store, hit)) {
      focusRunProbe = { focus, item: { kind: 'run', key: 'run|' + String(hit.workflow || '') + '#' + focus, run: hit }, pending: false };
    } else {
      focusRunProbe = { focus, item: null, pending: false };
    }
    apRerender(ctx);
  }).catch(() => { focusRunProbe = { focus: '', item: null, pending: false }; });
  return null;
}

/** 审批屏本体（#121 双栏：左紧凑清单 + 右判读面板；支持 approvals/:focus 定位）。
 * #210：「待处理」包含智能体提问（agent ask-user 会话投影）与工作流审批
 * 双 tab 合流；Workflow 审批面板保持既有待审/已决/收件箱三段不变。 */
let apTab = '';       // ''=未手选（按计数挑默认 tab）；用户点 tab 后记住本次会话选择
let apQSel = '';      // 询问等待当前选中行 key
let apQRequested = false;

function hydrateApprovalApplicant(ctx, el, item) {
  if (!item) return;
  const banners = [...el.querySelectorAll('[data-ap-parties]')];
  const applicants = [...el.querySelectorAll('[data-ap-applicant]')];
  if (!banners.length) return;
  const hash = globalThis.location?.hash;
  void resolveApprovalApplicant(ctx.api, item).then((row) => {
    if (!row || ctx.signal?.aborted || globalThis.location?.hash !== hash) return;
    for (const slot of applicants) if (slot.isConnected) slot.outerHTML = applicantLineHtml(row);
    for (const slot of banners) if (slot.isConnected) slot.outerHTML = adjudicatorHtml(applicantTextOf(row));
  }).catch(() => {});
}

// Repaints within the same view share a read. Switching scope, revision,
// navigation signal or API session starts a new one.
const proposalReads = new WeakMap();

export async function hydrateProposalReader(ctx, root, item) {
  const slot = root.querySelector('[data-proposal-reader]');
  const ref = proposalRef(item?.key);
  if (!slot || !ref || !ctx.api?.proposal) return;
  const { api, signal } = ctx;
  const revision = item.proposal?.resourceVersion ?? item.proposal?.rv;
  const hash = globalThis.location?.hash;
  let read = proposalReads.get(root);
  if (!read || read.key !== item.key || read.revision !== revision || read.api !== api || read.signal !== signal || read.hash !== hash) {
    read = { key: item.key, revision, api, signal, hash,
      result: Promise.resolve().then(() => api.proposal(ref.name, ref.scope, { signal })).catch(() => null) };
    proposalReads.set(root, read);
  }
  const res = await read.result;
  if (!slot.isConnected || signal?.aborted || globalThis.location?.hash !== hash || proposalReads.get(root) !== read) return;
  const data = res?.data;
  if (!res?.ok || data?.scope !== ref.scope || data?.name !== ref.name) {
    slot.textContent = tr(res?.status === 404 ? '找不到这份提案。' : '暂时无法读取提案。');
    const retry = slot.ownerDocument.createElement('button');
    retry.className = 'btn btn-secondary sm';
    retry.textContent = tr('重试');
    retry.onclick = () => {
      proposalReads.delete(root);
      retry.disabled = true;
      void hydrateProposalReader(ctx, root, item);
    };
    slot.append(' ', retry);
    return;
  }
  const proposal = { ...item.proposal, ...proposalReviewOf(data) };
  const it = { ...item, kind: 'proposal', proposal, reviewLoaded: true };
  const card = slot.parentElement;
  card.insertAdjacentHTML('afterend', itemHtml(ctx, it, 0));
  const panel = card.nextElementSibling;
  card.remove();
  if (revision == null) proposalReads.delete(root);
  bindApprovalActions(ctx, panel, proposal);
  hydrateApprovalApplicant(ctx, panel, it);
  hydrateProposalDiff(ctx, it, panel);
  panel.querySelector('[data-ap-pdiff-full]')?.addEventListener('click', () => proposalFullDiffModal(ctx, it));
}

function approvalsScreen(el, ctx) {
  apRoot = el;
  const focus = apTab ? '' : String(ctx.params?.focus || '').trim();
  const list = el.querySelector('[data-ap-list]');
  const scroll = list?.scrollTop || 0;
  const openGroups = new Set(Array.from(el.querySelectorAll('details[data-agg][open]'), d => d.dataset.agg));
  const tabsScroll = el.querySelector('.ap-tabs')?.scrollLeft || 0;
  const rawItems = pendingItems(ctx);
  const extra = attentionItems(ctx) ? null : probeFocusRun(ctx, focus, rawItems); // #168：snapshot 窗口缺号时按 run 号现读兜底
  const allItems = extra ? [extra].concat(rawItems) : rawItems;
  /* 2026-12-17 用户令：权限的 approve 与 workflow 流程的 approve 一定要分开——
   * domainOf 单点判别（permission=authreq 授权申请；workflow=run 闸锚/ApprovalNeeded 事件/bind
   * 裁决，批准=推进流程）。2026-12-26 用户令：draft/proposal 是提案不是权限审批——
   * 单独立「提案」tab（proposal 域），不再复用权限审批 tab。三域拆独立 tab、独立计数、
   * 独立清单与判读对象，不再混排一张清单。 */
  const propAll = allItems.filter((it) => domainOf(it) === 'proposal');
  const propCount = approvalGroupsOf(propAll).filter(g => g.items[0]?.draft?.kind === 'DesignDoc')
    .reduce((n,g) => n - g.items.length + 1, propAll.length);
  const permAll = allItems.filter((it) => domainOf(it) === 'permission');
  const permCount = permAll.length;
  const wfAll = allItems.filter((it) => domainOf(it) === 'workflow');
  const domainCountOf = (domain) => domain === 'proposal' ? propCount : domain === 'permission' ? permCount : domain === 'workflow' ? wfAll.length : 0;
  const domainItemsOf = (domain) => domain === 'proposal' ? propAll : domain === 'permission' ? permAll : wfAll;
  const domainTab = ['proposal', 'permission', 'workflow'].includes(apTab)
    ? apTab
    : (['proposal', 'permission', 'workflow'].find((d) => domainCountOf(d) > 0) || 'proposal'); // 手选缺省=首个有待审项的域
  // 定位深链先跨三域找命中——命中项的决策域决定本 tab。
  const focusMatched = focus ? allItems.filter((it) => matchesApprovalFocus(it, focus)) : [];
  const focusDomain = (focusMatched[0] && domainOf(focusMatched[0])) || domainTab;
  const domainItems = domainItemsOf((focus && focusMatched.length ? focusDomain : domainTab));
  const matched = focus ? domainItems.filter((it) => matchesApprovalFocus(it, focus)) : [];
  const rest = focus ? domainItems.filter((it) => !matchesApprovalFocus(it, focus)) : domainItems;
  const items = matched.concat(rest);
  // 当前判读对象：定位命中优先 > 会话记忆仍有效 > 首项（默认不点开即可读到判据）。
  const selIt = (focus && matched.length)
    ? matched[0]
    : (items.find((x) => x.key === apSelectedKey) || items[0] || null);
  apSelectedKey = selIt ? selIt.key : '';

  const qs = questionState();
  const qN = questionCount(qs.rows);
  // 新进入先处理待审项。询问异步返回只更新数字，不抢占所选记录。
  const tab = focus ? (focusMatched.length ? focusDomain : domainTab)
    : apTab || (allItems.length ? domainTab : qN ? 'questions' : 'ledger');
  const qsel = (qs.rows.find((r) => r.key === apQSel) || qs.rows[0] || null);

  const banner = focus || sessionReadonly() ? '<div class="ap-banner" data-ap-banner>' +
    // #283 只读会话：banner 一处明示（卡片按钮已替换为提示形态）。
    (sessionReadonly()
      ? '<div class="small kit-warn">' + esc(tr('只读会话无批准权') + '（' + (sessionWriteCap.reason || '写面拒绝') + '）——审批动作不可用，请登录或使用读写凭据。') + '</div>'
      : '') +
    (focus
      ? chip(tr('定位：') + focus, matched.length ? 'acc' : 'warn') +
        '<span class="small">' + esc(matched.length
          ? tr('已高亮对应待审项（') + matched.length + tr(' 项）。')
          : tr('待审区暂无匹配项——可能已处理或尚未提交草稿，请核查下方已决记录。')) + '</span>' +
        chipGo(tr('清除定位'), 'approvals', 'mute', true)
      : '') +
    '</div>' : '';

  const domainCountHtml = (n) => '<span class="ap-tab-n' + (n ? ' hot' : '') + '"><b>' + n + '</b></span>';
  const tabs = '<div class="ap-tabs" role="tablist" aria-label="' + esc(tr('人机协同分类')) + '">' +
    // 2026-12-26 用户令：提案（待审草稿/待批提案）独立 tab，不再复用权限审批。
    '<button type="button" class="ap-tab' + (tab === 'proposal' ? ' active' : '') + '" role="tab" data-ap-tab="proposal"' +
      ' aria-selected="' + (tab === 'proposal' ? 'true' : 'false') + '" title="' +
      esc(tr('批准=提案内容生效；驳回=不生效')) + '">' +
      esc(tr('提案')) + domainCountHtml(propCount) + '</button>' +
    // 2026-12-17 用户令：权限审批与工作流决策拆独立 tab——计数各自独立，不混排不合并。
    '<button type="button" class="ap-tab' + (tab === 'permission' ? ' active' : '') + '" role="tab" data-ap-tab="permission"' +
      ' aria-selected="' + (tab === 'permission' ? 'true' : 'false') + '" title="' +
      esc(tr('批准=权限申请生效；驳回=不生效')) + '">' +
      esc(tr('权限审批')) + domainCountHtml(permCount) + '</button>' +
    '<button type="button" class="ap-tab' + (tab === 'workflow' ? ' active' : '') + '" role="tab" data-ap-tab="workflow"' +
      ' aria-selected="' + (tab === 'workflow' ? 'true' : 'false') + '" title="' +
      esc(tr('批准=流程继续往下走；驳回=终止或保持')) + '">' +
      esc(tr('工作流决策')) + domainCountHtml(wfAll.length) + '</button>' +
    '<button type="button" class="ap-tab' + (tab === 'questions' ? ' active' : '') + '" role="tab" data-ap-tab="questions"' +
      ' aria-selected="' + (tab === 'questions') + '">' + esc(tr('智能体提问')) +
      (qs.status === 'ready' ? domainCountHtml(qN) : '') + '</button>' +
    // #477：已决记录独立 tab——不再与待批混排单列滚动；徽标=审批账全集（hydrateLedger 现读回填）
    '<button type="button" class="ap-tab' + (tab === 'ledger' ? ' active' : '') + '" role="tab" data-ap-tab="ledger"' +
      ' aria-selected="' + (tab === 'ledger' ? 'true' : 'false') + '">' +
      esc(tr('已决记录')) + '<span class="ap-tab-n" data-ap-ledger-count hidden></span></button>' +
    // #20 计数同源锚（hidden）：待你处理总量=pendingItems 长度——欢迎页与审批页同一数字。
    '<span data-ap-count hidden><b>' + allItems.length + '</b></span>' +
    '</div>';

  // R-UX-11 §3：同因聚合置于左栏（matched 命中行保持置顶不平铺）；右栏判读面板唯一。
  // #318 批量判定：同批（同 parentRun/同 Workflow 锚）待审项成组出「按组批准/驳回」入口
  // （22 个同质 escalate 逐条批不可持续——组批准=复用单卡发布链逐成员发，dedupKey 逐成员
  // 稳定键幂等）；组员仍在左栏聚合明细里逐条可点开。
  const batches = approvalGroupsOf(items);
  // #380 同内容提案合并：同指纹待审 Proposal ≥2 → 组条（badge 同类 N 条 + 点开明细 +
  // 同类批准/驳回一次）置顶；成员卡只在左栏出主卡（singlesHtml 指纹收敛）。
  const dupGroups = proposalDupGroupsOf(items);
  const groupedDocs = new Set(batches.filter((group) => group.items[0]?.kind === 'draft')
    .flatMap((group) => group.items.map((item) => item.key)));
  const aggs = aggregateBy(rest.filter(it => !groupedDocs.has(it.key)), (it) => sameCauseKeyOf(it));
  const grouped = new Set(aggs.filter(g => g.count > 1).flatMap(g => g.items));
  const individual = items.filter(item => !groupedDocs.has(item.key) && !grouped.has(item));
  const designGroup = batches.find(g => g.items[0]?.draft?.kind === 'DesignDoc' && g.items.includes(selIt));
  const rows = batchBarHtml(batches) + proposalDupBarHtml(dupGroups) + aggGroupHtml(ctx, aggs, selIt) + singlesHtml(ctx, individual, focus, selIt);
  const showingPending = tab === 'proposal' || tab === 'permission' || tab === 'workflow';
  const detail = !showingPending ? '' : designGroup ? designGroupDetail(designGroup) : selIt
    ? itemHtml(ctx, selIt, 0, !!focus && matchesApprovalFocus(selIt, focus), true)
    : emptyBox(tr('暂无待审事项'));

  // 域语义横幅：本 tab 批准到底授权了什么——三域动作语义不同（R-INNER-1 同源分层）。
  const domainBanner = '<div class="small mb-1">' +
    (tab === 'proposal'
      ? chip(tr('提案'), 'acc') + ' <span class="small faint">' +
        esc(tr('批准后提案内容生效，驳回后不生效。')) + '</span>'
      : tab === 'workflow'
      ? chip(tr('工作流决策'), 'acc') + ' <span class="small faint">' +
        esc(tr('批准后工作流继续，驳回后终止或保持等待。')) + '</span>'
      : chip(tr('权限审批'), 'acc') + ' <span class="small faint">' +
        esc(tr('批准后权限申请生效，驳回后不生效。')) + '</span>') +
    '</div>';
  const approvalPanel = banner + (selIt ? (reviewForRun(selIt.run) || selIt.kind === 'authreq' ? '' : domainBanner) +
    '<div class="ap-grid">' +
      '<div class="ap-list" data-ap-list>' + rows + '</div>' +
      '<div class="ap-read" data-ap-read>' + detail + '</div>' +
    '</div>' : detail);

  // #477 已决 tab 面板（data-ap-ledger 槽移入本面板——待批 tab 不再混入已决行；现读仍在册）
  const ledgerPanel = ledgerPanelHtml();

  el.innerHTML = '<div class="view-inner workspace-page">' +
    screenHead(tr('审批事件'), allItems.length ? tr('待审批') + ' ' + allItems.length : tr('暂无待审事项')) +
    tabs +
    inboxNoticeHtml(ctx.store.inbox?.(), allItems.length) +
    '<div class="ap-tab-panel" data-ap-panel="questions" role="tabpanel"' + (tab === 'questions' ? '' : ' hidden') + '>' +
      agentQuestionsPanelHtml(qs, qsel ? qsel.key : '') + '</div>' +
    '<div class="ap-tab-panel" data-ap-panel="proposal" role="tabpanel"' + (tab === 'proposal' ? '' : ' hidden') + '>' +
      (tab === 'proposal' ? approvalPanel : '') + '</div>' +
    '<div class="ap-tab-panel" data-ap-panel="permission" role="tabpanel"' + (tab === 'permission' ? '' : ' hidden') + '>' +
      (tab === 'permission' ? approvalPanel : '') + '</div>' +
    '<div class="ap-tab-panel" data-ap-panel="workflow" role="tabpanel"' + (tab === 'workflow' ? '' : ' hidden') + '>' +
      (tab === 'workflow' ? approvalPanel : '') + '</div>' +
    '<div class="ap-tab-panel" data-ap-panel="ledger" role="tabpanel"' + (tab === 'ledger' ? '' : ' hidden') + '>' +
      ledgerPanel + '</div>' +
    '</div>';

  const currentList = el.querySelector('[data-ap-list]');
  if (currentList) {
    currentList.querySelectorAll('details[data-agg]').forEach(group => {
      group.open = openGroups.has(group.dataset.agg) || !!group.querySelector('[aria-current="true"]');
    });
    currentList.scrollTop = scroll;
  }
  const tabList = el.querySelector('.ap-tabs');
  if (tabList) tabList.scrollLeft = tabsScroll;
  // 判据注水只针对当前判读对象（右栏唯一容器——不点开就能读到判决/差异）。
  if (!designGroup && showingPending) hydrateApprovalDetail(ctx, selIt, el);
  if (tab === 'proposal' && selIt) void hydrateProposalReader(ctx, el, selIt);
  // #379：提案项强制 diff 区注水（右栏判读对象+左栏主卡都补——多个子流程各自 diff 可见；
  // 同类组收敛后左栏只出主卡，右栏判读对象即主卡，四链实证的「看不出区别」两面同补）。
  if (tab === 'proposal' && selIt?.kind === 'proposal') hydrateProposalDiff(ctx, selIt, el);
  el.querySelectorAll('[data-ap-pdiff-full]').forEach((x) => {
    x.addEventListener('click', (ev) => {
      ev.stopPropagation(); // 不触发左栏选行/卡片其余动作
      const key = x.getAttribute('data-ap-pdiff-full') || '';
      const it = items.find((y) => y.kind === 'proposal' &&
        'proposal|' + String(y.proposal && y.proposal.scope || 'global') + '|' + String(y.proposal && y.proposal.name || '') === key);
      if (it) proposalFullDiffModal(ctx, it);
    });
  });
  if (tab === 'ledger') void hydrateLedger(ctx, el);
  probeWriteCap(ctx); // #283：写权探针一次，只读会话按钮换提示形态后原位重绘
  if (focus && matched.length && (tab === 'proposal' || tab === 'permission' || tab === 'workflow')) {
    const hit = el.querySelector('[data-ap-focused="1"]');
    if (hit && hit.scrollIntoView) hit.scrollIntoView({ behavior: 'smooth', block: 'center' });
  }

  // 左栏选行=切换右栏判读对象（原位重绘；主按钮随判读对象转移，同屏仍只一个）。
  el.querySelectorAll('[data-ap-sel]').forEach((row) => {
    row.addEventListener('click', () => {
      const key = row.getAttribute('data-ap-sel') || '';
      if (!key || key === apSelectedKey) return;
      apTab = tab;
      apSelectedKey = key;
      approvalsScreen(el, ctx);
      el.querySelector('[data-ap-sel][aria-current="true"]')?.focus({preventScroll:true});
    });
  });
  el.querySelectorAll('[data-ap-tab]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const key = btn.getAttribute('data-ap-tab') || '';
      if (!key || key === tab) return;
      apTab = key;
      if (key === 'questions') {
        apQRequested = true;
        approvalsScreen(el, ctx);
        refreshQuestions(el, ctx, true);
        return;
      }
      approvalsScreen(el, ctx);
    });
  });
  bindApprovalActions(ctx, el);
  // 询问 tab：行选择 + 就地作答；成功回填后重抓会话投影（问题已销账=清单同轮消失）。
  bindQuestionActions(ctx, el, qs, (key) => { apQSel = key; approvalsScreen(el, ctx); }, () => {
    apQSel = '';
    apTab = 'questions';
    approvalsScreen(el, ctx);
    refreshQuestions(el, ctx, true);
  }, () => refreshQuestions(el, ctx, true));

  // 询问投影按需现读（idle/过期才抓；错误不自动风暴重试）。首屏先出审批内容，
  // 会话面读完再原位重绘——不让宿主慢读卡住整页。
  const sourceReady = typeof window !== 'undefined' && window.__CC &&
    window.__CC.chatFaces && typeof window.__CC.chatFaces.sessions === 'function';
  if (qs.status === 'idle' || (sourceReady && qs.status === 'unavailable') ||
      (apQRequested && Date.now() - qs.at > 30 * 1000)) {
    refreshQuestions(el, ctx, false);
  }
}

/** 现读会话询问投影并原位重绘（双来源：宿主/会话转录折叠 + cored /v1/agent-questions 持久账
 * ——ConnectOps Agent webhook 上报的问询一并入面板；任一来源失败=另一来源照常出数）。 */
let questionRefresh = 0;
function refreshQuestions(el, ctx, force) {
  const generation = ++questionRefresh;
  const hash = globalThis.location?.hash;
  return Promise.all([
    loadPendingQuestions(null, { force: force === true }),
    typeof loadConnectorQuestions === 'function' ? loadConnectorQuestions() : Promise.resolve({ ok: false, rows: [] }),
  ]).then(([, connectorRes]) => {
    if (generation !== questionRefresh || !el?.isConnected || ctx.signal?.aborted || apRoot !== el || globalThis.location?.hash !== hash) return;
    replaceConnectorQuestions(connectorRes);
    const button = el.querySelector('[data-ap-tab="questions"]');
    if (!button || button.getAttribute('aria-selected') === 'true') {
      approvalsScreen(el, ctx);
      return;
    }
    const qs = questionState();
    if (qs.status !== 'ready') return;
    const n = questionCount(qs.rows);
    button.innerHTML = esc(tr('智能体提问')) + '<span class="ap-tab-n' + (n ? ' hot' : '') + '">' + n + '</span>';
  }).catch(() => {});
}
/** #160 卡片动作装配（审批中心双栏与审批详情整页共用——批闸/Apply/忽略同一条链）。 */
export function bindApprovalActions(ctx, root, reviewedProposal) {
  root.querySelectorAll('[data-ap-approve]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const d = ctx.store.drafts().find((x) => apKeyOf(x) === btn.dataset.apApprove);
      if (d) approve(ctx, d, btn);
    });
  });
  root.querySelectorAll('[data-ap-grant]').forEach((btn) => {
    btn.addEventListener('click', () => pubGateDecision(ctx, btn, true));
  });
  root.querySelectorAll('[data-ap-reject]').forEach((btn) => {
    btn.addEventListener('click', () => pubGateDecision(ctx, btn, false));
  });
  // F-09 ②：Proposal 判定按钮（data-ap-prop + decision 形态——Apply console:approve|reject 通路）。
  const propById = new Map((ctx.store.proposals() || [])
    .filter((p) => p && p.name)
    .map((p) => ['proposal|' + String(p.scope || 'global') + '|' + String(p.name), p]));
  if (reviewedProposal) propById.set('proposal|' + reviewedProposal.scope + '|' + reviewedProposal.name, reviewedProposal);
  root.querySelectorAll('[data-ap-prop]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const p = propById.get(btn.getAttribute('data-ap-prop') || '');
      if (p) proposalDecision(ctx, p, String(btn.getAttribute('data-ap-prop-decision') || 'approve'), btn);
    });
  });
  // #284：bind 判决按钮（批准下发/驳回——事件留痕形态见 bindDecision）。
  const bindByKey = new Map(pendingItems(ctx).filter((x) => x.kind === 'bind').map((x) => [x.key, x]));
  root.querySelectorAll('[data-ap-bind]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const it = bindByKey.get(btn.getAttribute('data-ap-bind') || '');
      if (it) {
        const card = btn.closest('.ap-item');
        const sel = card && card.querySelector('select[data-ap-bind-option]');
        const choice = sel && sel.value ? sel.value : '';
        bindDecision(ctx, it, String(btn.getAttribute('data-ap-bind-decision') || 'approve'), btn, choice);
      }
    });
  });
  // 授权申请判定按钮（独立链——data-ap-authreq + decision 形态）。
  const authreqByKey = new Map(pendingItems(ctx).filter((x) => x.kind === 'authreq').map((x) => [x.key, x]));
  root.querySelectorAll('[data-ap-authreq]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const it = authreqByKey.get(btn.getAttribute('data-ap-authreq') || '');
      if (it && it.authreq) authreqDecision(ctx, it.authreq, String(btn.getAttribute('data-ap-authreq-decision') || 'approve'), btn);
    });
  });
  // #318 批量判定按钮（按组批准/驳回——逐成员单卡同链发布，结果 toast 汇总 + 快照重基）。
  root.querySelectorAll('[data-ap-batch-grant], [data-ap-batch-reject]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      if (btn.disabled) return;
      const members = btn.getAttribute('data-ap-batch-grant') || btn.getAttribute('data-ap-batch-reject') || '';
      const grant = btn.hasAttribute('data-ap-batch-grant');
      // #8 组判定同样批注必填（同一批注随全组成员入账）。
      const rm = await remarkConfirmModal({
        title: grant ? tr('按组批准') : tr('按组驳回'),
        decision: grant ? 'approve' : 'reject',
        contextText: batchMembersOf(members).join('、'),
        body: esc(tr('本批 ') + batchMembersOf(members).length + tr(' 件：确认逐件发布') + (grant ? '批准' : '驳回') +
          (grant ? tr('？已处理的自动跳过。') : tr('？驳回后运行终止，不能恢复；已处理的自动跳过。'))),
        confirmText: grant ? tr('批准') : tr('驳回'),
        danger: !grant,
      });
      if (!rm || !rm.ok) return;
      btn.disabled = true;
      btn.textContent = tr('发布中…');
      const res = await batchDecision(ctx, members, grant, rm.note);
      const parts = [];
      if (res.granted) parts.push(tr('批准 ') + res.granted);
      if (res.rejected) parts.push(tr('驳回 ') + res.rejected);
      if (res.skipped) parts.push(tr('跳过（已处理）') + res.skipped);
      if (res.failed) parts.push(tr('失败 ') + res.failed);
      toast(esc(tr('按组判定：') + parts.join('、')), res.failed ? 'error' : 'accent');
      ctx.api.snapshot().then((s) => { if (s && s.ok) { ctx.store.init(s.data); apRerender(ctx); } });
    });
  });
  // #380 同类提案判定按钮（同类批准/驳回一次——确认与 Apply 判定在 proposalDupDecision
  // 单点：首成员走 Apply 判定通路，其余同类收敛出队；取消=零动作不误出队）。
  root.querySelectorAll('[data-ap-doc-batch]').forEach((button) => {
    button.addEventListener('click', () => approveDocumentGroup(ctx, button));
  });
  root.querySelectorAll('[data-ap-dup-approve], [data-ap-dup-reject]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      if (btn.disabled) return;
      const members = btn.getAttribute('data-ap-dup-approve') || btn.getAttribute('data-ap-dup-reject') || '';
      const grant = btn.hasAttribute('data-ap-dup-approve');
      btn.disabled = true;
      btn.textContent = tr('判定中…');
      const res = await proposalDupDecision(ctx, members, grant);
      btn.disabled = false;
      btn.textContent = grant ? tr('同类批准（一次）') : tr('同类驳回（一次）');
      const parts = [];
      if (res.applied) parts.push(tr('判定 ') + res.applied);
      if (res.converged) parts.push(tr('同类收敛 ') + res.converged);
      if (res.skipped) parts.push(tr('跳过 ') + res.skipped);
      if (res.failed) parts.push(tr('失败 ') + res.failed);
      toast(esc(tr('同类判定：') + parts.join('、')), res.failed ? 'error' : 'accent');
      ctx.api.snapshot().then((s) => { if (s && s.ok) { ctx.store.init(s.data); apRerender(ctx); } });
    });
  });
  // #379：同类组条成员 chip = 点开看该成员 diff（全文+diff 弹窗——逐链差异不再靠猜）。
  root.querySelectorAll('[data-ap-dup-diff]').forEach((x) => {
    x.addEventListener('click', (ev) => {
      ev.stopPropagation();
      const key = x.getAttribute('data-ap-dup-diff') || '';
      const it = pendingItems(ctx).find((y) => y.kind === 'proposal' && String(y.key) === key);
      if (it) proposalFullDiffModal(ctx, it);
    });
  });
  root.querySelectorAll('[data-ap-ignore]').forEach((btn) => {
    btn.addEventListener('click', () => {
      ignored.add(btn.dataset.apIgnore);
      apRerender(ctx); // 忽略后整屏重绘：左栏行出队、右栏换下一件、计数同减一
    });
  });
  // #357 复议入口（审批卡「复议」按钮——文档 + LLM 编辑界面；按 item.key 深链投复议屏）。
  root.querySelectorAll('[data-ap-revise]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const key = String(btn.getAttribute('data-ap-revise-key') || '');
      if (key) ctx.go('approval-revise/' + key); // key 已整段编码（与 approvalDetailRouteOf 同形态）
    });
  });
  // #307：审批文稿区 chip 开/收（点「已更新 N 篇 / 待审草稿 N 份」展开全文区——零响应死点不再）。
  root.querySelectorAll('[data-ap-docs-toggle]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const box = root.querySelector('[data-ap-docs="' + CSS.escape(btn.getAttribute('data-ap-docs-toggle') || '') + '"]');
      if (!box) return;
      box.hidden = !box.hidden;
      btn.textContent = btn.textContent.replace(/▾|▸/, box.hidden ? '▸' : '▾');
    });
  });
  root.querySelectorAll('[data-go]').forEach((x) => {
    x.addEventListener('click', () => ctx.go(x.dataset.go));
  });
}

export function render(el, ctx) {
  const query = listStateOf();
  ledgerView = initialLedgerView(query);
  apTab = query.system || query.q || ledgerView.decision ? 'ledger' : '';
  apSelectedKey = '';
  apQRequested = false;
  approvalsScreen(el, ctx);
}
