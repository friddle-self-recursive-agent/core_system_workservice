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

// Older servers did not project a formatted review. Keep their recorded
// facts readable without inferring permission from a trigger or a result.
export function reviewTextHtml(text) {
  return '<div class="ap-review-text" data-approval-review>' + esc(text) + '</div>';
}

export function authorizationHtml(a) {
  return reviewTextHtml(a.reviewText || [
    a.applicant, a.reason || a.summary || a.title, a.grantee,
    [a.sourceSystem, a.targetSystem].filter(Boolean).join(' → '), a.permission,
  ].filter(Boolean).join(' · ') || tr('授权信息未记录'));
}

export function reviewHtml(review, more = '') {
  if (!review) return '';
  const {what, how, decision} = reviewSections(review);
  const text = review.text || [
    [review.workflow,review.ticket,review.evidence].filter(Boolean).join(' · '),
    [review.executor,review.target].filter(Boolean).join(' → '),
    [review.action,review.scope].filter(Boolean).join(' · '),
  ].filter(Boolean).join('\n');
  return reviewTextHtml(text) +
    (!review.complete ? '<p class="kit-warn">' + esc(tr('审批依据不完整，建议先补充信息。')) + '</p>' : '') +
    '<details class="ap-evidence"><summary>' + esc(tr('查看依据、风险与执行步骤')) + '</summary>' +
    what + how + decision + more + '</details>';
}
