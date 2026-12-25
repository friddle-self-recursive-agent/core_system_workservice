// Only a terminal chat task receipt can select a run. Do not infer one from prose.
import { t as tr } from '../core/i18n.js';
import { renderMarkdown } from '../render/md.js';
import { htmlModal } from './modal.js';
import { objectDocumentOf, objectDocumentHtml, objectTitleOf } from './object-document.js';
import { receiptData } from './workflow-receipt.js';
import { runConclusion } from './run-conclusion.js';

const succeeded = status => ['converged', 'done', 'ok', 'success'].includes(status);
const text = value => typeof value === 'string' ? value.trim() : '';
const hidden = new Set(['SessionLog', 'AgentSessionReceipt', 'AgentReport', 'NodeResult', 'WorkflowPlan']);

export function completedTask(row) {
  return !!(row?.completedEvent && row.run && row.workflow && succeeded(row.runStatus));
}

function presentation(kind, kinds) {
  if (!kind || hidden.has(kind)) return '';
  const declared = kinds.find(k => (k?.name || k?.kind) === kind)?.presentation;
  if (declared === 'report' || declared === 'markdown') return declared;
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
  if (!completedTask(row) || !sid || !ctx.api?.workflowRunTrace) return;
  const read = await ctx.api.workflowRunTrace(row.run);
  const trace = read?.data, run = trace?.run;
  if (!read?.ok || run?.run !== row.run || run.workflow !== row.workflow || !succeeded(run.status) ||
      run.verify?.ok === false || run.parentRun || (run.eventId && run.eventId !== row.completedEvent) ||
      run.involved !== 'Session/cored/' + sid) return;
  const kinds = ctx.store?.kinds?.() || [];
  const artifacts = [...(trace.artifacts ?? run.nodeArtifacts ?? [])].reverse();
  const outputs = [];
  const add = item => { if (item) outputs.push(item); };
  const structured = (raw, role) => {
    const value = receiptData(raw) || raw;
    if (value?.evidenceTruncated || value?.truncated || value?.verified === false ||
        ['failed', 'blocked', 'error', 'unsupported'].includes(value?.status)) return;
    const data = value?.result ?? value;
    if (data?.document) add(inline(data.document, 'markdown', data.title));
    if (data?.report) add(inline(data.report, 'report', data.title));
    const format = presentation(data?.kind, kinds) || presentation(role, kinds);
    if (format) add(inline(data?.evidence ?? data, format, value?.title));
  };
  const seen = new Set();
  for (const a of artifacts) {
    const key = JSON.stringify([a.node, a.kind, a.role, a.kind === 'NodeResult' ? '' : a.name]);
    if (seen.has(key)) continue;
    seen.add(key);
    if (a.kind === 'NodeResult') {
      structured(a.summary, a.role);
      continue;
    }
    const format = presentation(a.kind, kinds);
    if (format && a.name) add({ format, ref: a });
  }
  const last = artifacts.find(a => a.kind === 'AgentReport' || a.kind === 'AgentSessionReceipt');
  const snap = run.llmSnapshots?.findLast(s => s.node === last?.node && (s.agentReply || ['connector-agent', 'service-session'].includes(s.kind)));
  if (last?.kind === 'AgentReport' && last.role === 'report' && snap && snap.finishReason !== 'length' &&
      (snap.agentReply || (snap.kind === 'connector-agent' && !snap.responseAbsent)) &&
      !(Date.parse(snap.at) < Date.parse(last.attempt))) {
    const answer = runConclusion(run, trace);
    if (answer && !answer.failed && !answer.blocked && !answer.partial) {
      const body = answer.answer.replace(/\s*\[decision:advance\]\s*$/i, '').trim();
      if (!/\[decision:[\w.-]+\]\s*$/i.test(body)) structured(body, 'report');
    }
  }
  const output = outputs.find(o => o.format === 'markdown') || outputs[0];
  if (!output?.ref) return output;
  const { kind, scope, name } = output.ref;
  const object = await ctx.api.object(kind, scope || 'global', name);
  if (!object?.ok || !text(object.data?.content)) return;
  const document = objectDocumentOf(object.data.content, output.format);
  return { format: output.format, title: objectTitleOf(document, name), document };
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
