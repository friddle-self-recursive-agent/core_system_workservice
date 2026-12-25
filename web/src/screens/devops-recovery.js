// #471: run recovery uses the existing workflow write and approval paths.
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { loadYaml, dumpYaml } from '../render/md.js';
import { confirmModal } from './modal.js';
import { wfEnabledOf } from './workflow-manage.js';
import { draftKey } from './approvals-model.js';

const enc = encodeURIComponent;

export function runRecoveryId(run) {
  const id = Number(run?.run ?? run?.no);
  return Number.isSafeInteger(id) && id > 0 ? id : null;
}

export function workflowRunRoute(workflow, run) {
  if (!workflow) return '';
  const base = 'wf/' + enc(workflow);
  const id = runRecoveryId({ run });
  return id ? base + '/r/' + id : base;
}

function suspensionReasonOf(run) {
  const reason = run.suspendWhy;
  switch (reason) {
    case 'escalate': return tr('升级后等待人工裁决');
    case 'fanout': return tr('等待子运行');
    case 'service':
    case 'inner-agent':
    case 'agent-cli':
    case 'plan-session': return tr('等待会话回执');
    case 'connectops':
    case 'nodeExecute': return tr('等待节点回执');
    case 'self-approve': return tr('等待自动审核');
    default: return run.phase === 'AwaitingApproval' ? tr('等待人工审批') : (reason || tr('未记录挂起原因'));
  }
}

export function recoveryGroups(runs, status) {
  const groups = new Map();
  for (const run of runs) {
    const state = run?.status || run?.state;
    if (state !== status && !(status === 'failed' && state === 'error')) continue;
    const history = Array.isArray(run.history) ? run.history : [];
    const incident = history.findLast((row) => row?.on === run.failureEdge || row?.note || row?.evidence);
    const reason = status === 'suspended' ? suspensionReasonOf(run)
      : run.failureEdge || run.machineOffline?.reason || incident?.on ||
        (run.phase ? tr('失败相位 ') + run.phase : tr('未记录失败原因'));
    const members = groups.get(reason) || [];
    members.push(run);
    groups.set(reason, members);
  }
  return [...groups].map(([reason, members]) => ({ reason, runs: members }));
}

function link(label, href) {
  return '<a class="lk" href="#/' + esc(href) + '">' + esc(label) + '</a>';
}

export function recoveryGroupsHtml(workflow, groups, status) {
  return groups.map(({ reason, runs }) => {
    const ids = [...new Set(runs.map(runRecoveryId).filter(Boolean))];
    const row = (run) => {
      const id = runRecoveryId(run);
      if (!id) return '';
      const more = status === 'failed' && (run.status || run.state) === 'failed'
        ? '<button type="button" class="btn btn-secondary sm" data-replay-run="' + id + '" data-recovery-workflow="' + esc(workflow) + '">' +
          esc(tr('重放')) + '</button> <a class="lk" target="_blank" rel="noopener noreferrer" href="https://github.com/friddle-self-recursive-agent/core_system_workservice/issues/new?title=' +
          esc(enc('运行失败 ' + workflow + ' #' + id)) + '&amp;body=' +
          esc(enc('工作流：' + workflow + '\n运行：#' + id)) + '">' + esc(tr('升级为 Issue')) + '</a>'
        : status === 'suspended' && (run.suspendWhy === 'escalate' || run.phase === 'AwaitingApproval')
          ? link(tr('去审批'), 'approvals/' + id)
          : '';
      return '<div class="small" data-recovery-run="' + id + '">' + link(tr('运行 #') + id, workflowRunRoute(workflow, id)) + ' ' + more +
        (run.failureReason || run.suspendDetail ? ' <span class="faint">' + esc(run.failureReason || run.suspendDetail) + '</span>' : '') +
        (run.suspendedAt ? ' <time datetime="' + esc(run.suspendedAt) + '">' + esc(run.suspendedAt) + '</time>' : '') +
        '<span data-recovery-result aria-live="polite"></span></div>';
    };
    return '<details class="mini-row"><summary>' + esc(reason) + ' ×' + runs.length + '</summary>' +
      runs.map(row).join('') + (status === 'suspended' && ids.length
        ? '<div><button type="button" class="btn btn-danger sm" data-terminate-runs="' + ids.join(',') + '">' +
          esc(tr('终止此组运行')) + '</button> <span data-recovery-result aria-live="polite"></span></div>' : '') +
      '</details>';
  }).join('');
}

export function workflowPauseHtml(workflow) {
  if (!workflow || wfEnabledOf(workflow)) return '';
  const declared = (workflow.objects || []).filter((obj) => obj?.scope && typeof obj.enabled === 'boolean');
  const override = declared.filter((obj) => obj.scope !== 'global')
    .sort((a, b) => a.scope.localeCompare(b.scope))[0];
  const scope = (override || declared.find((obj) => obj.scope === 'global'))?.scope || '';
  return '<div class="small" data-pause-scope="' + esc(scope) + '" data-pause-workflow="' + esc(workflow.name) + '">' +
    '<span data-pause-label>' + esc(tr('声明已停用自动触发')) + '</span> · <span data-pause-time>' + esc(scope ? tr('展开后查询停用时间') : tr('未记录停用时间')) + '</span> ' +
    (scope ? '<button type="button" class="btn btn-secondary sm" data-enable-workflow>' + esc(tr('提交恢复审批')) + '</button> ' : '') +
    link(tr('查看工作流'), workflowRunRoute(workflow.name)) + '<span data-recovery-result aria-live="polite"></span></div>';
}

export async function workflowPauseHistory(api, scope, name) {
  const res = await api.docHistory('Workflow', scope, name);
  if (!res?.ok) return null;
  const rows = [...(res.data?.history || [])].sort((a, b) => b.rev - a.rev);
  let disabled = null;
  // The transition is known only if contiguous snapshots reach the previous enabled state or rev 1.
  for (const row of rows.slice(0, 24)) {
    if (disabled && row.rev !== disabled.rev - 1) return null;
    const rev = await api.revContent('Workflow', scope, name, row.rev);
    if (!rev?.ok || typeof rev.data?.content !== 'string') return null;
    const yaml = loadYaml(rev.data.content);
    if (!yaml || typeof yaml !== 'object') return null;
    if (yaml.spec?.enabled !== false) return disabled;
    disabled = row;
    if (row.rev === 1) return disabled;
  }
  return null;
}

function showResult(slot, result) {
  if (slot) slot.textContent = ' ' + result;
}

export function bindDevopsRecovery(root, ctx) {
  if (!root?.addEventListener || !ctx?.api) return;
  root.addEventListener('toggle', async (event) => {
    const details = event.target;
    if (!details.open || !details.querySelector) return;
    const info = details.querySelector('[data-pause-scope]');
    const scope = info?.dataset.pauseScope;
    if (!scope || info.dataset.pauseLoaded) return;
    info.dataset.pauseLoaded = '1';
    const time = info.querySelector('[data-pause-time]');
    try {
      const row = await workflowPauseHistory(ctx.api, scope, info.dataset.pauseWorkflow);
      time.textContent = row?.at ? tr('停用于 ') + row.at : tr('未记录停用时间');
    } catch {
      time.textContent = tr('未记录停用时间');
    }
  }, true);
  root.addEventListener('click', async (event) => {
    const button = event.target?.closest?.('[data-replay-run], [data-terminate-runs], [data-enable-workflow]');
    if (!button || button.disabled) return;
    const slot = button.parentElement.querySelector('[data-recovery-result]');
    const data = button.dataset;
    const pause = button.closest('[data-pause-scope]');
    const target = pause?.dataset;
    let action;
    let approvalRoute;
    let title;
    let explanation;

    if (data.replayRun) {
      title = tr('重放失败运行');
      explanation = tr('按当前声明新建运行，沿用原运行的触发类型和涉及对象。原记录保留。');
      action = () => ctx.api.triggerWorkflow(data.recoveryWorkflow, { replayRun: Number(data.replayRun) });
    } else if (data.terminateRuns) {
      const runs = data.terminateRuns.split(',').map(Number);
      title = tr('终止挂起运行');
      explanation = tr('只终止仍在挂起的以下运行：') + runs.join(', ');
      action = () => ctx.api.terminateRuns(runs, tr('从工作台终止挂起运行'));
    } else if (target?.pauseScope) {
      const draft = { kind: 'Workflow', scope: target.pauseScope, name: target.pauseWorkflow };
      approvalRoute = 'approvals/' + enc(draftKey(draft));
      title = tr('提交恢复审批');
      explanation = tr('为工作流 ') + target.pauseWorkflow + tr(' 生成恢复草稿，由人工审批后启用。');
      action = async () => {
        const res = await ctx.api.object('Workflow', target.pauseScope, target.pauseWorkflow);
        if (!res?.ok) return res;
        const doc = loadYaml(res.data.content);
        if (doc?.spec?.enabled !== false) return { ok: false, error: tr('停用声明已改变，请刷新后复核') };
        doc.spec.enabled = true;
        return ctx.api.saveDraft({
          ...draft, baseResourceVersion: res.data.resourceVersion, content: dumpYaml(doc),
          fieldManager: 'console:devops', summary: tr('恢复工作流自动触发'), createOnly: true,
        });
      };
    } else return;

    button.disabled = true;
    try {
      if (!await confirmModal({ title, body: esc(explanation), confirmText: title, danger: !!data.terminateRuns })) return;
      const result = await action();
      if (approvalRoute && result?.data?.alreadyStaged) {
        if (slot) slot.innerHTML = ' ' + link(tr('已有草稿，去审批查看'), approvalRoute);
        return;
      }
      if (!result?.ok || result.data?.accepted === false) {
        showResult(slot, String(result?.data?.reason || result?.error || tr('操作未受理')));
        return;
      }
      if (data.replayRun && runRecoveryId(result.data)) {
        if (slot) slot.innerHTML = ' ' + link(tr('已受理，查看新运行'), workflowRunRoute(data.recoveryWorkflow, result.data.run));
      } else if (data.terminateRuns) {
        const decisions = result.data?.decisions || [];
        showResult(slot, tr('已终止 ') + (result.data?.terminated || 0) + ' / ' + (result.data?.requested || 0) +
          decisions.filter((decision) => !decision.applied).map((decision) => ' · #' + decision.run + ' ' + decision.reason).join('') +
          (result.data?.eventsFailed?.length ? ' · ' + tr('部分审计事件写入失败') : ''));
      } else if (approvalRoute) {
        if (slot) slot.innerHTML = ' ' + link(tr('已提交，去审批'), approvalRoute);
      }
    } catch (error) {
      showResult(slot, String(error?.message || tr('操作失败')));
    } finally {
      button.disabled = false;
    }
  });
}
