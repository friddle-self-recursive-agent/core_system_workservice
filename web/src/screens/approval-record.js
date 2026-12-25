import { esc, fmtAbs, fmtDate, fmtTime } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { chip, involvedRoute } from '../render/chips.js';

function runNumber(row) {
  return Number(row.run || /^run:(\d+)$/.exec(row.approvalId)?.[1]) || 0;
}

// Workflow decisions may only have an event receipt. Never infer a decision
// from a reminder or a run's current status. Keep separate gates on the same run.
export function workflowReceipts(approvals, events) {
  const anchor = row => JSON.stringify([row.obj, runNumber(row), row.decision]);
  const recorded = new Set(approvals.filter(runNumber).map(anchor));
  const ids = new Set(approvals.map(row => row.approvalId));
  const rows = [];
  for (const e of events) {
    if (!e?.eventId || !Number.isSafeInteger(e.run) || e.run <= 0 ||
        !/^Workflow\/[^/]+\/[^/]+$/.test(e.involved) ||
        !['ApprovalGranted','ApprovalRejected'].includes(e.type)) continue;
    const row = {
      approvalId: 'event:' + e.eventId, obj: e.involved, run: e.run, ts: e.ts,
      decision: e.type === 'ApprovalGranted' ? 'granted' : 'rejected',
      source: e.source, reasonRef: e.note, eventId: e.eventId,
    };
    if (recorded.has(anchor(row)) || ids.has(row.approvalId)) continue;
    ids.add(row.approvalId);
    rows.push(row);
  }
  return rows;
}

export function recordActor(row) {
  return row.judgedBy || row.grantedBy || (row.source === 'human' ? tr('人工审批') : row.source) || tr('未记录');
}

export function approvalRecordHtml(row, {title, description, extra = ''} = {}) {
  const obj = String(row.obj || '');
  const workflow = /^Workflow\/[^/]+\/([^/]+)$/.exec(obj);
  const run = workflow && runNumber(row);
  const target = involvedRoute(obj);
  const reason = String(row.reasonRef || '').replace(/^console:(?:approve|reject)(?:\s*·\s*批注[：:]\s*|$)/i, '').trim();
  const granted = row.decision === 'granted';
  const result = granted ? tr('已批准') : row.decision === 'rejected' ? tr('已驳回') : tr('结果未知');
  const link = (path, caption) => '<a href="#/' + esc(path) + '">' + esc(tr(caption)) + '</a>';
  return '<details class="ap-record" data-ap-detail><summary>' +
    chip(result, granted ? 'ok' : 'esc') +
    '<strong>' + esc(title || obj || row.approvalId) + (run ? ' #' + run : '') + '</strong>' +
    '<span class="small faint">' + esc(recordActor(row)) + '</span>' +
    '<time class="small faint" title="' + esc(row.ts ? fmtAbs(row.ts) : '') + '">' +
      esc(row.ts ? fmtDate(row.ts) + ' ' + fmtTime(row.ts) : '') + '</time></summary>' +
    '<div class="ap-record-body">' +
      (row.eventId ? '<div class="ap-review-text" data-ap-history-review>' + esc(description || obj) + '</div>' :
        description ? '<div class="ap-review-text">' + esc(description) + '</div>' : '') +
      (reason && !obj.startsWith('DesignDocBatch/') ? '<div class="ap-reason"><b>' + esc(tr('审批说明')) + '</b> ' + esc(reason) + '</div>' : '') +
      extra +
      '<div class="ap-record-links">' +
        (run ? link('wf/' + encodeURIComponent(workflow[1]) + '/r/' + run, '运行详情') : '') +
        (target ? link(target, '查看原对象') : '') +
      '</div></div></details>';
}
