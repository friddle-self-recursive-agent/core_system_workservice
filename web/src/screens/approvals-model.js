/* approvals-model.js —— 审批中心纯模型（#260 拆分）：待审清单/来源闸门/终态出队。
 * 从 approvals.js 抽出——入口壳的侧栏徽标需要 pendingItems 同步计数，但不能因此把
 * 88KB 审批屏（渲染/交互）塞进首屏 entry；这里只保留零 DOM 的判定函数与内存集合。
 * approvals.js 继续 re-export 本文件符号（既有调用面/测试零改动）。 */

import { trunc } from '../core/format.js';
import { loadYaml } from '../render/md.js';
import { proposalFingerprintOf } from '../core/fingerprint.js';

export const ignored = new Set();    // 本地忽略（内存态——刷新复位；非服务端驳回）
export const deadDrafts = new Set(); // 草稿不存在（apply/弃稿后快照残留的死稿——现读 404 即出队）
export const probeDrafts = new Set(); // #85 正文现读后才暴露的探针自述稿（清单层无标记，正文级核验后即时出队）
export const deadEndCounts = new Map(); // #57 判定死路同错计数（key=锚|错——超 2 次转 NeedsHuman）
export const needsHumanReported = new Set(); // 已上报去重（同错不重复风暴；发布失败回退可重试）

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
 * 无声明返回 null，有声明则解析 run# 与可选 Workflow/<scope>/<name>。 */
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
 * 无锚=真值（不凭空出队）。 */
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

/** #462 设计文档草稿路径词形预检（审批中心标注「必败草稿」——与后端 docrepo.ValidateDocPath
 * 同一把尺的精简投影）：DesignDoc 的 name 必须是仓内相对 .md 路径；课题标题（含 "/" 却非
 * .md）误落 name 时 apply 必被白名单拒绝。非 DesignDoc 稿（对象稿 name=普通对象名）不适用。 */
export function draftPathWordFormBad(d) {
  if (!d) return false;
  if (String(d.kind || '') !== 'DesignDoc') return false;
  const name = String(d.name || '').trim();
  if (!name) return false;
  if (name.startsWith('/') || name.includes('\\') || name.includes('..') ||
      name.includes('.git/') || !name.endsWith('.md')) return true;
  return false;
}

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
  // 同锚多 run（#484/#492）时，缺 run 号的老事件（原锚退化误杀根因）。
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
      continue; // 别号事件——绝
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
  /* #318 escalate-pause 停等（phase=Paused ∧ suspendWhy=escalate）：升级挂起不是闸锚挂起
   * （上面「suspended ∨ AwaitingApproval」滤词对 Paused 行不命中），此前审批页零卡片零动作
   * 入口。本段出同名 run 卡（kind='run'、suspendWhy=escalate）——批准=对 Workflow 锚发布
   * ApprovalGranted（引擎 EscalateResume 还原 PausedFrom 相位续行，run_signal.go 既有通路）；
   * 驳回=ApprovalRejected 落失败终态。已批/已终态同拍出队（与闸锚 run 同一判据，不重复挂卡）。 */
  const escRuns = ctx.store.runs()
    .filter((r) => r && String(r.status || r.state || '') === 'suspended' &&
      String(r.phase || '') === 'Paused' && String(r.suspendWhy || '') === 'escalate')
    .filter((r) => !runTerminalIn(ctx.store, r)) // 已终态出队（#57 案 B 同口径）
    .filter((r) => !runGrantedInLedger(ctx.store, r)) // 已批出队（ApprovalGranted 在账=已续行）
    .map((r) => ({ kind: 'run', key: 'run|' + String(r.workflow || '') + '#' + String(r.run != null ? r.run : ''), run: r }))
    .filter((x) => !runs.some((y) => y.key === x.key)); // 同键不重复挂卡（防御——Paused 行不会进 runs，本行为恒真）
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
  // 2026-12-04：已决提案的事件投影要自我收敛——Provosal 已 approved/rejected 后，
  // 对应的 ApprovalNeeded 事件不应再出现在「待办」（否则批准完仍挂 7 条）。
  const terminalProposalAnchors = new Set(
    ctx.store.proposals()
      .filter((p) => p && p.name && String(p.status || 'submitted') !== 'submitted')
      .map((p) => 'Proposal/' + String(p.scope || 'global') + '/' + String(p.name)),
  );
  const evs = ctx.store.events()
    .filter((e) => e && e.type === 'ApprovalNeeded' && !(ignored.has('ev|' + String(e.id ?? ''))))
    .filter((e) => !terminalProposalAnchors.has(String(e.involved || '')))
    .filter((e) => !eventRunTerminal(ctx.store, e)) // #57 案 B：归档行关联 run 已终态→出队
    .filter((e) => !aliveEventIds || aliveEventIds.has(String(e.id ?? ''))) // #245：跟后端对账后的活行集对齐
    .map((e) => ({ kind: 'event', key: 'ev|' + String(e.id ?? ''), ev: e }));
  // #284：judge bind 项（needs-friddle 人工裁决）出裁决入口——与草稿/run/提案/事件同清单
  // 同计数（审批屏「待你处理」同源），不再只躺在 WorkflowPlan 文档文本里无人可判。
  const binds = (typeof ctx.store.objects === 'function')
    ? bindItemsOf(ctx.store.objects(), ctx.store.events(), ignored)
    : []; // 旧夹具/降级快照无对象清单=零 bind 卡（诚实缺席，不抛错拖垮整清单）
  return drafts.concat(runs, escRuns, props, evs, binds); // #318：escalate 停等 run 同清单同计数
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
  if (it.kind === 'bind') return 'global'; // bind 判决项=WorkflowPlan/global 域（#284）
  return '';
}

/* ── #318 批量判定分组（issue 期望 5：同 dedupKey/同 involved 重复卡合并、按组批准）──
 * 22 个同质 escalate 逐条批不可持续；闸锚挂起的同批子 run（同 parentRun/同 workflow）逐条
 * 批同样是重复劳动。分组键按待审项语义选：run/escalate=同 parentRun 批次优先、退化同
 * workflow 锚；event=involved 锚；draft=同源稿（anchor）。纯函数零 DOM——组批准动作由
 * approvals.js 复用单卡发布链逐成员发（dedupKey 逐成员稳定键，幂等不双发）。 */

/** 待审项分组键（组批准的合并域；空串=不进组——单件逐条批）。 */
export function groupKeyOf(it) {
  if (!it) return '';
  if (it.kind === 'run' && it.run) {
    const r = it.run;
    // 同批（同 parentRun）同 workflow 优先——批扇出子 run 一组一决；无 parentRun 退化同锚。
    const batch = Number(r.parentRun) > 0 ? 'p' + Number(r.parentRun) : '';
    const anchor = 'Workflow/' + String(r.owner || 'global') + '/' + String(r.workflow || '');
    return batch ? anchor + '#' + batch : anchor;
  }
  if (it.kind === 'event' && it.ev) {
    const inv = String(it.ev.involved || '').split(',')[0].trim();
    return /^Workflow\//.test(inv) ? inv : '';
  }
  return '';
}

/** 待审项 → 分组清单（count≥2 才成组；返回 [{key, items}]，items 保清单原序）。 */
export function approvalGroupsOf(items) {
  const arr = Array.isArray(items) ? items : [];
  const index = new Map();
  const groups = [];
  for (const it of arr) {
    const k = groupKeyOf(it);
    if (!k) continue;
    let g = index.get(k);
    if (!g) { g = { key: k, items: [] }; index.set(k, g); groups.push(g); }
    g.items.push(it);
  }
  return groups.filter((g) => g.items.length >= 2);
}

/* ── #284 judge bind 项（needs-friddle 人工裁决）审批入口 ──
 * 病根（2026-12-06 实测 run 26578/26597）：batch-judge 对基础架构类 issue 判
 * action=defer + judge: bind（needs-friddle 人工裁决），Verdict 只存在于
 * WorkflowPlan/plan-run<N> 文档文本里——run 视图与审批屏都没有任何可点击裁决入口，
 * bind 项每小时 tick 重复 defer（#269 已重复 5 次）永远不动工。
 * 修法：审批屏出「bind 判决」卡（批准下发/驳回），点击=既有审批信号词形落痕
 * （ApprovalGranted/ApprovalRejected + run 号定向——ResumeSignal 同源；dedupKey
 * console-bind-decision:<plan>:<key>:<decision> 防重复发布）。下世代 judge/人经
 * 事件账读留痕。 */

/** bind 判定词形（ParseRulePlanJSON 落稿词形——reason 前缀「needs-friddle + @friddle …」；
 * judge: bind 留痕行同命中）。 */
export function isBindItem(it) {
  if (!it || String(it.action || '') !== 'defer') return false;
  return /needs-friddle|judge:\s*bind|@friddle/i.test(String(it.reason || ''));
}

/** bind 裁决留痕 dedupKey（发布幂等键——已决检测与发布同源）。 */
export function bindDecisionDedupKey(plan, key, decision) {
  return 'console-bind-decision:' + String(plan || '') + ':' + String(key || '') + ':' + String(decision || '');
}

/** WorkflowPlan 对象 → bind 判决项清单（纯函数）。只读最新一份 plan-run<N>（最高 N——
 * 旧世代 bind 项已随 defer 重复留痕，不再翻旧账重复挂卡）；已裁决（事件账 dedupKey 命中
 * 或本地 ignored）=出队。解析失败=诚实空。 */
export function bindItemsOf(objects, events, ignoredSet) {
  const plans = (Array.isArray(objects) ? objects : [])
    .filter((o) => o && o.kind === 'WorkflowPlan' && /^plan-run\d+$/.test(String(o.name || '')))
    .sort((a, b) => Number(String(b.name).slice(8)) - Number(String(a.name).slice(8)));
  if (!plans.length) return [];
  const decided = new Set((Array.isArray(events) ? events : [])
    .map((e) => String((e && e.dedupKey) || '')).filter(Boolean));
  const out = [];
  let seenSpec = false;
  for (const p of plans) { // 新→旧；首份可解析的 plan=最新世代（旧世代不再重复挂卡）
    let doc = null;
    try { doc = loadYaml(String(p.content || '')); } catch { doc = null; }
    const spec = doc && typeof doc === 'object' ? doc.spec : null;
    if (!spec) { if (seenSpec) break; continue; }
    seenSpec = true;
    const planName = String(p.name);
    const runNo = Number(spec.run) || 0;
    const items = Array.isArray(spec.items) ? spec.items : [];
    for (const it of items) {
      if (!isBindItem(it)) continue;
      const key = String(it.key || '');
      const item = {
        kind: 'bind',
        key: 'bind|' + planName + '|' + key,
        bind: {
          plan: planName, run: runNo, issue: key,
          title: String(it.bindTitle || it.title || ''), reason: String(it.reason || ''),
          involved: String(it.involved || ''),
          anchor: runNo > 0 ? ('Workflow/global/' + String(spec.workflow || 'gh-issue-trigger')) : '',
          // #345：bind-friddle 审批项锚（draft:Proposal/global/bind-friddle-...）
          // 存在于 plan 项时随卡投影——裁决按钮走 Proposal apply 通路而非只发事件。
          proposal: String(it.bindProposal || ''),
          options: Array.isArray(it.bindOptions) ? it.bindOptions : [],
        },
      };
      const decidedHit = ['approve', 'reject'].some((d) =>
        decided.has(bindDecisionDedupKey(planName, key, d)));
      if (decidedHit || (ignoredSet && ignoredSet.has(item.key))) continue;
      out.push(item);
    }
    break; // 只看最新一份可解析计划
  }
  return out;
}

/* ── #380 同内容提案去重（内容指纹合并审批卡）──
 * 病根（2026-12-08 盲批教训）：同一提案（同目标文档+同正文）被多波重复派发成 5 条
 * identical 链 → 审批中心 5 张一模一样的卡 → 用户盲批 5 次（同内容重复 apply 5 次）。
 * 根因：同一提案没有内容级去重——每波 fanout 各自成链各自占卡。
 * 修法（与后端 dedup380.go 同一把尺）：内容指纹 = sha256(kind/scope/name + "\n" + 正文)
 * 前 16 hex（web/src/core/fingerprint.js proposalFingerprintOf 与 Go approvaldiff.Fingerprint
 * 跨端同词形）；同指纹待审 Proposal 行合并为一张主卡，badge「同类 N 条」；
 * 展开可见各链 run 号（frontend 行集只留键面——run 号随成员卡 anchorChip 深链可查）；
 * 批准一次=一条 Apply（同内容重复落库幂等无害），其余成员标记「同类已批」收敛出队。 */

/** 单条待审 Proposal 行的内容指纹（纯函数；非 Proposal 行=空串不进组）。
 * 指纹=同目标（scope）+ 同正文词形——同一提案被多波派发时对象名随波次漂移（prop-<slug>
 * 尾缀带会话词），正文才是「同一提案」的稳定半边；对象名不入键。content 原文优先，
 * 缺省=按 title+summary 词形兜底——快照行常缺全文，兜底词形让快照行也能并组。 */
export function proposalFpOf(it) {
  if (!it || it.kind !== 'proposal' || !it.proposal) return '';
  const p = it.proposal;
  const kind = 'Proposal';
  const scope = String(p.scope || 'global');
  // 指纹=同目标（kind/scope）+ 同正文词形（content 原文优先；快照行缺全文=title+summary
  // 兜底——同目标同内容的快照行也能并组）。同一提案被多波派发时对象名随波次漂移
  // （prop-<slug> 尾缀带会话词），正文才是「同一提案」的稳定半边——对象名不入键
  const body = String(p.content != null && String(p.content).trim() ? p.content :
    (String(p.title || '') + '\n' + String(p.summary || '')));
  return proposalFingerprintOf(kind, scope, '', body);
}

/** 同内容提案 → 分组清单（同指纹 ≥2 条合并；返回 [{key, fingerprint, items}]，items 保原序）。
 * 纯函数——组批准动作由 approvals.js 复用单卡判定链逐成员发（console:approve|reject 幂等）。 */
export function proposalDupGroupsOf(items) {
  const arr = Array.isArray(items) ? items : [];
  const index = new Map();
  const groups = [];
  for (const it of arr) {
    const fp = proposalFpOf(it);
    if (!fp) continue;
    let g = index.get(fp);
    if (!g) { g = { key: fp, fingerprint: fp, items: [] }; index.set(fp, g); groups.push(g); }
    g.items.push(it);
  }
  return groups.filter((g) => g.items.length >= 2);
}

/** 同类提案组 → 一张主卡 + N-1 个收敛成员（纯函数）：items[0]=主卡（保清单原序首个——
 * rv 最新同序），其余成员标「同类已批收敛」词形供展示（不渲染操作按钮——盲批根因收口）。
 * 返回 {primary, duplicates: [{it, fingerprint}]}；非同类组不适用（单条照旧平铺）。 */
export function proposalDupPrimaryOf(items) {
  const arr = (Array.isArray(items) ? items : []).filter((x) => proposalFpOf(x));
  if (arr.length === 0) return null;
  return { primary: arr[0], duplicates: arr.slice(1).map((it) => ({ it, fingerprint: proposalFpOf(it) })) };
}
