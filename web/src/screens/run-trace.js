/* run-trace.js —— #276 workflow run 全留痕视图纯函数（零 DOM，node --test 直测）：
 *   1. runTriggerTraceHtml：触发溯源（为什么触发：type/involved/dedupKey/eventId/parentRun/失败因由）；
 *   2. runInterventionsOf + wfRunInterventionRowsHtml：人工介入点一等节点（审批/驳回/代批/授权记忆/答复）；
 *   3. wfNodeExplicitArtifacts：节点显式产物匹配（含 defer 判定文档/身份命名 DocumentDiff/raw SessionLog）；
 *   4. runRelationsGraphHtml：结构化关联图（commits/issues/docs/parentRun/subRuns）；
 *   5. runRawSessionsHtml + extractSessionLogRaw：raw session 原始对话落稿展开入口（不摘要不加工）。
 */
import { esc, trunc, relAge } from '../core/format.js';
import { chip, chipGo } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

const INTERVENTION_META = {
  'approval-granted':   { label: '批准通过', cls: 'ok' },
  'approval-rejected':  { label: '驳回终止', cls: 'danger' },
  'approval-delegated': { label: '代批通过', cls: 'ok' },
  'grant-remembered':   { label: '授权记忆放行', cls: 'acc' },
  'approval-self':      { label: '自审批放行', cls: 'ok' },
  'approval-escalated': { label: '转人工审批', cls: 'warn' },
  'approval-timeout':   { label: '审批超时', cls: 'danger' },
  'escalation-answer':  { label: '人工答复', cls: 'acc' },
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
  if (segs.length >= 3 && segs[0] && segs[2]) {
    return 'doc/' + encodeURIComponent(segs[0]) + '/' + encodeURIComponent(segs[1] || 'global') + '/' +
      encodeURIComponent(segs.slice(2).join('/'));
  }
  return '';
}

/** 1. 触发溯源卡（为什么触发 + 失败因由 + 父 run 链）。 */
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
    items.push('<span class="small mono faint">' + esc(t('聚合键')) + ': ' + esc(trunc(dedupKey, 48)) + '</span>');
  }
  if (startedAt) {
    items.push('<span class="small mono faint">' + esc(t('启动')) + ': ' + esc(fmtTime(startedAt)) + '</span>');
  }

  const failHtml = failureReason
    ? '<div class="small" style="margin-top:8px;padding:6px 8px;border-radius:6px;background:rgba(220,38,38,.08);color:var(--danger,#b91c1c)">' +
      '<b>' + esc(t('异常/失败因由')) + '：</b>' + esc(failureReason) +
      (failureEvidence ? '<details style="margin-top:4px"><summary class="small mono">' + esc(t('展开结构化失败证据')) + '</summary>' +
        '<pre class="mono small" style="white-space:pre-wrap;margin:4px 0 0">' + esc(failureEvidence) + '</pre></details>' : '') +
      '</div>'
    : '';

  return '<div class="card" data-run-trace-origin style="margin-bottom:14px">' +
    '<div class="card-h"><span class="h-title">' + esc(t('触发溯源（为什么触发）')) + '</span>' +
    (r.deliveryStatus ? '<span class="h-right">' + chip(t('交付 ') + r.deliveryStatus, r.deliveryStatus === 'pushed' ? 'ok' : (r.deliveryStatus === 'local-only' ? 'warn' : 'mute')) + '</span>' : '') +
    '</div>' +
    '<div class="card-b"><div style="display:flex;flex-wrap:wrap;gap:8px;align-items:center">' +
    items.join('') + '</div>' + failHtml + '</div></div>';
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
      label: String(iv.decision || meta.label),
      cls: meta.cls,
      phase: String(iv.phase || 'AwaitingApproval'),
      actor: String(iv.actor || 'human'),
      delegatedBy: String(iv.delegatedBy || ''),
      at: String(iv.at || ''),
      content: String(iv.content || ''),
      docRef: String(iv.docRef || ''),
      eventId: String(iv.eventId || ''),
    });
  };
  const explicit = (trace && Array.isArray(trace.interventions) ? trace.interventions : null)
    || (Array.isArray(r.interventions) ? r.interventions : []);
  for (const iv of explicit) push(iv);

  const hist = Array.isArray(r.history) ? r.history : [];
  for (const h of hist) {
    if (!h) continue;
    const on = String(h.on || '');
    let kind = '';
    let decision = '';
    let defActor = 'human';
    if (on === 'ApprovalGranted') { kind = 'approval-granted'; decision = '批准通过'; }
    else if (on === 'ApprovalRejected') { kind = 'approval-rejected'; decision = '驳回终止'; }
    else if (on === 'grant-remembered') { kind = 'grant-remembered'; decision = '授权记忆放行'; defActor = 'grant-memory'; }
    else if (on === 'approval-escalate') { kind = 'approval-escalated'; decision = '转人工审批'; defActor = 'agent:ops_core_inner_agent'; }
    else if (on === 'approval-timeout') { kind = 'approval-timeout'; decision = '审批超时'; defActor = 'system:timeout'; }
    else if (on === 'escalation-answer') { kind = 'escalation-answer'; decision = '人工答复'; }
    else continue;
    const at = String(h.at || '');
    const dupSameTime = list.some((x) => x.at && at && x.at === at &&
      (x.kind === kind || (kind === 'approval-granted' && (x.kind === 'approval-self' || x.kind === 'approval-delegated'))));
    if (dupSameTime) continue;
    push({
      kind,
      phase: String(h.from || h.to || 'AwaitingApproval'),
      actor: String(h.actor || defActor),
      at,
      decision,
      content: String(h.note || ''),
    });
  }

  const runNo = String(r.run != null ? r.run : (r.no != null ? r.no : ''));
  const events = (store && typeof store.events === 'function') ? (store.events() || []) : [];
  for (const e of events) {
    if (!e) continue;
    const eno = String(e.run != null ? e.run : (e.targetRun != null ? e.targetRun : ''));
    if (!runNo || eno !== runNo) continue;
    const typ = String(e.type || '');
    if (typ === 'ApprovalGranted') {
      push({ kind: 'approval-granted', phase: 'AwaitingApproval', actor: String(e.actor || e.source || 'human'), at: String(e.ts || e.at || ''), decision: '批准通过', content: String(e.note || ''), eventId: String(e.eventId || e.id || '') });
    } else if (typ === 'ApprovalRejected') {
      push({ kind: 'approval-rejected', phase: 'AwaitingApproval', actor: String(e.actor || e.source || 'human'), at: String(e.ts || e.at || ''), decision: '驳回终止', content: String(e.note || ''), eventId: String(e.eventId || e.id || '') });
    } else if (typ === 'EscalateAnswered') {
      push({ kind: 'escalation-answer', phase: String(r.phase || ''), actor: String(e.actor || e.source || 'human'), at: String(e.ts || e.at || ''), decision: '人工答复', content: String(e.note || ''), eventId: String(e.eventId || e.id || '') });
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
    return '<div class="wfv-node wfv-human-node" data-rn-intervention="' + esc(iv.id) + '" ' +
      'style="display:flex;flex-wrap:wrap;align-items:center;gap:6px;border:1px dashed rgba(37,99,235,.45);background:rgba(37,99,235,.04);border-radius:8px;padding:6px 8px;margin-bottom:6px">' +
      '<span class="chip tiny acc">' + esc(t('人工介入')) + '</span>' +
      '<span class="chip tiny ' + esc(iv.cls) + '">' + esc(t(iv.label)) + '</span>' +
      (iv.phase ? '<span class="chip tiny mute">' + esc(iv.phase) + '</span>' : '') +
      '<span class="small mono" data-iv-actor><b>' + esc(actorText) + '</b></span>' +
      '<span class="small faint mono" data-iv-at>' + esc(fmtTime(iv.at)) + '</span>' +
      '<span class="small" data-iv-content style="flex:1 1 220px">' + esc(trunc(contentText, 160)) + '</span>' +
      '<span style="display:flex;flex-wrap:wrap;gap:6px;margin-left:auto">' + docChip + evChip + '</span>' +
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

  // 若 relations.issues 缺席但 run.involved 为 Repository/<scope>/<repo>#<n>，自动补齐一条 issue 关联。
  const finalIssues = issues.slice();
  if (!finalIssues.length && r.involved) {
    const m = /Repository\/[^/]+\/([^#\s]+)#(\d+)/.exec(String(r.involved));
    if (m) {
      finalIssues.push({
        repo: m[1], number: Number(m[2]), key: m[2], involved: String(r.involved),
        url: 'https://github.com/friddle-self-recursive-agent/' + m[1] + '/issues/' + m[2],
      });
    }
  }

  const commitsHtml = commits.length
    ? commits.map((c) => {
      const shortSha = String(c.short || String(c.sha || '').slice(0, 7));
      const shaEl = c.url
        ? '<a class="chip acc tiny mono" href="' + esc(c.url) + '" target="_blank" rel="noopener">' + esc(shortSha) + ' ↗</a>'
        : '<span class="chip acc tiny mono">' + esc(shortSha) + '</span>';
      const files = Array.isArray(c.files) ? c.files : [];
      const filesHtml = files.length
        ? '<details class="small" style="margin-top:3px"><summary class="faint">' + esc(t('改动文件（') + files.length + t('）')) + '</summary>' +
          '<div class="mono small" style="margin-top:2px">' + files.map((f) => '<div>' + esc(f) + '</div>').join('') + '</div></details>'
        : '';
      return '<div class="mini-row" data-rel-commit="' + esc(String(c.sha || '')) + '">' +
        '<div class="mr-main" style="width:100%">' + shaEl +
        (c.branch ? ' <span class="chip tiny mute mono">' + esc(c.branch) + '</span>' : '') +
        (c.repo ? ' <span class="small faint mono">' + esc(c.repo) + '</span>' : '') +
        (c.message ? '<div class="small" style="margin-top:2px">' + esc(trunc(c.message, 120)) + '</div>' : '') +
        filesHtml + '</div></div>';
    }).join('')
    : '<div class="small faint">' + esc(t('本 run 暂无关联 commit（非代码改动或尚未提交）。')) + '</div>';

  const issuesHtml = finalIssues.length
    ? '<div style="display:flex;flex-wrap:wrap;gap:6px">' + finalIssues.map((it) => {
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
    ? '<div style="display:flex;flex-wrap:wrap;gap:6px">' + docs.map((d) => {
      const roleTag = ROLE_LABELS[d.role] ? '（' + ROLE_LABELS[d.role] + '）' : '';
      const route = 'doc/' + encodeURIComponent(String(d.kind)) + '/' + encodeURIComponent(String(d.scope || 'global')) + '/' + encodeURIComponent(String(d.name));
      return chipGo(d.kind + '/' + trunc(d.name, 36) + roleTag, route, d.role === 'defer' ? 'warn' : 'acc', true, d.kind + '/' + (d.scope || 'global') + '/' + d.name);
    }).join('') + '</div>'
    : '<div class="small faint">' + esc(t('本 run 暂无登记的落稿文档。')) + '</div>';

  const chainHtml = (parentRun > 0 || subRuns.length)
    ? '<div style="margin-top:10px"><div class="panel-h">' + esc(t('关联运行链')) + '</div><div style="display:flex;flex-wrap:wrap;gap:6px">' +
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

  return '<div class="card" data-run-relations-graph style="margin-bottom:16px">' +
    '<div class="card-h"><span class="h-title">' + esc(t('关联图（Commit · Issue · 文档）')) + '</span>' +
    '<span class="h-right">' +
    chip(commits.length + ' commit', commits.length ? 'ok' : 'mute') + ' ' +
    chip(finalIssues.length + ' issue', finalIssues.length ? 'acc' : 'mute') + ' ' +
    chip(docs.length + ' ' + t('文档'), docs.length ? 'acc' : 'mute') +
    '</span></div>' +
    '<div class="card-b">' +
    '<div style="margin-bottom:10px"><div class="panel-h">' + esc(t('Commit 关联')) + '</div>' + commitsHtml + '</div>' +
    '<div style="margin-bottom:10px"><div class="panel-h">' + esc(t('Issue 关联')) + '</div>' + issuesHtml + '</div>' +
    '<div><div class="panel-h">' + esc(t('落稿文档')) + '</div>' + docsHtml + '</div>' +
    chainHtml +
    '</div></div>';
}

/** 5. 原始会话对话（Raw SessionLog）展开区 + 清理策略注记。 */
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
      return '<div class="wfv-raw-item" data-raw-sess-row="' + esc(docName) + '" style="border:1px solid rgba(0,0,0,.08);border-radius:8px;padding:8px;margin-bottom:8px">' +
        '<div style="display:flex;flex-wrap:wrap;align-items:center;gap:6px">' +
        '<span class="mono" style="font-weight:600">' + esc(rs.node || docName) + '</span>' +
        (rs.phase ? chip(rs.phase, 'mute') : '') +
        (rs.sessionId ? '<span class="small mono faint">' + esc(rs.sessionId) + '</span>' : '') +
        (sizeStr ? chip(sizeStr, 'mute') : '') +
        (rs.capturedAt ? '<span class="small mono faint">' + esc(fmtTime(rs.capturedAt)) + '</span>' : '') +
        '<span style="display:flex;gap:6px;margin-left:auto">' +
        '<button type="button" class="btn btn-chip sm" data-raw-sess-toggle="' + esc(docName) + '" data-raw-sess-scope="' + esc(docScope) + '">' + esc(t('展开原始对话')) + '</button>' +
        chipGo(t('打开文档'), 'doc/' + encodeURIComponent(docKind) + '/' + encodeURIComponent(docScope) + '/' + encodeURIComponent(docName), 'mute', true) +
        '</span></div>' +
        (rs.sourcePath ? '<div class="small mono faint" style="margin-top:4px">' + esc(t('源文件：') + rs.sourcePath) + '</div>' : '') +
        '<div data-raw-sess-body="' + esc(docName) + '" style="display:none;margin-top:8px"></div>' +
        '</div>';
    }).join('')
    : '<div class="small faint">' + esc(t('本 run 暂无原始会话落稿（service/agent 会话完成后原文自动存入 SessionLog）。')) + '</div>';

  return '<div class="card" data-run-raw-sessions-card style="margin-bottom:16px">' +
    '<div class="card-h"><span class="h-title">' + esc(t('原始会话对话（Raw Transcript）')) + '</span>' +
    '<span class="h-right">' + policyNote + '</span></div>' +
    '<div class="card-b">' + body + '</div></div>';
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
