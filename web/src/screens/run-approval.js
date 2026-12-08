/* run-approval.js —— 运行详情的「审批」常驻区（2026-12-02 用户令：「前端需要有审批，
 * 详情页里没看到」）。病根：详情页只在 suspended+审批闸时于 hero 冒一个「去审批 →」chip，
 * 已批/已驳/无闸/终态整页看不到审批二字。本模块把「状态词 + 闸锚 + 事件账 + 动作」
 * 做成纯函数常驻区；依赖单向：run-approval → run-identity/approvals/chips（不反向）。
 * 纯函数零 DOM——node 直测。 */
import { esc, trunc, relAge } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { isApprovalGate } from './run-identity.js';
import { runGrantedInLedger } from './approvals-model.js';

/* ---------- 运行详情·审批区（2026-12-02 用户令：「前端需要有审批，详情页里没看到」） ----------
 * 病根：详情页只在「suspended 且是审批闸」时于 hero 里冒一个「去审批 →」chip，
 * 其余情况（已批/已驳/无闸/终态）整页看不到审批二字——用户点进 run 无从判断这条流程
 * 到底要不要人批、批过没有。本区**常驻**：状态词 + 闸锚 + 事件账 + 动作，缺数据=诚实空态。 */
const APPROVAL_EVENT_TYPES = ['ApprovalNeeded', 'ApprovalGranted', 'ApprovalRejected'];

/** 审批族事件里「属于本 run」的那些（新→旧）：有 run 号按号，缺号按闸锚兜底（#168 同口径）。 */
export function runApprovalLedgerOf(events, run) {
  const r = run || {};
  const no = String(r.run != null ? r.run : (r.no != null ? r.no : ''));
  const anchor = 'Workflow/' + String(r.owner || 'global') + '/' + String(r.workflow || r.name || '');
  return (Array.isArray(events) ? events : [])
    .filter((e) => e && APPROVAL_EVENT_TYPES.includes(String(e.type || '')))
    .filter((e) => {
      const eno = String(e.run != null ? e.run : (e.targetRun != null ? e.targetRun : ''));
      if (no && eno) return eno === no;
      return String(e.involved || '') === anchor;
    })
    .sort((a, b) => String(b.ts || b.at || '').localeCompare(String(a.ts || a.at || '')));
}

/** 审批区判读（纯函数）：状态词 + 是否可操作 + 锚 + 账。 */
export function runApprovalStateOf(run, store) {
  const r = run || {};
  const events = (store && typeof store.events === 'function') ? (store.events() || []) : [];
  const ledger = runApprovalLedgerOf(events, r);
  const granted = !!(store && typeof store === 'object' && runGrantedInLedger(store, r));
  const gate = isApprovalGate(r);
  const st = String(r.status || '');
  const latest = ledger[0] || null;
  // 闸史检测（2026-12-05 用户令「approval-gate 展示信息有误」）：run 已过闸（含 grant-memory
  // 记忆放行/approval-timeout/历史 AwaitingApproval 驻留）时不再是闸，但审批史必须如实展示
  // ——此前终态/已过闸 run 一律落「无审批闸」= 展示错误（run 25972 实证：history 有
  // grant-remembered 授权记忆放行，页面却称「没有审批闸」）。
  const hist = Array.isArray(r.history) ? r.history : [];
  const gateRows = hist.filter((h) => h && (String(h.to || '') === 'AwaitingApproval' ||
    ['grant-remembered', 'approval-timeout', 'ApprovalGranted', 'ApprovalRejected', 'self-approved']
      .includes(String(h.on || ''))));
  const lastGateRow = gateRows[gateRows.length - 1] || null;
  // #351：escalate-pause 挂起 run（suspendWhy=escalate ∧ phase=Paused）是审批闸——
  // isApprovalGate 已认领（run-identity），此处 state=pending 走标准待批词形与动作按钮，
  // 不再落「无审批闸」误导词形（该词形只对真无闸 run 显示）。
  const escalated = String(r.suspendWhy || '').trim().toLowerCase() === 'escalate' &&
    String(r.phase || '') === 'Paused';
  let state = 'none';           // none=无闸；pending=待批；granted；rejected
  if (gate && !granted) state = 'pending';
  else if (escalated && !granted) state = 'pending'; // 防御：判据漂移时 escalate 仍不掉「无闸」
  else if (latest && latest.type === 'ApprovalGranted') state = 'granted';
  else if (latest && latest.type === 'ApprovalRejected') state = 'rejected';
  else if (gate && granted) state = 'granted';
  else if (lastGateRow) state = 'granted';
  return {
    state,
    gate,
    granted,
    passedGateRow: lastGateRow,
    canAct: gate && !granted && st !== 'converged',
    anchor: 'Workflow/' + String(r.owner || 'global') + '/' + String(r.workflow || r.name || ''),
    ledger,
    latest,
  };
}

/** 审批区 HTML（纯函数，零 DOM）：标题+状态 chip+闸锚+事件账+动作。 */
export function runApprovalSectionHtml(run, store, tr0) {
  const t = tr0 || ((k) => k);
  const r = run || {};
  const a = runApprovalStateOf(r, store);
  // #351：escalate 词形在 HTML 层同样现读（state 判定与展示共用同一判据单点）。
  const escalated = String(r.suspendWhy || '').trim().toLowerCase() === 'escalate' &&
    String(r.phase || '') === 'Paused';
  const no = String(r.run != null ? r.run : (r.no != null ? r.no : ''));
  const word = a.state === 'pending' ? t('待审批') : a.state === 'granted' ? t('已批准')
    : a.state === 'rejected' ? t('已驳回') : (a.passedGateRow ? t('已过审批闸') : t('无审批闸'));
  const cls = a.state === 'pending' ? 'warn' : a.state === 'granted' ? 'ok' : a.state === 'rejected' ? 'danger' : 'mute';
  let rows = a.ledger.slice(0, 5).map((e) => {
    const type = String(e.type || '');
    const label = type === 'ApprovalGranted' ? t('批准') : type === 'ApprovalRejected' ? t('驳回') : t('请求审批');
    return '<div class="tl-row"><div class="tl-dot"></div><div class="tl-main"><b>' + esc(label) + '</b>' +
      '<div class="mr-sub small mono">' + esc(trunc(String(e.involved || a.anchor), 72)) + '</div></div>' +
      '<div class="tl-time mono">' + esc(relAge(e.ts || e.at) || '') + '</div></div>';
  }).join('');
  // 事件账缺席但 run.history 有闸史（grant-memory 记忆放行不发布事件——run 25972 口径）：
  // 用闸史行如实展示，不落「无审批闸」。
  if (!rows && a.passedGateRow) {
    const g = a.passedGateRow;
    const gNote = String(g.note || '') || (String(g.on || '') === 'grant-remembered'
      ? t('授权记忆放行——与首次批准的版本一致，记忆未失效') : String(g.on || ''));
    rows = '<div class="tl-row"><div class="tl-dot"></div><div class="tl-main"><b>' + esc(t('已过审批闸')) + '</b>' +
      '<div class="mr-sub small mono">' + esc(trunc(gNote, 110)) + '</div></div>' +
      '<div class="tl-time mono">' + esc(relAge(g.at) || '') + '</div></div>';
  }
  const emptyNote = a.state === 'none' && !a.passedGateRow
    ? t('本 run 没有审批闸（定时/事件触发直接推进，不等人批）。')
    : (escalated && a.state === 'pending'
      ? t('升级挂起待批——批准后 run 从 Paused 恢复点（EscalateResume）续行；驳回则终止。')
      : (a.state === 'pending' ? t('还没有审批记录——这条流程正卡在闸上等人批。') : t('暂无审批事件账。')));
  const actions = a.canAct
    ? '<div class="dh-actions" style="margin-top:8px">' +
      '<span class="ref-chip" data-go="approvals/' + esc(encodeURIComponent(no)) + '">' + esc(t('去审批 →')) + '</span> ' +
      '<button class="btn btn-primary sm" data-gate-act="grant">' + esc(t('批准继续')) + '</button> ' +
      '<button class="btn btn-ghost btn-danger sm" data-gate-act="reject">' + esc(t('驳回终止')) + '</button></div>'
    : '';
  return '<div class="card run-approvals" data-run-approvals>' +
    '<div class="card-h"><span class="h-title">' + esc(t('审批')) + '</span>' +
    '<span class="h-right">' + chip(word, cls) + '</span></div>' +
    '<div class="card-b">' +
    '<div class="small mono faint">' + esc(t('闸锚：')) + esc(a.anchor) + '</div>' +
    (rows || '<div class="small faint" style="margin-top:6px">' + esc(emptyNote) + '</div>') +
    (rows && a.state === 'none' ? '<div class="small faint" style="margin-top:6px">' + esc(emptyNote) + '</div>' : '') +
    actions +
    '</div></div>';
}

