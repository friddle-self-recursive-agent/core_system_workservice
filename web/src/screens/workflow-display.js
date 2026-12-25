import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { createConfirmDialog, showDialog } from '../library/dialog.js';
import { runDisplayTitle } from './run-title.js';

export function displayButton(kind, id, compact = false) {
  const label = kind === 'run' ? tr('编辑运行名称和介绍') : tr('编辑工作流名称和介绍');
  return '<button type="button" data-nogo="1" data-' + kind + '-display="' + esc(String(id)) +
    '" class="btn btn-ghost sm wf-display-btn" aria-label="' + esc(label) + '" title="' + esc(label) + '">' +
    (compact ? '<svg aria-hidden="true" width="15" height="15" viewBox="0 0 24 24" fill="none" stroke="currentColor" stroke-width="1.8" stroke-linejoin="round"><path d="M15 5l4 4M4 20l5-1L21 7a2 2 0 000-3l-1-1a2 2 0 00-3 0L5 15z"/></svg>' : esc(tr('编辑名称和介绍'))) + '</button>';
}

export function displayDescription(row) {
  return String(row.description ?? row.spec?.description ?? row.spec?.summary ?? row.spec?.purpose ?? '');
}

// Workflow identity is scope + name. Run identity is always its original number.
export async function editDisplay(ctx, row, kind, saved) {
  const run = kind === 'run';
  const scope = row.scope || row.primaryScope || 'global';
  const id = run ? '#' + row.run : scope + '/' + row.name;
  const title = run ? runDisplayTitle(row) : row.title || row.name;
  const dialog = createConfirmDialog({
    title: run ? tr('编辑运行名称和介绍') : tr('编辑工作流名称和介绍'),
    confirmText: tr('保存'),
    body: '<form class="wf-display-form"><div class="small faint mono">' + esc(id) + '</div>' +
      '<label>' + esc(tr('显示名称')) + '<input class="inp" required maxlength="80" name="title" value="' + esc(title) + '"></label>' +
      '<label>' + esc(tr('介绍')) + '<textarea class="inp" name="description" maxlength="500" rows="4">' +
      esc(displayDescription(row)) + '</textarea></label><div class="small faint">' +
      esc(run ? tr('运行编号和执行记录保持不变。') : tr('工作流标识、执行配置和版本保持不变。')) +
      '</div><div class="small" role="alert"></div></form>',
  });
  const form = dialog.querySelector('form');
  const submit = dialog.querySelector('[data-cc-modal-ok]');
  const cancel = dialog.querySelector('[data-cc-modal-cancel]');
  const error = dialog.querySelector('[role=alert]');
  const close = await showDialog(dialog, {initialFocus: '[name=title]'});
  if (!close) return;
  cancel.onclick = close;
  submit.onclick = () => form.requestSubmit();
  form.onsubmit = async event => {
    event.preventDefault();
    if (submit.disabled || ctx.signal?.aborted) return;
    const title = form.elements.namedItem('title').value.trim();
    const description = form.elements.namedItem('description').value.trim();
    if (!title || Array.from(title).length > 80 || Array.from(description).length > 500) {
      error.textContent = tr('请输入名称（最多 80 字）和介绍（最多 500 字）');
      return;
    }
    submit.disabled = cancel.disabled = true;
    error.textContent = '';
    try {
      const response = run ? await ctx.api.workflowRunRename(row.run, title, description) :
        await ctx.api.saveWorkflowDisplay(row.name, {scope, title, description, revision:row.displayRevision || 0});
      if (!response?.ok) throw new Error(response?.error || tr('保存失败'));
      close();
      if (!ctx.signal?.aborted) saved({title, description, ...(run ? {titleSource:'manual'} : {displayRevision:response.data.revision})});
    } catch (err) {
      error.textContent = err.message || tr('保存失败');
    } finally {
      submit.disabled = cancel.disabled = false;
    }
  };
}
