import { inspectorHtml, nodeTabsHtml } from './workflow-node-inspector.js';
import { receiptBrief, receiptData, resultHtml } from './workflow-receipt.js';
import { collectorFinding } from './workflow-bug-doc.js';
import { esc, trunc, issueExternalURL } from '../core/format.js';
import { chip, chipGo, docRoute, involvedRoute, safeLink } from '../render/chips.js';
import { loadYaml, renderMarkdown } from '../render/md.js';
import { t as tr } from '../core/i18n.js';
import { incidentEvidenceOf, workloadRoute } from './incident-evidence.js';
import { runConclusion } from './run-conclusion.js';
import { runStatusWord, runChatLink } from './run-identity.js';
import { wfNodeVerdictsHtml } from './workflow-node-verdicts.js';
import { wfRunSpecNodes } from './workflow-parts.js';
import { runConfigButton } from './run-config-preview.js';
import { runIssueAnchorOf } from './wf-artifacts.js';
import {
  fmtDurationWords, runBindVerdictsHtml, runInterventionsOf, dispatchNoteOf,
  runNodeArtifactsOf, runVerifyEvidenceHtml, wfRunInterventionRowsHtml,
} from './run-trace.js';

const roleLabels = {
  event: '触发事件', planItem: '执行计划', diff: '变更补丁', result: '执行回执',
  plan: '方案', prerequisite: '前置检查回执', verdict: '审批判决', acceptance: '验收产物', 'raw-session': '原始会话',
};
const incidentLabels = {
  Unhealthy: '健康探针失败', BackOff: '容器反复启动失败', FailedScheduling: 'Pod 调度失败',
  FailedMount: '存储挂载失败', FailedAttachVolume: '存储卷挂接失败', WorkloadUnavailable: '工作负载就绪不足',
  'application-error': '应用报错', 'uncaught-exception': '应用未捕获异常',
  'database-field-overflow': '数据库字段写入超长',
  'dependency-unavailable': '依赖连接失败', 'http-5xx': 'HTTP 5xx',
  'dependency-timeout': '依赖调用超时', 'http-handler-panic': 'HTTP 请求处理发生 panic',
};
const failedEdge = /error|failed|timeout|blocked|rejected|unverified/i;
const eventLabels = {
  BugRepairRequested: '缺陷修复请求', DevOpsIncidentRequested: '运维处置请求', ManualRun: '手动触发',
  IncidentRepairLinked: '已关联后续修复', SystemChannel: '系统变更', FeedbackBuildPassed: '反馈构建通过',
  GhIssueOpened: 'GitHub Issue', GitHubIssueOpened: 'GitHub Issue',
};
const nodeLabels = {
  event: '接收触发事件', prepare: '核对仓库与工单', develop: 'Agent 修复与验证',
  verify: '核验 OneDev 构建', 'test-release': '发布到测试环境', 'production-release': '发布到正式环境',
  report: '回写工单结果', complete: '结束运行',
};
const longNodeLabels = {
  '核对仓库与登记 OneDev 工单': '核对仓库与工单',
  '开发 Agent 修复': 'Agent 修复与验证',
  '核对同一提交的 OneDev 验证构建': '核验 OneDev 构建',
  '发布已验收提交到测试环境并核对滚动更新': '发布到测试环境',
  '发布已验收提交到正式环境并核对滚动更新': '发布到正式环境',
};

function nodeDisplayTitle(node) {
  const title = node.title || '';
  return tr(longNodeLabels[title] || title || nodeLabels[node.name] || node.name);
}

function eventDisplayTitle(type, reason) {
  return [eventLabels[type] || type || '事件', incidentLabels[reason] || reason].filter(Boolean).map(tr).join(' · ');
}

// ChatTaskNote precedes the submitted task with a routing header. The event
// link retains the original note, including its optional preflight digest.
function taskBody(note) {
  if (!/^routeRecord:\s/.test(note)) return '';
  const body = note.replace(/^routeRecord:[^\n]*?\bpreflight=[a-f0-9]{64}\s+/i, '');
  if (body !== note) return body.trim();
  const split = note.indexOf('\n');
  return split < 0 ? '' : note.slice(split + 1).trim().replace(/^preflight=[a-f0-9]{64}\s+/i, '').trim();
}

function summaryCopy(value, key, markdown = false) {
  const data = receiptData(value);
  const text = data ? receiptBrief(data) : String(value);
  if (data) markdown = false;
  const end = key === 'action' ? text.search(/\s+(?:filesTouched:|\[decision:)/i) : -1;
  const body = end > 0 ? text.slice(0, end) : text;
  const html = markdown ? '<div class="chat-md">' + renderMarkdown(body) + '</div>' : '<p>' + esc(body) + '</p>';
  const extra = end > 0 ? rawText(text.slice(end).trimStart()) : '';
  if (!extra && body.length <= 120 && body.split('\n').filter(line => line.trim()).length <= 5) return html;

  // Never cut a Markdown link or code fence in half. The collapsed summary
  // contains only text, so links in the full document remain keyboard accessible.
  let preview = body;
  if (markdown && typeof document !== 'undefined') {
    const template = document.createElement('template');
    template.innerHTML = html;
    preview = template.content.textContent || body;
  }
  const chars = Array.from(preview.trim().replace(/\s+/g, ' '));
  const short = chars.slice(0, 96).join('') + (chars.length > 96 ? '…' : '');
  return '<details class="run-summary-more" data-run-section="summary-' + key + '"><summary>' +
    '<span class="run-summary-preview">' + esc(short) + '</span>' +
    '<span class="run-summary-expand">' + esc(tr('查看全文')) + '</span>' +
    '<span class="run-summary-collapse">' + esc(tr('收起')) + '</span></summary>' + html + extra + '</details>';
}

function readJSON(raw) {
  if (typeof raw !== 'string') return raw || null;
  try { return JSON.parse(raw); } catch { return null; }
}

function info(text) {
  return '<p class="small faint">' + esc(text) + '</p>';
}

function details(label, content, key, className = '') {
  return '<details data-run-section="' + esc(key) + '" class="' + esc(className) + '"><summary>' +
    esc(label) + '</summary>' + content + '</details>';
}

function rawText(text) {
  return '<pre class="mono run-raw-text">' + esc(text) + '</pre>';
}

function runLink(number, name, label) {
  return number && name
    ? chipGo(label || ('#' + number), 'wf/' + encodeURIComponent(name) + '/r/' + encodeURIComponent(number), 'acc')
    : '';
}

function relatedArtifacts(run, trace) {
  return trace?.artifacts ?? run.nodeArtifacts ?? [];
}

function resultOf(artifact) {
  if (artifact.kind !== 'NodeResult' || artifact.role !== 'result') return null;
  return readJSON(artifact.summary);
}

function releaseEvidence(result) {
  const production = result?.releases?.production;
  const test = result?.releases?.test;
  const stage = production ? tr('正式发布') : tr('测试发布');
  const receipt = production || test;
  if (receipt) return stage + tr(buildOutcome(receipt, '尚未验证'));
  return result?.deliveryStatus === 'release-unconfigured' ? tr('验收通过，未配置发布') : '';
}

function buildOutcome(receipt, fallback) {
  if (receipt.verified === true) return '通过';
  switch (receipt.build?.status) {
    case 'FAILED': return '失败';
    case 'CANCELLED': return '已取消';
    case 'TIMED_OUT': return '超时';
    default: return fallback;
  }
}

export function repairFollowups(trace, currentRun) {
  const links = new Map();
  for (const event of trace?.events || []) {
    if (event.type !== 'IncidentRepairLinked') continue;
    const followup = readJSON(event.note)?.repair;
    if (Number.isSafeInteger(followup?.run) && followup.run > 0 && followup.run !== currentRun &&
        typeof followup.workflow === 'string' && /^[a-zA-Z0-9._-]+$/.test(followup.workflow)) {
      links.set(followup.run, followup);
    }
  }
  return [...links.values()];
}

function countOf(observed) {
  return Number.isInteger(observed?.ready) && Number.isInteger(observed?.desired)
    ? observed.ready + '/' + observed.desired : '';
}

function operationEvidence(run, trace) {
  const artifacts = relatedArtifacts(run, trace);
  const plan = readJSON(artifacts.find((a) => a.kind === 'NodeResult' && a.role === 'planItem')?.summary);
  const patch = readJSON(artifacts.find((a) => a.kind === 'NodeResult' && a.role === 'diff')?.summary)?.patch;
  const results = artifacts.map(resultOf).filter(Boolean);
  const verification = results.findLast((r) => typeof r.verified === 'boolean');
  const agent = results.findLast((r) => r.sessionId || typeof r.summary === 'string');
  if (verification?.rolloutConfirmed === true && Array.isArray(patch) && patch.length > 0) {
    return { action: tr('已应用事件关联补丁并验证滚动更新'), plan, verification };
  }
  if (plan && Array.isArray(patch) && !patch.length && agent) {
    const diagnostic = plan.restartRequested === false && verification?.rolloutConfirmed === false;
    return { action: tr(diagnostic ? '只读诊断，未应用变更' : 'Agent 完成现场诊断'), plan, verification, diagnostic };
  }
  const delivery = trace?.relations?.commits ?? run.relations?.commits ?? [];
  const sessionReceipts = artifacts.filter((a) => a.kind === 'AgentSessionReceipt');
  const latestSession = readJSON(sessionReceipts.at(-1)?.summary);
  const action = agent?.summary || latestSession?.summary || (delivery.length
    ? tr('已记录 ') + delivery.length + tr(' 个代码提交')
    : Array.isArray(patch) && patch.length ? tr('已生成变更补丁，等待执行回执') : '');
  return { action, plan, verification };
}

function verifiedCommit(evidence) {
  const { verification } = evidence;
  const commit = verification?.commit;
  return verification?.verified === true && typeof commit === 'string' && /^(?:[0-9a-f]{40}|[0-9a-f]{64})$/.test(commit)
    ? commit : '';
}

export function relatedRelease(run, trace, candidate) {
  const next = candidate?.run;
  if (!next || !repairFollowups(trace, run.run).some((ref) => ref.run === next.run && ref.workflow === next.workflow)) return null;
  const event = trace?.trigger?.eventId || run.eventId;
  if (!event || event !== (candidate.trigger?.eventId || next.eventId)) return null;
  const commit = verifiedCommit(operationEvidence(run, trace));
  const delivery = operationEvidence(next, candidate);
  const production = delivery.verification?.releases?.production;
  if (!commit || commit !== verifiedCommit(delivery) || production?.verified !== true ||
      production.build?.status !== 'SUCCESSFUL' || production.build.commitHash !== commit) return null;
  return { run: next, delivery };
}

function repositoryUrl(raw) {
  try {
    const url = new URL(raw);
    if (url.protocol !== 'https:' || url.username || url.password || url.search || url.hash) return '';
    return url.origin + url.pathname.replace(/\/+$/, '');
  } catch { return ''; }
}

function deliveryHtml({ plan, verification }) {
  if (!verification) return '';
  const repo = repositoryUrl(plan?.repository);
  const steps = [[tr('构建验收'), verification], [tr('测试发布'), verification.releases?.test],
    [tr('正式发布'), verification.releases?.production]];
  const rows = steps.flatMap(([title, receipt]) => {
    const number = receipt?.build?.number;
    if (!Number.isSafeInteger(number) || number <= 0) return [];
    const label = title + ' #' + number;
    const url = repo && repo + '/~builds/' + number;
    return ['<li>' + safeLink(label, url) + chip(tr(buildOutcome(receipt, '尚未验证')),
      receipt.verified ? 'ok' : receipt.build.status === 'FAILED' ? 'danger' : 'mute') + '</li>'];
  });
  const issue = verification.issueNumber ?? plan?.issueNumber;
  if (Number.isSafeInteger(issue) && issue > 0) {
    const url = repo && repo + '/~issues/' + issue;
    rows.push('<li>' + safeLink(tr('工单反馈') + ' #' + issue, url) +
      chip(tr(verification.reported === true ? '已回写' : '待回写'), verification.reported === true ? 'ok' : 'mute') + '</li>');
  }
  return rows.length ? '<ul class="run-delivery-receipts">' + rows.join('') + '</ul>' : '';
}

export function runSummaryOf(run, trace, children, followup) {
  const event = (trace?.events || []).find((e) => e.eventId === (trace?.trigger?.eventId || run.eventId));
  const note = event?.note || trace?.trigger?.note;
  const payload = readJSON(note);
  const incident = incidentEvidenceOf(event, payload);
  const task = typeof note === 'string' && !payload ? taskBody(note) : '';
  const finding = collectorFinding(run, event);
  const signal = finding && [finding.environment + '/' + finding.namespace + '/' + finding.service,
    trace?.bugDoc?.error || finding.rule, finding.count + ' ' + tr('条采集记录'), finding.observedAt].filter(Boolean).join(' · ');
  const reason = signal || payload?.group?.fields?.reason || payload?.reason || payload?.message ||
    task || (typeof note === 'string' && !payload ? note : '');
  const problem = reason ? tr(incidentLabels[reason] || String(reason)) : tr(eventLabels[event?.type || run.type] || event?.type || run.type || '');
  let evidence = operationEvidence(run, trace);
  let origin = null;
  for (const detail of children.values()) {
    const child = operationEvidence(detail.run, detail);
    if (child.verification && (!evidence.verification || child.verification.verified === false)) {
      evidence = child;
      origin = detail.run;
    }
  }
  const before = countOf(evidence.plan?.observed);
  const after = countOf(evidence.verification?.observed);
  let verdict = run.failureReason || run.verify?.note || '';
  if (evidence.verification) {
    const detail = releaseEvidence(evidence.verification) || (evidence.diagnostic && evidence.verification.verified
      ? tr('已核对目标工作负载') : tr(evidence.verification.verified ? '验收通过' : '验收未通过'));
    const readiness = before && after ? before + ' → ' + after : (after || before);
    verdict = [detail, readiness && tr('就绪副本 ') + readiness, verdict].filter(Boolean).join(' · ');
  }
  if (!verdict) {
    verdict = runStatusWord(run);
  }
  const conclusion = runChatLink(run, trace) && runConclusion(run, trace);
  if (conclusion && !origin && !evidence.plan) {
    if (conclusion.answer) evidence.action = tr('已收到 Agent 分析结果');
    if (typeof run.verify?.ok !== 'boolean' || run.verify.ok) verdict = conclusion.summary;
  }
  const action = run.status === 'queued' ? tr('尚未进入执行节点') : evidence.action || (run.subRuns?.length
    ? tr('已派发子流程，等待执行回执')
    : run.history?.length ? tr('已记录节点运行轨迹') : tr('尚未进入执行节点'));
  return { event, incident, problem, taskMarkdown: !!task, action, verdict, origin, delivery: deliveryHtml(evidence),
    followups: repairFollowups(trace, run.run), release: relatedRelease(run, trace, followup) };
}

export function runSummaryHtml(run, trace, children, followup) {
  const s = runSummaryOf(run, trace, children, followup);
  const triggerId = trace?.trigger?.eventId || run.eventId || s.event?.eventId;
  const parentRun = trace?.relations?.parentRun || run.parentRun;
  const parentWorkflow = trace?.relations?.parentWorkflow || '';
  const trigger = triggerId
    ? chipGo(tr('查看触发事件'), 'event/' + encodeURIComponent(triggerId), 'mute')
    : '';
  const cause = readJSON(s.event?.note || trace?.trigger?.note);
  const issueTrigger = /(?:github|gh)?issue/i.test(s.event?.type || trace?.trigger?.type || run.type || '');
  const explicit = cause?.issue || cause;
  const anchor = runIssueAnchorOf(run, trace);
  const issueSource = issueTrigger || anchor?.source === 'self';
  const number = explicit?.number || explicit?.issueNumber || anchor?.number;
  const repo = explicit?.repository?.full_name || explicit?.repo || cause?.repository?.full_name || anchor?.repo;
  const linkedIssue = (trace?.relations?.issues || []).find((item) => item && number &&
    String(item.number || item.key) === String(number) &&
    (!item.repo || !repo || String(item.repo).split('/').at(-1) === String(repo).split('/').at(-1)));
  const sourceURL = explicit?.html_url || explicit?.issueURL || explicit?.issueUrl ||
    (issueTrigger ? trace?.trigger?.url || explicit?.url : '') || linkedIssue?.url;
  const issueURL = issueSource ? issueExternalURL(repo, number, sourceURL) : '';
  const issue = issueURL ? '<a class="chip mute click" href="' + esc(issueURL) +
    '" target="_blank" rel="noopener noreferrer">' + esc(tr('查看来源 Issue') + (number ? ' #' + number : '')) + '</a>' : '';
  const involved = trace?.trigger?.involved || run.involved;
  const excerpt = s.incident?.message ? '<div class="run-incident-message" data-incident-evidence>' +
    esc(s.incident.message) + '</div>' : '';
  const workload = s.incident?.workload;
  const target = workload ? chipGo(tr('查看工作负载'), workloadRoute(workload), 'mute')
    : runChatLink(run, trace) || (involved ? '<div class="small faint">' + esc(involved) + '</div>' : '');
  const monitoringParent = s.delivery && parentWorkflow === 'kube-inner-log-monitor' && parentRun
    ? runLink(parentRun, parentWorkflow, tr('kube-inner 监控触发 #') + parentRun) : '';
  const release = s.release ? '<div class="run-delivery-followup" data-run-release-followup>' +
    runLink(s.release.run.run, s.release.run.workflow, tr('同一提交后续发布 #') + s.release.run.run) +
    deliveryHtml(s.release.delivery) + '</div>' : '';
  const followups = s.followups.filter((repair) => repair.run !== s.release?.run.run)
    .map((repair) => runLink(repair.run, repair.workflow, tr('后续修复 #') + repair.run)).join('');
  const parentLabel = parentWorkflow === 'kube-inner-log-monitor' ? 'kube-inner 监控触发 #' : '上游运行 #';
  const parent = parentRun && parentWorkflow ? runLink(parentRun, parentWorkflow, tr(parentLabel) + parentRun) : '';
  const child = s.origin ? runLink(s.origin.run, s.origin.workflow, tr('查看执行子流程')) : '';
  return '<div class="run-summary" data-run-summary>' +
    '<section class="run-summary-problem"><h2>' + esc(tr('触发问题')) + '</h2>' +
    summaryCopy(s.problem || tr('触发记录未附问题摘要'), 'problem', s.taskMarkdown) + excerpt +
    '<div class="run-summary-links">' + target + issue + trigger + (monitoringParent ? '' : parent) + '</div></section>' +
    '<section class="run-summary-action"><h2>' + esc(tr('已做的事')) + '</h2>' + summaryCopy(s.action, 'action', true) +
    '<div class="run-summary-links">' + child + '</div></section>' +
    '<section class="run-summary-result" data-run-result="' + esc(run.status || '') + '"><h2>' +
    esc(tr('验收结果')) + '</h2>' + summaryCopy(s.verdict, 'result') + '<div class="run-summary-links">' + monitoringParent + '</div>' +
    s.delivery + release + '<div class="run-summary-links">' + followups + '</div></section></div>';
}

function mergeNodes(run, trace, definition) {
  const nodes = wfRunSpecNodes(run, definition);
  const declared = definition?.spec?.phases ?? definition?.phases ?? [];
  for (const node of nodes) {
    if (!node.title) node.title = declared.find((item) =>
      item?.name === node.name && item?.phase === node.phase)?.title || '';
  }
  const artifacts = relatedArtifacts(run, trace);
  const historyPhases = new Set((run.history || []).flatMap((row) => [row.from, row.to]));
  for (const value of historyPhases) {
    const phase = String(value || '');
    if (!phase || phase === 'Failed' || nodes.some((n) => n.phase === phase)) continue;
    const artifact = artifacts.find((a) => a.phase === phase && a.node);
    const name = artifact?.node || phase;
    nodes.push({ key: name, name, phase, unit: '' });
  }
  for (const artifact of artifacts) {
    if (!artifact.node || !artifact.phase || nodes.some((n) => n.name === artifact.node)) continue;
    nodes.push({ key: artifact.node, name: artifact.node, phase: artifact.phase, unit: '' });
  }
  return nodes;
}

function sourceFromRef(ref) {
  const match = /^NodeExecuteOps\/(.+)\/([^/]+)$/.exec(String(ref || ''));
  if (match) return { scope: match[1], name: match[2] };
  return /^[^/]+$/.test(ref || '') ? { scope: 'global', name: ref } : null;
}

function sourcePanel(source, key, label) {
  if (!source?.name) return '';
  const title = label || tr('执行脚本');
  return details(title + (source.revision ? '' : ' · ' + tr('当前声明')),
    '<div class="run-source" data-run-source="' + esc(JSON.stringify(source)) + '">' +
      info(source.revision ? tr('已归档执行声明的版本，展开读取正文') : tr('该次执行未归档版本，展开查看当前声明')) +
    '</div>', key, 'run-output');
}

export function executionSourceText(yaml) {
  const parsed = loadYaml(yaml);
  const impl = (parsed?.spec || parsed)?.implementation;
  if (!impl) return '';
  if (impl.type === 'bootstrap') {
    return (impl.bootstrap?.checks || []).map((step) =>
      [step.name, step.command, step.install].filter(Boolean).join('\n')).join('\n\n');
  }
  const script = impl.script || impl.generated || {};
  const command = impl.cli || impl.generated || {};
  if (typeof script.body === 'string' && script.body.length) return script.body;
  if (command.command) {
    return [command.command, ...(Array.isArray(command.args) ? command.args : [])]
      .map((x) => JSON.stringify(String(x))).join(' ');
  }
  if (script.entry) return [script.runtime, script.entry].filter(Boolean).join(' ');
  return impl.type === 'builtin' ? tr('此节点执行内置实现') : '';
}

function renderArtifact(a, key) {
  if (a.kind === 'AgentSession') return sessionPanel(null, key, a.name);
  if (a.kind === 'AgentReport') {
    const data = readJSON(a.summary);
    const label = a.role === 'error' ? tr('执行失败报告') : tr('执行报告');
    return details(label, rawText(data == null ? a.summary : JSON.stringify(data, null, 2)), key, 'run-output');
  }
  if (a.kind === 'AgentSessionReceipt') {
    const receipt = readJSON(a.summary);
    return sessionPanel(null, key, receipt?.sessionId, receipt);
  }
  if (a.kind === 'NodeExecutionSource') {
    const source = readJSON(a.summary);
    const word = a.role === 'prerequisite-source' ? '节点前置脚本' : '执行脚本';
    return sourcePanel(source, key, tr(word) + (source?.revision ? ' · r' + source.revision : ''));
  }
  if (a.kind === 'NodeResult') {
    const data = readJSON(a.summary);
    if (a.role === 'event' && data?.id) {
      return details(eventDisplayTitle(data.type, data.reason),
        chipGo(tr('打开事件详情'), 'event/' + encodeURIComponent(data.id), 'mute') +
        rawText(JSON.stringify(data, null, 2)), key, 'run-output');
    }
    const release = releaseEvidence(data);
    const label = release && data?.releases ? tr('发布回执') : data && typeof data.verified === 'boolean'
      ? tr('验收回执') : tr(roleLabels[a.role] || a.role || '节点输出');
    const brief = release || (data?.verified === true ? tr('验收通过')
      : data?.verified === false ? tr('验收未通过') : '');
    return details(label + (brief ? ' · ' + brief : ''), rawText(data == null ? a.summary : JSON.stringify(data, null, 2)), key, 'run-output');
  }
  return '<div class="run-doc-artifact">' +
    chipGo(a.name, docRoute(a.kind, a.scope || 'global', a.name), 'acc') +
    '<span class="small faint">' + esc(tr(roleLabels[a.role] || a.kind)) + '</span>' +
    (a.summary ? info(trunc(a.summary, 240)) : '') + '</div>';
}

function sessionPanel(raw, key, sid, receipt, node, caption) {
  if (!raw && !sid && !receipt && !node) return '';
  const route = sid && /^session[-_]/i.test(sid) ? 'headless/' + encodeURIComponent(sid) : '';
  const target = raw && JSON.stringify({ kind: raw.docKind || 'SessionLog', scope: raw.docScope || 'global', name: raw.docName });
  const commands = receipt?.successfulCommands;
  const steps = receipt?.steps;
  const archive = raw?.docName ? chipGo(tr('打开归档'), docRoute(raw.docKind || 'SessionLog', raw.docScope || 'global', raw.docName), 'acc') : '';
  const rawCandidates = raw?.docName ? [raw.docName] : [];
  const identity = sid ? (route ? chipGo(sid, route + '?logs=' + encodeURIComponent(rawCandidates.join(',')), 'llm') : '<code>' + esc(sid) + '</code>') : '';
  const body = '<div class="run-session-bar">' + identity + archive + '</div>' +
    (raw?.docName ?
      '<div class="run-source" data-run-transcript="' + esc(target) + '">' + info(tr('展开读取原始会话')) + '</div>'
      : '<div data-run-live-session="' + esc(JSON.stringify({ session: sid, node })) + '">' +
        info(tr('原始会话正文未归档')) + '</div>') +
    '<div class="run-session-records">' +
    (Array.isArray(steps) && steps.length ? details(tr('会话步骤') + ' · ' + steps.length,
      rawText(steps.map(step => [step?.type, step?.exitCode].filter(v => v != null).join(' · ')).join('\n')), key + '-steps', 'run-output') : '') +
    (Array.isArray(commands) && commands.length ? details(tr('已执行命令') + ' · ' + commands.length,
      rawText(commands.join('\n')), key + '-commands', 'run-output') : '') +
    (receipt ? details(tr('原始回执'), rawText(JSON.stringify(receipt, null, 2)), key + '-receipt', 'run-output') : '') + '</div>';
  const label = /-briefing$/.test(raw?.docName || '') ? tr('会话输入') : tr('Agent 会话');
  const anchor = sid ? '<span hidden data-agent-session-id="' + esc(sid) + '"></span>' : '';
  return details(caption ? label + ' · ' + caption : label, anchor + body, key, 'run-output run-session');
}

function eventPanel(event, key) {
  const issue = readJSON(event.note);
  const incident = incidentEvidenceOf(event, issue);
  const summary = eventDisplayTitle(event.type, issue?.group?.fields?.reason || issue?.reason);
  const identifiers = [event.type, issue?.group?.fields?.type || issue?.group?.evidence?.type,
    issue?.group?.fields?.reason, event.level].filter(Boolean).join(' · ');
  const link = event.eventId ? chipGo(tr('打开事件详情'), 'event/' + encodeURIComponent(event.eventId), 'mute') : '';
  const at = event.ts ? info(event.ts) : '';
  return details(summary, info(identifiers) + at + link + (incident?.context ? info(incident.context) : '') +
    (incident?.message ? rawText(incident.message) : event.note ? rawText(issue ? JSON.stringify(issue, null, 2) : event.note) : ''),
  key, 'run-output');
}

const stepLabels = {
  'fanout-spawn': '派发子任务',
  'fanout-complete': '子任务已结束',
  'fanout-failed': '子任务执行失败',
  'fanout-budget': '达到子任务派发上限',
  'manual-replay': '重新触发',
  'operator-pause': '手动暂停',
  'operator-resume': '恢复运行',
  'operator-retry': '从失败处恢复',
  'fork-queued': 'Fork 重新排队',
  'queue-start': '开始执行',
  'advance': '继续流程',
  'agentcli-spawn': '启动 Agent 会话', 'agentcli-resume': '收到 Agent 回执', 'agentcli-error': 'Agent 执行异常',
  'service-spawn': '启动服务', 'service-resume': '收到服务回执', 'converged': '运行结束',
};

function stepList(rows) {
  return '<ol class="run-step-records">' + rows.map((row) => {
    const noTasks = row.on === 'fanout-complete' && row.note === 'zero-items';
    const label = noTasks ? '没有可派发的子任务' : stepLabels[row.on];
    let note = row.note;
    if (noTasks) note = '';
    else if (row.on === 'manual-resume') note = dispatchNoteOf(note);
    else if (row.on === 'fanout-failed') note = note?.replace(/子 run (\d+) 失败/, '子任务 #$1 执行失败');
    else if (row.on === 'fanout-spawn') note = note?.replace(/^nested:/, '');
    return '<li><span>' + esc(label ? tr(label) : row.on || row.to) + '</span>' + (row.at ? ' <time datetime="' + esc(row.at) +
      '">' + esc(String(row.at).slice(11, 19)) + '</time>' : '') +
      (note ? info(trunc(note, 320)) : '') + '</li>';
  }).join('') + '</ol>';
}

function nodeOutcome(receipt, rows, node, nodes, failure, key) {
  const transition = rows.findLast(row => row.to && row.to !== node.phase);
  const next = nodes.filter(n => n.phase === transition?.to);
  const destination = next.length === 1 ? nodeDisplayTitle(next[0]) : transition?.to;
  const blocked = receipt?.decision === 'blocked' || transition?.to === 'Failed' || failure;
  const action = blocked ? tr('无法继续') : transition?.on === 'advance' && destination
    ? tr('继续到') + '「' + destination + '」' : receipt?.decision === 'advance' ? tr('继续流程') : '';
  const output = resultHtml(failure || receipt?.summary, key);
  if (!action && !output) return '';
  const go = !blocked && transition?.on === 'advance' && next.length === 1;
  const label = !action ? '' : go ? '<button type="button" data-node-pick="' + esc(next[0].key) + '">' +
    esc(action) + '<span aria-hidden="true"> →</span></button>' : '<strong>' + esc(action) + '</strong>';
  return '<div class="run-node-conclusion" data-run-node-conclusion>' +
    (label ? '<div class="run-transition">' + label + '</div>' : '') + output + '</div>';
}

function hasReached(node, history, current, artifacts, rawSessions) {
  return node.phase === current || history.some((h) => h.from === node.phase || h.to === node.phase) ||
    artifacts.length > 0 || rawSessions.length > 0;
}

function forNode(items, node, nodes) {
  return items.filter((item) => item.node ? item.node === node.name || item.node === node.key
    : item.phase === node.phase && nodes.filter((n) => n.phase === node.phase).length === 1);
}

const sessionEdges = /^(?:agentcli-(?:spawn|resume|error)|plan-session-(?:spawn|resume)|service-(?:spawn|resume))$/;

function agentOutputHtml(node, run, nKey, output) {
  const agent = involvedRoute(node.agentRef);
  const connector = node.connector && runConfigButton(node.connector,
    { kind: 'ConnectorOps', scope: 'global', name: node.connector, node: node.name, agentRef: node.agentRef });
  const links = (agent ? '<a class="chip llm tiny click" href="#/' + esc(agent) + '">' + esc(node.agentRef.split('/').at(-1)) + '</a>' : '') +
    (connector || '');
  if (links) output = '<div class="run-node-actions">' + links + '</div>' + output;
  if (!run.llmSnapshots?.some((s) => s.node === node.name) && node.contextFields?.length) {
    output += details(tr('会话上下文声明'), rawText(node.contextFields.join(', ')), nKey + '-context-declaration', 'run-output');
  }
  return output;
}

function childWorkflowHtml(node, { nodes, subRuns, children, unresolved, childRows }) {
  if (!node.workflow) return '';
  const attached = subRuns.filter((item) => item.itemKey === 'ref-' + node.name ||
    (nodes.filter((n) => n.workflow === node.workflow).length === 1 &&
      children.get(Number(item.run))?.run?.workflow === node.workflow));
  attached.forEach((item) => unresolved.delete(item));
  return childRows(attached);
}

function sessionOutputsHtml(node, { run, rows, oldSessions, receipts, raw, nKey }) {
  const ids = new Set([...rows.filter(h => sessionEdges.test(h.on || '')).map(h => h.sessionId), ...oldSessions,
    run.phase === node.phase && /^(agent|service)$/.test(node.unit) ? run.sessionId : ''].filter(Boolean));
  const matched = new Set();
  const panels = raw.map(item => {
    const sid = item.sessionId;
    ids.delete(sid);
    const byID = [...receipts.values()].filter(r => r.sid === sid);
    const result = byID.find(r => r.attempt === item.attempt) ||
      (byID.length === 1 && (!item.attempt || !byID[0].attempt) ? byID[0] : null);
    if (result) matched.add(result);
    return {item, sid, receipt:result?.receipt, attempt:item.attempt};
  });
  for (const result of receipts.values()) {
    ids.delete(result.sid);
    if (!matched.has(result)) panels.push(result);
  }
  for (const sid of ids) panels.push({sid});
  if (node.unit === 'service' && !panels.length) panels.push({sid:''});
  const html = panels.map(({item,sid,receipt,attempt},i) => {
    const key = nKey + '-session-' + JSON.stringify([sid,attempt,item?.docScope,item?.docName]);
    const caption = panels.length > 1 ? [i + 1,sid || item?.docName,attempt].filter(Boolean).join(' · ') : '';
    return sessionPanel(item,key,sid,receipt,item || node.unit === 'service' ? node.name : '',caption);
  }).join('');
  return {html,count:panels.length};
}

function nodePanels(node, output, context) {
  const { arts, triggerEvent, entryNode, leftoverEvents, nKey } = context;
  const observedEvent = arts.some((a) => a.kind === 'NodeResult' && a.role === 'event');
  const legacyInspect = node.op === 'inspect' && sourceFromRef(node.nodeExecute)?.name === 'kubernetes-observation';
  if (triggerEvent && (node === entryNode || observedEvent || legacyInspect)) {
    output = eventPanel(triggerEvent, nKey + '-trigger') + output;
    leftoverEvents.delete(triggerEvent);
  }
  if (legacyInspect) {
    output = runConfigButton('connector-k8s / logs-watch',
      { kind: 'ConnectorOps', scope: 'stand-deploy-system', name: 'connector-k8s', monitor: true }) + output;
  }
  const source = node.nodeExecute && sourceFromRef(node.nodeExecute);
  const settings = source
    ? '<div class="run-node-settings">' + runConfigButton(tr('节点配置'), { kind: 'NodeExecuteOps', ...source }) + '</div>' : '';
  const meta = node.unit === 'agent' ? agentOutputHtml(node, context.run, nKey, '')
    : node.unit === 'workflow' ? childWorkflowHtml(node, context) : '';
  if (!arts.some((a) => a.kind === 'NodeExecutionSource' && a.role === 'source') && node.nodeExecute) {
    const source = sourceFromRef(node.nodeExecute);
    if (source) output = sourcePanel(source, nKey + '-current-source') + output;
  }
  if (node.prerequisiteRef && !arts.some((a) => a.role === 'prerequisite-source')) {
    output = sourcePanel(sourceFromRef(node.prerequisiteRef), nKey + '-prerequisite', tr('节点前置脚本')) + output;
  }
  return { output, settings, meta };
}

function nodeHistoryHtml(node, { nodes, run, nKey, ec, rows, interventions }) {
  const model = run.llmSnapshots?.some(s => s.node === node.name)
    ? details(tr('模型与会话上下文'), '<div data-run-llm="' + esc(node.name) + '"></div>', nKey + '-model', 'run-output') : '';
  const events = ec.length ? details(tr('关联事件') + ' · ' + ec.length, ec.map((e, i) =>
    eventPanel(e, nKey + '-event-' + (e.eventId || i))).join(''), nKey + '-events', 'run-output') : '';
  const verdicts = wfNodeVerdictsHtml(run, node);
  const notes = forNode(interventions, node, nodes);
  const history = (rows.length ? details(tr('执行日志') + ' · ' + rows.length, stepList(rows), nKey + '-history', 'run-output') : '') +
    (notes.length ? wfRunInterventionRowsHtml(notes, tr) : '');
  return { model, events, history, verdicts: verdicts ? details(tr('节点结论'), verdicts, nKey + '-verdict', 'run-output') : '' };
}

function runEventsHtml(trace, leftoverEvents) {
  let other = '';
  if (trace?.eventNextUntil) {
    other += '<button class="btn btn-secondary" type="button" data-run-more-events="' +
      esc(trace.eventNextUntil) + '">' + esc(tr('加载更早事件')) + '</button>';
  }
  if (leftoverEvents.size) {
    other += details(tr('运行事件') + ' · ' + leftoverEvents.size, [...leftoverEvents].map((e, i) =>
      eventPanel(e, 'run-event-' + i)).join(''), 'run-events', 'run-output');
  }
  return other;
}

export function workflowNodesHtml(run, trace, definition, children, store, controls, approvalActions) {
  const nodes = mergeNodes(run, trace, definition);
  const histories = run.history || [];
  const rawSessions = trace?.rawSessions || run.rawSessions || [];
  const rawRefs = new Set(rawSessions.map((r) => [r.docKind || 'SessionLog', r.docScope || 'global', r.docName].join('/')));
  const artifacts = relatedArtifacts(run, trace).filter((a) => !rawRefs.has([a.kind, a.scope || 'global', a.name].join('/')));
  const located = runNodeArtifactsOf(run, nodes, { artifacts });
  const interventions = runInterventionsOf(run, store, trace);
  const subRuns = run.subRuns || [];
  const events = trace?.events || [];
  const triggerId = trace?.trigger?.eventId || run.eventId;
  const triggerEvent = events.find((e) => e.eventId === triggerId);
  const entryPhase = histories[0]?.from || histories[0]?.to;
  const entryNode = nodes.find((node) => node.phase === entryPhase);
  const unresolved = new Set(subRuns);
  const leftoverEvents = new Set(events);
  const steps = [];
  const active = run.phase;
  let placedControls = false;
  let placedVerification = false;
  let placedApproval = false;

  const elapsed = new Map((run.metrics?.duration?.phases || []).map((p) => [p.phase, p.elapsedMs]));
  const childRows = (items) => items.map((item) => {
    const child = children.get(Number(item.run));
    const wf = child?.run?.workflow || item.workflow;
    return '<div class="run-child-result">' + (runLink(item.run, wf, tr('子运行 #') + item.run) ||
      '<strong>#' + esc(item.run) + '</strong>') + chip(runStatusWord(child?.run || item), 'mute') + '</div>';
  }).join('');

  for (const node of nodes) {
    const arts = located.ofNode.get(String(node.key)) || [];
    const raw = forNode(rawSessions, node, nodes);
    const rows = histories.filter((h) => h.from === node.phase);
    const ec = forNode(events.filter((e) => e.eventId !== triggerId), node, nodes);
    if (!hasReached(node, histories, active, arts, raw) && !ec.length && !rows.length) {
      const title = nodeDisplayTitle(node), status = tr('未到达');
      steps.push({ key: node.key, title, status, tone: 'skipped',
        html: '<li class="run-node run-node-list-compact" data-node-tone="skipped" data-run-node="' + esc(node.key) +
          '"><div class="run-node-heading"><span class="run-node-name">' + esc(title) + '</span>' +
          '<span class="run-node-status">' + esc(status) + '</span></div>' +
          info(tr('该节点尚无执行记录')) + '</li>' });
      continue;
    }
    for (const e of ec) leftoverEvents.delete(e);
    const retry = histories.findLastIndex(h => h.on === 'operator-retry' && h.to === node.phase);
    const currentRows = retry < 0 ? rows : histories.slice(retry + 1).filter(h => h.from === node.phase);
    const current = active === node.phase;
    const held = current && ['paused', 'queued', 'canceled', 'cancelled'].includes(run.status);
    const running = current && ['suspended', 'running'].includes(run.status);
    const failed = (current && ['failed', 'error'].includes(run.status)) ||
      currentRows.some(h => h.to === 'Failed' || failedEdge.test(h.on || ''));
    const completed = currentRows.some(h => h.to && h.to !== node.phase) ||
      (current && ['converged', 'done', 'success', 'ok'].includes(run.status));
    const tone = held || (running && run.status === 'suspended') ? 'waiting' : running ? 'running'
      : failed ? 'failed' : completed ? 'done' : 'reached';
    const status = held || running ? runStatusWord(run) : tr(failed ? '执行异常' : completed ? '已完成' : '已到达');
    const nKey = 'node-' + node.key;
    const duration = fmtDurationWords(elapsed.get(node.phase));
    const receipts = new Map();
    const oldSessions = arts.filter((a) => a.kind === 'AgentSession').map((a) => a.name);
    const nodeOutputs = arts.filter((a) => {
      if (a.kind === 'NodeResult' && a.role === 'event' && triggerEvent) return false;
      const receipt = a.kind === 'AgentSessionReceipt' ? readJSON(a.summary) : resultOf(a);
      if (!receipt?.sessionId) return a.kind !== 'AgentSession';
      const sid = receipt.sessionId, attempt = a.attempt;
      const id = JSON.stringify([sid,attempt]);
      if (a.kind === 'AgentSessionReceipt' || !receipts.has(id)) receipts.set(id, {sid,attempt,receipt});
      return false;
    });
    const output = nodeOutputs.map((a, i) => renderArtifact(a, nKey + '-out-' + i)).join('');
    const latest = [...receipts.values()].at(-1)?.receipt;
    const result = nodeOutputs.findLast(a => resultOf(a));
    const data = result && resultOf(result);
    const receipt = latest || (data ? {summary: receiptData(data.summary) || data} : null);
    const failure = tone === 'failed' ? currentRows.findLast(h => h.to === 'Failed' || failedEdge.test(h.on))?.note || (current ? run.failureReason : '') : '';
    const conclusion = held || (retry >= 0 && running) ? '' : nodeOutcome(receipt, currentRows, node, nodes, failure, nKey);
    const panels = nodePanels(node, output, { run, nKey, nodes, subRuns, children, unresolved, childRows,
      arts, triggerEvent, entryNode, leftoverEvents });
    const settings = panels.settings;
    const sessions = sessionOutputsHtml(node, { run, rows, oldSessions, receipts, raw, nKey });
    const records = nodeHistoryHtml(node, { nodes, run, nKey, ec, rows, interventions });
    let overview = conclusion + records.verdicts;
    switch (node.phase) {
      case 'AwaitingApproval':
        if (approvalActions) {
          overview += approvalActions;
          placedApproval = true;
        }
        break;
      case 'Verifying':
        if (!arts.some((a) => typeof resultOf(a)?.verified === 'boolean')) overview += runVerifyEvidenceHtml(run);
        placedVerification = true;
        break;
    }
    const actions = running && !placedControls ? controls : '';
    if (actions) placedControls = true;
    const title = nodeDisplayTitle(node);
    const technical = [node.title && tr(node.title) !== title ? node.title : '',
      node.nodeExecute || node.service, node.op || node.name].filter(Boolean).join(' · ');
    const fallback = running ? tr('等待节点返回结果') : held ? status : tr('该节点未归档执行明细');
    const contents = nodeTabsHtml({ ...records, overview: (overview || info(fallback)) + panels.meta +
      (technical ? '<p class="run-node-technical">' + esc(technical) + '</p>' : ''),
      sessions: sessions.html, outputs: panels.output }, {
      sessions: sessions.count > 1 ? sessions.count : 0, events: ec.length, history: rows.length,
    });
    const html = '<li class="run-node' + (settings ? ' has-settings' : '') + '" data-node-tone="' + tone +
      '" data-run-node="' + esc(node.key) + '"><details data-run-node-toggle="' + esc(node.key) +
      '" open><summary class="run-node-heading"><span class="run-node-name">' + esc(title) + '</span>' +
      '<span class="run-node-badges"><span class="run-node-status">' + esc(status) + '</span>' +
      (duration ? '<span class="run-node-duration">' + esc(duration) + '</span>' : '') + '</span></summary>' +
      '<div class="run-node-outputs">' + contents + actions + '</div></details>' + settings + '</li>';
    steps.push({ key: node.key, title, status, tone, duration, current, html });
  }

  const leftoverRaw = rawSessions.filter((raw) => !nodes.some((node) => forNode([raw], node, nodes).length));
  const leftoverIv = interventions.filter((iv) => !nodes.some((node) => forNode([iv], node, nodes).length));
  const commits = trace?.relations?.commits ?? [];
  const issues = (trace?.relations?.issues ?? []).filter((issue) => issue.action !== 'defer' && !issue.bind);
  let other = located.unlocated.map((a, i) => renderArtifact(a, 'unlocated-' + i)).join('') +
    childRows([...unresolved]) +
    leftoverRaw.map((raw, i) => sessionPanel(raw, 'unlocated-session-' + i, raw.sessionId)).join('') +
    wfRunInterventionRowsHtml(leftoverIv, tr) + runBindVerdictsHtml(run, trace);
  if (!placedVerification) other += runVerifyEvidenceHtml(run);
  if (!placedControls) other += controls;
  if (!placedApproval) other += approvalActions;
  other += runEventsHtml(trace, leftoverEvents);
  for (const item of [...commits, ...issues]) {
    const label = item.short || item.title || item.sha || (item.number && '#' + item.number);
    if (label) other += '<div>' + (/^https:\/\//i.test(item.url || '')
      ? '<a href="' + esc(item.url) + '" rel="noopener noreferrer">' + esc(label) + '</a>' : esc(label)) + '</div>';
  }
  if (run.sessionId && !rawSessions.some((raw) => raw.sessionId === run.sessionId) &&
    !histories.some((h) => sessionEdges.test(h.on || '') && h.sessionId === run.sessionId && nodes.some((n) => n.phase === h.from)) &&
    !artifacts.some((a) => (a.node || a.phase) && (resultOf(a) || readJSON(a.summary))?.sessionId === run.sessionId) &&
    !nodes.some((n) => n.phase === active && /^(agent|service)$/.test(n.unit))) {
    other += sessionPanel(null, 'unlocated-session', run.sessionId);
  }
  return inspectorHtml(steps, info(tr('尚无节点执行记录')), other ? details(tr('本次运行的其他记录'), other, 'run-level', 'run-output') : '');
}

export function executionLocationHtml(loc) {
  if (!loc) return '';
  const states = { 'awaiting-receipt': '控制端等回执', running: 'Worker 运行中', exited: 'Worker 已退出', 'awaiting-authorization': '等待授权' };
  const w = loc.worker;
  const fields = [['计划', loc.plan], ['交付单元', loc.unit], ['阶段', loc.stage || loc.phase], ['执行尝试', loc.attempt],
    ['执行器', loc.executor], ['执行节点', loc.node], ['Worker', w?.workerId], ['Pod', w?.pod], ['远程会话', w?.session],
    ['工作区锁', w?.workspaceLock], ['最近观测', w?.observedAt]];
  return '<details data-run-location data-run-section="location"><summary>' + esc(tr(states[loc.state] || '执行位置')) +
    '<span>' + esc([loc.stage || loc.phase, loc.node, w?.workerId].filter(Boolean).join(' · ')) + '</span></summary>' +
    '<dl class="run-facts">' + fields.filter(([, v]) => v).map(([k, v]) => '<div><dt>' + esc(tr(k)) +
      '</dt><dd>' + esc(v) + '</dd></div>').join('') + '</dl></details>';
}
