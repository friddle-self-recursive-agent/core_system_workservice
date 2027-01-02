import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { chip, docRoute } from '../render/chips.js';
import { receiptData } from './workflow-receipt.js';
import { conclusionHtml } from './run-conclusion.js';
import { runVerifyEvidenceHtml } from './run-trace.js';
import { acceptanceDocsHtml, screenshotGalleryHtml } from './plan-run-report.js';

const reportKinds = new Set(['AcceptanceDoc', 'VerifyReport']);

function matchesRun(report, run) {
  return (report?.run == null || Number(report.run) === run.run) &&
    (!report?.plan || report.plan === run.involved) && (!report?.workflow || report.workflow === run.workflow);
}

function receiptOf(artifact) {
  if (artifact.kind !== 'NodeResult' || artifact.role !== 'result') return null;
  try {
    const receipt = JSON.parse(artifact.summary);
    return typeof receipt?.verified === 'boolean' ? receipt : null;
  } catch {
    return null;
  }
}

function artifactRows(run, trace) {
  const rows = [];
  const seenDocuments = new Set();
  for (const artifact of trace?.artifacts ?? run.nodeArtifacts ?? []) {
    if (!artifact) continue;
    const receipt = receiptOf(artifact);
    if (receipt) {
      if (!matchesRun(receipt, run)) continue;
      rows.push('<li>' + chip(tr(receipt.verified ? '节点校验通过' : '节点校验未通过'), receipt.verified ? 'ok' : 'danger') +
        ' ' + esc(artifact.node || artifact.phase || tr('验收回执')) +
        (artifact.at ? ' · ' + esc(artifact.at) : '') + '<details data-run-section="receipt-' + rows.length + '"><summary>' + esc(tr('查看回执')) +
        '</summary><pre class="run-raw-text">' + esc(JSON.stringify(receipt, null, 2)) + '</pre></details></li>');
      continue;
    }
    // NodeResult carries the declared output type in role, not kind. Display
    // only its report fields, never arbitrary node inputs or session data.
    if (artifact.kind === 'NodeResult' && (reportKinds.has(artifact.role) || artifact.role === 'Report' || artifact.role === 'report' ||
        trace?.outputPresentations?.[artifact.role] === 'report' || artifact.role === 'result')) {
      const data = receiptData(artifact.summary);
      const report = data?.spec ?? data?.result ?? data;
      const description = [report?.synopsis, report?.summary, report?.conclusion, report?.markdown,
        report?.reason, report?.error, report?.message,
        artifact.role !== 'result' && typeof report === 'string' ? report : ''].find(x => typeof x === 'string' && x.trim());
      if (description && matchesRun(data, run) && matchesRun(report, run)) {
        rows.push('<li><strong>' + esc(artifact.node || artifact.phase || tr('节点输出')) +
          '</strong> · ' + esc(artifact.role) + (artifact.at ? ' · ' + esc(artifact.at) : '') +
          '<pre class="run-raw-text">' + esc(description) + '</pre></li>');
      }
      continue;
    }
    if (!reportKinds.has(artifact.kind) || !artifact.name) continue;
    const route = docRoute(artifact.kind, artifact.scope || 'global', artifact.name);
    if (seenDocuments.has(route)) continue;
    seenDocuments.add(route);
    rows.push('<li><a href="#/' + esc(route) + '">' + esc(artifact.name) + '</a> · ' +
      esc(artifact.kind) + (artifact.node ? ' · ' + esc(artifact.node) : '') + '</li>');
  }

  return rows;
}

export function runArtifactsHtml(run, trace, docs) {
  const rows = artifactRows(run, trace);
  const conclusion = conclusionHtml(run, trace);
  if (!rows.length && !docs.length) return conclusion;
  return conclusion + '<section class="card"><div class="card-h"><h2>' + esc(tr('本次运行产物')) +
    '</h2></div><div class="card-b">' + acceptanceDocsHtml(docs) +
    (rows.length ? '<ul>' + rows.join('') + '</ul>' : '') + '</div></section>';
}

export function runAcceptanceIndexHtml(run, trace, traceError = false, docs = []) {
  const conclusion = conclusionHtml(run, trace);
  const rows = artifactRows(run, trace);
  const verdict = run.verify;
  let summary = '';
  if (typeof verdict?.ok === 'boolean') {
    const blocked = !verdict.ok && verdict.unbound > 0 && !verdict.errorFindings;
    const evidence = runVerifyEvidenceHtml(run);
    summary = (blocked ? chip(tr('验收阻塞'), 'warn') : '') + (evidence ||
      chip(tr(verdict.ok ? '验收通过' : '验收未通过'), verdict.ok ? 'ok' : 'danger') +
      (verdict.note ? '<p>' + esc(verdict.note) + '</p>' : ''));
  }
  for (const f of Array.isArray(verdict?.findings) ? verdict.findings : []) {
    const note = typeof f?.evidence === 'string' ? f.evidence.trim() : '';
    const gallery = Array.isArray(f?.screenshots) ? screenshotGalleryHtml(f.screenshots, String(f.rule || '')) : '';
    if (note || gallery) rows.push('<li><b>' + esc(f.rule || tr('验收证据')) + '</b>' +
      (note ? '<div class="plan-check-evidence">' + esc(note) + '</div>' : '') + gallery + '</li>');
  }
  const proofRows = (Array.isArray(verdict?.proofs) ? verdict.proofs.filter(Boolean) : []).map(proof => '<li>' + esc(proof.criterion) + ' · ' + esc(proof.owner) +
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
