import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { chip } from '../render/chips.js';
import { receiptData } from './workflow-receipt.js';
import { isTerminalRunStatus, runStatusWord } from './run-identity.js';

const text = (...values) => values.find(value => typeof value === 'string' && value.trim())?.trim() || '';
const list = value => Array.isArray(value) ? value : [];

// AgentReport and session receipts may contain only a prefix. Read the same
// node's final answer, never the inputs, the prompt or a prior retry's answer.
function finalAnswer(run, artifacts) {
  const last = artifacts.findLast(a => a?.kind === 'AgentReport' || a?.kind === 'AgentSessionReceipt');
  const snap = list(run.llmSnapshots).findLast(s => s && (!last?.node || last.node === s.node) &&
    (s.kind === 'connector-agent' || s.agentReply));
  if (snap) {
    const answer = text(snap.agentReply, snap.response);
    const clipped = snap.agentReply ? snap.agentReplyTruncated : snap.responseTruncated;
    if (answer) return { answer, clipped };
    if (snap.responseAbsent) return { answer: '', clipped: true };
  }
  const answer = last?.kind === 'AgentReport' ? text(last.summary) : text(receiptData(last?.summary)?.summary);
  return { answer, clipped: false };
}

function gapList(value) {
  const items = value && typeof value === 'object' ? Object.values(value) : [value];
  return [...new Set(items.map(v => text(v, v?.reason, v?.message, v?.evidence, v?.detail, v?.description)).filter(Boolean))];
}

export function runConclusion(run, trace) {
  if (!isTerminalRunStatus(run?.status)) return null;
  const artifacts = list(trace?.artifacts ?? run.nodeArtifacts);
  const { answer, clipped } = finalAnswer(run, artifacts);
  // Some agents add a human explanation after a fenced report. Only the
  // leading complete JSON block supplies fields. Keep all prose as evidence.
  const first = /^(`{3}|~~~)json[ \t]*\r?\n([\s\S]*?)\r?\n\1(?:\s|$)/i.exec(answer);
  const data = receiptData(answer) || receiptData(first?.[2]);
  const result = data?.result && typeof data.result === 'object' ? data.result : data;
  const partial = clipped || (!data && /^(?:```(?:json)?\s*|~~~(?:json)?\s*)?[{[]/i.test(answer));
  const note = text(result?.totals?.note, data?.totals?.note);
  const gaps = gapList(result?.evidenceGaps ?? result?.gaps ?? data?.evidenceGaps ?? data?.gaps ?? data?.blockingPoints);
  const failed = run.status === 'failed' || run.status === 'error' || run.verify?.ok === false;
  const canceled = run.status === 'canceled' || run.status === 'cancelled';
  const problem = text(result?.reason, result?.error, data?.reason, data?.error);
  const blocked = result?.verified === false || ['blocked', 'failed', 'error', 'unsupported'].includes(result?.status);
  const prose = !data && !partial ? answer.replace(/\s*\[decision:[\w.-]+\]\s*$/i, '').trim() : '';
  const report = text(result?.conclusion, data?.conclusion, result?.summary, data?.summary, result?.message,
    data?.contextFeedback?.handoff, data?.result, note, prose, problem);
  const summary = canceled ? tr('运行已取消') : failed || blocked
    ? text(run.verify?.ok === false && run.verify.note, problem, blocked && result?.summary, run.failureReason, blocked && tr('任务受阻'), runStatusWord(run))
    : report;
  if (!answer && !run.failureReason && !clipped) return null;
  if (!summary && !partial && !gaps.length && !data) return null;
  return {
    summary: trunc(summary || tr('请核对原始回执'), 480), gaps, partial,
    note: note === summary || failed || blocked || canceled ? '' : note, answer, failed, blocked,
    state: canceled ? tr('运行已取消') : blocked && !failed ? tr('任务受阻') : runStatusWord(run),
  };
}

export function conclusionHtml(run, trace) {
  const info = runConclusion(run, trace);
  if (!info) return '';
  const watch = info.gaps.length || info.partial || info.blocked;
  const status = info.failed && run.verify?.ok === false ? tr('验收未通过') : info.state;
  return '<section class="card run-conclusion" data-run-conclusion><div class="card-h"><h2>' +
    esc(tr('分析结论')) + '</h2>' + chip(status, info.failed ? 'danger' : watch ? 'warn' : 'mute') +
    '</div><div class="card-b"><p class="run-conclusion-lead">' + esc(info.summary) + '</p>' +
    (info.note ? '<p>' + esc(trunc(info.note, 480)) + '</p>' : '') +
    (info.gaps.length ? '<h3>' + esc(tr('待核实')) + ' · ' + info.gaps.length + '</h3><ul>' +
      info.gaps.slice(0, 10).map(item => '<li>' + esc(trunc(item, 350)) + '</li>').join('') + '</ul>' : '') +
    (info.partial ? '<p class="small">' + esc(tr('结果不完整，请核对原始回执')) + '</p>' : '') +
    (info.answer ? '<details data-run-section="conclusion-answer"><summary>' + esc(tr('查看 Agent 输出')) +
      '</summary><pre class="run-raw-text">' + esc(info.answer) + '</pre></details>' : '') + '</div></section>';
}
