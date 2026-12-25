// Only a terminal chat task receipt can select a run. Do not infer one from prose.
import { t as tr } from '../core/i18n.js';
import { renderMarkdown } from '../render/md.js';
import { htmlModal } from './modal.js';
import { objectDocumentOf, objectDocumentHtml, objectTitleOf } from './object-document.js';
import { receiptData } from './workflow-receipt.js';
import { runConclusion } from './run-conclusion.js';

const succeeded = status => ['converged', 'done', 'ok', 'success'].includes(status);
const text = value => typeof value === 'string' ? value.trim() : '';
const hidden = new Set(['SessionLog', 'AgentSessionReceipt', 'AgentReport', 'NodeResult', 'WorkflowPlan', 'NodeExecutionSource']);

export function completedTask(row) {
  return !!(row?.completedEvent && row.run && row.workflow && succeeded(row.runStatus));
}

// Older conversations only have the intake event. It may identify a run for
// a passive read, but neither proves success nor authorizes an automatic popup.
export function hasTaskReceipt(row) {
  return completedTask(row) || !!(row?.taskIntake && !row.completedEvent && row.run && row.workflow);
}

function presentation(kind, kinds) {
  if (!text(kind) || hidden.has(kind)) return '';
  const declared = kinds.get(kind);
  if (declared) return ['report', 'markdown'].includes(declared) ? declared : '';
  if (/Report$/.test(kind) || kind === 'report') return 'report';
  return /Doc$/.test(kind) || ['document', 'Document', 'doc', 'markdown'].includes(kind) ? 'markdown' : '';
}

function inline(value, format, title) {
  if (!value || value.truncated || value.evidenceTruncated || value.verified === false ||
      ['failed', 'error', 'blocked', 'unsupported'].includes(value.status)) return;
  const content = text(value.content) || text(value.markdown) || text(value.body) || text(value);
  const name = text(value.title) || text(title);
  if (content && !/^\s*[{[]/.test(content)) {
    return { format, title: name || /^#\s+(.+)$/m.exec(content)?.[1] || tr(format === 'report' ? '报告' : '文档'), content };
  }
  if (format !== 'report' || typeof value !== 'object') return;
  const spec = value.spec || value;
  const fields = Object.fromEntries(['summary', 'verdict', 'result', 'findings', 'changes', 'checks', 'actions', 'evidence']
    .filter(k => spec[k] != null).map(k => [k, spec[k]]));
  if (Object.keys(fields).length) {
    const document = objectDocumentOf(JSON.stringify({ spec: fields }), format);
    return { format, title: text(spec.title) || name || tr('报告'), document };
  }
}

// A named output of the Agent stage becomes NodeResult.role. Prefer its document
// to a generic AgentReport. Never render a session receipt, prompt or raw log.
export async function taskDeliverable(ctx, sid, row) {
  if (!hasTaskReceipt(row) || !sid || !ctx.api?.workflowRunTrace) return;
  const read = await ctx.api.workflowRunTrace(row.run);
  const trace = read?.data, run = trace?.run;
  if (!read?.ok || run?.run !== row.run || run.workflow !== row.workflow || !succeeded(run.status) ||
      run.verify?.ok === false || run.parentRun || run.eventId !== (row.completedEvent || row.taskIntake) ||
      run.involved !== 'Session/cored/' + sid || (trace.trigger?.involved && trace.trigger.involved !== run.involved)) return;
  const kinds = new Map((ctx.store?.kinds?.() || []).map(k => [k?.name || k?.kind, k?.presentation]));
  for (const [kind, style] of Object.entries(trace.outputPresentations || {})) kinds.set(kind, style);
  const formats = node => (run.nodes?.find(n => n.name === node)?.outputs || []).filter(k => presentation(k, kinds));
  const artifacts = [...(trace.artifacts ?? run.nodeArtifacts ?? [])].reverse();
  const outputs = [];
  const add = (item, fixed = false) => { if (item) outputs.push({ item, fixed }); };
  const structured = (raw, role, node) => {
    const value = receiptData(raw) || raw;
    if (value?.evidenceTruncated || value?.truncated || value?.verified === false ||
        ['failed', 'blocked', 'error', 'unsupported'].includes(value?.status)) return;
    const data = value?.result ?? value;
    if (!data || data.evidenceTruncated || data.truncated || data.verified === false ||
        ['failed', 'blocked', 'error', 'unsupported'].includes(data.status)) return;
    const fixed = formats(node);
    for (const kind of fixed) {
      if (Object.hasOwn(data, kind)) add(inline(data[kind], presentation(kind, kinds), data.title), true);
    }
    if (data?.document) add(inline(data.document, 'markdown', data.title));
    if (data?.report) add(inline(data.report, 'report', data.title));
    const format = presentation(data?.kind, kinds) || presentation(role, kinds);
    if (format) add(inline(data?.evidence ?? data, format, value?.title), fixed.includes(role) || fixed.includes(data?.kind));
  };
  const seen = new Set();
  for (const a of artifacts) {
    const key = JSON.stringify([a.node, a.kind, a.role, a.kind === 'NodeResult' ? '' : a.name]);
    if (seen.has(key)) continue;
    seen.add(key);
    if (a.kind === 'NodeResult') {
      structured(a.summary, a.role, a.node);
      continue;
    }
    const format = presentation(a.kind, kinds);
    if (format && a.name) add({ format, ref: a }, formats(a.node).includes(a.kind));
  }
  const last = artifacts.find(a => a.kind === 'AgentReport' || a.kind === 'AgentSessionReceipt');
  const snap = run.llmSnapshots?.findLast(s => s.node === last?.node && (s.agentReply || ['connector-agent', 'service-session'].includes(s.kind)));
  if (last?.kind === 'AgentReport' && last.role === 'report' && snap && snap.finishReason !== 'length' &&
      (snap.agentReply || (snap.kind === 'connector-agent' && !snap.responseAbsent)) &&
      !(Date.parse(snap.at) < Date.parse(last.attempt))) {
    const answer = runConclusion(run, trace);
    if (answer && !answer.failed && !answer.blocked && !answer.partial) {
      const body = answer.answer.replace(/\s*\[decision:advance\]\s*$/i, '').trim();
      const fixed = formats(last.node);
      if (!/\[decision:[\w.-]+\]\s*$/i.test(body)) structured(body, fixed.length === 1 ? fixed[0] : 'report', last.node);
    }
  }
  const pool = outputs.some(o => o.fixed) ? outputs.filter(o => o.fixed) : outputs;
  const output = (pool.find(o => o.item.format === 'markdown') || pool[0])?.item;
  if (!output?.ref) return output;
  const { kind, scope, name } = output.ref;
  const object = await ctx.api.object(kind, scope || 'global', name);
  if (!object?.ok || !text(object.data?.content)) return;
  const format = object.data.presentation || output.format;
  if (!['markdown', 'report'].includes(format)) return;
  const document = objectDocumentOf(object.data.content, format);
  return { format, title: objectTitleOf(document, name), document };
}

export function showDeliverable(output) {
  const node = document.createElement('article');
  node.className = 'chat-md chat-document-preview';
  node.dataset.presentation = output.format;
  node.innerHTML = output.document ? objectDocumentHtml(output.document) : renderMarkdown(output.content);
  const heading = node.querySelector(':scope > h1:first-child');
  if (heading?.textContent.trim() === output.title) heading.remove();
  return htmlModal({ title: output.title, wide: true, node });
}
