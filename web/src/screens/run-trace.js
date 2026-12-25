/* run-trace.js —— #276 workflow run 全留痕视图纯函数（零 DOM，node --test 直测）：
 *   1. runTriggerTraceHtml：触发溯源（为什么触发：type/involved/dedupKey/eventId/parentRun/失败原因）；
 *   2. runInterventionsOf + wfRunInterventionRowsHtml：人工介入点一等节点（审批/驳回/代批/授权记忆/答复）；
 *   3. wfNodeExplicitArtifacts：节点显式产物匹配（含 defer 判定文档/身份命名 DocumentDiff/raw SessionLog）；
 *   4. runRelationsGraphHtml：结构化关联图（commits/issues/docs/parentRun/subRuns）；
 *   5. runRawSessionsHtml + extractSessionLogRaw：raw session 原始对话写入展开入口（不摘要不加工）。
 */
import { esc, trunc, relAge } from '../core/format.js';
import { chip, chipGo } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { isApprovalGate, runStatusWord, RUN_TERMINAL } from './run-identity.js';
import { runIssueAnchorOf } from './wf-artifacts.js'; // #374 外链仓名单点解析

// #285/#398 run 终态闭合集单点（run-identity.RUN_TERMINAL 引用——不再本地手抄）。
const RUN_TERMINAL_SET = RUN_TERMINAL;
function isTerminalRunLocal(st) { return RUN_TERMINAL_SET.includes(String(st || '')); }

const INTERVENTION_META = {
  'approval-granted':   { label: '批准通过', cls: 'ok' },
  'approval-rejected':  { label: '驳回终止', cls: 'danger' },
  'approval-delegated': { label: '代批通过', cls: 'ok' },
  'grant-remembered':   { label: '授权记忆放行', cls: 'acc' },
  'approval-self':      { label: '自动审批放行', cls: 'ok' },
  'approval-escalated': { label: '转人工审批', cls: 'warn' },
  'approval-timeout':   { label: '审批超时', cls: 'danger' },
  'escalation-answer':  { label: '人工答复', cls: 'acc' },
  // #278 人工介入控制词表（手动继续/重派/修改下一步——主体+时间+旧值→新值可溯）。
  'manual-resume':      { label: '手动继续', cls: 'acc' },
  'manual-respawn':     { label: '重试当前节点', cls: 'acc' },
  'manual-plan-edit':   { label: '修改下一步', cls: 'warn' },
  // issue #324：openai CLI 登录 URL 透出（OpenAILoginRequired 事件——可点链接完成认证）。
  'agent-cli-login':    { label: 'openai 登录待完成', cls: 'warn' },
};

const ROLE_LABELS = {
  defer: 'defer 决策',
  decision: '决策',
  plan: '计划',
  verdict: '审批判决',
  'raw-session': '原始对话',
  acceptance: '验收',
  summary: '汇总',
  artifact: '产物',
};

function fmtTime(at) {
  if (!at) return '—';
  const s = String(at);
  return relAge(s) || s.slice(0, 19).replace('T', ' ');
}

function fmtBytes(n) {
  const b = Number(n) || 0;
  if (b <= 0) return '';
  if (b < 1024) return b + ' B';
  if (b < 1024 * 1024) return (b / 1024).toFixed(1) + ' KB';
  return (b / (1024 * 1024)).toFixed(2) + ' MB';
}

function docRouteOf(ref) {
  const s = String(ref || '').trim();
  const segs = s.split('/');
  if (segs[0] === 'Doc' && segs.length >= 3 && segs.slice(1).every(Boolean)) {
    return 'obj/Doc/' + encodeURIComponent(segs.slice(1, -1).join('/')) + '/' + encodeURIComponent(segs.at(-1));
  }
  if (segs.length >= 3 && segs[0] && segs[2]) {
    return 'doc/' + encodeURIComponent(segs[0]) + '/' + encodeURIComponent(segs[1] || 'global') + '/' +
      encodeURIComponent(segs.slice(2).join('/'));
  }
  return '';
}

export function runEvidenceHtml(run, trace, t = tr) {
  const r = { ...run, ...(trace?.run || {}) };
  const history = r.history || [];
  const nodes = new Map((r.nodes || []).map((node) => [node.phase, node.name]));
  const runbookRoutes = new Set([r.rollback?.docRef, ...(r.nodes || []).map((node) => node.rollback?.docRef)]
    .map(docRouteOf).filter(Boolean));
  const steps = history.filter((step) => step.to && step.from !== step.to);
  const failureSteps = history.filter((step) => /(?:error|failed|timeout|blocked|rejected|unverified)/i.test(step.on || ''));
  const events = (trace?.events || []).filter((e) => /^(error|fatal|critical)$/i.test(e.level));
  const approvals = (trace?.interventions || r.interventions || []).filter((item) => /^(approval-|grant-remembered)/.test(item.kind));
  const allArtifacts = trace?.artifacts || r.nodeArtifacts || [];
  const artifacts = allArtifacts.filter((item) =>
    item.phase === 'AwaitingApproval' || /^(plan|decision|verdict|diff)$/.test(item.role) || item.kind === 'DocumentDiff');
  const sessionRefs = new Map();
  const addSession = (sid, label, route) => {
    if (sid && !sessionRefs.has(sid)) sessionRefs.set(sid, { label, route });
  };
  for (const raw of trace?.rawSessions || r.rawSessions || []) {
    const ref = raw.docName && docRouteOf([raw.docKind || 'SessionLog', raw.docScope || 'global', raw.docName].join('/'));
    addSession(raw.sessionId, raw.node || raw.phase, ref);
  }
  for (const step of history) addSession(step.sessionId, nodes.get(step.to) || step.to);
  for (const verdict of r.nodeVerdicts || []) addSession(verdict.session, verdict.node || verdict.phase);
  addSession(r.sessionId, r.agent);
  const text = (value) => '<div class="small">' + esc(value) + '</div>';
  const empty = (value) => '<div class="small faint">' + esc(t(value)) + '</div>';
  const block = (label, body) => '<section><h3>' + esc(t(label)) + '</h3>' + body + '</section>';
  const title = r.status === 'triggered' && !r.phase ? t('已收到触发，尚未进入节点')
    : r.status === 'failed' ? t('执行失败')
      : r.status === 'converged' ? t('执行已完成') : runStatusWord(r);
  const lastVerdict = (r.nodeVerdicts || []).at(-1);
  let verification = '';
  for (const item of allArtifacts) {
    if (item.kind !== 'NodeResult' || item.role !== 'result') continue;
    try {
      const result = JSON.parse(item.summary || '{}');
      if (result.verified === false) {
        const { ready, desired } = result.observed || {};
        verification = t('验收未通过') + (Number.isFinite(ready) && Number.isFinite(desired)
          ? ' · ' + t('就绪副本') + ' ' + ready + '/' + desired : '');
      }
    } catch { /* Older node output may only contain a text summary. */ }
  }
  const conclusion = r.failureReason || r.verify?.note || lastVerdict?.note || verification;
  return '<div class="card run-evidence"><div class="card-h"><span class="h-title">' + esc(t('运行概览')) + '</span></div>' +
    '<div class="card-b run-evidence-grid">' +
    block('结论', '<strong>' + esc(title) + '</strong>' + (conclusion ? text(conclusion) : '')) +
    block('错误事件与执行错误',
      (events.map((e) => chipGo(e.type, 'event/' + encodeURIComponent(e.eventId), 'danger') +
        (e.note ? text(trunc(e.note, 320)) : '')).join('') +
       failureSteps.map((step) => text([step.on, step.note].filter(Boolean).join(' · '))).join('')) ||
      empty(trace && Array.isArray(trace.events) ? '暂无关联错误事件或执行错误' : '错误事件归档暂不可用')) +
    block('实际进入的节点', steps.length
      ? '<ol>' + steps.map((step) => '<li>' + esc(nodes.get(step.to) || step.to) + ' <span class="small faint">' +
        esc(step.on || '') + '</span></li>').join('') + '</ol>'
      : empty('没有节点进入记录')) +
    (runbookRoutes.size ? block('回滚手册', Array.from(runbookRoutes, (route) => chipGo(t('查看文档'), route, 'mute')).join(' ')) : '') +
    block('审批人与产物',
      ((isApprovalGate(r) ? text(t('等待审批')) : '') +
        approvals.map((item) => (item.eventId
          ? chipGo(item.decision || item.kind, 'event/' + encodeURIComponent(item.eventId), 'mute')
          : text(item.decision || item.kind)) + text(item.actor || t('审批人未记录')) +
          (item.content ? text(item.content) : '') +
          (docRouteOf(item.docRef) ? chipGo(t('审批文档'), docRouteOf(item.docRef), 'mute') : '')).join('') +
        artifacts.map((item) => {
          const ref = item.kind === 'NodeResult' ? '' : docRouteOf([item.kind, item.scope || 'global', item.name].join('/'));
          return (ref ? chipGo(item.name, ref, 'mute') : text(item.name || item.role)) +
            (item.summary ? text(trunc(item.summary, 320)) : '');
        }).join('')) || empty('暂无审批记录或审批产物')) +
    block('Agent 会话', Array.from(sessionRefs, ([sid, { label, route }]) =>
      '<div>' + (route || /^session[-_]/i.test(sid)
        ? chipGo(sid, route || 'headless/' + encodeURIComponent(sid), 'llm')
        : esc(sid)) + (label ? ' <span class="small faint">' + esc(label) + '</span>' : '') + '</div>'
    ).join('') || empty('没有已归档的 Agent 会话')) +
    '</div></div>';
}

/** 1. 触发溯源卡（为什么触发 + 失败原因 + 父 run 链）。 */
export function runTriggerTraceHtml(run, trace, tr0) {
  const t = tr0 || tr;
  const r = (trace && trace.run) || run || {};
  const tg = (trace && trace.trigger) || {};
  const type = String(tg.type || r.type || '');
  const involved = String(tg.involved || r.involved || '');
  const dedupKey = String(tg.dedupKey || r.dedupKey || '');
  const eventId = String(tg.eventId || r.eventId || '');
  const route = String(tg.route || r.route || '');
  const parentRun = Number(tg.parentRun != null ? tg.parentRun : r.parentRun) || 0;
  const startedAt = tg.startedAt || r.startedAt || '';
  const failureReason = String(r.failureReason || '');
  const failureEvidence = String(r.failureEvidence || '');

  const items = [];
  items.push('<span><span class="faint">' + esc(t('触发事件')) + '：</span>' +
    (type ? chip(type, 'acc') : '<span class="faint">—</span>') + '</span>');
  if (involved) {
    const invRoute = docRouteOf(involved);
    items.push('<span><span class="faint">' + esc(t('触发锚')) + '：</span>' +
      (invRoute ? chipGo(trunc(involved, 56), invRoute, 'mute', true, involved) : '<code class="mono">' + esc(involved) + '</code>') + '</span>');
  }
  if (eventId) {
    items.push('<span><span class="faint">' + esc(t('来源事件')) + '：</span>' +
      chipGo(trunc(eventId, 24), 'event/' + encodeURIComponent(eventId), 'mute', true, eventId) + '</span>');
  }
  if (parentRun > 0) {
    items.push('<span><span class="faint">' + esc(t('父运行')) + '：</span>' +
      '<span class="chip tiny acc mono">parent run #' + esc(String(parentRun)) + '</span></span>');
  }
  if (route) {
    items.push('<span class="small mono faint">' + esc(t('路由')) + ': ' + esc(route) + '</span>');
  }
  if (dedupKey) {
    items.push('<span class="small mono faint" title="dedupKey: ' + esc(trunc(dedupKey, 64)) + '">' +
      esc(t('合并去重标识')) + ': ' + esc(trunc(dedupKey, 48)) + '</span>');
  }
  if (startedAt) {
    items.push('<span class="small mono faint">' + esc(t('启动')) + ': ' + esc(fmtTime(startedAt)) + '</span>');
  }

  const failHtml = failureReason
    ? '<div class="small kx-margin-top-8px kx-padding-6px-8px kx-border-radius-6px kx-background-rgba-220-38-38-08 kx-color-var-danger-b91c1c">' +
      '<b>' + esc(t('异常/失败原因')) + '：</b>' + esc(failureReason) +
      (failureEvidence ? '<details class="mt-1"><summary class="small mono">' + esc(t('展开结构化失败证据')) + '</summary>' +
        '<pre class="mono small kx-white-space-pre-wrap kx-margin-4px-0-0">' + esc(failureEvidence) + '</pre></details>' : '') +
      '</div>'
    : '';

  return '<div class="card mb-3" data-run-trace-origin >' +
    '<div class="card-h"><span class="h-title">' + esc(t('触发溯源（为什么触发）')) + '</span>' +
    (r.deliveryStatus ? '<span class="h-right">' + chip(t('交付 ') + r.deliveryStatus, r.deliveryStatus === 'pushed' ? 'ok' : (r.deliveryStatus === 'local-only' ? 'warn' : 'mute')) + '</span>' : '') +
    '</div>' +
    '<div class="card-b"><div class="d-flex flex-wrap gap-2 align-items-center">' +
    items.join('') + '</div>' + failHtml + '</div></div>';
}

export function dispatchNoteOf(text, t = tr) {
  return String(text || '')
    .replace(/重新派发子任务\/引用节点（零子记录缺口(?:——同节点再发一次 spawn)?）/g,
      t('上次未能创建子任务，已请求重新派发'))
    .replace(/派发 join 复核续行（全子 run 终态）/g, t('所有子任务均已结束，继续执行'));
}

// 与 Go collectRunInterventions 的历史事件分类一致。展示文案取 INTERVENTION_META。
function historyIntervention(on) {
  switch (on) {
    case 'ApprovalGranted': return { kind: 'approval-granted', actor: 'human' };
    case 'ApprovalRejected': return { kind: 'approval-rejected', actor: 'human' };
    case 'grant-remembered': return { kind: on, actor: 'grant-memory' };
    case 'approval-escalate': return { kind: 'approval-escalated', actor: 'agent:ops_core_inner_agent' };
    case 'approval-timeout': return { kind: on, actor: 'system:timeout' };
    case 'escalation-answer': return { kind: on, actor: 'human' };
    case 'manual-resume':
    case 'manual-plan-edit': return { kind: on, actor: 'console-operator' };
    default: return null;
  }
}

/** 2. 归一化人工介入点列表（显式 interventions ∪ run.history ∪ store events，兼容老代历史 run）。 */
export function runInterventionsOf(run, store, trace) {
  const r = (trace && trace.run) || run || {};
  const list = [];
  const seen = new Set();
  const push = (iv) => {
    if (!iv || !iv.kind) return;
    const key = iv.eventId ? ('ev:' + iv.kind + ':' + iv.eventId) : (iv.kind + '|' + (iv.at || '') + '|' + (iv.actor || ''));
    if (seen.has(key)) return;
    seen.add(key);
    const meta = INTERVENTION_META[iv.kind] || { label: iv.decision || iv.kind, cls: 'mute' };
    list.push({
      id: String(iv.id || ('iv-' + (list.length + 1))),
      kind: String(iv.kind),
      label: iv.decision === '手动重新派发子任务' ? '重新派发子任务' : String(iv.decision || meta.label),
      cls: meta.cls,
      phase: String(iv.phase || 'AwaitingApproval'),
      actor: String(iv.actor || 'human'),
      delegatedBy: String(iv.delegatedBy || ''),
      at: String(iv.at || ''),
      content: /^manual-/.test(iv.kind) ? dispatchNoteOf(iv.content) : String(iv.content || ''),
      docRef: String(iv.docRef || ''),
      eventId: String(iv.eventId || ''),
      // issue #324：登录 URL 可点链接投影（agent-cli-login 形态；非 http 形态=空串不编造）。
      loginUrl: String(iv.loginUrl || ''),
    });
  };
  const explicit = (trace && Array.isArray(trace.interventions) ? trace.interventions : null)
    || (Array.isArray(r.interventions) ? r.interventions : []);
  for (const iv of explicit) push(iv);

  const hist = Array.isArray(r.history) ? r.history : [];
  for (const h of hist) {
    if (!h) continue;
    const action = historyIntervention(String(h.on || ''));
    if (!action) continue;
    const { kind, actor } = action;
    const at = String(h.at || '');
    const dupSameTime = list.some((x) => x.at && at && x.at === at &&
      (x.kind === kind || (kind === 'approval-granted' && (x.kind === 'approval-self' || x.kind === 'approval-delegated'))));
    if (dupSameTime) continue;
    push({
      kind,
      phase: String(h.from || h.to || 'AwaitingApproval'),
      actor: String(h.actor || actor),
      at,
      content: String(h.note || ''),
    });
  }

  const runNo = String(r.run != null ? r.run : (r.no != null ? r.no : ''));
  const events = (store && typeof store.events === 'function') ? (store.events() || []) : [];
  for (const e of events) {
    if (!e) continue;
    const eno = String(e.run != null ? e.run : (e.targetRun != null ? e.targetRun : ''));
    if (!runNo || eno !== runNo) continue;
    const event = { at: String(e.ts || e.at || ''), eventId: String(e.eventId || e.id || ''),
      actor: String(e.actor || e.source || 'human'), content: String(e.note || '') };
    switch (e.type) {
      case 'ApprovalGranted':
      case 'ApprovalRejected':
        push({ ...event, kind: historyIntervention(e.type).kind, phase: 'AwaitingApproval' });
        break;
      case 'EscalateAnswered':
        push({ ...event, kind: 'escalation-answer', phase: String(r.phase || '') });
        break;
      case 'OpenAILoginRequired': {
        const url = event.content.trim();
        push({ ...event, kind: 'agent-cli-login', phase: String(r.phase || ''), actor: 'openai-cli',
          decision: tr('openai 登录待完成'), content: url, loginUrl: /^https?:\/\//i.test(url) ? url : '' });
        break;
      }
    }
  }
  return list.sort((a, b) => a.at.localeCompare(b.at));
}

/** 独立的人工介入节点行 HTML（主体 + 时间 + 内容 + 关联文档，一等节点渲染）。 */
export function wfRunInterventionRowsHtml(interventions, tr0) {
  const t = tr0 || tr;
  const rows = Array.isArray(interventions) ? interventions : [];
  if (!rows.length) return '';
  return rows.map((iv) => {
    const docRoute = docRouteOf(iv.docRef);
    const docChip = docRoute ? chipGo(trunc(iv.docRef, 36), docRoute, 'mute', true, iv.docRef) : '';
    const evChip = iv.eventId ? chipGo('event/' + trunc(iv.eventId, 16), 'event/' + encodeURIComponent(iv.eventId), 'mute', true, iv.eventId) : '';
    const actorText = iv.actor + (iv.delegatedBy ? '（代 ' + iv.delegatedBy + '）' : '');
    const contentText = iv.content || iv.label;
    // issue #324 需求 1②：openai CLI 登录 URL（agent-cli-login 形态）渲染为可点链接
    // ——用户点开完成认证后宿主轮询自动续跑；非 http 形态=诚实只留文本不编造链接。
    const loginLink = iv.kind === 'agent-cli-login' && iv.loginUrl
      ? '<a class="fw-600" href="' + esc(iv.loginUrl) + '" target="_blank" rel="noopener noreferrer" data-login-url="1">' + esc(t('打开登录链接完成认证')) + '</a>'
      : '';
    const contentHtml = loginLink || esc(trunc(contentText, 160));
    return '<div class="wfv-node wfv-human-node kx-display-flex kx-flex-wrap-wrap kx-align-items-center kx-gap-6px kx-border-1px-dashed-rgba-37-99-235-45 kx-background-rgba-37-99-235-04 kx-border-radius-8px kx-padding-6px-8px kx-margin-bottom-6px" data-rn-intervention="' + esc(iv.id) + '" ' +
      '>' +
      '<span class="chip tiny acc">' + esc(t('人工介入')) + '</span>' +
      '<span class="chip tiny ' + esc(iv.cls) + '">' + esc(t(iv.label)) + '</span>' +
      (iv.phase ? '<span class="chip tiny mute">' + esc(iv.phase) + '</span>' : '') +
      '<span class="small mono" data-iv-actor><b>' + esc(actorText) + '</b></span>' +
      '<span class="small faint mono" data-iv-at>' + esc(fmtTime(iv.at)) + '</span>' +
      '<span class="small kit-flex-a" data-iv-content >' + contentHtml + '</span>' +
      '<span class="d-flex flex-wrap gap-2 ml-auto">' + docChip + evChip + '</span>' +
      '</div>';
  }).join('');
}

/** 3. 节点显式产物匹配（与 wfNodeDocAnchorsInRegistry 合并，补齐 defer 决策文档与身份命名文档）。 */
export function wfNodeExplicitArtifacts(run, node, trace) {
  const all = (trace && Array.isArray(trace.artifacts) ? trace.artifacts : null)
    || (run && Array.isArray(run.nodeArtifacts) ? run.nodeArtifacts : []);
  if (!all.length || !node) return [];
  const nName = String(node.name || '').toLowerCase();
  const nKey = String(node.key || '').toLowerCase();
  const nPhase = String(node.phase || '').toLowerCase();
  const out = [];
  for (const a of all) {
    if (!a || !a.kind || !a.name) continue;
    const an = String(a.node || '').toLowerCase();
    const ap = String(a.phase || '').toLowerCase();
    const hitNode = an && (an === nName || an === nKey);
    const hitPhase = !an && ap && ap === nPhase;
    if (!hitNode && !hitPhase) continue;
    out.push({
      kind: String(a.kind),
      scope: String(a.scope || 'global'),
      name: String(a.name),
      role: String(a.role || ''),
      summary: String(a.summary || ''),
      from: ROLE_LABELS[a.role] || '节点产物',
    });
  }
  return out;
}

/** 4. run 结构化关联图（Commit · Issue · 产出文档 · 运行链）。 */
export function runRelationsGraphHtml(run, trace, objects, tr0) {
  const t = tr0 || tr;
  const r = (trace && trace.run) || run || {};
  const rel = (trace && trace.relations) || r.relations || {};
  const commits = Array.isArray(rel.commits) ? rel.commits : [];
  const issues = Array.isArray(rel.issues) ? rel.issues : [];
  const docs = Array.isArray(rel.docs) ? rel.docs
    : (Array.isArray(trace && trace.artifacts) ? trace.artifacts : (Array.isArray(r.nodeArtifacts) ? r.nodeArtifacts : []));
  const subRuns = Array.isArray(rel.subRuns) ? rel.subRuns : (Array.isArray(r.subRuns) ? r.subRuns : []);
  const parentRun = Number(rel.parentRun != null ? rel.parentRun : r.parentRun) || 0;

  // #374：issue 外链仓名单点解析——involved 末段=workflow 名（timer 父 run 形态）不可信，
  // 走 runIssueAnchorOf（自身可信锚 → 关联账行内锚 → 缺席）；无可靠仓名=不拼外链（零编造）。
  const wfBase = String(r.workflow || r.name || '').includes('/')
    ? String(r.workflow || r.name || '').slice(String(r.workflow || r.name || '').lastIndexOf('/') + 1)
    : String(r.workflow || r.name || '');
  const trustRepo = (repo) => String(repo || '') !== '' && String(repo) !== wfBase;
  const anchor = runIssueAnchorOf(r, trace);
  const finalIssues = issues.map((it) => {
    if (!it) return it;
    // 入库 Repo 可能是 timer 父 run 的 workflow 名形态——不可信时以锚为准；无锚=清空（不拼外链）。
    if (!trustRepo(it.repo)) {
      const rep = anchor ? anchor.repo : '';
      const num = Number(it.number || it.key) || (anchor ? anchor.number : 0);
      if (!rep) return Object.assign({}, it, { repo: '', url: '' });
      return Object.assign({}, it, {
        repo: rep,
        number: num,
        url: it.url && trustRepo((String(it.url).match(/\/([^/]+)\/issues\/\d+$/) || [])[1] || '')
          ? it.url
          : 'https://github.com/friddle-self-recursive-agent/' + rep + '/issues/' + num,
      });
    }
    return it;
  });
  if (!finalIssues.length && anchor) {
    finalIssues.push({
      repo: anchor.repo, number: anchor.number, key: String(anchor.number), involved: String(r.involved || ''),
      url: 'https://github.com/friddle-self-recursive-agent/' + anchor.repo + '/issues/' + anchor.number,
    });
  }

  const commitsHtml = commits.length
    ? commits.map((c) => {
      const shortSha = String(c.short || String(c.sha || '').slice(0, 7));
      const shaEl = c.url
        ? '<a class="chip acc tiny mono" href="' + esc(c.url) + '" target="_blank" rel="noopener">' + esc(shortSha) + ' ↗</a>'
        : '<span class="chip acc tiny mono">' + esc(shortSha) + '</span>';
      const files = Array.isArray(c.files) ? c.files : [];
      const filesHtml = files.length
        ? '<details class="small mt-05"><summary class="faint">' + esc(t('改动文件（') + files.length + t('）')) + '</summary>' +
          '<div class="mono small mt-05">' + files.map((f) => '<div>' + esc(f) + '</div>').join('') + '</div></details>'
        : '';
      return '<div class="mini-row" data-rel-commit="' + esc(String(c.sha || '')) + '">' +
        '<div class="mr-main w-100">' + shaEl +
        (c.branch ? ' <span class="chip tiny mute mono">' + esc(c.branch) + '</span>' : '') +
        (c.repo ? ' <span class="small faint mono">' + esc(c.repo) + '</span>' : '') +
        (c.message ? '<div class="small mt-05">' + esc(trunc(c.message, 120)) + '</div>' : '') +
        filesHtml + '</div></div>';
    }).join('')
    : '<div class="small faint">' + esc(t('本 run 暂无关联 commit（非代码改动或尚未提交）。')) + '</div>';

  const issuesHtml = finalIssues.length
    ? '<div class="d-flex flex-wrap gap-2">' + finalIssues.map((it) => {
      const label = (it.repo ? it.repo + '#' : '#') + String(it.number || it.key || '');
      const act = it.action ? ' [' + it.action + ']' : '';
      const title = it.title ? ' · ' + trunc(it.title, 40) : '';
      const cls = it.action === 'defer' ? 'warn' : 'acc';
      return it.url
        ? '<a class="chip tiny ' + cls + '" data-rel-issue="' + esc(String(it.key || it.number || '')) + '" href="' + esc(it.url) + '" target="_blank" rel="noopener" title="' + esc(it.title || it.url) + '">' + esc(label + act + title) + ' ↗</a>'
        : '<span class="chip tiny ' + cls + '" data-rel-issue="' + esc(String(it.key || it.number || '')) + '">' + esc(label + act + title) + '</span>';
    }).join('') + '</div>'
    : '<div class="small faint">' + esc(t('本 run 暂无关联 issue。')) + '</div>';

  const docsHtml = docs.length
    ? '<div class="d-flex flex-wrap gap-2">' + docs.map((d) => {
      const roleTag = ROLE_LABELS[d.role] ? '（' + ROLE_LABELS[d.role] + '）' : '';
      const route = 'doc/' + encodeURIComponent(String(d.kind)) + '/' + encodeURIComponent(String(d.scope || 'global')) + '/' + encodeURIComponent(String(d.name));
      return chipGo(d.kind + '/' + trunc(d.name, 36) + roleTag, route, d.role === 'defer' ? 'warn' : 'acc', true, d.kind + '/' + (d.scope || 'global') + '/' + d.name);
    }).join('') + '</div>'
    : '<div class="small faint">' + esc(t('本 run 暂无登记的写入文档。')) + '</div>';

  const chainHtml = (parentRun > 0 || subRuns.length)
    ? '<div class="mt-25"><div class="panel-h">' + esc(t('关联运行链')) + '</div><div class="d-flex flex-wrap gap-2">' +
      (parentRun > 0 ? '<span class="chip tiny mute mono">parent #' + esc(String(parentRun)) + '</span>' : '') +
      subRuns.map((s) => {
        const srNo = s && (s.run || s.Run);
        const srWf = String((s && (s.workflow || s.Workflow)) || r.workflow || '');
        const srSt = String((s && (s.status || s.Status)) || '');
        const srKey = String((s && (s.itemKey || s.ItemKey)) || '');
        const label = 'sub #' + srNo + (srKey ? ' (#' + srKey + ')' : '') + (srSt ? ' · ' + srSt : '');
        return srNo && srWf
          ? chipGo(label, 'wf/' + encodeURIComponent(srWf) + '/r/' + encodeURIComponent(String(srNo)), srSt === 'converged' ? 'ok' : (srSt === 'failed' ? 'danger' : 'mute'), true)
          : '<span class="chip tiny mute mono">' + esc(label) + '</span>';
      }).join('') + '</div></div>'
    : '';

  return '<div class="card mb-4" data-run-relations-graph >' +
    '<div class="card-h"><span class="h-title">' + esc(t('关联图（Commit · Issue · 文档）')) + '</span>' +
    '<span class="h-right">' +
    chip(commits.length + ' commit', commits.length ? 'ok' : 'mute') + ' ' +
    chip(finalIssues.length + ' issue', finalIssues.length ? 'acc' : 'mute') + ' ' +
    chip(docs.length + ' ' + t('文档'), docs.length ? 'acc' : 'mute') +
    '</span></div>' +
    '<div class="card-b">' +
    '<div class="mb-25"><div class="panel-h">' + esc(t('Commit 关联')) + '</div>' + commitsHtml + '</div>' +
    '<div class="mb-25"><div class="panel-h">' + esc(t('Issue 关联')) + '</div>' + issuesHtml + '</div>' +
    '<div><div class="panel-h">' + esc(t('写入文档')) + '</div>' + docsHtml + '</div>' +
    chainHtml +
    '</div></div>';
}

/** 5. 原始会话对话（Raw SessionLog）展开区 + 清理策略注记。 */
/** raw session 行 sessionId→执行会话下钻 chip（#/headless/:sid，#51 会话锚同款形态——
 * 只认真实 session-*（dsh 会话 id）；inner:/pid: 等任务锚不出 chip，退回原文展示）。 */
export function rawSessionIdChip(sid) {
  const s = String(sid || '');
  if (!/^session[-_]/i.test(s)) return '';
  return chipGo(tr('下钻会话'), 'headless/' + encodeURIComponent(s), 'llm', true,
    tr('Headless 执行会话（对话与行为过程）'));
}

export function runRawSessionsHtml(run, trace, tr0) {
  const t = tr0 || tr;
  const r = (trace && trace.run) || run || {};
  const list = (trace && Array.isArray(trace.rawSessions) ? trace.rawSessions : null)
    || (Array.isArray(r.rawSessions) ? r.rawSessions : []);
  const policy = trace && trace.cleanupPolicy;
  const policyNote = policy
    ? '<span class="small faint">' + esc(t('自动清理：') + (policy.enabled ? t('开启（') + policy.retentionDays + t(' 天）') : t('关闭（默认全量留痕）')) +
      ' · ' + String(policy.workflow || 'runtime-artifact-cleanup')) + '</span>'
    : '';

  const body = list.length
    ? list.map((rs) => {
      const docName = String(rs.docName || '');
      const docScope = String(rs.docScope || 'global');
      const docKind = String(rs.docKind || 'SessionLog');
      const sizeStr = fmtBytes(rs.bytes);
      return '<div class="wfv-raw-item kx-border-1px-solid-rgba-0-0-0-08 kx-border-radius-8px kx-padding-8px kx-margin-bottom-8px" data-raw-sess-row="' + esc(docName) + '">' +
        '<div class="d-flex flex-wrap align-items-center gap-2">' +
        '<span class="mono fw-600">' + esc(rs.node || docName) + '</span>' +
        (rs.phase ? chip(rs.phase, 'mute') : '') +
        (rs.sessionId
          ? (rawSessionIdChip(rs.sessionId)
            || '<span class="small mono faint">' + esc(rs.sessionId) + '</span>')
          : '') +
        (sizeStr ? chip(sizeStr, 'mute') : '') +
        (rs.capturedAt ? '<span class="small mono faint">' + esc(fmtTime(rs.capturedAt)) + '</span>' : '') +
        '<span  class="kx-display-flex kx-gap-6px kx-margin-left-auto">' +
        '<button type="button" class="btn btn-ghost sm" data-raw-sess-toggle="' + esc(docName) + '" data-raw-sess-scope="' + esc(docScope) + '">' + esc(t('展开原始对话')) + '</button>' +
        chipGo(t('打开文档'), 'doc/' + encodeURIComponent(docKind) + '/' + encodeURIComponent(docScope) + '/' + encodeURIComponent(docName), 'mute', true) +
        '</span></div>' +
        (rs.sourcePath ? '<div class="small mono faint mt-1">' + esc(t('源文件：') + rs.sourcePath) + '</div>' : '') +
        '<div class="d-none mt-2" data-raw-sess-body="' + esc(docName) + '"></div>' +
        '</div>';
    }).join('')
    : '<div class="small faint">' + esc(t('本 run 暂无原始会话写入（service/agent 会话完成后原文自动存入 SessionLog）。')) + '</div>';

  return '<div class="card mb-4" data-run-raw-sessions-card >' +
    '<div class="card-h"><span class="h-title">' + esc(t('原始会话对话（Raw Transcript）')) + '</span>' +
    '<span class="h-right">' + policyNote + '</span></div>' +
    '<div class="card-b">' + body + '</div></div>';
}

/* ── #285 bug(run 视图)：节点产物单点映射 / note 格式化 / 中文状态徽标 / 节点自耗时 / bind 判决 ──
 * 缺陷复现（#/wf/gh-issue-trigger/r/26597）：产物 chips 全节点复读、merge-results 副标裸吐
 * JSON、repo-push 无相位徽标、bind 判决不可见。以下纯函数为零 DOM 单点，node --test 直测。 */

/** #285 产物→节点单点映射：显式 node 命中 → 相位唯一命中 → 名称唯一命中；
 * 三级都未定位=落 run 级一次呈现（不再整 run 产物在每节点复读）。
 * 返回 { ofNode: Map<nodeKey, docs[]>, unlocated: docs[] }；docs 元素 {kind,scope,name,role,summary}。
 * 一个产物只挂一个节点：显式 node 多节点同名时取首个（声明表 name 唯一）；名称命中要求唯一命中。 */
export function runNodeArtifactsOf(run, nodes, trace) {
  const all = (trace && Array.isArray(trace.artifacts) ? trace.artifacts : null)
    || (run && Array.isArray(run.nodeArtifacts) ? run.nodeArtifacts : []);
  const list = (Array.isArray(nodes) ? nodes : []);
  const ofNode = new Map(); // nodeKey → [{kind,scope,name,role,summary}]
  const unlocated = [];
  const seenNode = new Map(); // nodeKey → 'kind/name' 去重
  const seenUn = new Set();
  const pushTo = (key, a) => {
    const doc = { kind: String(a.kind), scope: String(a.scope || 'global'), name: String(a.name), role: String(a.role || ''), summary: String(a.summary || '') };
    if (a.attempt) doc.attempt = String(a.attempt);
    if (key) {
      const k = String(key);
      const dedup = seenNode.get(k) || new Set();
      const sig = JSON.stringify([doc.kind, doc.scope, doc.name, doc.attempt]);
      if (!dedup.has(sig)) { dedup.add(sig); seenNode.set(k, dedup); if (!ofNode.has(k)) ofNode.set(k, []); ofNode.get(k).push(doc); }
    } else {
      const sig = JSON.stringify([doc.kind, doc.scope, doc.name, doc.attempt]);
      if (!seenUn.has(sig)) { seenUn.add(sig); unlocated.push(doc); }
    }
  };
  for (const a of all) {
    if (!a || !a.kind || !a.name) continue;
    const an = String(a.node || '').trim().toLowerCase();
    const ap = String(a.phase || '').trim().toLowerCase();
    const nm = String(a.name).toLowerCase();
    // ① 显式 node 字段：与节点 name/key 精确比对（后端 NodeArtifact.Node 同词域）。
    if (an) {
      const hit = list.find((n) => String(n.name || '').toLowerCase() === an || String(n.key || '').toLowerCase() === an);
      if (hit) { pushTo(hit.key, a); continue; }
    }
    // ② 相位唯一命中：artifact.phase 与唯一一个节点相位一致才挂（多节点同相位=不猜）。
    if (ap) {
      const hits = list.filter((n) => String(n.phase || '').toLowerCase() === ap);
      if (hits.length === 1) { pushTo(hits[0].key, a); continue; }
      if (hits.length > 1) { pushTo('', a); continue; }
    }
    // ③ 名称唯一命中：产物名内嵌节点词（engineInnerDocName 'inneragent-<node>-run<N>' /
    // raw session 'session-raw-run<N>-<node>' 形态）且全声明表唯一命中才挂。
    const byName = list.filter((n) => {
      const nn = String(n.name || '').toLowerCase();
      return nn.length >= 3 && nm.includes(nn);
    });
    if (byName.length === 1) { pushTo(byName[0].key, a); continue; }
    // ④ 未定位：run 级一次呈现（不逐节点复读）。
    pushTo('', a);
  }
  return { ofNode, unlocated };
}

/** #285 节点轨迹词格式化：merge-results 类节点 note 是结构化 JSON（{"parentRun":N,"children":[…]}）
 * ——解析后父/子 run 链接化（chipGo → wf/<wf>/r/<n>），不再裸吐原始 JSON；
 * 非 JSON / 解析失败=原文转义截断（诚实降级零编造）。 */
export function runNodeNoteHtml(note, wfName, tr0) {
  const t = tr0 || tr;
  const raw = String(note == null ? '' : note).trim();
  if (!raw) return '';
  if (raw.startsWith('{') || raw.startsWith('[{')) {
    try {
      const o = JSON.parse(raw);
      const children = Array.isArray(o && o.children) ? o.children : [];
      const parent = Number(o && o.parentRun) || 0;
      if (parent > 0 || children.length) {
        const wf = encodeURIComponent(String(wfName || ''));
        const parts = [];
        if (parent > 0) parts.push(chipGo(t('父 run #') + parent, 'wf/' + wf + '/r/' + parent, 'mute', true, t('父运行')));
        for (const c of children) {
          const no = c && (c.run || c.Run);
          const key = String((c && (c.itemKey || c.ItemKey)) || '');
          const st = String((c && (c.status || c.Status)) || '');
          if (!no) continue;
          const label = t('子 run #') + no + (key ? '（#' + key + '）' : '') + (st ? ' · ' + st : '');
          parts.push(chipGo(label, 'wf/' + wf + '/r/' + no, st === 'converged' ? 'ok' : 'mute', true));
        }
        // children/parentRun 之外的剩余标量字段（action/decision 等）仍给人话小字，不丢信息。
        const rest = Object.keys(o || {}).filter((k) => k !== 'parentRun' && k !== 'children')
          .map((k) => k + '=' + String(o[k])).join(' · ');
        return parts.join(' ') + (rest ? ' <span class="small faint mono">' + esc(trunc(rest, 80)) + '</span>' : '');
      }
    } catch { /* 非 JSON=原文走词 */ }
  }
  return '<span class="small faint">' + esc(trunc(raw, 120)) + '</span>';
}

/** #285 节点状态徽标（恒中文词，收束 run 不残留 Idle/英文相位词）：
 * 当前相位=run 级人话状态词（runStatusWord）；到过=「已走过」；
 * 终态 run 未到过的节点=「未到达」（不再冒 Idle）；在途未到过=不出徽标（尚未发生不给词）。 */
export function runNodeStateBadge(run, node, visitedKeys) {
  const st = String((run && run.status) || '');
  const cur = String((run && run.phase) || '');
  const visited = visitedKeys instanceof Set ? visitedKeys : new Set();
  if (String(node.phase || '') === cur && !isTerminalRunLocal(st)) {
    return chip(runStatusWord(run), 'acc'); // 人话状态词（等审批/运行中/已挂起…）
  }
  if (visited.has(String(node.key || ''))) return chip('已走过', 'ok');
  if (isTerminalRunLocal(st)) return chip('未到达', 'mute'); // 收束 run：缺席相位诚实「未到达」，不残留 Idle
  return '';
}

/** #285 节点自耗时（history 自耗时口径）：相邻两条 history 行的时间差记到前一行 to 相位头上的
 * 节点（末行无后继不计——终态词不是节点）。返回 Map<nodeKey, ms>（缺席=无表项，不冒 0）。 */
export function runNodeDurationsOf(run, nodes) {
  const hist = (Array.isArray(run && run.history) ? run.history : [])
    .filter((h) => h && h.at).slice()
    .sort((a, b) => String(a.at).localeCompare(String(b.at)));
  const byPhase = new Map();
  for (let i = 0; i + 1 < hist.length; i++) {
    const t0 = Date.parse(String(hist[i].at));
    const t1 = Date.parse(String(hist[i + 1].at));
    if (!Number.isFinite(t0) || !Number.isFinite(t1) || t1 <= t0) continue;
    const ph = String(hist[i].to || '');
    if (!ph) continue;
    byPhase.set(ph, (byPhase.get(ph) || 0) + (t1 - t0));
  }
  const out = new Map();
  for (const n of (Array.isArray(nodes) ? nodes : [])) {
    const ms = byPhase.get(String(n.phase || ''));
    if (ms) out.set(String(n.key), ms);
  }
  return out;
}

/** 时长形态（#285/#282 共用）：ms→'42s'/'3m05s'/'1h02m'；非法/非正=空串（不编造）。 */
export function fmtDurationWords(ms) {
  const s = Math.round((Number(ms) || 0) / 1000);
  if (!(s > 0)) return '';
  if (s < 60) return s + 's';
  const m = Math.floor(s / 60), sec = s % 60;
  if (m < 60) return m + 'm' + String(sec).padStart(2, '0') + 's';
  return Math.floor(m / 60) + 'h' + String(m % 60).padStart(2, '0') + 'm';
}

/** #353 P2 验收证据结构化面板（run.verify.findings 逐条 pass/fail 稿）：
 * 判据「通过与否都应有结构化 findings 稿（条件逐条 pass/fail）」——绿的时候证据面不再为空。
 * ✓=pass / △=warn / ✗=error；无 verify 投影=空串。 */
export function runVerifyEvidenceHtml(run, tr0) {
  const t = tr0 || tr;
  const v = run && run.verify;
  if (!v || typeof v !== 'object') return '';
  const rows = Array.isArray(v.findings) ? v.findings : [];
  if (!rows.length) return '';
  const pass = rows.filter((f) => f && f.severity === 'pass').length;
  const warn = rows.filter((f) => f && f.severity === 'warn').length;
  const fail = rows.filter((f) => f && f.severity !== 'pass' && f.severity !== 'warn').length;
  const line = (f) => {
    const sev = String(f.severity || 'error');
    const mark = sev === 'pass' ? '✓' : (sev === 'warn' ? '△' : '✗');
    const loc = f.file ? String(f.file) + (f.line ? ':' + f.line : '') : '';
    return '<div class="small mono kx-margin-top-2px kx-display-flex kx-gap-6px kx-align-items-baseline">' +
      '<span>' + esc(mark) + '</span>' +
      '<b class="mono">' + esc(trunc(String(f.rule || ''), 48)) + '</b>' +
      (loc ? '<span class="faint">' + esc(trunc(loc, 48)) + '</span>' : '') +
      (f.message ? '<span class="faint kx-flex-1-1-200px">' + esc(trunc(String(f.message), 120)) + '</span>' : '') +
      '</div>';
  };
  const head = '<div class="d-flex gap-2 align-items-center flex-wrap mb-1">' +
    chip(v.ok ? t('验收通过') : t('验收未通过'), v.ok ? 'ok' : 'danger') +
    (pass ? chip(pass + ' pass', 'ok') : '') +
    (warn ? chip(warn + ' warn', 'warn') : '') +
    (fail ? chip(fail + ' fail', 'danger') : '') +
    (Number(v.unbound) ? chip(t('unbound ') + v.unbound, 'danger') : '') +
    (v.auditId ? '<span class="small mono faint" title="' + esc(t('审核结果句柄')) + '">' + esc(trunc(String(v.auditId), 20)) + '</span>' : '') +
    '</div>' +
    (v.note ? '<div class="small faint mb-1">' + esc(trunc(String(v.note), 200)) + '</div>' : '');
  return '<div class="mt-2" data-run-verify-evidence ><div class="panel-h">' +
    esc(t('验收证据（条件逐条 pass/fail）')) + '</div>' + head +
    '<div  class="kx-border-1px-solid-rgba-0-0-0-08 kx-border-radius-8px kx-padding-8px">' + rows.map(line).join('') + '</div></div>';
}

/** #285 bind/defer 判决行：relations.issues 中 action=defer（含 judge:bind→needs-friddle 人工裁决）
 * 一行一判决（issue 锚 + 判决词 + 理由摘要）；bind 项给人工裁决入口（深链 approvals/<runNo>，联动 #284）。
 * 无判决=空串（不装卡）。 */
export function runBindVerdictsHtml(run, trace, tr0) {
  const t = tr0 || tr;
  const rel = (trace && trace.relations) || (run && run.relations) || {};
  const issues = Array.isArray(rel.issues) ? rel.issues : [];
  const rows = issues.filter((it) => it && (String(it.action || '') === 'defer' || it.bind === true));
  if (!rows.length) return '';
  const runNo = String((run && (run.run != null ? run.run : run.no)) || '');
  const body = rows.map((it) => {
    const reason = String(it.reason || '');
    const isBind = it.bind === true || /judge:\s*bind|needs-friddle/i.test(reason);
    const label = (it.repo ? it.repo + '#' : '#') + String(it.number || it.key || '');
    const title = it.title ? ' · ' + trunc(it.title, 40) : '';
    return '<div class="wfv-node kx-display-flex kx-flex-wrap-wrap kx-align-items-center kx-gap-6px kx-border-1px-dashed-rgba-217-119-6-45 kx-background-rgba-217-119-6-05 kx-border-radius-8px kx-padding-6px-8px kx-margin-bottom-6px" data-run-bind-verdict="' + esc(String(it.key || it.number || '')) + '" ' +
      '>' +
      '<span class="chip tiny ' + (isBind ? 'warn' : 'mute') + ' mono">' + esc(label + title) + '</span>' +
      (isBind ? chip(t('bind 需人工裁决'), 'warn') : chip('defer 暂缓', 'mute')) +
      (reason ? '<span class="small faint kit-flex-a"  title="' + esc(reason) + '">' + esc(trunc(reason, 100)) + '</span>' : '') +
      (isBind && runNo ? chipGo(t('去裁决'), 'approvals/' + encodeURIComponent(runNo), 'warn', true, t('人工裁决入口（审批屏）')) : '') +
      '</div>';
  }).join('');
  return '<div class="mt-2" data-run-bind-verdicts ><div class="panel-h">' + esc(t('bind/defer 判决（needs-friddle 项给人工裁决入口）')) + '</div>' + body + '</div>';
}

/* ── #282 feat(run 视图)：run 运行时长与 token 消耗统计（列表列 + 详情顶部统计卡）──
 * 口径：token=run.llmSnapshots 逐条求和，键域 inputTokens/outputTokens/cacheReadTokens/
 * cacheWriteTokens 与 chat-nodes.js usageTotal 同口径；数据缺席=「无记录」不是 0。
 * 时长：startedAt→终态（history 末行 at）；挂起中=「已挂起 Xm」（等待时长口径，卡死一眼可见）。 */

/** #282 token 数求和单条（usage 对象四键域——与 chat-nodes.usageTotal 完全同口径）。 */
function usageSum4(u) {
  const o = (u && typeof u === 'object') ? u : {};
  return ['inputTokens', 'outputTokens', 'cacheReadTokens', 'cacheWriteTokens']
    .reduce((sum, k) => sum + (Number.isFinite(Number(o[k])) ? Number(o[k]) : 0), 0);
}

/** 千分位形态（#282 token 计数展示）。 */
export function fmtTokenNum(n) {
  const v = Math.round(Number(n) || 0);
  return String(v).replace(/\B(?=(\d{3})+(?!\d))/g, ',');
}

/** #282 run token 汇总：llmSnapshots 全量求和（快照.tokens 形态优先，顶层兼容）。
 * 无快照/全缺 tokens=返回 null（读侧显式「无记录」，不是 0——零编造纪律）。 */
export function runTokensTotalOf(run) {
  const snaps = (run && Array.isArray(run.llmSnapshots)) ? run.llmSnapshots : [];
  if (!snaps.length) return null;
  const acc = { input: 0, output: 0, cacheRead: 0, cacheWrite: 0 };
  let counted = 0;
  for (const s of snaps) {
    if (!s) continue;
    const u = (s.tokens && typeof s.tokens === 'object') ? s.tokens : s; // tokens 形态缺席=顶层兼容一次
    const i = Number(u.inputTokens) || 0, o = Number(u.outputTokens) || 0;
    const cr = Number(u.cacheReadTokens) || 0, cw = Number(u.cacheWriteTokens) || 0;
    if (!(Number.isFinite(Number(u.inputTokens)) || Number.isFinite(Number(u.outputTokens)) ||
      Number.isFinite(Number(u.cacheReadTokens)) || Number.isFinite(Number(u.cacheWriteTokens)))) continue;
    counted++;
    acc.input += i; acc.output += o; acc.cacheRead += cr; acc.cacheWrite += cw;
  }
  if (!counted) return null; // 有快照但全无 tokens=仍是「无记录」
  return {
    calls: snaps.length,
    input: acc.input, output: acc.output, cacheRead: acc.cacheRead, cacheWrite: acc.cacheWrite,
    total: usageSum4({ inputTokens: acc.input, outputTokens: acc.output, cacheReadTokens: acc.cacheRead, cacheWriteTokens: acc.cacheWrite }),
  };
}

/** #282 分节点 token 明细行（llmSnapshots 按 node 聚合，保首次出现序）。返回 [{node,calls,total}]。 */
export function runTokenRowsOf(run) {
  const snaps = (run && Array.isArray(run.llmSnapshots)) ? run.llmSnapshots : [];
  const order = [];
  const byNode = new Map();
  for (const s of snaps) {
    if (!s) continue;
    const key = String(s.node || '—');
    const u = (s.tokens && typeof s.tokens === 'object') ? s.tokens : s;
    const total = usageSum4(u);
    if (!byNode.has(key)) { byNode.set(key, { node: key, calls: 0, total: 0 }); order.push(key); }
    const row = byNode.get(key);
    row.calls++;
    row.total += total;
  }
  return order.map((k) => byNode.get(k));
}

/** #282 run 时长形态：终态=startedAt→history 末行 at；挂起=「已挂起 Xm」（等待时长口径）；
 * 在途=已运行 Xm；startedAt 缺席=「无记录」（不是 0）。nowMs 可注入（node 直测）。 */
export function runDurationOf(run, nowMs) {
  const now = Number.isFinite(Number(nowMs)) ? Number(nowMs) : Date.now();
  const started = Date.parse(String((run && (run.startedAt || run.at || run.ts)) || ''));
  if (!Number.isFinite(started)) return { word: '无记录', hanging: false, missing: true };
  const st = String((run && run.status) || '');
  if (st === 'triggered' && !run.phase && !run.history?.length) {
    return { word: '尚未开始', hanging: false, missing: true };
  }
  if (String(st) === 'suspended') {
    const w = fmtDurationWords(now - started);
    return { word: (w ? '已挂起 ' + w : '已挂起'), hanging: true, missing: false };
  }
  let endMs = now;
  if (isTerminalRunLocal(st)) {
    const hist = (Array.isArray(run && run.history) ? run.history : []).filter((h) => h && h.at);
    const last = hist.length ? Date.parse(String(hist[hist.length - 1].at)) : NaN;
    if (!Number.isFinite(last) || last < started) return { word: '无记录', hanging: false, missing: true };
    endMs = last;
  }
  if (endMs - started >= 0 && endMs - started < 500) return { word: '<1s', hanging: false, missing: false };
  return { word: fmtDurationWords(endMs - started) || '无记录', hanging: false, missing: endMs - started <= 0 };
}

/** #282 run 详情顶部统计卡：时长 + token 消耗（总量 + 分节点 <details> 明细）。
 * 数据缺席显式「无记录」——不冒 0 不装卡内容。 */
export function runStatsCardHtml(run, tr0) {
  const t = tr0 || tr;
  const r = run || {};
  const dur = runDurationOf(r);
  const tok = runTokensTotalOf(r);
  const tokRows = tok ? runTokenRowsOf(r).filter((x) => x.total > 0) : [];
  const detail = tokRows.length
    ? '<details class="mt-15"><summary class="small faint">' + esc(t('分节点 token 明细')) + '</summary>' +
      '<div class="mono small mt-1">' + tokRows.map((x) =>
        '<div>' + esc(x.node) + ' · ' + esc(t('次') + ' ') + x.calls + ' · ' + fmtTokenNum(x.total) + '</div>').join('') + '</div></details>'
    : '';
  return '<div class="card mb-3" data-run-stats-card >' +
    '<div class="card-h"><span class="h-title">' + esc(t('运行统计')) + '</span>' +
    '<span class="h-right">' + (dur.hanging ? chip(dur.word, 'warn') : chip(t('时长 ') + dur.word, dur.missing ? 'mute' : 'acc')) + '</span></div>' +
    '<div class="card-b"><div class="run-stat-grid">' +
    '<span><span class="faint">' + esc(t('运行时长')) + '：</span><b class="mono">' + esc(dur.word) + '</b>' +
    (dur.hanging ? ' <span class="small faint">' + esc(t('（挂起等待中——卡死一眼可见）')) + '</span>' : '') + '</span>' +
    '<span><span class="faint">' + esc(t('token 消耗')) + '：</span>' +
    (tok ? '<b class="mono">' + esc(fmtTokenNum(tok.total)) + '</b> <span class="small faint mono">' +
      esc(t('入 ') + fmtTokenNum(tok.input) + ' / 出 ' + fmtTokenNum(tok.output) +
        ' / 缓读 ' + fmtTokenNum(tok.cacheRead) + ' / 缓写 ' + fmtTokenNum(tok.cacheWrite)) +
      '</span> <span class="small faint">' + esc(t('（') + tok.calls + esc(t(' 次 LLM 调用）'))) + '</span>' + detail
      : '<span class="small faint mono" title="' + esc((runMetricsNoRecordOf(r, t) || { word: t('该运行未记录 token 用量') }).word) + '">' + esc('—') + '</span>') +
    '</span>' +
    '</div>' + runMetricBarsHtml(r, t) + '</div>' +
    '</div>';
}

/** 从 SessionLog YAML 正文无损提取 spec.raw 原文（不摘要、不改写）。 */
export function extractSessionLogRaw(yamlText) {
  const txt = String(yamlText || '');
  if (!txt) return '';
  const m = /\n\s*raw:\s*\|[+-]?\d*\n([\s\S]*)$/.exec(txt);
  if (m) {
    const block = m[1];
    const lines = block.split('\n');
    let indent = Infinity;
    for (const ln of lines) {
      if (!ln.trim()) continue;
      const sp = ln.match(/^(\s*)/)[1].length;
      if (sp < indent) indent = sp;
    }
    if (!Number.isFinite(indent)) indent = 0;
    return lines.map((ln) => (ln.length >= indent ? ln.slice(indent) : ln)).join('\n');
  }
  const m2 = /\n\s*raw:\s*"((?:\\.|[^"\\])*)"/.exec(txt);
  if (m2) {
    try { return JSON.parse('"' + m2[1] + '"'); } catch { return m2[1]; }
  }
  return txt;
}

/* ── #369「无记录」语义细分三态：早于采集上线 / 尚无完成 LLM 调用 / 采集缺口 ──
 * 判别依据（前端只读投影，不编造）：
 * ① run.metrics 整体缺席 → 采集上线前的旧代 run（#354 起每 run 均写 metrics 侧车）；
 * ② metrics 在但四族全无样本且无 gaps → 动态态「尚无完成 LLM 调用」，首个调用完成后自动填充；
 * ③ metrics 在但有 gaps / missing 样 → 采集缺口，显式原因形态（后端已给 gaps 形态）。 */
export function runMetricsNoRecordOf(run, tr0) {
  const t = tr0 || tr;
  const m = (run && run.metrics) || null;
  if (!m || typeof m !== 'object') {
    return { kind: 'pre-collect', word: t('该 run 早于指标采集启用——无历史数据') };
  }
  const tok = m.tokens || {};
  const dur = m.duration || {};
  const ctx = m.context || {};
  const rel = m.relevance || {};
  const hasAny = (Number(tok.calls) || 0) > 0 || (Number(tok.totalTokens) || 0) > 0 ||
    (Array.isArray(dur.phases) && dur.phases.length > 0) ||
    (Number(ctx.packs) || 0) > 0 || (Number(rel.injected) || 0) > 0;
  if (hasAny) return null; // 有实数=不进无记录形态
  const gaps = Array.isArray(m.gaps) ? m.gaps.filter(Boolean) : [];
  if (gaps.length) return { kind: 'gap', word: t('采集缺口（原因见下方缺口说明）'), gaps };
  return { kind: 'no-calls', word: t('暂无（run 起跑后尚无完成 LLM 调用，完成后自动填充）') };
}

/* ── #354 workflow metric 体系四族：运行统计卡实数条（缺样=显式「无记录」不是 0）──
 * 数据源=run.metrics（服务端同源 BuildRunMetrics：LLMSnapshots+history 纯投影）；
 * 旧代 run 无 metrics=「早于采集启用」形态（#369），不拿 0 谎称已采。条形宽度按同组最大值归一。 */
function metricBarRow(label, value, max, suffix, t) {
  const pct = max > 0 && Number(value) > 0 ? Math.max(2, Math.round(Number(value) / max * 100)) : 0;
  return '<div class="run-metric-row">' +
    '<span class="small faint">' + esc(t(label)) + '</span>' +
    '<span class="run-metric-track">' +
      '<span class="run-metric-fill" data-width="' + pct + '"></span></span>' +
    '<span class="small mono">' + esc(String(value == null ? '—' : value) + (suffix || '')) + '</span>' +
    '</div>';
}

/** #354 四族条形区：token 三元组 + 分节点 token + 分段耗时 + ctxPack 大小 + 相关性分布。 */
export function runMetricBarsHtml(run, tr0) {
  const t = tr0 || tr;
  const m = (run && run.metrics) || {};
  const tok = m.tokens || {};
  const dur = m.duration || {};
  const ctx = m.context || {};
  const rel = m.relevance || {};
  const nr = runMetricsNoRecordOf(run, t); // #369 三态形态
  const out = ['<div class="small faint mt-25">' + esc(t('运行指标（四族·现采现存）')) + '</div>'];
  // #369 早于采集上线=单一说明行收口（后续三族逐条「无记录」不重复刷屏）
  if (nr && nr.kind === 'pre-collect') {
    out.push('<div class="small faint mt-05">' + esc(nr.word) + '</div>');
    return out.join('');
  }
  const noWord = nr ? nr.word : t('无记录');
  // 族1 token 三元组（prompt/completion/total——与 usage 同源，非前端二次估算）
  if (tok.calls > 0 || tok.totalTokens > 0) {
    out.push('<div class="mono small mt-05">' + esc(t('token 三元组')) + '：' +
      esc(fmtTokenNum(tok.promptTokens || 0) + ' / ' + fmtTokenNum(tok.completionTokens || 0) +
        ' / ' + fmtTokenNum(tok.totalTokens || 0)) + '</div>');
  } else {
    out.push('<div class="small faint mt-05">' + esc(t('token 三元组：') + noWord) + '</div>');
  }
  // 族1 分节点下钻（node × op × model）
  const nodes = Array.isArray(tok.nodes) ? tok.nodes : [];
  if (nodes.length) {
    const max = Math.max.apply(null, nodes.map((n) => Number(n.totalTokens) || 0));
    for (const n of nodes) {
      out.push(metricBarRow((n.node || '—') + ' · ' + (n.op || '—') + (n.model ? ' · ' + n.model : ''),
        n.totalTokens, max, '', t));
    }
  }
  // 族2 分段耗时（相位停留；超 budget 标慢链）
  const phases = Array.isArray(dur.phases) ? dur.phases : [];
  if (phases.length) {
    const max = Math.max.apply(null, phases.map((p) => Number(p.elapsedMs) || 0));
    out.push('<div class="small faint mt-15">' + esc(t('分段耗时')) + '</div>');
    for (const p of phases) {
      out.push(metricBarRow(p.phase + (p.overBudget ? ' ⚠' : ''), Number(p.elapsedMs) || 0, max, 'ms', t));
    }
    if (Array.isArray(dur.slowChains) && dur.slowChains.length) {
      out.push('<div class="small kx-color-d9534f kx-margin-top-3px">' + esc(t('慢链：') + dur.slowChains.join('；')) + '</div>');
    }
  }
  // 族3 预制上下文大小（总字节/估算 token/分块）
  if (ctx.packs > 0) {
    out.push('<div class="small faint mt-15">' + esc(t('预制上下文')) + '：' +
      esc(fmtTokenNum(ctx.totalBytes || 0) + ' 字节 / ≈' + fmtTokenNum(ctx.estTokens || 0) + ' token' +
        (ctx.overBudget ? '（超 budget ×' + ctx.overBudget + '）' : '') +
        (ctx.hugePacks ? '，异常大包 ×' + ctx.hugePacks : '')) + '</div>');
    const blocks = Array.isArray(ctx.blocks) ? ctx.blocks : [];
    if (blocks.length) {
      const max = Math.max.apply(null, blocks.map((b) => Number(b.bytes) || 0));
      for (const b of blocks) out.push(metricBarRow(b.name, b.bytes, max, 'B', t));
    }
  } else {
    out.push('<div class="small faint mt-15">' + esc(t('预制上下文：') + noWord) + '</div>');
  }
  // 族4 相关性分布（0–100 分档 + 低相关占比 + artifact 复用率）
  if (rel.injected > 0) {
    const buckets = rel.buckets && typeof rel.buckets === 'object' ? rel.buckets : {};
    const keys = Object.keys(buckets).sort();
    const max = keys.length ? Math.max.apply(null, keys.map((k) => Number(buckets[k]) || 0)) : 0;
    out.push('<div class="small faint mt-15">' + esc(t('注入块相关性')) + '：' +
      esc(t('低相关占比 ') + Math.round((Number(rel.lowShare) || 0) * 100) + '%' +
        (rel.reuseRate != null ? ' · 产物复用率 ' + Math.round(Number(rel.reuseRate) * 100) + '%' : '')) + '</div>');
    for (const k of keys) out.push(metricBarRow(k + ' 分', buckets[k], max, '', t));
  } else {
    out.push('<div class="small faint mt-15">' + esc(t('注入块相关性：') + noWord) + '</div>');
  }
  // 显式缺口形态（采集失败不编造）
  if (Array.isArray(m.gaps) && m.gaps.length) {
    out.push('<div class="small faint mt-15">' + esc(m.gaps.join('；')) + '</div>');
  }
  return out.join('');
}
