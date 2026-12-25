import yaml from 'js-yaml';
import { effectiveHtml } from './session-policy.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { renderMarkdown, splitFrontmatter } from '../render/md.js';
import { createDialog, showDialog } from '../library/dialog.js';

const modeLabels = new Map([
  ['talk', '问答'], ['direct', '直接交互'], ['task', '任务委派'],
  ['doc-edit', '文档编辑'], ['install', '安装引导'], ['guide', '首启引导'],
]);

export function chatModeDesignButtonHtml() {
  return '<button type="button" class="btn btn-ghost sm" data-cc-mode-design aria-haspopup="dialog">' + esc(tr('模式设计')) + '</button>';
}

function modeDetailHtml(route, mode, body, guide) {
  const fixed = route.fixed === mode.name;
  const state = !mode.enabled ? '已禁用' : fixed ? '固定模式' : route.fixed ? '当前会话不可选' : '可用';
  const spec = {
    mode: mode.name,
    enable: mode.enabled,
    route: fixed ? 'fixed' : 'prompt',
    capabilities: mode.capabilities || {},
    designRef: mode.designRef,
    workflows: mode.workflows || [],
    tools: mode.tools || [],
    refRules: mode.refRules || [],
    refDocs: mode.refDocs || [],
    prompt: mode.prompt || '',
  };
  if (mode.title) spec.title = mode.title;
  const scheme = guide?.scheme || yaml.dump({ apiVersion: 'core/v1', kind: 'ChatMode', spec });
  const document = guide?.document ? splitFrontmatter(guide.document).body : body;
  const rules = guide?.rules ? '<h3>' + esc(tr('引导规则')) + '</h3><div class="chat-md">' +
    renderMarkdown(splitFrontmatter(guide.rules).body) + '</div>' : '';
  return '<p class="small faint">' + esc(mode.name) + (mode.enabled !== undefined ? ' · ' + esc(tr(state)) : '') +
    (mode.level ? ' · ' + esc(tr('模板要求')) + ' <code>' + esc(mode.level) + '</code>' : '') + '</p>' +
    (mode.ref?.startsWith('ChatMode/global/') || guide ? '<a class="lk" href="#/builtins?ref=' +
      encodeURIComponent(guide ? 'Scheme/builtin/project-guide' : mode.ref) + '">' + esc(tr('查看版本与还原')) + '</a>' : '') +
    '<h3>' + esc(tr(guide ? '引导 Scheme' : '生效 Scheme')) + '</h3><pre class="md-pre"><code>' + esc(scheme) + '</code></pre>' +
    '<h3>' + esc(tr('设计文档')) + '</h3><div class="chat-md">' +
    (document ? renderMarkdown(document) : '<p class="small faint">' + esc(tr('此模式暂无可读的设计文档。')) + '</p>') + '</div>' + rules;
}

function renderModes(panel, { chatMode: route, policy, designDocs, designErrors, guideDesign }, initialMode) {
  const modes = guideDesign?.scheme && !route.modes.some((mode) => mode.name === 'guide')
    ? [...route.modes, { name: 'guide' }] : route.modes;
  if (!modes.length) {
    panel.textContent = tr('这个会话没有配置对话模式。');
    return;
  }
  panel.innerHTML = effectiveHtml(policy) + '<p class="small faint">' + esc(tr('作用域')) + ' <code>' + esc(route.scope) + '</code></p>' +
    '<div class="chat-mode-tabs" role="group" aria-label="' + esc(tr('查看模式')) + '">' + modes.map((mode, i) =>
      '<button type="button" class="btn btn-secondary sm" data-chat-design-mode="' + i + '" aria-pressed="false">' +
      esc(mode.title || tr(modeLabels.get(mode.name) || mode.name)) + '</button>').join('') + '</div>' +
    '<div class="chat-mode-detail"></div>';
  const buttons = [...panel.querySelectorAll('[data-chat-design-mode]')];
  const detail = panel.querySelector('.chat-mode-detail');
  const select = (index) => {
    const mode = modes[index];
    buttons.forEach((button, i) => button.setAttribute('aria-pressed', String(i === index)));
    const body = Object.hasOwn(designDocs || {}, mode.name) ? designDocs[mode.name] : '';
    detail.innerHTML = modeDetailHtml(route, mode, body, mode.name === 'guide' ? guideDesign : null);
    if (designErrors?.[mode.name]) {
      const warning = document.createElement('p');
      warning.setAttribute('role', 'alert');
      warning.textContent = designErrors[mode.name];
      detail.append(warning);
    }
  };
  buttons.forEach((button, i) => button.addEventListener('click', () => select(i)));
  select(Math.max(0, modes.findIndex((mode) => mode.name === (initialMode || route.fixed))));
}

export async function openChatModeDesign(ctx, trigger, { sessionId, initialMode } = {}) {
  if (ctx.signal?.aborted) return;
  const panel = document.createElement('div');
  const status = document.createElement('p');
  status.setAttribute('role', 'status');
  panel.append(status);
  const dialog = createDialog({
    title: tr('模式设计'),
    wide: true,
    headerActions: '<button type="button" class="btn btn-ghost sm" data-chat-design-close>' + esc(tr('关闭')) + '</button>',
  });
  dialog.querySelector('.modal-body').replaceChildren(panel);
  const closeButton = dialog.querySelector('[data-chat-design-close]');
  const controller = new AbortController();
  const close = await showDialog(dialog, {
    initialFocus: '[data-chat-design-close]',
    onClose: () => {
      controller.abort();
      ctx.signal?.removeEventListener('abort', close);
      if (trigger?.isConnected) trigger.focus();
    },
  });
  if (!close) return;
  closeButton.addEventListener('click', close);
  if (ctx.signal?.aborted) {
    close();
    return;
  }
  ctx.signal?.addEventListener('abort', close, { once: true });

  const load = async () => {
    status.textContent = tr('正在读取模式配置…');
    panel.replaceChildren(status);
    let response;
    const path = sessionId ? 'v1/sessions/' + encodeURIComponent(sessionId) + '/chat-mode?view=design' : 'v1/chat/modes/design';
    try {
      response = await ctx.api?.request(path, { signal: controller.signal });
    } catch { /* Show retry below. */ }
    if (!panel.isConnected) return;
    if (response?.ok && Array.isArray(response.data?.chatMode?.modes)) {
      renderModes(panel, response.data, initialMode);
      return;
    }
    status.textContent = tr('暂时无法读取会话模式。') + (response?.data?.error ? ' ' + response.data.error : '');
    const retry = document.createElement('button');
    retry.className = 'btn btn-secondary sm';
    retry.type = 'button';
    retry.textContent = tr('重试');
    retry.addEventListener('click', () => { closeButton.focus(); void load(); });
    panel.append(retry);
  };
  await load();
}
