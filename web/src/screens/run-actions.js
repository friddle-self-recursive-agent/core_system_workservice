import { btn } from '../ui/kit.js';
import { oneShotDialog } from './one-shot.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { confirmModal, toast } from './modal.js';

const pending = new Set();

function actionLabel(action, status) {
  if (action === 'pause') return tr('暂停');
  if (action === 'resume') return status === 'failed' ? tr('从失败处恢复') : tr('恢复');
  if (action === 'one-shot') return tr('Fork 为一次性任务');
  if (action === 'fork') return tr('Fork 重新排队');
  return '';
}

export function runActionItems(run) {
  if (!Array.isArray(run?.controls) || !(run.run > 0) || !run.workflow) return [];
  return run.controls.map(action => {
    if (action === 'one-shot' && run.controls.includes('fork')) return '';
    const label = action === 'fork' && run.controls.includes('one-shot') ? 'Fork…' : actionLabel(action, run.status);
    if (!label) return '';
    return { label, variant: action === 'resume' ? 'primary' : 'secondary',
      attrs: 'data-run-action="' + action + '" data-run-id="' + Number(run.run) + '" data-nogo="1"' +
        (pending.has(Number(run.run)) ? ' disabled' : '') };
  }).filter(Boolean);
}

export function runActionsHtml(run) {
  const buttons = runActionItems(run).map(item => btn(item.label, item)).join('');
  return buttons ? '<div class="wf-run-actions">' + buttons + '</div>' : '';
}

export async function performRunAction(button, run, ctx, refresh) {
  const action = button.dataset.runAction;
  const id = Number(button.dataset.runId);
  if (pending.has(id) || id !== Number(run?.run) || !run?.controls?.includes(action)) return;
  const label = actionLabel(action, run.status);
  if (!label) return;
  const fork = action === 'fork';
  const retry = action === 'resume' && run.status === 'failed';
  pending.add(id);
  const group = button.closest('.wf-run-actions,.kit-actions');
  const disable = value => group?.querySelectorAll('[data-run-action]').forEach(b => { b.disabled = value; });
  disable(true);
  let reload = false;
  try {
    if ((action === 'one-shot' || fork) && run.controls.includes('one-shot')) {
      if (!await oneShotDialog(ctx, { source: run })) return;
    }
    if (fork || retry) {
      const body = fork
        ? tr('新建一个 Run，按当前工作流从入口重新排队。原运行和历史记录保留。')
        : tr('在原 Run 中重试失败阶段。该阶段可能再次调用外部服务，请确认可以重复执行。');
      if (!await confirmModal({ title: label + ' · #' + id, body: esc(body), confirmText: label })) return;
    }
    if (ctx.signal?.aborted) return;
    const result = fork
      ? await ctx.api.triggerWorkflow(run.workflow, { forkRun: id })
      : await ctx.api.controlRun(id, action, run.status);
    if (ctx.signal?.aborted) return;
    if (!result?.ok || (fork && !(result.data?.run > 0))) {
      reload = result?.status === 409;
      throw new Error(result?.data?.reason || result?.data?.error || result?.error || tr('操作失败'));
    }
    if (fork) {
      ctx.go('wf/' + encodeURIComponent(run.workflow) + '/r/' + Number(result.data.run));
      return;
    }
    reload = true;
    toast(esc(action === 'pause' ? tr('已暂停，已派发的任务仍可完成。') : tr('运行已恢复')), 'accent');
  } catch (error) {
    if (!ctx.signal?.aborted) toast(esc(label + ' · ' + error.message), 'error');
  } finally {
    pending.delete(id);
    disable(false);
    if (reload && !ctx.signal?.aborted) await refresh();
  }
}
