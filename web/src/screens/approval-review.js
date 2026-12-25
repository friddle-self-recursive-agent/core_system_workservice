import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

export function reviewForRun(run) {
  const review = run?.approvalReview;
  if (!review || run.status !== 'suspended' || run.phase !== 'AwaitingApproval' ||
      !review.run || String(review.run) !== String(run.run) ||
      String(review.workflow || '').split('/').pop() !== run.workflow) return null;
  return review;
}

// Use the same evidence and action on the list, detail page and confirmation.
// An incident is a reason to ask. It never describes the authority granted.
export function reviewSections(r) {
  const row = (label, text) => text
    ? '<div class="mt-1"><span class="small faint">' + esc(tr(label)) + '</span> ' + esc(String(text)) + '</div>'
    : '';
  const what = row('本次申请', r.action) + row('申请流程', r.workflow) + row('目标', r.target) + row('审批节点', r.gate) +
    row('触发事件', r.trigger) + row('判断依据', r.evidence) + row('工单', r.ticket);
  const how = row('处置建议', r.advice) + row('风险', r.risk) + row('权限范围', r.scope);
  const decision = (r.complete
    ? row('建议批准', r.approveWhen) + row('建议驳回', r.rejectWhen)
    : '<div class="small mt-1"><strong>' + esc(tr('审批依据不完整，建议先补充信息。')) + '</strong></div>') +
    row('批准后', r.after) + row('执行方', r.executor) + row('驳回后', r.rejected);
  return { what, how, decision };
}

export function reviewHtml(review) {
  if (!review) return '';
  const { what, how, decision } = reviewSections(review);
  return '<div data-approval-review class="kit-divided">' + what +
    '<div class="kit-divided">' + how + '</div>' +
    '<div class="kit-divided">' + decision + '</div></div>';
}
