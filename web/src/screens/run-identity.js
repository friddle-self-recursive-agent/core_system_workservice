import { btnGo } from '../ui/kit.js';
/* run-identity.js —— #91 run 详情「身份校验 + 挂起分流」单点模块（纯函数/零 DOM）。
 *
 * 背景（2026-11-29 Chrome 巡检）：#/wf/gh-issue-trigger/r/252 曾渲染 #255（store 窗口
 * 缺 252 时 workflows.js 用 runs[0] 顶替）；suspendWhy=service / fanout 的挂起曾被一律
 * 标「等审批」并给批准/驳回按钮——service 续行只认 ServiceSessionCompleted，发
 * ApprovalGranted 要么静默无效、要么谎称续行。
 *
 * 本模块只做判定与HTML片段；屏幕接线在 screens/router.js（深链入参+现读兜底）与
 * workflows.js（一处调用点，交 B 完成）。零前端自建业务状态：身份只按 URL 编号与
 * run 对象编号比对，取不到就诚实空态，绝不以窗口首条顶替。 */

import { esc } from '../core/format.js';
import { chip, chipGo, emptyBox } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

/** 终态闭合集（#398/#400 律三收敛：前端唯一词表——run 终态第 4+ 份手抄全收敛到此处；
 * workflow-parts.isTerminalRun / run-trace / dev-status 引用本单点；与 Go 后端
 * runtimestore.IsTerminalRunStatus 同源口径（含 cancelled 与 error 拼写——后端
 * terminalRunStatus 曾缺 cancelled，此处补齐后两端一致）。新增终态形态只改本行。 */
export const RUN_TERMINAL = Object.freeze(['done', 'converged', 'failed', 'canceled', 'cancelled', 'ok', 'success', 'error']);

/** run 终态判定单点（#398；在途=任何不在册形态）。 */
export function isTerminalRunStatus(st) { return RUN_TERMINAL.includes(String(st || '')); }

// The worker's sessionId can be a CLI resume key. Only an explicit chat
// origin is a link to a conversation. Its normal owner checks still apply.
export function runChatLink(run, trace) {
  const anchor = run?.involved || trace?.trigger?.involved;
  if (trace?.trigger?.involved && trace.trigger.involved !== anchor) return '';
  const sid = /^Session\/cored\/(sc-[A-Za-z0-9_-]+)$/.exec(anchor || '')?.[1];
  return sid ? '<a class="lk run-chat-origin" data-nogo="1" href="#/session/' + encodeURIComponent(sid) +
    '" title="' + esc(tr('打开原会话查看上下文')) + '">' + esc(tr('返回 Chat 会话')) + '</a>' : '';
}

/** run 序号读取：run / no / runNo 三种投影兼容，缺号=空串。 */
export function runSeqOf(run) {
  if (!run || typeof run !== 'object') return '';
  const raw = run.run != null ? run.run : (run.no != null ? run.no : (run.runNo != null ? run.runNo : ''));
  return String(raw).trim();
}

/** URL 参数解析：只接受十进制正整数（run 编号），其余=不合法深链（不猜测）。 */
export function parseRunSeq(raw) {
  const s = String(raw == null ? '' : raw).trim();
  if (!/^\d+$/.test(s)) return null;
  const n = Number(s);
  if (!Number.isSafeInteger(n) || n < 1) return null;
  return n;
}

/**
 * 身份判定：在给定 run 集合中按「工作流名 + 序号」精确取 run。
 * 返回 { ok:true, run, no } | { ok:false, reason:'missing'|'mismatch', candidates }。
 * mismatch = 同一工作流存在别号 run（典型 runs[0]=#255）——这是「顶替」高风险信号，
 * 调用方必须显示空态，禁止用 candidates[0] 顶替渲染。
 */
export function runIdentityOf(runs, name, no) {
  const seq = parseRunSeq(no);
  const rows = (Array.isArray(runs) ? runs : []).filter(Boolean);
  const wf = String(name == null ? '' : name);
  const sameWf = rows.filter((r) => String((r && (r.workflow || r.name)) || '') === wf);
  if (seq == null) return { ok: false, reason: 'missing', candidates: sameWf.map((r) => runSeqOf(r)) };
  const hit = sameWf.find((r) => runSeqOf(r) === String(seq));
  if (hit) return { ok: true, run: hit, no: seq };
  return { ok: false, reason: sameWf.length ? 'mismatch' : 'missing', candidates: sameWf.map((r) => runSeqOf(r)) };
}

/** hero 编号恒取 URL 序号（不是 run.run，也不取窗口首条）——编号与地址始终一致。 */
export function heroNoHtml(no) {
  return '<span class="rh-run">#' + esc(String(no)) + '</span>';
}

/** 诚实空态：run 不在册/已归档；标明「不顶替」，并给出回到工作流的出口。 */
export function runMissingHtml({ name = '', no = '', reason = 'missing' } = {}) {
  const sub = reason === 'mismatch'
    ? tr('这个编号不在运行记录里；窗口里只有别的运行，不会拿它们顶替本页。')
    : tr('暂无此运行记录（可能已归档）。');
  const wf = String(name || '');
  const back = wf
    ? chipGo(tr('回 ' + wf), 'wf/' + encodeURIComponent(wf), 'mute', false)
    : chipGo(tr('回流程运行'), 'workflows', 'mute', false);
  return '<div class="view-inner">' +
    '<div class="run-hero"><div class="rh-top">' + btnGo(tr('← 流程运行'), 'workflows', { variant: 'ghost' }) + '</div>' +
    '<div class="rh-title">' + esc(wf || tr('运行')) + ' ' + heroNoHtml(no) + chip(tr('运行记录不在册'), 'mute', false) + '</div></div>' +
    emptyBox(tr('运行记录不在册'), sub, back) + '</div>';
}

/* ---------- 挂起原因分流（suspendWhy → 审批族 / 非审批族） ---------- */

/** 挂起细分归一。空=人审（cored 投影契约）；未知细分一律。 */
export function suspendKindOf(run) {
  const why = String((run && run.suspendWhy) || '').trim().toLowerCase();
  switch (why) {
    case '':
    case 'approval':
    case 'self-approve':
    case 'awaitingapproval': return 'approval';
    case 'service':
    case 'fanout':
    case 'connectops': return why;
    case 'inneragent':
    case 'inner-agent': return 'inner-agent';
    case 'nodeexecute':
    case 'node-execute': return 'nodeExecute';
    case 'escalate':
    case 'escalate-pause': return 'escalate';
    case 'agentcli':
    case 'agent-cli': return 'agent-cli';
    case 'plan-session':
    case 'plan-session-spawn': return 'plan-session';
    default: return 'unknown';
  }
}

/** 审批闸唯一判据：审批族挂起，且处于 suspended 或 AwaitingApproval 相位。
 * 非审批族（service/fanout/connectops/inner-agent/nodeExecute/unknown）恒 false。
 * 终态 run 恒 false——终态不再给任何「批准继续/驳回终止」动作。 */
export function isApprovalGate(run) {
  if (!run || typeof run !== 'object') return false;
  const st = String(run.status || '');
  if (RUN_TERMINAL.includes(st) || st === 'paused' || st === 'queued') return false;
  const kind = suspendKindOf(run);
  // #351：escalate-pause 挂起（suspendWhy=escalate ∧ phase=Paused）也是审批闸——
  // 人批 ApprovalGranted 经引擎 ResumeSignal→EscalateResume 续行（run_signal.go 环扫描
  // 前段）；此前不认领 → run 详情写「没有审批闸」、approvals 页 0 待审，与 welcome 待批
  // 口径相反，run 挂到超时收割整链白跑（run 29100/29128-29131 实证）。
  if (kind === 'escalate') {
    return st === 'suspended' && String(run.phase || '') === 'Paused';
  }
  if (kind !== 'approval') return false;
  return st === 'suspended' || String(run.phase || '') === 'AwaitingApproval';
}

/** 当前状态词：挂起按真实原因显示；终态显示收束/驳回，不再与「进行中」并排。 */
export function runStatusWord(run) {
  const st = String((run && run.status) || '');
  if (st === 'suspended' && run.suspendWhy === 'agent-cli' && run.activeExecution === false) return tr('等待退出回执');
  if (st === 'suspended') return suspendWordOf(run);
  if (st === 'converged' || st === 'done' || st === 'ok' || st === 'success') return tr('已完成');
  if (st === 'failed' || st === 'error') {
    if (run.failureEdge === 'queue-rejected') return tr('队列拒绝');
    return tr(run.history?.some((row) => row.on === 'ApprovalRejected') ? '已驳回' : '执行失败');
  }
  if (st === 'paused') return tr('已暂停');
  if (st === 'queued') return tr('排队中');
  if (st === 'triggered') return tr('已受理');
  if (st === 'running') return tr('运行中');
  return st || tr('未知');
}

/** 各挂起族的用户可见词。service 明确是「会话挂起」，不是审批等待。 */
export function suspendWordOf(run) {
  const kind = suspendKindOf(run);
  switch (kind) {
    case 'approval': return tr('等审批');
    case 'escalate': return tr('升级停等');
    case 'service': return tr('service 会话挂起');
    case 'fanout': return tr(run?.subRuns?.length ? '等待子任务完成' : '正在派发子任务');
    case 'connectops': return tr('等待连接器操作');
    case 'inner-agent': return tr('等待内部 agent');
    case 'nodeExecute': return tr('等待节点执行');
    case 'agent-cli': return tr('等待 openai CLI 会话');
    case 'plan-session': return tr('等待 plan session');
    default: return tr('挂起原因待查') + (String((run && run.suspendWhy) || '') ? '（' + String(run.suspendWhy) + '）' : '');
  }
}

/** 挂起恢复入口形态（不发布任何事件——只说明真实续行条件与去处）。 */
export function suspendRecoveryOf(run) {
  const kind = suspendKindOf(run);
  const sid = String((run && run.sessionId) || '');
  switch (kind) {
    case 'escalate':
      if (isApprovalGate(run)) return { word: tr('去处理这条审批'), route: 'approvals', gate: true };
      return { word: tr('升级停等'), route: '', gate: false };
    case 'approval': return { word: tr('去处理这条审批'), route: 'approvals', gate: true };
    case 'service': return {
      word: tr('查看会话活性'),
      route: /^session[-_]/i.test(sid) ? 'session/' + encodeURIComponent(sid) : 'welcome',
      note: tr('service 挂起只认 ServiceSessionCompleted 续行；会话无回执时先重挂或按失败收口，不发布审批事件。'),
      gate: false,
    };
    case 'agent-cli': return {
      word: tr('openai CLI 会话进行中'),
      route: /^session[-_]/i.test(sid) ? 'session/' + encodeURIComponent(sid) : '',
      note: tr('agent-cli 挂起只认 OpenAICLISessionCompleted 续行；未登录时登录 URL 随 OpenAILoginRequired 事件透出（点开完成认证后自动续跑），等待超时显式失败不空等。'),
      gate: false,
    };
    case 'plan-session': return {
      word: tr('等待 plan session 回执'),
      route: '', note: tr('plan session 完成后自动续行——当前没有审批闸。'), gate: false,
    };
    case 'fanout': return { word: tr(run?.subRuns?.length ? '等待子任务完成' : '正在派发子任务'), route: '', note: tr('子任务全部结束后，流程会继续。'), gate: false };
    case 'connectops': return { word: tr('等待连接器回执'), route: '', note: tr('连接器执行回执到位后自动续行——当前没有审批闸。'), gate: false };
    case 'inner-agent': return { word: tr('等待内部 agent 回执'), route: '', note: tr('内部 agent 完成后自动续行——当前没有审批闸。'), gate: false };
    case 'nodeExecute': return { word: tr('等待节点执行回执'), route: '', note: tr('节点执行回执到位后自动续行——当前没有审批闸。'), gate: false };
    default: return { word: tr('挂起原因待查'), route: '', note: tr('该挂起未标注原因——不提供审批动作，以免误触续行。'), gate: false };
  }
}

/** 悬挂时长诊断：只取后端投影（suspendedFor / attentionReasons），不前端造时间。 */
export function suspendAgeOf(run) {
  if (!run) return '';
  if (run.suspendedFor) return String(run.suspendedFor);
  const reasons = Array.isArray(run.attentionReasons) ? run.attentionReasons : [];
  const hang = reasons.find((x) => String(x).includes(tr('悬挂')));
  return hang ? String(hang) : '';
}

/**
 * 挂起诊断片段：suspendWhy 显式 + 会话活性 + 悬挂时长 + 恢复入口 + 登录 URL（issue #324
 * ——agent-cli 挂起且 run 带登录透出锚 loginUrl 时渲染可点链接，用户点开完成认证）。
 * 非审批族绝不渲染 approvals 链接 / data-gate-act / ApprovalGranted 文案。
 */
export function suspendDiagHtml(run) {
  if (!run || String(run.status || '') !== 'suspended') return '';
  const kind = suspendKindOf(run);
  const rec = suspendRecoveryOf(run);
  const sid = String(run.sessionId || '');
  const sess = sid
    ? chip(tr('会话锚 ') + sid, /^session[-_]/i.test(sid) ? 'acc' : 'mute', true)
    : chip(tr('会话未记录'), 'mute', true);
  const dead = run.sessionDead === true || run.sessionState === 'disposed' || run.sessionState === 'dead';
  const alive = dead ? chip(tr('会话已死'), 'esc', true) : chip(tr('会话状态未确认'), 'mute', true);
  const age = suspendAgeOf(run);
  const loginUrl = String(run.loginUrl || '').trim();
  const loginRow = kind === 'agent-cli' && loginUrl
    ? '<div class="small">' + esc(tr('openai 登录待完成：')) +
      '<a href="' + esc(loginUrl) + '" target="_blank" rel="noopener noreferrer" data-login-url="1">' +
      esc(tr('打开登录链接完成认证')) + '</a></div>'
    : '';
  const rows = [
    '<div class="small faint">' + esc(tr('挂起原因：')) + esc(suspendWordOf(run)) + '</div>',
    '<div class="small faint">' + esc(tr('会话活性：')) + sess + ' ' + alive + '</div>',
    (age ? '<div class="small faint">' + esc(tr('悬挂：')) + esc(age) + '</div>' : ''),
    loginRow,
    (rec.note ? '<div class="small faint">' + esc(rec.note) + '</div>' : ''),
  ].filter(Boolean).join('');
  const act = rec.route
    ? '<div class="now-act"><span class="ref-chip" data-go="' + esc(rec.route) + '">' + esc(rec.word) + '</span></div>'
    : (kind === 'approval' ? '' : '<div class="now-act">' + esc(rec.word) + '</div>');
  return '<div class="w6-suspend-diag" data-suspend-why="' + esc(kind) + '">' + rows + act + '</div>';
}

/** 挂起摘要（纯对象，供机械测试）：审批入口是否存在、恢复入口形态、诊断是否含审批。 */
export function suspendSummary(run) {
  const rec = suspendRecoveryOf(run);
  const html = suspendDiagHtml(run);
  return {
    kind: suspendKindOf(run),
    word: runStatusWord(run),
    canGate: isApprovalGate(run),
    recovery: rec.word,
    route: rec.route,
    hasApprovalAction: rec.gate === true || html.includes('data-go="approvals"') || html.includes('data-gate-act'),
    html,
  };
}

const phaseNames = {
  Idle: '排队', Planning: '规划', Designing: '设计', Analyzing: '分析', AwaitingApproval: '等待审批',
  Executing: '执行', Verifying: '验收', Reporting: '报告', Deploying: '部署',
  Failed: '失败', InSync: '已完成', Paused: '等待恢复', Feedback: '反馈', Completed: '完成', Reviewing: '复核',
};
export const phaseLabel = phase => tr(phaseNames[phase] || phase || '无记录');
