import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { chip, docRoute } from '../render/chips.js';
import { conclusionHtml } from './run-conclusion.js';
import { runVerifyEvidenceHtml } from './run-trace.js';
import { acceptanceDocsHtml } from './plan-run-report.js';

const reportKinds = new Set(['AcceptanceDoc', 'VerifyReport']);

function receiptOf(artifact) {
  if (artifact.kind !== 'NodeResult' || artifact.role !== 'result') return null;
  try {
    const receipt = JSON.parse(artifact.summary);
    return typeof receipt?.verified === 'boolean' ? receipt : null;
  } catch {
    return null;
  }
}

export function runAcceptanceIndexHtml(run, trace, traceError = false, docs = []) {
  const conclusion = conclusionHtml(run, trace);
  const rows = [];
  const seenDocuments = new Set();
  for (const artifact of trace?.artifacts ?? run.nodeArtifacts ?? []) {
    if (!artifact) continue;
    const receipt = receiptOf(artifact);
    if (receipt) {
      rows.push('<li>' + chip(tr(receipt.verified ? '节点校验通过' : '节点校验未通过'), receipt.verified ? 'ok' : 'danger') +
        ' ' + esc(artifact.node || artifact.phase || tr('验收回执')) +
        (artifact.at ? ' · ' + esc(artifact.at) : '') + '<details data-run-section="receipt-' + rows.length + '"><summary>' + esc(tr('查看回执')) +
        '</summary><pre class="run-raw-text">' + esc(JSON.stringify(receipt, null, 2)) + '</pre></details></li>');
      continue;
    }
    if (!reportKinds.has(artifact.kind) || !artifact.name) continue;
    const route = docRoute(artifact.kind, artifact.scope || 'global', artifact.name);
    if (seenDocuments.has(route)) continue;
    seenDocuments.add(route);
    rows.push('<li><a href="#/' + esc(route) + '">' + esc(artifact.name) + '</a> · ' +
      esc(artifact.kind) + (artifact.node ? ' · ' + esc(artifact.node) : '') + '</li>');
  }

  const verdict = run.verify;
  let summary = '';
  if (typeof verdict?.ok === 'boolean') {
    const blocked = !verdict.ok && verdict.unbound > 0 && !verdict.errorFindings;
    const evidence = runVerifyEvidenceHtml(run);
    summary = (blocked ? chip(tr('验收阻塞'), 'warn') : '') + (evidence ||
      chip(tr(verdict.ok ? '验收通过' : '验收未通过'), verdict.ok ? 'ok' : 'danger') +
      (verdict.note ? '<p>' + esc(verdict.note) + '</p>' : ''));
  }
  const proofRows = (verdict?.proofs || []).map(proof => '<li>' + esc(proof.criterion) + ' · ' + esc(proof.owner) +
    '<ul>' + (proof.checks || []).map(check => '<li>' + esc(check) + '</li>').join('') +
    (proof.receipts || []).map(receipt => '<li>' + esc(receipt.participant) + ' · ' + esc(receipt.ref) + '</li>').join('') + '</ul></li>');
  const info = traceError ? tr('验收留痕读取失败') : !trace ? tr('正在读取验收留痕…') :
    !rows.length && !summary && !proofRows.length && !docs.length ? tr('本次运行暂无验收报告或回执') : '';
  return conclusion + '<section class="card" data-run-acceptance-index><div class="card-h"><h2>' + esc(tr('验收报告')) +
    '</h2></div><div class="card-b">' + summary + acceptanceDocsHtml(docs) + (rows.length ? '<ul>' + rows.join('') + '</ul>' : '') +
    (proofRows.length ? '<h3>' + esc(tr('验收证据')) + '</h3><ul>' + proofRows.join('') + '</ul>' : '') +
    (info ? '<p>' + esc(info) + '</p>' : '') + (traceError ? '<button class="btn btn-secondary" data-run-refresh>' +
      esc(tr('重试')) + '</button>' : '') + '</div></section>';
}
