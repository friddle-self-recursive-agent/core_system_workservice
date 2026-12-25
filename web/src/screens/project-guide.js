import { esc } from '../core/format.js';

const channels = {
  deepseek: ['DeepSeek', 'deepseek-flash'],
  openai: ['OpenAI', 'gpt-4.1-mini'],
  dashscope: ['阿里云百炼（北京）', 'qwen-plus'],
  'dashscope-intl': ['阿里云百炼（新加坡）', 'qwen-plus'],
  hunyuan: ['腾讯云 TokenHub', 'hy4-flash'],
  compatible: ['自定义 OpenAI 兼容渠道', ''],
};

const steps = new Map([
  ['channel', '选择模型渠道并输入 API Key。验证成功后将配置默认聊天模型。'],
  ['goal', '你想用 Fio 做什么？用 /goal 描述维护目标，并给项目一个标识。'],
  ['resources', '现有资源有哪些？可以填写 Git 地址，以及部署、账号和监控的概要。'],
  ['review', '我从 GitHub 的 Fio Market 找到了以下插件。勾选需要安装的项并提交。'],
  ['installing', '正在并行安装你选中的插件。'],
  ['install-error', '部分插件安装失败，可以重试失败项。'],
  ['ask', '工作流需要确认以下配置。可以上传本地仓库文档；未填写的可选资源会记为待配置。'],
  ['importing', '正在将项目目标、系统和资料写入对象库。'],
  ['import-error', '导入中断。可重新选择文件或补充 Git 凭据后重试。'],
  ['done', '项目和系统已导入。'],
]);

const input = (name, title, props = '') => `<label>${title}<input class="form-control" name="${name}" ${props}></label>`;
const textarea = (name, title, value = '', props = '') => `<label>${title}<textarea class="form-control" name="${name}" ${props}>${esc(value)}</textarea></label>`;
const form = (action, content, label) => `<form data-guide-action="${action}">${content}<button class="btn btn-primary" type="submit">${label}</button></form>`;
const systemOneForm = (s) => ['channel', 'goal', 'done'].includes(s.stage)
  ? `<details class="project-guide-systemone"><summary>${s.systemOneConfigured ? 'System One 已配置' : 'System One（可选）'}</summary>
      <p class="small faint">用于自动选择会话模式。可以跳过这项，继续项目引导。</p>
      ${form('configure-systemone', input('baseUrl', 'System One API 地址',
        'type="url" required placeholder="https://工作空间.地域.maas.aliyuncs.com/compatible-mode/v1/systemone"') +
        input('apiKey', 'System One API Key', 'type="password" autocomplete="off" required'), '验证并保存')}
    </details>`
  : '';
const linkObject = (ref) => '#/doc/' + ref.split('/').map(encodeURIComponent).join('/');
const pluginRows = (plugins, selectable) => (plugins || []).filter((p) => selectable || p.selected).map((p) =>
  `<div class="project-guide-plugin">${selectable ? `<input class="form-check-input" type="checkbox" name="plugin" value="${esc(p.name)}" ${p.recommended ? 'checked' : ''} aria-label="${esc(p.name)}">` : ''}
    <div><strong>${esc(p.name)}</strong> ${p.status ? `<span>${esc(({installed:'已安装',failed:'失败'})[p.status] || p.status)}</span>` : ''}
    <p>${esc(p.error || p.description || p.package)}</p></div></div>`).join('');

function controls(s) {
  switch (s.stage) {
    case 'channel':
      return form('configure', `<label>模型渠道<select class="form-select" name="channel">${Object.entries(channels).map(([id, v]) => `<option value="${id}">${v[0]}</option>`).join('')}</select></label>` +
        `<div data-guide-endpoint hidden>${input('baseUrl', 'HTTPS API 地址', 'type="url"')}</div>` +
        input('model', '模型', `value="${channels.deepseek[1]}" required`) +
        input('apiKey', 'API Key', 'type="password" autocomplete="off" required'), '验证并保存');
    case 'goal':
      return form('goal', textarea('text', '维护目标', '', 'placeholder="/goal 我想维护…" rows="3" required') +
        input('name', '项目标识', 'pattern="[a-z0-9][a-z0-9\x2d]{1,47}" maxlength="48" placeholder="picturebook-go" required'), '发送目标');
    case 'resources':
      return form('resources', input('repository', 'HTTPS Git 仓库地址', `type="url" value="${esc(s.repository || '')}"`) +
        textarea('text', '现有资源', s.resources, 'rows="4" placeholder="已有的环境、账号名称、监控和维护范围"'), '扫描 GitHub 并推荐插件');
    case 'review':
      return form('submit', pluginRows(s.plugins, true), '提交并安装');
    case 'installing':
      return pluginRows(s.plugins, false) + (s.busy ? '' : form('retry', '', '恢复安装'));
    case 'install-error':
      return pluginRows(s.plugins, false) + form('retry', '', '重试安装');
    case 'ask':
    case 'import-error':
      return form('answer', `<details ${s.asks?.length ? 'open' : ''}><summary>工作流 Ask</summary>${(s.asks || []).map((q) => {
        const attrs = q.value ? 'placeholder="已保存，可留空保留"' : 'placeholder="可选"';
        if (q.id === 'kubeconfig') return input('ask:' + q.id, esc(q.title), 'type="file" accept=".yaml,.yml,.json,.config"');
        return input('ask:' + q.id, esc(q.title), attrs + (q.secret ? ' type="password" autocomplete="off"' : ''));
      }).join('')}</details>` +
      input('documents', '从本地仓库选择文档', 'type="file" accept=".md,.markdown,.rst" multiple'), '提交 Ask 并导入项目');
    case 'done':
      return pluginRows(s.plugins, false) + '<ul>' + (s.refs || []).map((r) =>
        `<li><a href="${linkObject(r)}">${esc(r)}</a></li>`).join('') + '</ul>' +
        '<a class="btn btn-secondary" href="#/tasks">返回任务</a> ' + form('restart', '', '导入另一个项目');
    default:
      return '';
  }
}

export function render(el, ctx) {
  let timer;
  let current;
  function showError(text) {
    const error = el.querySelector('[data-guide-error]');
    if (error) { error.textContent = text; error.hidden = false; }
  }
  const active = () => el.isConnected && !!el.querySelector('[data-project-guide]');
  function draw(s) {
    current = s;
    el.innerHTML = `<section class="screen project-guide workspace-page" data-project-guide>
      <header class="screen-head"><h1>项目导入 · Chat</h1><a class="btn btn-secondary" href="#/tasks">任务</a></header>
      ${s.goal ? `<article class="card project-guide-user"><strong>你</strong><p>/goal ${esc(s.goal)}</p></article>` : ''}
      ${s.resources ? `<article class="card project-guide-user"><strong>现有资源</strong><p>${esc(s.resources)}</p></article>` : ''}
      <article class="card project-guide-message"><strong>Fio</strong>
      <p>${esc(steps.get(s.stage) || '')}</p>${s.plan ? `<p>${esc(s.plan)}</p>` : ''}
      ${s.run ? `<a href="#/wf/simple-shot/r/${encodeURIComponent(s.run)}">工作流 Run #${esc(s.run)}</a>` : ''}</article>
      <p data-guide-error role="alert" ${s.error ? '' : 'hidden'}>${esc(s.error || '')}</p>
      ${controls(s)}${systemOneForm(s)}</section>`;
    if (s.busy) {
      timer = setTimeout(load, 1200);
      return;
    }
    el.querySelector('[name=channel]')?.addEventListener('change', (ev) => {
      const root = ev.currentTarget.form;
      const id = ev.currentTarget.value;
      root.elements.model.value = channels[id][1];
      root.querySelector('[data-guide-endpoint]').hidden = id !== 'compatible';
      root.elements.baseUrl.required = id === 'compatible';
    });
    el.querySelectorAll('[data-guide-action]').forEach((form) => form.addEventListener('submit', submit));
  }

  async function load() {
    if (!active()) return;
    const res = await ctx.api.request('v1/chat/guide');
    if (!active()) return;
    if (res.ok) draw(res.data);
    else {
      showError(res.error || '引导暂时无法读取');
      if (current?.busy) timer = setTimeout(load, 2400);
    }
  }

  async function submit(ev) {
    ev.preventDefault();
    const target = ev.currentTarget;
    const values = new FormData(target);
    const action = target.dataset.guideAction;
    const body = { action, answers: {}, plugins: [], documents: [] };
    const button = target.querySelector('button[type=submit]');
    button.disabled = true;
    try {
      for (const [key, value] of values) {
        if (key === 'plugin') {
          body.plugins.push(value);
        } else if (key === 'documents') {
          if (value.size > 60 * 1024) throw new Error('每份文档最多 60 KiB');
          if (value.size > 0) body.documents.push({ path: value.name, body: await value.text() });
        } else if (key.startsWith('ask:')) {
          if (typeof value !== 'string' && value.size > 128 * 1024) throw new Error('kubeconfig 文件最多 128 KiB');
          body.answers[key.slice(4)] = typeof value === 'string' ? value : await value.text();
        } else {
          body[key] = value;
        }
      }
      const res = await ctx.api.request('v1/chat/guide', { method: 'POST', body, timeout: 110000 });
      if (!active()) return;
      if (res.ok) draw(res.data);
      else showError(res.error || '提交失败');
    } catch (err) {
      if (active()) showError(err.message);
    } finally {
      button.disabled = false;
    }
  }
  el.innerHTML = '<section class="screen project-guide workspace-page" data-project-guide><h1>项目导入 · Chat</h1><p data-guide-error role="alert" hidden></p><p>正在读取引导进度…</p></section>';
  void load();
  return () => clearTimeout(timer);
}
