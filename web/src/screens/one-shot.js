import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { createDialog, showDialog } from '../library/dialog.js';

const label = text => esc(tr(text));

export function requestHtml(request) {
  if (!request?.intent) return '';
  return `<details class="run-request"><summary>${label('意图和上下文')} · ${esc(request.system || 'global')}</summary>
    <p>${esc(request.intent)}</p>${request.context ? '<p>' + esc(request.context) + '</p>' : ''}
    <div class="small faint">${esc(request.workflowRef)} v${Number(request.workflowRevision)}
    ${request.policyRef ? ' · ' + esc(request.policyRef) + ' v' + Number(request.policyRevision) : ''}</div></details>`;
}

// Closing the editor never starts a run. A second confirmation is required
// when the operator switches from editing a request to rerunning the source.
export async function oneShotDialog(ctx, { source, system = '' } = {}) {
  const forkRun = Number(source?.run || 0);
  const dialog = createDialog({
    title: forkRun ? label('Fork 为一次性任务') + ' · #' + forkRun : label('一次性任务'),
    body: `<form class="one-shot-form" data-one-shot>
      <p class="small faint">${label('复用已审核的工作流。以下内容只用于本次运行。')}</p>
      <label>${label('系统')}<input class="inp" name="system" value="${esc(system)}" placeholder="global" ${forkRun ? 'readonly' : ''}></label>
      <div class="small" data-shot-route aria-live="polite"></div>
      <label>${label('意图')}<textarea name="intent" required class="inp" rows="3" placeholder="${label('要解决什么问题，交付什么结果？')}"></textarea></label>
      <label>${label('上下文')}<textarea name="context" class="inp" rows="5" placeholder="${label('补充文档引用、版本、验收条件和操作边界。请勿填写密钥。')}"></textarea></label>
      <div class="small" role="alert" data-shot-error></div>
    </form>`,
    footer: (source?.controls?.includes('fork') ? `<button type="button" class="btn btn-ghost me-auto" data-shot-original>${label('按原流程重新排队…')}</button>` : '') +
      `<button type="button" class="btn btn-ghost" data-shot-cancel>${label('取消')}</button>
       <button type="button" class="btn btn-primary" data-shot-submit disabled>${label('提交排队')}</button>`,
  });
  const form = dialog.querySelector('form');
  const fields = form.elements;
  const submit = dialog.querySelector('[data-shot-submit]');
  const routeLine = dialog.querySelector('[data-shot-route]');
  const error = dialog.querySelector('[data-shot-error]');
  let route, timer, seq = 0, busy = false, original = false;
  let resolve;
  const done = new Promise(finish => { resolve = finish; });
  const close = await showDialog(dialog, {
    initialFocus: '[name=intent]',
    onClose: () => { clearTimeout(timer); seq++; resolve(original); },
  });
  if (!close) return false;
  const requestKey = crypto.randomUUID?.() || Array.from(crypto.getRandomValues(new Uint32Array(4))).join('-');
  const preview = async () => {
    const generation = ++seq;
    route = null;
    submit.disabled = true;
    routeLine.textContent = tr('正在核对运行规则…');
    const res = await ctx.api.previewOneShot(fields.system.value.trim(), forkRun);
    if (ctx.signal?.aborted || generation !== seq || !dialog.isConnected) return;
    if (!res?.ok || !res.data?.route) {
      routeLine.textContent = res?.data?.error || res?.error || tr('一次性任务入口不可用');
      return;
    }
    route = res.data.route;
    if (forkRun) {
      fields.system.value = res.data.system || '';
      if (!fields.intent.value) fields.intent.value = res.data.intent || '';
      if (!fields.context.value) fields.context.value = res.data.context || '';
    }
    routeLine.textContent = route.workflowRef + ' · v' + route.workflowRevision;
    routeLine.title = route.policyRef + ' · v' + route.policyRevision;
    submit.disabled = false;
  };
  fields.system.addEventListener('input', () => {
    clearTimeout(timer);
    seq++;
    route = null;
    submit.disabled = true;
    routeLine.textContent = '';
    timer = setTimeout(preview, 250);
  });
  dialog.querySelector('[data-shot-cancel]').onclick = close;
  const same = dialog.querySelector('[data-shot-original]');
  if (same) same.onclick = () => { if (!busy) { original = true; close(); } };
  submit.onclick = () => form.requestSubmit();
  form.onsubmit = async event => {
    event.preventDefault();
    if (busy || !route || !fields.intent.value.trim() || ctx.signal?.aborted) return;
    const body = { requestKey, route, forkRun, system: fields.system.value.trim(),
      intent: fields.intent.value.trim(), context: fields.context.value.trim() };
    busy = submit.disabled = true;
    error.textContent = '';
    try {
      const res = await ctx.api.submitOneShot(body);
      if (!dialog.isConnected || ctx.signal?.aborted) return;
      if (res?.ok && res.data?.run > 0 && res.data?.workflow) {
        close();
        ctx.go('wf/' + encodeURIComponent(res.data.workflow) + '/r/' + Number(res.data.run));
        return;
      }
      error.textContent = res?.data?.error || res?.error || tr('操作失败');
      if (res?.status === 409) await preview();
    } finally {
      busy = false;
      submit.disabled = !route;
    }
  };
  void preview();
  return done;
}
