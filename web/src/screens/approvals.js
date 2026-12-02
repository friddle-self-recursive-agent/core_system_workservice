/* approvals.js —— 审批 + 收件箱。待审区=草稿缓存（store.drafts——DocReview 类同源）
 * ∪ ApprovalNeeded 归档事件行（已批的不出现）。批准=两步（dry-run 预检 → 确认 Apply，
 * fieldManager=console:approve）；驳回=本地忽略（弃稿通路待后端词形，显式注记不装假）。
 * diff 注水=稿 content（GET /v1/drafts/{kind}/{name}）vs 面现值（GET /v1/objects）现读。
 * 已决记录=GET /v1/approvals 现读不缓存（缺席=诚实降级注记，零 4xx 假装成功）。
 * 收件箱=快照 inbox 投影（四类汇总+计数+深链）；「待你处理」计数与清单同读 pendingItems
 * 单点（#20——welcome 大屏不再另数 inbox.items）。
 * #57 两案：①Proposal 判定 fromDraft 草稿缺席→现势直写降级（status 翻转不依赖草稿）；
 * ②run 已终态（converged/failed 等）的挂起卡/归档行 join 现势出队，不再挂不可能决策；
 * 判定死路同错超 2 次转 NeedsHuman 上报（不静默 toast 完事）。 */

import { esc, trunc, relAge } from '../core/format.js';
import { confirmModal, toast } from './modal.js';
import { chip, chipGo, kv, emptyBox, screenHead, kindBadge, docRoute, involvedRoute, objRoute, sessionTargetOf } from '../render/chips.js';
import { diffLines, renderDiff, diffStats } from '../render/diff.js';
import { t as tr } from '../core/i18n.js';
import { copyLinkBtn } from '../core/trace.js';
import { priorityNoteHtml, aggregateBy, aggregateGroupHtml } from '../core/ux11.js';
import {
  questionState, questionCount, loadPendingQuestions,
  agentQuestionsPanelHtml, bindQuestionActions,
} from './agent-questions.js';

const ignored = new Set();    // 本地忽略（内存态——刷新复位；非服务端驳回）
const deadDrafts = new Set(); // 草稿不存在（apply/弃稿后快照残留的死稿——现读 404 即出队）
const probeDrafts = new Set(); // #85 正文现读后才暴露的探针自述稿（清单层无标记，正文级核验后即时出队）
const deadEndCounts = new Map(); // #57 判定死路同错计数（key=锚|错——超 2 次转 NeedsHuman）
const needsHumanReported = new Set(); // 已上报去重（同错不重复风暴；发布失败回退可重试）

/** 草稿对象键（pendingItems / 忽略集 / 死稿集同形——出队判据零双写）。 */
export function draftKey(d) {
  return 'draft|' + d.kind + '|' + (d.scope || 'global') + '|' + d.name;
}

/** 死稿出队：apply/弃稿/正文现读 404 后调用——此后 pendingItems 与 welcome 计数同步除名。 */
export function dequeueDeadDraft(d) {
  if (d && d.kind && d.name) deadDrafts.add(draftKey(d));
}

/* ── #85 生产待审来源闸门（#146 结构化纠偏）──
 * 旧判据按正文文本猜来源（fieldManager/reasonRef/summary/content 任一命中 PROBE_TEXT_RE
 * 即整卡隔离）——#85 探针隔离反向误伤：真实 DocumentDiff 判决正文引用「探针自述」字样做
 * 核对说明就被隔离，人审失去判决依据。#146 起隔离只认来源结构字段：显式探针 label +
 * writer/fieldManager 白名单命名空间；正文词形只做加分提示（probeHintOf），绝不整卡隔离。
 * 被隔离时给出具体字段证据（field=value），不再只给「已隔离」结论。 */

/** 显式探针 label 词形（只作用于 labels 结构字段——probe 作为标签词、core/probe 命名空间、
 * 明确中文自述）。普通 fieldManager=agent:probe 是夹具命名，不在此判据内。 */
const PROBE_LABEL_RE = /(?:^|[\s,;|])probe(?:$|[\s,;:：|/])|core\/probe|验收探针|self[-\s]?test/i;
/** 正文词形（#146 降级为加分提示，不参与隔离）：命中只标「可疑来源（提示）」，
 * 真实判决正文引用这些词做核对说明照常上屏。 */
const PROBE_TEXT_RE = /core\/probe|\bprobe\s*[:：]|\bprobe[-_ ]?(?:draft|note|comment|self[-\s]?report)\b|\bself[-\s]?test\b|验收探针|探针自述|判决通路验证|测试注释|验证\u7a3f/i;
/** 来源结构字段白名单：writer/fieldManager 命中探针命名空间才隔离（agent:probe 夹具命名不误杀）。 */
const PROBE_SOURCE_RE = /(?:^|[:/])core\/probe(?:$|[:])|(?:^|[:/])probe:(?:ui|verify|self[-\s]?test)\b/i;

function labelsTextOf(d) {
  const lb = d && d.labels;
  if (lb == null) return '';
  if (Array.isArray(lb)) return lb.map((x) => String(x == null ? '' : x)).join(' ');
  if (typeof lb === 'object') return Object.entries(lb).map(([k, v]) => k + ':' + String(v == null ? '' : v)).join(' ');
  return String(lb);
}

/** 结构化隔离证据（命中返回 {field,value,mark}，未命中 null）。只认 label + writer/
 * fieldManager 白名单——正文词形（reasonRef/summary/content）绝不参与整卡隔离。 */
export function probeEvidenceOf(d) {
  if (!d) return null;
  const lb = labelsTextOf(d);
  if (PROBE_LABEL_RE.test(lb)) return { field: 'labels', value: lb, mark: 'label' };
  for (const f of ['writer', 'fieldManager']) {
    const v = String(d[f] == null ? '' : d[f]);
    if (PROBE_SOURCE_RE.test(v)) return { field: f, value: v, mark: 'source' };
  }
  return null;
}

/** 兼容调用面：结构化命中返回短标记（''=未见结构化来源标记），可单测。 */
export function probeMarkOf(d) {
  const ev = probeEvidenceOf(d);
  return ev ? ev.mark + ':' + ev.field : '';
}

export function isProbeDraft(d) { return !!probeEvidenceOf(d); }

/** 正文词形加分提示（#146——不隔离）：命中返回字段名（首个命中），供 UI 标「可疑来源（提示）」。
 * 只有提示、无结构化证据时判决/草稿照常上屏，不再因引用探针字样失去判决依据。 */
export function probeHintOf(d) {
  if (!d) return '';
  for (const f of ['reasonRef', 'summary', 'content']) {
    if (PROBE_TEXT_RE.test(String(d[f] == null ? '' : d[f]))) return f;
  }
  return '';
}

/** 隔离证据的一行可读文本（field=value，截断防刷屏）——被隔离卡必须显示具体字段证据。 */
export function probeEvidenceTextOf(d) {
  const ev = probeEvidenceOf(d);
  if (!ev) return '';
  return trunc(String(ev.field), 24) + '=' + trunc(String(ev.value), 80);
}

/** 草稿 run 锚只认显式声明（d.run / d.labels.run / d.runRef）——绝不按「最新挂起 run」猜测。
 * 无声明返回 null（该草稿不冒充任何 run），有声明则解析 run# 与可选 Workflow/<scope>/<name>。 */
export function draftRunAnchorOf(d) {
  if (!d) return null;
  const lb = (d.labels && typeof d.labels === 'object') ? d.labels : {};
  const raw = [d.runRef, lb.run, lb['core/run'], lb['run-ref']]
    .map((x) => String(x == null ? '' : x)).find((s) => /\d/.test(s)) || '';
  const no = d.run != null && String(d.run) !== '' ? String(d.run) : '';
  if (!no && !raw) return null;
  const mWf = /(?:Workflow\/)([^/\s#]+)\/([^/\s#]+)/.exec(raw);
  const mNo = /(\d+)/.exec(raw);
  return {
    run: no || (mNo ? mNo[1] : ''),
    workflow: (mWf && mWf[2]) || String(d.workflow || lb.workflow || ''),
    scope: (mWf && mWf[1]) || String(lb['run-scope'] || ''),
    raw: raw || no,
  };
}

/** 显式 run 锚必须在当前在册 runs 里命中；草稿是 Workflow 时锚名必须与稿对象同名
 * （否则=误挂 run，不冒充该 run 的待审改动）。无锚=真值（不凭空出队）。 */
export function draftRunAnchorInLedger(store, anchor, d) {
  if (!anchor) return true;
  const runs = (store && typeof store.runs === 'function') ? (store.runs() || []) : [];
  const hit = runs.some((r) => r &&
    (!anchor.run || String(r.run != null ? r.run : '') === String(anchor.run)) &&
    (!anchor.workflow || String(r.workflow || r.wf || '') === String(anchor.workflow)) &&
    (!anchor.scope || String(r.owner || r.scope || 'global') === String(anchor.scope)));
  if (!hit) return false;
  if (String((d && d.kind) || '') === 'Workflow' && anchor.workflow &&
      String(anchor.workflow) !== String((d && d.name) || '')) return false;
  return true;
}

/** 生产待审单一闸门：结构化探针来源（带字段证据）/ 显式 run 锚不在册 / 正文级结构化核验
 * 未过 = 不进生产清单。正文词形只做提示，不再单独隔离。 */
export function draftProdExcludeReason(d, store) {
  if (!d) return '草稿缺席';
  /* 2026-12-02：探针稿按来源词形直接排除（fieldManager/name 带 probe）——此前只有翻过正文
   * 的探针稿才进 probeDrafts，导致侧栏徽标按「有草稿」算 1、页面按「非生产」算 0 两套口径。 */
  {
    const fm = String((d && d.fieldManager) || '').toLowerCase();
    const nm = String((d && d.name) || '').toLowerCase();
    // 只认「…-probe」尾缀（cli-approve-diff-probe 这一族）；agent:probe 这类正常来源词不排除。
    if (/-probe$/.test(fm) || /-probe$/.test(nm)) return '探针来源（非生产待审）';
  }
  if (probeDrafts.has(draftKey(d))) return '正文来源核验未过';
  if (probeEvidenceOf(d)) return '来源标记非生产（' + probeEvidenceTextOf(d) + '）';
  const anchor = draftRunAnchorOf(d);
  if (anchor && !draftRunAnchorInLedger(store, anchor, d)) return '运行锚不在册';
  return '';
}

export function isProdDraft(d, store) { return !draftProdExcludeReason(d, store); }

/** 判决正文来源核验（#146 结构化）：只认 DocumentDiff 对象的 writer/fieldManager/label
 * 结构字段；正文引用「探针自述」等词做核对说明不再被隔离。入参可为对象（原件）或纯文本
 * （旧调用面——纯文本无结构字段=不隔离）。返回 {isolated, body, evidence}。 */
export function verdictBodyOf(data) {
  const text = typeof data === 'string' ? data : String((data && data.content) || '');
  const ev = (data && typeof data === 'object') ? probeEvidenceOf(data) : null;
  return { isolated: !!ev, body: ev ? '' : text, evidence: ev ? probeEvidenceTextOf(data) : '' };
}

/** run 终态词形闭合集（与 workflows.js isTerminalRun 同源——终态 run 的审批动作无意义：
 * 批准=空操作、驳回=语义混乱；状态词≠相位词，不占相位链节点）。 */
export function isTerminalRunStatus(st) {
  return ['done', 'converged', 'failed', 'canceled', 'ok', 'success'].includes(String(st || ''));
}

/** run 现势终态判据（#57 案 B）：自身状态已终态，或按 workflow/run# 在 store 现势 runs
 * 命中终态记录（审批卡快照可能滞后于引擎收口——join 现势才不挂不可能决策）。
 * 现读失败/数据缺席=保守不判终态（不误杀活体待批）。 */
export function runTerminalIn(store, ref) {
  if (!ref) return false;
  if (isTerminalRunStatus(ref.status || ref.state || '')) return true;
  const wf = String(ref.workflow || '');
  const no = String(ref.run != null ? ref.run : '');
  if (!wf || !store || typeof store.runs !== 'function') return false;
  const all = store.runs() || [];
  return all.some((x) => x && String(x.workflow || '') === wf &&
    (!no || String(x.run != null ? x.run : '') === no) &&
    isTerminalRunStatus(x.status || x.state || ''));
}

/** ApprovalNeeded 归档行→关联 run 现势终态判据（#57 案 B）：involved 首段 Workflow 锚
 * 同名 run 全部终态即出队；无锚/现势缺席=保守保留（无 run 号可辨时不误杀）。 */
export function eventRunTerminal(store, ev) {
  const m = /^Workflow\/[^/\s]+\/([^/\s]+)$/.exec(String((ev && ev.involved) || '').split(',')[0].trim());
  if (!m || !store || typeof store.runs !== 'function') return false;
  const wf = m[1];
  const peers = (store.runs() || []).filter((x) => x && String(x.workflow || '') === wf);
  return peers.length > 0 && peers.every((x) => isTerminalRunStatus(x.status || x.state || ''));
}

/** run 是否已有 ApprovalGranted 落在事件账（#146 批闸闭环：已批的同拍出队，不再挂「待审批」）。
 * 定向 run 号优先；缺席才退化为 Workflow 锚同锚匹配。现读失败/无事件=保守 false（不误出队）。 */
export function runGrantedInLedger(store, r) {
  if (!r) return false;
  const events = (store && typeof store.events === 'function') ? (store.events() || []) : [];
  const no = String(r.run != null ? r.run : '');
  const anchor = 'Workflow/' + String(r.owner || 'global') + '/' + String(r.workflow || '');
  // #168(5) 以最新判定为准：归档账新→旧（events 首=最新），取第一笔**确属本 run**的
  // 审批族事件；旧的 Granted/Rejected 被后续 ApprovalNeeded（重挂）覆盖时不再挡新审批。
  // 同锚多 run（#484/#492）时，缺 run 号的老事件不冒充本 run 判定（原锚退化误杀根因）。
  const family = ['ApprovalGranted', 'ApprovalRejected', 'ApprovalNeeded'];
  const enoOf = (e) => String((e && e.run != null) ? e.run : ((e && e.targetRun != null) ? e.targetRun : ''));
  const peers = (store && typeof store.runs === 'function') ? (store.runs() || []) : [];
  const activePeers = peers.filter((x) => x && String(x.workflow || '') === String(r.workflow || '') &&
    !isTerminalRunStatus(x.status || x.state || ''));
  for (const e of events) {
    if (!e || !family.includes(e.type)) continue;
    const eno = enoOf(e);
    if (no && eno) {
      if (eno === no) return e.type === 'ApprovalGranted';
      continue; // 别号事件——绝不冒充本 run
    }
    // 事件缺 run 号：同锚多 run 在册/账内已有别号带号事件时保守不判（不误出队）。
    if (activePeers.length > 1 || events.some((x) => x && family.includes(x.type) && enoOf(x) && enoOf(x) !== no)) continue;
    if (!!anchor && String(e.involved || '').indexOf(anchor) >= 0) return e.type === 'ApprovalGranted';
  }
  return false;
}

/** 待审区单一过滤面（#20）：审批中心清单与 welcome「待你处理」计数同读本函数——
 * 一处过滤口径，两处长度必然相等（R-ENG-9 计数=真实账目源）。四源：挂起 Workflow run
 * （suspended ∨ AwaitingApproval）∪ 待批 Proposal（status=submitted）∪ 草稿缓存（DocReview
 * 同源，已 apply/弃稿/正文不存在的死稿出队）∪ ApprovalNeeded 归档事件行。终态 run 的
 * 挂起卡/归档行 join 现势出队（#57 案 B——终态审批动作无意义，不挂「待批」）。 */
export function pendingItems(ctx) {
  const drafts = ctx.store.drafts()
    .filter((d) => d && d.kind && d.name)
    .filter((d) => !draftProdExcludeReason(d, ctx.store)) // #85 探针/误挂 run 稿不进生产待审
    .map((d) => ({ kind: 'draft', key: draftKey(d), draft: d }))
    .filter((x) => !ignored.has(x.key) && !deadDrafts.has(x.key));
  // #146：fanout/service/self-approve 等非闸挂起不是审批对象（批准事件对它们零作用），
  // 不再冒充「待审批」；已批（ApprovalGranted 在册）同拍出队，与审批账一致。
  /* 2026-12-02：执行期挂起（connectops 回执等待 / inner-agent 执行）也不是审批对象——
   * 此前只排除 fanout/service/self-approve，1097/1102/1107 这类被误记成「待你处理」，
   * 页面显示 3 条待批却一条都不可批。gate 型仍按「suspended ∨ AwaitingApproval」判（#183）。 */
  const NON_APPROVABLE_SUSPEND = ['fanout', 'service', 'self-approve', 'connectops', 'inner-agent'];
  const runs = ctx.store.runs()
    .filter((r) => r && (String(r.status || r.state || '') === 'suspended' || String(r.phase || '') === 'AwaitingApproval'))
    .filter((r) => !NON_APPROVABLE_SUSPEND.includes(String(r.suspendWhy || '')))
    .filter((r) => !runTerminalIn(ctx.store, r)) // #57 案 B：终态 run 不进待批
    .filter((r) => !runGrantedInLedger(ctx.store, r)) // #146：已批不再待审（与事件账同拍）
    .map((r) => ({ kind: 'run', key: 'run|' + String(r.workflow || '') + '#' + String(r.run != null ? r.run : ''), run: r }));
  const props = ctx.store.proposals()
    .filter((p) => p && p.name && String(p.status || 'submitted') === 'submitted')
    .map((p) => ({ kind: 'proposal', key: 'proposal|' + String(p.scope || 'global') + '|' + String(p.name), proposal: p }));
  /* #245：后端 inbox 已按 run 现态对账（终态 run 的 ApprovalNeeded 行只报 stale 不进 items）。
   * 前端归档行集直接跟这份权威行集对齐——store 的 runs 只有近期窗口，靠它判「run 是否终态」
   * 对旧 run 必然判不出来（1026/1034/1035 就是这么漏在页面上的）。inbox 不可用时退回旧判据。 */
  const inboxNow = typeof ctx.store.inbox === 'function' ? ctx.store.inbox() : null;
  /* 只在「新代后端」（带 stale 字段）上启用这份对齐：旧载荷/夹具没有 stale=保留原有判据，
   * 不让读面口径依赖 payload 里 items 是否为空这种偶然状态。 */
  const aliveEventIds = inboxNow && typeof inboxNow.stale === 'number' && Array.isArray(inboxNow.items)
    ? new Set(inboxNow.items.filter((x) => x && x.class === 'ApprovalNeeded').map((x) => String(x.eventId || '')))
    : null;
  const evs = ctx.store.events()
    .filter((e) => e && e.type === 'ApprovalNeeded' && !(ignored.has('ev|' + String(e.id ?? ''))))
    .filter((e) => !eventRunTerminal(ctx.store, e)) // #57 案 B：归档行关联 run 已终态→出队
    .filter((e) => !aliveEventIds || aliveEventIds.has(String(e.id ?? ''))) // #245：跟后端对账后的活行集对齐
    .map((e) => ({ kind: 'event', key: 'ev|' + String(e.id ?? ''), ev: e }));
  return drafts.concat(runs, props, evs);
}

/** 待审项 scope（Service 视角大屏按 scope 收窄——与清单同形，计数口径不另立）。 */
export function pendingItemScope(it) {
  if (!it) return '';
  if (it.kind === 'draft') return String(it.draft && it.draft.scope || 'global');
  if (it.kind === 'run') {
    const inv = String((it.run && (it.run.involved || it.run.route || '')) || '');
    const m = /^Workflow\/([^/\s]+)\//.exec(inv);
    return m ? m[1] : String((it.run && (it.run.scope || it.run.ownerScope)) || '') || 'global';
  }
  if (it.kind === 'proposal') return String(it.proposal && it.proposal.scope || 'global');
  if (it.kind === 'event') return String(it.ev && it.ev.scope || '');
  return '';
}

function apKeyOf(d) {
  return (d.kind + '/' + (d.scope || 'global') + '/' + d.name).replace(/[^A-Za-z0-9]/g, '_');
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
};

/** 待审项人话标题（左栏一行一待审的主文案）。 */
export function apHumanTitleOf(it) {
  if (!it) return '';
  if (it.kind === 'draft') {
    const d = it.draft || {};
    return AP_HUMAN_NAMES[d.name] || String(d.summary || '').trim() || String(d.name || '');
  }
  if (it.kind === 'run') {
    const r = it.run || {};
    const name = AP_HUMAN_NAMES[r.workflow] || String(r.workflow || tr('工作流'));
    // #168：同锚多 run（#484/#492）必须一眼分得清——标题带 run 号，脚注仍留内部锚。
    const no = r.run != null && String(r.run) !== '' ? ' #' + String(r.run) : '';
    return name + no;
  }
  if (it.kind === 'proposal') {
    const p = it.proposal || {};
    return String(p.title || '').trim() || AP_HUMAN_NAMES[p.name] || String(p.name || tr('提案'));
  }
  if (it.kind === 'event') {
    const ty = String((it.ev && it.ev.type) || '');
    return AP_HUMAN_KINDS[ty] || ty || tr('待批提醒');
  }
  return '';
}

/** 待审项次级类型徽标（人话；原始内部 kind 留作 title 提示，不占主标题位）。 */
export function apKindLabelOf(it) {
  if (!it) return '';
  let raw = '';
  if (it.kind === 'draft') raw = String((it.draft && it.draft.kind) || '');
  else if (it.kind === 'run') raw = 'Workflow';
  else if (it.kind === 'proposal') raw = 'Proposal';
  else if (it.kind === 'event') raw = String((it.ev && it.ev.type) || '');
  return AP_HUMAN_KINDS[raw] || raw || tr('待审');
}

/** 原始内部 ID（次级脚注——可核对但不冒充标题）。 */
export function apInternalIdOf(it) {
  if (!it) return '';
  if (it.kind === 'draft') {
    const d = it.draft || {};
    return String(d.kind || '') + '/' + String(d.scope || 'global') + '/' + String(d.name || '');
  }
  if (it.kind === 'run') {
    const r = it.run || {};
    const no = r.run != null && String(r.run) !== '' ? ' #' + String(r.run) : '';
    return String(r.workflow || '') + no;
  }
  if (it.kind === 'proposal') {
    const p = it.proposal || {};
    return 'Proposal/' + String(p.scope || 'global') + '/' + String(p.name || '');
  }
  if (it.kind === 'event') {
    const e = it.ev || {};
    return String(e.type || '') + (e.id != null ? ' · ' + String(e.id) : '');
  }
  return '';
}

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
  return '<button type="button" class="ap-row' + (selected ? ' active' : '') + '" data-ap-sel="' + esc(it.key) + '"' +
    (selected ? ' aria-current="true"' : '') + '>' +
    '<span class="ap-row-title">' + esc(trunc(apHumanTitleOf(it), 48)) + '</span>' +
    '<span class="ap-row-meta">' + chip(apKindLabelOf(it), 'mute') +
    (age ? '<span class="ap-row-age small faint">' + esc(age) + '</span>' : '') + '</span></button>';
}

/* ── 审批信息面（2026-11-27 三次裁决「批准啥？approve 至少要展示更新了哪些文档」）──
 * 待批行/卡不得只有裸按钮：①本 run 窗口内已更新文档（DocApplied 事件归集）②待 apply
 * 文档稿（草稿缓存——批准将落哪些文档）③闸前判断摘要（ApprovalNeeded 事件 summary=
 * agent 判定词形——LLM 整理的信息随事件词形携带；缺席=诚实注记不编造）。 */

export function runApprovalInfoOf(store, wf, scope, run, startedAt) {
  const anchor = 'Workflow/' + String(scope || 'global') + '/' + String(wf || '');
  const events = store.events() || [];
  // #168 run 一等锚优先：同锚多 run 时按 run 号精确取本 run 的 ApprovalNeeded（引擎挂起同拍
  // 自产、involved=Workflow 锚、run=<N>），缺席才退化为 Workflow 锚匹配（兼容老事件）——
  // 不再因同锚旧 run（如 #484）先入而把判断摘要错配到当前 run（#492）。
  const no = String(run == null ? '' : run);
  const ev = (no && events.find((e) => e && e.type === 'ApprovalNeeded' &&
    String(e.run != null ? e.run : '') === no)) ||
    events.find((e) => e && e.type === 'ApprovalNeeded' &&
      String(e.involved || '').indexOf(anchor) >= 0);
  const docs = events
    .filter((e) => e && e.type === 'DocApplied')
    .filter((e) => !startedAt || String(e.ts || e.at || '') >= String(startedAt))
    .slice(0, 5)
    .map((e) => String(e.involved || '').split(',')[0].trim())
    .filter(Boolean);
  const drs = (store.drafts() || [])
    .filter((d) => d && d.kind && d.name && !draftProdExcludeReason(d, store)) // #85 同生产清单口径
    .slice(0, 5)
    .map((d) => d.kind + '/' + (d.scope || 'global') + '/' + d.name);
  return { judge: ev ? String(ev.summary || '') : '', docs, drafts: drs };
}

export function runApprovalInfoHtml(info) {
  const parts = [];
  if (info.docs.length) {
    parts.push('<span class="chip ok tiny">已更新 ' + info.docs.length + ' 篇</span> <span class="mono small">' +
      esc(info.docs.map((d) => trunc(d, 30)).join('、')) + '</span>');
  }
  if (info.drafts.length) {
    parts.push('<span class="chip warn tiny">待审草稿 ' + info.drafts.length + ' 份</span> <span class="mono small">' +
      esc(info.drafts.map((d) => trunc(d, 30)).join('、')) + '</span>');
  }
  if (info.judge) {
    parts.push('<span class="small">' + esc(tr('判断：')) + esc(trunc(info.judge, 110)) + '</span>');
  }
  if (!parts.length) return '<span class="small faint">' + esc(tr('窗口内暂无文档更新（暂无待审草稿）——批准前详情请看「运行详情」。')) + '</span>';
  return parts.join(' <span class="faint">·</span> ');
}

/** 事件行→Workflow 锚（§19 R3 批闸语义：run 恢复唯一人工通路=对 Workflow 锚发
 * ApprovalGranted/ApprovalRejected——involved 首段非 Workflow 词形=无锚，按钮置灰诚实注记）。 */
function wfAnchorOf(ev) {
  const first = String((ev && ev.involved) || '').split(',')[0].trim();
  return /^Workflow\/[^/\s]+\/[^/\s]+$/.test(first) ? first : '';
}

/** V-13/V-14/F-09 定位匹配：draft 按对象键/name/apKey；run 按 workflow/run 号；proposal 按
 * name/scope；ApprovalNeeded 事件按 involved/summary/dedupKey。 */
export function matchesApprovalFocus(it, focus) {
  const f = String(focus || '').trim();
  if (!f || !it) return false;
  if (it.kind === 'draft' && it.draft) {
    const d = it.draft;
    const key = d.kind + '/' + (d.scope || 'global') + '/' + d.name;
    return apKeyOf(d) === f || key === f || String(d.name) === f;
  }
  if (it.kind === 'run' && it.run) {
    const r = it.run;
    // #168 定位词三态：纯 run 号（approvals/492——run 页 chip 通路）、Workflow 锚、锚#号复合词。
    return String(r.workflow || '') === f || ('Workflow/' + String(r.owner || 'global') + '/' + String(r.workflow || '')) === f ||
      String(r.run) === f;
  }
  if (it.kind === 'proposal' && it.proposal) {
    const p = it.proposal;
    return String(p.name) === f || ('Proposal/' + String(p.scope || 'global') + '/' + String(p.name)) === f;
  }
  if (it.kind === 'event' && it.ev) {
    const e = it.ev;
    return String(e.involved || '').includes(f) || String(e.summary || '').includes(f) || String(e.dedupKey || '').includes(f);
  }
  return false;
}

/** run 审批卡的任务/会话直达（R-UX-9 §3 + console-ui §16）：只认 run 真有的字段——
 *  agentSession（真 sessionId→#/session/:id；任务键 hint→#/task/:id）与 involved 中的
 *  Task/<scope>/<name>（经 involvedRoute 验形→#/task/scope%2Fname）。缺失=空串不渲染
 *  （绝不伪造链接）；路由与 chipGo 复用 render/chips.js 词形。 */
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

/** 单条平铺（聚合组之外、以及 focus 命中行——matched 置顶语义照旧）。 */
function singlesHtml(ctx, items, focus, selIt) {
  const grouped = new Set();
  return (items || []).map((it) => {
    const key = sameCauseKeyOf(it);
    if (grouped.has(key)) return ''; // 已进聚合组的成员不重复平铺
    grouped.add(key);
    return apRowHtml(it, it === selIt);
  }).join('');
}

/** #160 审批详情深链路径（item.key 整段编码——router 解码回原键，单参数段可分享）。 */
export function approvalDetailRouteOf(it) {
  return it && it.key ? 'approval/' + encodeURIComponent(String(it.key)) : '';
}

/** #160 卡片内详情入口（2026-12-01 用户令改形）：**标题即可点进详情**，复制=右上角纯图标
 * （不再出「详情页」chip 与「复制详情链接」文字按钮——按钮文字占位大且黑话）。
 * 本函数只保留复制图标（供 card-h 右上角插位）；标题链接由 apTitleHtml 生成。 */
export function approvalDetailLinkHtml(it) {
  const route = approvalDetailRouteOf(it);
  return route ? copyLinkBtn(route, '') : '';
}

/** 卡片标题词形：有详情路由=可点链接（点进去看详情）；无路由=纯文本（不造假链接）。 */
export function apTitleHtml(it, title) {
  const route = approvalDetailRouteOf(it);
  const t = esc(String(title || ''));
  if (!route) return '<span class="h-title">' + t + '</span>';
  return '<a class="h-title" href="#' + esc(String(route).replace(/^#!?\/?/, '')) +
    '" title="' + esc(tr('点开看详情')) + '" style="text-decoration:none;color:inherit;cursor:pointer">' + t + '</a>';
}

/** 右栏判读面板（#121）：人话标题 + 次级徽章/内部 ID 脚注 + 判据（diff/判决/证据）
 * + 操作区。只有当前判读对象（selected）持主按钮，其余动作一律 ghost/secondary。
 * #160：同一卡片渲染函数供审批详情屏复用——卡片语义两处同源，只有版面不同。 */
export function itemHtml(ctx, it, idx, focused = false, selected = true) {
  const approveCls = selected ? 'btn btn-primary sm' : 'btn btn-secondary sm';
  const hl = focused ? ' data-ap-focused="1" style="outline:2px solid var(--accent)"' : '';
  const subId = (extra = '') => '<div class="small faint mono" style="margin-top:4px">' +
    esc(apInternalIdOf(it)) + extra + '</div>';
  if (it.kind === 'run') {
    // F-09 ①：挂起 Workflow run 行（总览审批区同源——批准/驳回=对 Workflow 锚发布
    // ApprovalGranted/ApprovalRejected；锚词形与 §19 R3 批闸语义同源）。
    // 审批信息面（三次裁决）：批准前展示已更新文档/待批稿/闸前判断摘要——不再裸按钮。
    const r = it.run;
    const a0 = verdictAnchorOf(r);
    const anchor = 'Workflow/' + String(r.owner || 'global') + '/' + String(r.workflow || '');
    const no = String(r.run != null ? r.run : '');
    // #57 案 B 兜底：终态 run 的审批动作无意义——即使被外部直调渲染也置灰无按钮，
    // 不挂「待批」（pendingItems 已先出队，此处防绕过）。
    if (runTerminalIn(ctx.store, r)) {
      return '<div class="card ap-item" style="opacity:.55"' + hl + '><div class="card-h">' +
        apTitleHtml(it, apHumanTitleOf(it)) +
        '<span class="h-right">' + chip(tr('已失效（run 终态）'), 'mute') + ' ' + approvalDetailLinkHtml(it) + '</span></div>' +
        '<div class="card-b">' + subId() +
        '<div class="small faint">' + esc(tr('关联 run 已终态（converged/failed）——审批动作无意义，卡片不再挂待批。')) + '</div>' +
        '<div class="dh-actions" style="margin-top:10px">' +
        chipGo(tr('运行详情 ') + anchor, 'wf/' + encodeURIComponent(String(r.workflow || '')) + (no ? '/r/' + encodeURIComponent(no) : ''), 'mute', true, tr('运行详情')) +
        copyLinkBtn('wf/' + encodeURIComponent(String(r.workflow || '')) + (no ? '/r/' + encodeURIComponent(no) : '')) +
        '</div></div></div>';
    }
    const info = runApprovalInfoHtml(runApprovalInfoOf(ctx.store, String(r.workflow || ''), String(r.owner || 'global'), no, String(r.startedAt || '')));
    const decided = no && runGrantedInLedger(ctx.store, r); // #168(4) 已批 run 不重复发（按钮置灰）
    return '<div class="card ap-item"' + hl + '><div class="card-h">' +
      apTitleHtml(it, apHumanTitleOf(it)) +
      '<span class="h-right">' + chip(apKindLabelOf(it), 'mute') + ' ' + chip(String(r.phase || 'AwaitingApproval'), 'warn') + ' ' + approvalDetailLinkHtml(it) + '</span></div>' +
      '<div class="card-b">' + subId() +
      '<div class="small">' + esc(trunc(String(r.involved || r.route || tr('工作流闸锚挂起——等待审批信号')), 160)) + '</div>' +
      '<div class="small" style="margin-top:8px;border-top:1px dashed var(--border);padding-top:8px">' + info + '</div>' +
      '<div data-apverdict="' + esc(apVerdictKeyOf(r, a0)) +
      '"><div class="small faint" style="margin-top:8px">' + esc(tr('判决文档（ops_core_inner_agent）现读中…')) + '</div></div>' +
      '<div style="margin-top:8px;display:flex;gap:6px;flex-wrap:wrap">' +
      chipGo(tr('锚 ') + anchor, 'wf/' + encodeURIComponent(String(r.workflow || '')) + (no ? '/r/' + encodeURIComponent(no) : ''), 'acc', true, tr('运行详情——批闸锚')) +
      runLinkChipsHtml(r) +
      copyLinkBtn('wf/' + encodeURIComponent(String(r.workflow || '')) + (no ? '/r/' + encodeURIComponent(no) : '')) +
      '</div>' +
      '<div class="dh-actions" style="margin-top:10px">' +
      (decided
        ? '<button class="btn btn-secondary sm" disabled title="' + esc(tr('已批准（ApprovalGranted 在账）——不重复发布')) + '">' + esc(tr('已批准')) + '</button>'
        : '<button class="' + approveCls + '" data-ap-grant="' + esc(it.key) + '" data-ap-anchor="' + esc(anchor) + '" data-ap-run="' + esc(no) + '">' + esc(tr('批准继续')) + '</button>') + ' ' +
      '<button class="btn btn-ghost btn-danger sm" data-ap-reject="' + esc(it.key) + '" data-ap-anchor="' + esc(anchor) + '" data-ap-run="' + esc(no) + '">' + esc(tr('驳回终止')) + '</button>' +
      '</div></div></div>';
  }
  if (it.kind === 'proposal') {
    // F-09 ②：待批 Proposal 行（批闸锚=Proposal/<scope>/<name>——批准/驳回=Apply
    // console:approve|console:reject 判定串通路（apiserver 落 approval_log+随行发布
    // ApprovalGranted/Rejected——ApprovalNeeded 按钮置灰死路收口）。
    const p = it.proposal;
    const anchor = 'Proposal/' + String(p.scope || 'global') + '/' + String(p.name);
    return '<div class="card ap-item"' + hl + '><div class="card-h">' +
      apTitleHtml(it, apHumanTitleOf(it)) +
      '<span class="h-right">' + chip(apKindLabelOf(it), 'mute') + ' ' + chip(String(p.status || 'submitted'), 'warn') + ' ' + approvalDetailLinkHtml(it) + '</span></div>' +
      '<div class="card-b">' + subId() +
      '<div class="small">' + esc(trunc(String(p.summary || ''), 200) || tr('（summary 缺席——详情见对象工作台）')) + '</div>' +
      '<div style="margin-top:8px;display:flex;gap:6px;flex-wrap:wrap">' +
      chipGo(tr('锚 ') + anchor, 'obj/Proposal/' + encodeURIComponent(String(p.scope || 'global')) + '/' + encodeURIComponent(String(p.name)), 'mute', true, tr('对象工作台')) +
      (p && p.name ? copyLinkBtn('prop/' + encodeURIComponent(String(p.name))) : '') +
      '</div>' +
      '<div class="dh-actions" style="margin-top:10px">' +
      '<button class="' + approveCls + '" data-ap-prop="' + esc(it.key) + '" data-ap-prop-anchor="' + esc(anchor) + '" data-ap-prop-decision="approve">' + esc(tr('批准（= Apply）')) + '</button> ' +
      '<button class="btn btn-ghost btn-danger sm" data-ap-prop="' + esc(it.key) + '" data-ap-prop-anchor="' + esc(anchor) + '" data-ap-prop-decision="reject">' + esc(tr('驳回')) + '</button>' +
      '</div></div></div>';
  }
  if (it.kind === 'event') {
    const e = it.ev;
    const involved = String(e.involved || '');
    const anchor = wfAnchorOf(e);
    const wfName = anchor ? String(anchor.split('/')[2] || '') : '';
    const route = involvedRoute(involved.split(',')[0] || '');
    const gateBtns = anchor
      ? '<button class="' + approveCls + '" data-ap-grant="' + esc(it.key) + '" data-ap-ev="' + esc(String(e.id == null ? '' : e.id)) + '" data-ap-anchor="' + esc(anchor) + '">' + esc(tr('批准继续')) + '</button> ' +
        '<button class="btn btn-ghost btn-danger sm" data-ap-reject="' + esc(it.key) + '" data-ap-ev="' + esc(String(e.id == null ? '' : e.id)) + '" data-ap-anchor="' + esc(anchor) + '">' + esc(tr('驳回终止')) + '</button> '
      : '<button class="btn btn-secondary sm" disabled title="' + esc(tr('事件未携带 Workflow 锚')) + '">' + esc(tr('批准继续')) + '</button> ' +
        '<button class="btn btn-ghost btn-danger sm" disabled title="' + esc(tr('事件未携带 Workflow 锚')) + '">' + esc(tr('驳回终止')) + '</button> ';
    return '<div class="card ap-item"' + hl + '><div class="card-h">' + apTitleHtml(it, apHumanTitleOf(it)) +
      '<span class="h-right">' + chip(apKindLabelOf(it), 'mute') + ' ' + chip(String(e.level || 'warn'), 'warn') + ' ' + approvalDetailLinkHtml(it) + '</span></div>' +
      '<div class="card-b">' + subId() +
      '<div class="small">' + esc(trunc(String(e.summary || e.involved || ''), 160)) + '</div>' +
      '<div style="margin-top:8px;display:flex;gap:6px;flex-wrap:wrap">' +
      (route ? chipGo(involved.split(',')[0], route, 'mute', true, tr('去对象工作台')) : chip(involved || '—', 'mute')) +
      (wfName ? chipGo(tr('锚 ') + anchor, 'wf/' + encodeURIComponent(wfName), 'acc', true, tr('Workflow 详情——批闸锚')) : '') +
      '</div>' +
      '<div class="dh-actions" style="margin-top:10px">' + gateBtns +
      '<button class="btn btn-ghost sm" data-ap-ignore="' + esc(it.key) + '">' + esc(tr('忽略')) + '</button></div></div></div>';
  }
  const d = it.draft;
  const scope = d.scope || 'global';
  return '<div class="card ap-item" data-ap-item="' + esc(apKeyOf(d)) + '"' + hl + '>' +
    '<div class="card-h">' + apTitleHtml(it, apHumanTitleOf(it)) +
    '<span class="h-right">' + chip(apKindLabelOf(it), 'mute') + ' ' + kindBadge(d.kind) + ' ' + chip(tr('草稿: ') + (d.fieldManager || '—'), 'mute') + ' ' + approvalDetailLinkHtml(it) + '</span></div>' +
    '<div class="card-b">' +
    '<div class="small faint mono"><span class="lk" data-go="' + esc(docRoute(d.kind, scope, d.name)) + '">' +
    esc(apInternalIdOf(it)) + '</span></div>' +
    '<div data-apdiff="' + esc(apKeyOf(d)) + tr('"><div class="small faint">diff 现读中…</div></div>') +
    '<div class="dh-actions" style="margin-top:10px">' +
    '<button class="' + approveCls + '" data-ap-approve="' + esc(apKeyOf(d)) + tr('">批准（= Apply）</button> ') +
    '<button class="btn btn-ghost sm" data-ap-ignore="' + esc(it.key) + tr('">忽略</button> ') +
    '<button class="btn btn-secondary sm" data-go="' + esc(docRoute(d.kind, scope, d.name)) + tr('">编辑器</button>') +
    '</div></div></div>';
}

/** 页面计数即时回填（死稿出队/本地忽略后——数字与清单同步，无残留旧值）。 */
export function refreshPendingCount(ctx) {
  const el = document.querySelector('[data-ap-count]');
  if (!el) return;
  el.innerHTML = esc(tr('待你处理')) + ' <b>' + pendingItems(ctx).length + '</b> ' + esc(tr('件（与总览收件箱同源）'));
}

/** 草稿正文 404（=草稿不存在）判据：只认 404 或后端 ErrNoDraft 词形——网络/5xx 不冒充死稿。 */
export function isDeadDraftResult(r) {
  return !!r && !r.ok && (Number(r.status) === 404 || String(r.error || '').includes('草稿不存在'));
}

/** Proposal spec.status 机械翻转（与后端 proposal.FlipStatus 同形——行锚定缩进+status:+词，
 * 不碰散文/注释；零命中=null 诚实失败，不编造判定词形）。 */
export function flipProposalStatus(content, from, to) {
  if (!content || from === to) return null;
  const reEsc = (s) => String(s).replace(/[.*+?^${}()|[\]\\]/g, '\\$&');
  const re = new RegExp('^([ \\t]+status:[ \\t]*)' + reEsc(from) + '([ \\t]*)$', 'm');
  const out = String(content).replace(re, (m, a, b) => a + to + b);
  return out === content ? null : out;
}

/** 案 A 降级（#57）：fromDraft 草稿缺席→对象现势直写——GET 现读 content+rv，机械翻转
 * spec.status，带 console:approve|reject 直写 apply（本例人工通路）。现读失败/形态漂移
 * =诚实失败，不盲写、不冒充成功。 */
export async function applyDecisionDirect(ctx, target, decision) {
  const fm = decision === 'approve' ? 'console:approve' : 'console:reject';
  const scope = String((target && target.scope) || 'global');
  const name = String((target && target.name) || '');
  const kind = String((target && target.kind) || 'Proposal');
  const cur = await ctx.api.object(kind, scope, name);
  if (!cur || !cur.ok || !cur.data) {
    return { ok: false, status: cur && cur.status,
      error: tr('对象现势暂不可读（') + String((cur && (cur.error || cur.status)) || tr('网络')) + tr('）——无法降级判定') };
  }
  const data = cur.data;
  const content = String(data.content || '');
  const rv = Number(data.resourceVersion != null ? data.resourceVersion : (data.rv != null ? data.rv : 0)) || 0;
  const flipped = flipProposalStatus(content, 'submitted', decision === 'approve' ? 'approved' : 'rejected');
  if (flipped == null) {
    return { ok: false, error: tr('对象现值 spec.status 非 submitted（或形态漂移）——拒绝盲写') };
  }
  return ctx.api.apply({
    kind, scope, name, content: flipped, resourceVersion: rv,
    fieldManager: fm, reasonRef: 'console:' + decision + ':' + name + ':fallback',
  });
}

/** 判定死路同错计数（#57——不静默 toast 完事）：同锚同错第 3 次（超 2 次）自动转
 * NeedsHuman 事件上报（involved=判定锚、dedupKey 同错防风暴）；发布失败不冒充成功，
 * 下一拍同错再试。成功即清计数——不跨成功累计。返回 true=已触发/已上报。 */
export function noteDecisionDeadEnd(ctx, anchor, errText) {
  const a = String(anchor || 'unknown');
  const err = String(errText || 'unknown');
  const k = a + '|' + err;
  const n = (deadEndCounts.get(k) || 0) + 1;
  deadEndCounts.set(k, n);
  if (n <= 2) return false;
  if (needsHumanReported.has(k)) return true;
  needsHumanReported.add(k); // 同步置位=同错不重复风暴（发布失败回退，下一拍再试）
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
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const [draftR, faceR] = await Promise.all([
    ctx.api.draft(d.kind, d.name, d.scope || 'global'),
    ctx.api.object(d.kind, d.scope || 'global', d.name),
  ]);
  if ((typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
  const rerender = onGone || (() => apRerender(ctx));
  if (isDeadDraftResult(draftR)) {
    dequeueDeadDraft(d);
    rerender(); // 出队即整屏重绘：左栏行+右栏判读+计数同步减一（详情屏传自己的收口号）
    return;
  }
  const dr = draftR.data && typeof draftR.data === 'object' ? draftR.data : {};
  const working = String(dr.content || '');
  // #85 正文级来源核验（#146 结构化）：快照层无标记、GET 现读才暴露的 writer/fieldManager/
  // label 探针来源字段现读即出队；正文词形只做提示，不再凭「探针自述」字样把真稿出队。
  if (draftR.ok && probeEvidenceOf({ ...d, ...dr })) {
    probeDrafts.add(draftKey(d));
    rerender(); // 正文级核验未过即整屏重绘（清单+判读+计数同出队；详情屏传自己的收口号）
    return;
  }
  const box = root.querySelector('[data-apdiff="' + apKeyOf(d) + '"]');
  if (!box) return;
  if (!draftR.ok) {
    box.innerHTML = tr('<div class="small faint">正文暂不可读（') + esc(String(draftR.error || draftR.status)) + tr('）——重进即恢复。</div>');
    hydrateVerdict(ctx, d, root); // 判决文档独立注水（稿消费后 diff 缺席——判决恰是此时最有用）
    return;
  }
  let base = tr('（对象尚未保存——批准即创建）');
  let baseNote = tr('基准=r?');
  if (faceR.ok) {
    const data = faceR.data && typeof faceR.data === 'object' ? faceR.data : {};
    base = data.content != null ? String(data.content) : '';
    baseNote = tr('基准=r') + (dr.baseResourceVersion != null ? dr.baseResourceVersion : (data.resourceVersion != null ? data.resourceVersion : '?'));
  } else if (faceR.status !== 404) {
    base = tr('（当前值暂不可读：') + String(faceR.error || faceR.status) + '）';
  }
  const stats = diffStats(diffLines(base, working));
  box.innerHTML = renderDiff(diffLines(base, working), 26) +
    '<div class="small faint" style="margin-top:4px">' + esc(baseNote) + tr(' · 草稿 ') + working.length + tr('B vs 已保存值 ') + base.length + tr('B（现读，不缓存） · ') +
    '<span class="chip ok tiny">+' + stats.add + '</span> <span class="chip esc tiny">-' + stats.del + '</span></div>' +
    '<div data-apverdict="' + esc(apKeyOf(d)) + '"><div class="small faint">' + esc(tr('判决文档（ops_core_inner_agent）现读中…')) + '</div></div>';
  hydrateVerdict(ctx, d, root);
}

/** 判决文档注水（2026-11-28 用户裁定 ops_core_inner_agent：审批裁定走小内置 agent 整理
 * DocumentDiff 生成 Diff 文档——引擎人审挂起即生成）。名字解析：d.run 携带=per-run 名
 * docdiff-<kind>-<name>-run<N> 优先（每次挂起各自一份——幂等域=run），旧名不带 run 后缀
 * 回退（历史档）；在册=渲染判决正文；全缺席=诚实词形（生成中/未生成，不编造）。 */
export function verdictDocNames(d) {
  const base = 'docdiff-' + String(d.kind + '-' + d.name).toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '');
  return (d.run != null && d.run !== '' && Number(d.run) > 0 ? [base + '-run' + Number(d.run), base] : [base]);
}

/** 判决锚=run.Involved（后端 Generator.OnApprovalSuspended 消费的权威键——勿用卡头 r.workflow：
 * 编排器 core-workflow ≠ 挂起对象 gh-issue-trigger，用错=判决名必然 404）。involved 形
 * `Workflow/global/gh-issue-trigger`（可带后续逗号段），解析三段对象键；非 Workflow 词形
 * 回退卡头 r.workflow（防御——不冒充）。 */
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
        vbox.innerHTML = '<div style="margin-top:8px">' + chip(tr('已隔离'), 'mute') +
          ' <span class="small faint mono">' + esc(checked.evidence || tr('来源结构字段非生产')) + '</span></div>';
        return;
      }
      const raw = checked.body;
      const vm = raw.match(/verdict:\s*\|\n([\s\S]*?)(?:\n  [a-zA-Z]|\n\w|$)/);
      const cm = raw.match(/changed:\s*"?([^"\n]+)"?/);
      const verdict = vm ? vm[1].trim() : raw;
      // #146：正文词形只做加分提示——真实判决引用「探针自述」做核对说明照常上屏。
      const bodyHint = probeHintOf(hit.data);
      vbox.innerHTML = '<div class="card" style="border:1px solid var(--ds-accent);margin-top:8px"><div class="card-h"><span class="h-title">' +
        esc(tr('Diff 判决 · ops_core_inner_agent')) + '</span><span class="h-right">' + esc(cm ? cm[1] : '') + '</span></div>' +
        '<div class="card-b"><div class="small" style="white-space:pre-wrap">' + esc(verdict) + '</div>' +
        '<div class="small faint" style="margin-top:6px">' + esc(tr('对象 DocumentDiff/global/')) + esc(hit.name) +
        (bodyHint ? ' <span class="chip tiny mute" title="' + esc(tr('正文含探针类表述——仅提示，来源结构字段为生产，判决照常显示')) + '">' +
          esc(tr('正文表述提示：') + bodyHint) + '</span>' : '') + '</div></div></div>';
    } else {
      vbox.innerHTML = '<div class="small faint" style="margin-top:8px">' + esc(tr('判决文档尚未生成（DocumentDiff/global/')) + esc(candidates.join('、')) +
        esc(tr(' 缺席——引擎人审挂起即自动生成；缺席=未到生成窗口，不编造')) + '</div>';
    }
  } catch (e) { /* 判决注水失败不挡 diff 主面 */ }
}

/** #160 判据注水单点（审批中心右栏与审批详情整页同一入口——diff/判决文档同源）。
 * onGone=详情屏的失效注记回呼（不重绘双栏）；审批中心沿用默认整屏重绘。 */
export function hydrateApprovalDetail(ctx, it, root = document, onGone = null) {
  if (!it || !root) return;
  if (it.kind === 'draft') { hydrateDiff(ctx, it.draft, root, onGone); return; }
  if (it.kind === 'run') {
    const a = verdictAnchorOf(it.run);
    hydrateVerdict(ctx, {
      kind: a.kind, scope: a.scope, name: a.name, run: it.run.run,
      apVerdictKey: apVerdictKeyOf(it.run, a),
    }, root);
  }
}

/** 批准（两步：dry-run 预检 → 人确认 → fromDraft 落库，fieldManager=console:approve）。 */
async function approve(ctx, d, btn) {
  const anchor = String(d.kind) + '/' + String(d.scope || 'global') + '/' + String(d.name);
  btn.disabled = true;
  btn.textContent = tr('预检中…');
  const dry = await ctx.api.apply({
    kind: d.kind, scope: d.scope || 'global', name: d.name, fromDraft: true, dryRun: true,
    fieldManager: 'console:approve', reasonRef: 'console:approve-dry',
  });
  btn.disabled = false;
  btn.textContent = tr('批准（= Apply）');
  if (!dry.ok) {
    noteDecisionDeadEnd(ctx, anchor, String(dry.error || dry.status)); // #57 死路超 2 次上报
    toast(esc(tr('dry-run 预检未过（') + String(dry.error || dry.status) + tr('）——未作任何更改，草稿已保留。')), 'error');
    return;
  }
  const cur = dry.data && dry.data.rv != null ? Number(dry.data.rv) : null;
  const expect = d.baseResourceVersion != null ? Number(d.baseResourceVersion) : null;
  const lockNote = cur != null && expect != null ? (cur === expect ? tr('版本对齐 r') + cur : tr('版本已变化（现 r') + cur + tr(' vs 编辑基线 r') + expect + tr('——保存前请先刷新）')) : '';
  const approved = await confirmModal({
    title: tr('批准（= Apply）'),
    body: esc(tr('确认批准（Apply）') + d.kind + '/' + d.name + tr('？dry-run 已过（rv=') + String(cur) + '）' + (lockNote ? '；' + lockNote : '') + '。'),
    confirmText: tr('批准'),
  });
  if (!approved) return;
  btn.disabled = true;
  btn.textContent = tr('保存中…');
  const r = await ctx.api.apply({
    kind: d.kind, scope: d.scope || 'global', name: d.name, fromDraft: true,
    fieldManager: 'console:approve', reasonRef: 'console:approve',
  });
  btn.disabled = false;
  btn.textContent = tr('批准（= Apply）');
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
  ctx.api.snapshot().then((s) => { if (s.ok) ctx.store.init(s.data); apRerender(ctx); });
}

/** 批闸事件发布（§19 R3——run 在 AwaitingApproval 闸锚挂起后恢复的唯一人工通路：
 * 发布 ApprovalGranted（run 沿声明相位序列续行）/ ApprovalRejected（run 终态 Failed）。
 * involved=事件携带的 Workflow 锚；dedupKey=console-<eventId>；失败=显式 toast 不装成功
 * （2026-11-28 弹窗裁决——style.md §3.3）。 */
/** rejectWithEdit 驳回前编辑具体内容（2026-12-02 用户令「拒绝前端要可以编辑具体内容」）：
 * 摊开被批对象正文为可编辑 textarea——可「存草稿并驳回」（改动落草稿，后续仍能 Apply）或
 * 原样驳回。自建 DeepSeek 风格弹窗（.chat-modal 族，与 confirmModal 同源 token），
 * 返回 'cancel' | 'reject' | 'save'。anchor 词形=Kind/scope/name。 */
async function rejectWithEdit(ctx, anchor, runNo) {
  const parts = String(anchor || '').split('/');
  if (parts.length < 3) return 'reject'; // 锚不完整=没有可编辑对象，交回原驳回路径
  const [kind, scope, name] = parts;
  let content = '';
  try {
    const r = await ctx.api.object(kind, scope, name);
    if (r && r.ok && r.data) content = String(r.data.content || '');
  } catch { /* 读失败=只给原样驳回 */ }
  return new Promise((resolve) => {
    const modal = document.createElement('div');
    modal.className = 'chat-modal';
    modal.setAttribute('data-cc-modal', '1');
    modal.innerHTML = '<div class="chat-modal-mask" data-rje-mask></div>' +
      '<div class="chat-modal-panel" style="width:680px;max-width:calc(100vw - 48px)">' +
      '<div class="chat-modal-head"><div class="chat-modal-title">' + esc(tr('驳回前编辑内容')) + '</div></div>' +
      '<div class="chat-modal-body" style="max-height:70vh;overflow:auto">' +
      '<div class="small faint" style="margin-bottom:6px">' + esc(tr('被批对象：')) +
      '<b class="mono">' + esc(kind + '/' + scope + '/' + name) + '</b>' +
      (runNo ? ' · run <b class="mono">' + esc(String(runNo)) + '</b>' : '') + '</div>' +
      (content
        ? '<textarea data-rje-text style="width:100%;min-height:300px;font-family:ui-monospace,SFMono-Regular,Menlo,monospace;font-size:12px;line-height:1.5"></textarea>'
        : '<div class="small" style="color:var(--warn)">' + esc(tr('对象正文读取失败（或为空）——只能原样驳回。')) + '</div>') +
      '</div>' +
      '<div style="display:flex;justify-content:flex-end;gap:8px;padding:12px 16px 16px">' +
      '<button type="button" class="btn btn-secondary sm" data-rje="cancel">' + esc(tr('取消')) + '</button>' +
      '<button type="button" class="btn btn-ghost btn-danger sm" data-rje="reject">' + esc(tr('原样驳回')) + '</button>' +
      (content ? '<button type="button" class="btn btn-ghost btn-danger sm" data-rje="save">' + esc(tr('存草稿并驳回')) + '</button>' : '') +
      '</div></div>';
    const host = (typeof document !== 'undefined' && document.querySelector('.cc-app')) || document.body;
    const done = (v) => { modal.remove(); document.removeEventListener('keydown', onKey, true); resolve(v); };
    const onKey = (e) => { if (e.key === 'Escape') done('cancel'); };
    document.addEventListener('keydown', onKey, true);
    modal.querySelector('[data-rje-mask]').addEventListener('click', () => done('cancel'));
    modal.querySelectorAll('[data-rje]').forEach((b) => b.addEventListener('click', () => done(b.getAttribute('data-rje'))));
    const ta = modal.querySelector('[data-rje-text]');
    if (ta) ta.value = content; // 用 value 注入避免 HTML 转义丢失原文
    host.appendChild(modal);
  });
}

async function pubGateDecision(ctx, btn, grant) {
  const anchor = btn.getAttribute('data-ap-anchor') || '';
  const key = btn.getAttribute(grant ? 'data-ap-grant' : 'data-ap-reject') || '';
  const evId = btn.getAttribute('data-ap-ev') || '';
  if (!anchor || !key) return;
  if (!grant) {
    // 用户令（2026-12-02）：拒绝前可编辑具体内容——编辑面里选「原样驳回」= 直接走下面的
    // 发布逻辑；选「存草稿并驳回」= 先落草稿再发布。
    const pick = await rejectWithEdit(ctx, anchor, Number(btn.getAttribute('data-ap-run') || 0) || 0);
    if (pick === 'cancel') return;
    if (pick === 'save') {
      const ta = document.querySelector('[data-rje-text]');
      const parts = String(anchor || '').split('/');
      const sr = await ctx.api.saveDraft({
        kind: parts[0], scope: parts[1], name: parts[2],
        content: ta ? String(ta.value || '') : '',
        fieldManager: 'console:approve', summary: tr('驳回前人工编辑'),
      });
      if (!sr || !sr.ok) {
        toast(esc(tr('草稿保存失败（') + String((sr && (sr.error || sr.status)) || '?') + tr('）——已取消驳回。')), 'error');
        return;
      }
      toast(esc(tr('已存草稿（可稍后 Apply）——继续驳回该 run。')), 'accent');
    }
  }
  const confirmed = await confirmModal({
    title: grant ? tr('批准继续') : tr('驳回终止'),
    body: esc(grant
      ? tr('确认批准继续？')
      : tr('确认驳回终止？')) + ' <b class="mono">' + esc(anchor) + '</b>' +
      esc(grant
        ? tr('：发布 ApprovalGranted 后 run 沿声明相位序列续行。')
        : tr('：发布 ApprovalRejected 后 run 将进入终态 Failed（不可恢复）。')),
    confirmText: grant ? tr('批准') : tr('驳回'),
    danger: !grant,
  });
  if (!confirmed) return;
  const runNo = Number(btn.getAttribute('data-ap-run') || 0) || 0;
  // #168(4) 二次复核：已批准/已终态的 run 不再重复发事件（按钮禁用只是首层防御，
  // 快照滞后/外部直调仍被本闸拦住；重挂后最新判定=ApprovalNeeded 则放行新一轮）。
  if (runNo > 0) {
    const rr = ((ctx.store && typeof ctx.store.runs === 'function') ? (ctx.store.runs() || []) : [])
      .find((x) => x && String(x.run) === String(runNo));
    if (rr && (runGrantedInLedger(ctx.store, rr) || runTerminalIn(ctx.store, rr))) {
      toast(esc(tr('这条运行已处理（已批准或已终态）——不重复发布。')), 'accent');
      return;
    }
  }
  btn.disabled = true;
  btn.textContent = tr('发布中…');
  const payload = { type: grant ? 'ApprovalGranted' : 'ApprovalRejected', involved: anchor, ...(runNo > 0 ? { run: runNo } : {}) };
  if (evId) payload.dedupKey = 'console-' + evId;
  // #168(4) 重复 approve 幂等：run 卡以 run 号+判定词为稳定键（已 granted/rejected 同窗口
  // 不重复发）；无 run 锚的行（proposal/草稿）仍用会话内唯一键，不冒充幂等。
  else if (runNo > 0) payload.dedupKey = 'console-' + (grant ? 'grant' : 'reject') + '-run' + runNo;
  else payload.dedupKey = 'console-appr-' + key + '-' + Date.now(); // 无事件/run 锚——会话内唯一 dedup 键（不冒充幂等）
  const r = await ctx.api.eventPub(payload);
  if (!r.ok) {
    btn.disabled = false;
    btn.textContent = grant ? tr('批准继续') : tr('驳回终止');
    toast(esc(tr('事件发布失败（') + String(r.error || r.status) + tr('）——run 仍挂原相位，未装成功。')), 'error');
    return;
  }
  ignored.add(key);
  const card = btn.closest('.ap-item');
  if (card) card.remove();
  ctx.api.snapshot().then((s) => { if (s.ok) ctx.store.init(s.data); apRerender(ctx); });
}

/** Proposal 判定动作（F-09 ②批闸闭环——批准/驳回=Apply 判定通路：
 * fieldManager=console:approve|console:reject（apiserver 落 approval_log + 随行发布
 * ApprovalGranted/Rejected——与草稿批准同一条 Apply 链零旁路；失败=alert 显式不装成功）。
 * #57 案 A：fromDraft 草稿缺席=通路选型死路（判定不该以草稿缓存为前置）——自动降级为
 * 对象现势直写（content 全文+rv+翻转 spec.status，本例人工通路同款）。 */
async function proposalDecision(ctx, p, decision, btn) {
  const isApprove = decision === 'approve';
  const fm = isApprove ? 'console:approve' : 'console:reject';
  const key = 'proposal|' + String(p.scope || 'global') + '|' + String(p.name || '');
  const anchor = 'Proposal/' + String(p.scope || 'global') + '/' + String(p.name || '');
  const confirmed = await confirmModal({
    title: isApprove ? tr('批准提案') : tr('驳回提案'),
    body: esc((isApprove ? tr('确认批准提案（Apply console:approve）') : tr('确认驳回提案（Apply console:reject）')) +
      ' ' + String(p.name) + '？'),
    confirmText: isApprove ? tr('批准') : tr('驳回'),
    danger: !isApprove,
  });
  if (!confirmed) return;
  btn.disabled = true;
  btn.textContent = tr('判定中…');
  const target = { kind: 'Proposal', scope: p.scope || 'global', name: p.name };
  let r = await ctx.api.apply({
    ...target, fromDraft: true,
    fieldManager: fm, reasonRef: 'console:' + decision + ':' + String(p.name || ''),
  });
  // 草稿缺席降级：fromDraft 失败且词形含「草稿不存在」→现势直写（不依赖草稿缓存）。
  if ((!r || !r.ok) && isDeadDraftResult(r)) {
    toast(esc(tr('草稿缺席——转对象现势直写判定（不依赖草稿缓存）。')), 'accent');
    r = await applyDecisionDirect(ctx, target, decision);
  }
  btn.disabled = false;
  btn.textContent = isApprove ? tr('批准（= Apply）') : tr('驳回');
  if (!r || !r.ok) {
    const err = String((r && (r.error || r.status)) || tr('网络'));
    noteDecisionDeadEnd(ctx, anchor, err); // #57：同错超 2 次转 NeedsHuman（不静默 toast）
    toast(esc(tr('提案判定失败（') + err + tr('）——提案状态未翻转，可重试。')), 'error');
    return;
  }
  clearDecisionDeadEnd(anchor); // 判定落账即清同错计数
  ignored.add(key);
  const card = btn.closest('.ap-item');
  if (card) card.remove();
  ctx.api.snapshot().then((s) => { if (s.ok) ctx.store.init(s.data); apRerender(ctx); });
}

/* ---------- #180 已决记录：过滤/翻页/只读详情 纯逻辑（node 直测） ---------- */

/** 已决记录页大小（翻页窗口）。 */
export const LEDGER_PAGE_SIZE = 20;

/** 状态过滤词形集合（闭合集；''=全部）。 */
export function ledgerDecisions() { return ['', 'granted', 'rejected']; }

/** 过滤词形归一（闭合集外回落 ''=全部——不发明第四态）。 */
export function ledgerDecisionOf(v) {
  const s = String(v == null ? '' : v);
  return ledgerDecisions().includes(s) ? s : '';
}

/** 行集过滤（decision 词形见 ledgerDecisionOf；ts 降序假设由服务端保证——本面不再排序）。 */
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
export function ledgerDetailFields(x) {
  const r = (x && typeof x === 'object') ? x : {};
  return [
    ['判定流水', r.approvalId || '—'],
    ['时刻', String(r.ts || '').replace('T', ' ').slice(0, 19) || '—'],
    ['对象', r.obj || '—'],
    ['判定', r.decision || '—'],
    ['判定主体', r.judgedBy || 'anonymous'],
    ['fieldManager', r.fieldManager || '—'],
    ['rv', r.rv ? 'r' + r.rv : '—'],
    ['reasonRef', r.reasonRef || '—'],
  ];
}

/** 已决记录（现读不缓存；缺席=诚实降级）。#180：状态过滤 chips+统计 / 翻页 / 行点击
 * 只读详情展开（账面全字段，无审批按钮——判定已决不重开）。视图态（过滤词形/页码/展开键）
 * 挂容器 data-* 属性——重绘不丢态、深链无关。 */
let ledgerView = { decision: '', page: 0, open: '' };

async function hydrateLedger(ctx) {
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const slot = document.querySelector('[data-ap-ledger]');
  if (!slot) return;
  const DECISIONS = ledgerDecisions();
  const labelOf = { '': tr('全部'), granted: tr('批准'), rejected: tr('驳回') };
  const size = LEDGER_PAGE_SIZE;
  const r = await ctx.api.approvals(500, { decision: ledgerView.decision, offset: 0 });
  if (!el__isConnected(slot) || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
  if (!r.ok) {
    slot.innerHTML = tr('<div class="small faint">审批记录暂不可读（') + esc(String(r.error || r.status)) + tr('）。</div>');
    return;
  }
  const all = (r.data && Array.isArray(r.data.approvals)) ? r.data.approvals : [];
  const stats = ledgerStatsOf(r.data && r.data.stats, all, ledgerView.decision);
  const rows = ledgerFilterRows(all, ledgerView.decision);
  const pages = ledgerPageCount(rows, size);
  if (ledgerView.page >= pages) ledgerView.page = pages - 1;
  const pageRows = ledgerPageRows(rows, ledgerView.page, size);
  if (!all.length) {
    slot.innerHTML = tr('<div class="small faint">暂无已决记录（批准/驳回后此处显示）。</div>');
    return;
  }
  const chips = DECISIONS.map((d) => {
    const cnt = d === '' ? stats.granted + stats.rejected : stats[d];
    const on = ledgerView.decision === d;
    return '<button type="button" class="btn btn-chip sm' + (on ? ' active' : '') + '" data-ap-dec="' + d + '" title="' + esc(tr('按判定状态过滤')) + '">' +
      esc(labelOf[d]) + ' ' + cnt + '</button>';
  }).join(' ');
  const pager = pages > 1
    ? '<span style="float:right"><button type="button" class="btn btn-chip sm" data-ap-page="prev"' + (ledgerView.page <= 0 ? ' disabled' : '') + '>' + esc(tr('上一页')) + '</button> ' +
      '<span class="small faint">' + (ledgerView.page + 1) + '/' + pages + '</span> ' +
      '<button type="button" class="btn btn-chip sm" data-ap-page="next"' + (ledgerView.page >= pages - 1 ? ' disabled' : '') + '>' + esc(tr('下一页')) + '</button></span>'
    : '';
  slot.innerHTML = tr('<h2 class="sec-title">已决记录</h2>') +
    '<div style="margin-bottom:8px">' + chips + pager + '</div>' +
    '<div style="overflow-x:auto"><table class="tbl"><thead><tr>' +
    tr('<th>时刻</th><th>判定</th><th>对象</th><th>判定主体</th><th>rv</th><th></th></tr></thead><tbody>') +
    pageRows.map((x) => {
      const key = String(x.approvalId || (x.obj + ':' + x.ts));
      const open = ledgerView.open === key;
      const detail = open
        ? '<tr><td colspan="6"><div class="card"><div class="card-b">' + ledgerDetailFields(x).map((f) =>
            '<div class="small"><span class="faint">' + esc(tr(f[0])) + '</span> <span class="mono">' + esc(String(f[1])) + '</span></div>').join('') +
          '<div class="small faint">' + esc(tr('只读详情（已决记录不可重开判定）')) + '</div></div></div></td></tr>'
        : '';
      return '<tr><td class="mono small">' + esc(String(x.ts || '').replace('T', ' ').slice(0, 19)) + '</td>' +
        '<td>' + chip(String(x.decision || ''), x.decision === 'granted' ? 'ok' : 'esc') + '</td>' +
        '<td class="mono small">' + (involvedRoute(x.obj) ? '<span class="lk" data-go="' + esc(involvedRoute(x.obj)) + '">' + esc(String(x.obj || '')) + '</span>' : esc(String(x.obj || ''))) + '</td>' +
        '<td class="mono small">' + esc(String(x.judgedBy || 'anonymous')) + '</td>' +
        '<td class="mono small">' + esc(x.rv ? 'r' + x.rv : '—') + '</td>' +
        '<td><button type="button" class="btn btn-chip sm" data-ap-detail="' + esc(key) + '">' + esc(open ? tr('收起') : tr('详情')) + '</button></td></tr>' + detail;
    }).join('') +
    '</tbody></table></div>';
  slot.querySelectorAll('[data-ap-dec]').forEach((b) => b.addEventListener('click', () => {
    ledgerView = { decision: ledgerDecisionOf(b.getAttribute('data-ap-dec')), page: 0, open: '' };
    hydrateLedger(ctx);
  }));
  slot.querySelectorAll('[data-ap-page]').forEach((b) => b.addEventListener('click', () => {
    const dir = b.getAttribute('data-ap-page');
    ledgerView.page = Math.max(0, Math.min(pages - 1, ledgerView.page + (dir === 'next' ? 1 : -1)));
    hydrateLedger(ctx);
  }));
  slot.querySelectorAll('[data-ap-detail]').forEach((b) => b.addEventListener('click', () => {
    const k = b.getAttribute('data-ap-detail');
    ledgerView.open = ledgerView.open === k ? '' : k;
    hydrateLedger(ctx);
  }));
}

function el__isConnected(x) { return !!(x && x.isConnected); }

/** 收件箱（快照 inbox 投影——四类汇总+计数+深链；缺席=诚实空态）。
 * F-09 ④：行读取=投影真实词形 x.digest/at/link（此前读 x.title/summary/note——字段不存在
 * 全显无字空白行；digest=服务端拼装摘要、at=时刻、link=#/ 深链路由）。 */
function inboxHtml(ctx) {
  const inbox = ctx.store.inbox();
  if (!inbox) return tr('<div class="card"><div class="card-h"><span class="h-title">收件箱</span></div><div class="card-b"><div class="small faint">收件箱暂不可用。</div></div></div>');
  const items = Array.isArray(inbox.items) ? inbox.items : [];
  if (!items.length && !Number(inbox.total)) {
    return tr('<div class="card"><div class="card-h"><span class="h-title">收件箱</span></div><div class="card-b"><div class="small faint">收件箱为空（零待办）。</div></div></div>');
  }
  /* #245 终态不清账：已失效（所属 run 已落终态）= 读面对账掉的死账，只报数不进待办；
   * 人能看到「为什么这里只有 1 条」而不是以为丢账（数字来自 /v1/inbox 的 stale 字段）。 */
  const staleN = Number((inbox && inbox.stale) || 0);
  return '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('收件箱')) + '</span>' +
    (staleN > 0 ? '<span class="h-right">' + chip(tr('已失效 ') + staleN, 'mute', true, 'title="' + esc(tr('所属 run 已结束，不再计入待办')) + '"') + '</span>' : '') +
    '</div><div class="card-b">' + items.slice(0, 50).map((x) => {
    const linkRaw = String((x && (x.link || x.ref || x.obj)) || '');
    const link = linkRaw.replace(/^#\//, '');
    const route = link ? (involvedRoute(link) || link) : '';
    const main = String((x && (x.digest || x.title || x.summary || x.kind)) || '—');
    const cls = String((x && x.class) || (x && x.kind) || '');
    const at = relAge(String((x && x.at) || '')) || '';
    return '<div class="mini-row"><div class="mr-main"><div>' + esc(trunc(main, 80)) + ' ' + chip(cls, 'mute') + '</div>' +
      '<div class="mr-sub small faint">' + esc(at) + '</div></div>' +
      (route ? '<span class="ws-chip">' + chipGo(tr('去处理'), route, 'acc', true) + '</span>' : '') + '</div>';
  }).join('') + '</div>';
}

/** #121 当前审批屏容器 / 当前判读对象（左栏选中；会话内记忆）。 */
let apRoot = null;
let apSelectedKey = '';

/** 原位重绘（选中切换 / 出队 / 判定完成后——不导航、不丢屏）。
 * #160：审批详情屏 route='approval' 与主屏共享同一 view 容器——判定完成后回审批中心，
 * 不把双栏审批内容误画回详情屏（深链页动作与主屏同一条事件发布链）。 */
function apRerender(ctx) {
  const route = String((ctx && ctx.route) || '');
  if (route && route !== 'approvals' && route !== 'inbox') {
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
  Promise.resolve(ctx.api.workflowRuns()).then((res) => {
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
 * #210：页面升级为「Agent 辅助」——询问等待（agent ask-user 会话投影）与 Workflow 审批
 * 双 tab 合流；Workflow 审批面板保持既有待审/已决/收件箱三段不变。 */
let apTab = '';       // ''=未手选（按计数挑默认 tab）；用户点 tab 后记住本次会话选择
let apQSel = '';      // 询问等待当前选中行 key
let apQRequested = false;

function approvalsScreen(el, ctx) {
  apRoot = el;
  const focus = String((ctx.params && ctx.params.focus) || '').trim();
  const rawItems = pendingItems(ctx);
  const extra = probeFocusRun(ctx, focus, rawItems); // #168：snapshot 窗口缺号时按 run 号现读兜底
  const allItems = extra ? [extra].concat(rawItems) : rawItems;
  const matched = focus ? allItems.filter((it) => matchesApprovalFocus(it, focus)) : [];
  const rest = focus ? allItems.filter((it) => !matchesApprovalFocus(it, focus)) : allItems;
  const items = matched.concat(rest);
  // 当前判读对象：定位命中优先 > 会话记忆仍有效 > 首项（默认不点开即可读到判据）。
  const selIt = (focus && matched.length)
    ? matched[0]
    : (items.find((x) => x.key === apSelectedKey) || items[0] || null);
  apSelectedKey = selIt ? selIt.key : '';

  const qs = questionState();
  const qN = questionCount(qs.rows);
  // #210：定位深链是审批对象，恒落 Workflow 审批；用户手选优先；否则有询问先看询问，
  // 0 询问落审批（R-UX-11 §5：0 计数项不作默认选中）。
  const tab = focus ? 'approvals' : (apTab || (qN > 0 ? 'questions' : 'approvals'));
  const qsel = (qs.rows.find((r) => r.key === apQSel) || qs.rows[0] || null);

  // 全局 banner：计数 + 一次性策略提示 + 定位——重复文案全页仅一处。
  const banner = '<div class="ap-banner" data-ap-banner>' +
    '<div class="small" data-ap-count>' + esc(tr('待你处理')) + ' <b>' + items.length + '</b> ' +
      esc(tr('件（Workflow 审批，与总览收件箱同源）')) + '</div>' +
    '<div class="small" data-aq-count>' + esc(tr('询问等待')) + ' <b>' + qN + '</b> ' + esc(tr('件（agent 会话里等你回答）')) + '</div>' +
    '<div class="small faint">' + esc(tr('批量批准即将上线，目前请逐条批准')) +
      ' · ' + esc(tr('非生产来源的草稿与判决已隔离，不作为审批依据')) + '</div>' +
    (focus
      ? chip(tr('定位：') + focus, matched.length ? 'acc' : 'warn') +
        '<span class="small">' + esc(matched.length
          ? tr('已高亮对应待审项（') + matched.length + tr(' 项）。')
          : tr('待审区暂无匹配项——可能已处理或尚未提交草稿，请核查下方已决记录。')) + '</span>' +
        chipGo(tr('清除定位'), 'approvals', 'mute', true)
      : '') +
    '</div>';

  const tabs = '<div class="ap-tabs" role="tablist" aria-label="' + esc(tr('Agent 辅助分类')) + '">' +
    '<button type="button" class="ap-tab' + (tab === 'questions' ? ' active' : '') + '" role="tab" data-ap-tab="questions"' +
      ' aria-selected="' + (tab === 'questions' ? 'true' : 'false') + '">' +
      esc(tr('询问等待')) + '<span class="ap-tab-n' + (qN ? ' hot' : '') + '">' + qN + '</span></button>' +
    '<button type="button" class="ap-tab' + (tab === 'approvals' ? ' active' : '') + '" role="tab" data-ap-tab="approvals"' +
      ' aria-selected="' + (tab === 'approvals' ? 'true' : 'false') + '">' +
      esc(tr('Workflow 审批')) + '<span class="ap-tab-n' + (items.length ? ' hot' : '') + '">' + items.length + '</span></button>' +
    '</div>';

  // R-UX-11 §3：同因聚合置于左栏（matched 命中行保持置顶不平铺）；右栏判读面板唯一。
  const aggs = aggregateBy(rest, (it) => sameCauseKeyOf(it));
  const rows = aggGroupHtml(ctx, aggs, selIt) + singlesHtml(ctx, items, focus, selIt);
  const detail = selIt
    ? itemHtml(ctx, selIt, 0, !!focus && matchesApprovalFocus(selIt, focus), true)
    : emptyBox(tr('暂无待审事项'), '', chipGo(tr('回 Welcome'), 'welcome', 'acc', false));

  const approvalPanel = banner +
    priorityNoteHtml('approvals') +
    '<div class="ap-grid">' +
      '<div class="ap-list" data-ap-list>' + rows + '</div>' +
      '<div class="ap-read" data-ap-read>' + detail + '</div>' +
    '</div>' +
    tr('<div data-ap-ledger style="margin-top:20px"><div class="small faint">已决记录现读中…</div></div>') +
    tr('<h2 class="sec-title">收件箱（待你处理）</h2>') + inboxHtml(ctx);

  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('Agent 辅助'), tr('Agent 问你的、Workflow 等你批的，都在这里处理')) +
    tabs +
    '<div class="ap-tab-panel" data-ap-panel="questions" role="tabpanel"' + (tab === 'questions' ? '' : ' hidden') + '>' +
      agentQuestionsPanelHtml(qs, qsel ? qsel.key : '') + '</div>' +
    '<div class="ap-tab-panel" data-ap-panel="approvals" role="tabpanel"' + (tab === 'approvals' ? '' : ' hidden') + '>' +
      approvalPanel + '</div>' +
    '</div>';

  // 判据注水只针对当前判读对象（右栏唯一容器——不点开就能读到判决/差异）。
  hydrateApprovalDetail(ctx, selIt);
  hydrateLedger(ctx);
  if (focus && matched.length && tab === 'approvals') {
    const hit = el.querySelector('[data-ap-focused="1"]');
    if (hit && hit.scrollIntoView) hit.scrollIntoView({ behavior: 'smooth', block: 'center' });
  }

  // 左栏选行=切换右栏判读对象（原位重绘；主按钮随判读对象转移，同屏仍只一个）。
  el.querySelectorAll('[data-ap-sel]').forEach((row) => {
    row.addEventListener('click', () => {
      const key = row.getAttribute('data-ap-sel') || '';
      if (!key || key === apSelectedKey) return;
      apSelectedKey = key;
      approvalsScreen(el, ctx);
    });
  });
  el.querySelectorAll('[data-ap-tab]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const key = btn.getAttribute('data-ap-tab') || '';
      if (!key || key === apTab) return;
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
  // 询问 tab：行选择 + 就地作答；成功回填后重抓会话投影（问题已销账=清单同拍消失）。
  bindQuestionActions(ctx, el, qs, (key) => { apQSel = key; approvalsScreen(el, ctx); }, () => {
    apQSel = '';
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

/** 现读会话询问投影并原位重绘（失败=页面显式降级，不冒充 0 件）。 */
function refreshQuestions(el, ctx, force) {
  const stamp = el;
  loadPendingQuestions(null, { force: force === true }).then(() => {
    if (!stamp || stamp.isConnected === false) return;
    if (apRoot !== stamp) return;
    approvalsScreen(stamp, ctx);
  }).catch(() => {});
}
/** #160 卡片动作装配（审批中心双栏与审批详情整页共用——批闸/Apply/忽略同一条链）。 */
export function bindApprovalActions(ctx, root) {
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
  // F-09 ②：Proposal 判定按钮（data-ap-prop + decision 词形——Apply console:approve|reject 通路）。
  const propById = new Map((ctx.store.proposals() || [])
    .filter((p) => p && p.name)
    .map((p) => ['proposal|' + String(p.scope || 'global') + '|' + String(p.name), p]));
  root.querySelectorAll('[data-ap-prop]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const p = propById.get(btn.getAttribute('data-ap-prop') || '');
      if (p) proposalDecision(ctx, p, String(btn.getAttribute('data-ap-prop-decision') || 'approve'), btn);
    });
  });
  root.querySelectorAll('[data-ap-ignore]').forEach((btn) => {
    btn.addEventListener('click', () => {
      ignored.add(btn.dataset.apIgnore);
      apRerender(ctx); // 忽略后整屏重绘：左栏行出队、右栏换下一件、计数同减一
    });
  });
  root.querySelectorAll('[data-go]').forEach((x) => {
    x.addEventListener('click', () => ctx.go(x.dataset.go));
  });
}

export function render(el, ctx) {
  approvalsScreen(el, ctx);
}
