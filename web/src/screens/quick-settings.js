import { actionBar, btn } from '../ui/kit.js';
import { configuredModels, modelPicker, profileList } from './model-discovery.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listRoute } from '../core/paged-list.js';
import { objRoute } from '../render/chips.js';
import { dumpYaml } from '../render/md.js';
import { parseScheme } from './editor-detail.js';
import { settingsDirectory } from './settings-directory.js';
import { readSettingsObjects } from './settings-objects.js';
import { filterSearch } from '../render/list-filters.js';
import { icon } from '../library/icons.js';
import { showSettingsScheme } from './settings-scheme-view.js';

async function modelProviders(api, signal) {
  const catalog = await api.listObjects('Provider', 'global', 'model-services');
  if (!catalog?.ok) throw new Error('provider catalogue');
  const reads = await readSettingsObjects(catalog.data?.objects || [], signal, async ({ name, scope, modelService }) => {
    if (modelService === false) return { name, scope, spec: {}, model: false };
    const response = await api.object('Provider', scope, name, { editor: true, signal });
    const spec = response?.ok ? parseScheme(response.data.content)?.spec : null;
    if (!spec) throw new Error('read');
    // Older consoles lack the capability flag. Keep declared models available.
    const model = modelService ?? (isChatModel(spec) ||
      (['cli','generic',undefined].includes(spec.kind || spec.type) && !!spec.connector && configuredModels(spec.config || {}).length > 0));
    return { name, scope, response, spec, model };
  });
  const services = reads.flatMap(read => read.value ? [read.value] : []);
  return {
    services, providers: services.filter(row => row.model),
    partial: reads.some(read => read.failed),
  };
}

function options(rows, selected) {
  return rows.map(({ value, label }) => '<option value="' + esc(value) + '"' +
    (value === selected ? ' selected' : '') + '>' + esc(label) + '</option>').join('');
}

const t = key => esc(tr(key));
const providerRef = row => 'Provider/' + (row.scope || 'global') + '/' + row.name;
const isChatModel = spec => ['llm', 'openai'].includes(spec.kind || spec.type);

function providerSelect(providers, chat, saved) {
  const choices = providers.filter(row => !chat || isChatModel(row.spec))
    .map(row => ({ value: row.name === saved ? saved : providerRef(row),
      label: row.name }));
  // Existing aliases, short names and references outside the catalogue are valid declarations.
  if (saved && !choices.some(choice => choice.value === saved)) choices.unshift({ value: saved, label: saved });
  return '<select class="inp" ' + (chat ? 'data-quick-chat' : 'data-quick-value') + '>' +
    options([{ value: '', label: tr(chat ? '自动选择' : '未指定服务') }, ...choices]) + '</select>';
}

function factsHtml(spec, models) {
  const facts = models ? [
    ['服务类型', spec.kind || spec.type], ['连接器', spec.connector], ['授权方式', spec.auth?.scheme],
  ] : [
    ['运行时', spec.runtime], ['权限模式', spec.permission?.mode], ['授权级别', spec.permission?.authLevel],
    ['角色', spec.roles], ['执行机', spec.remote?.provider], ['代理服务', spec.proxyProvider],
    ['模型池', spec.selections?.filter(item => item.purpose === 'model').map(item => item.pool)],
    ['全局规则', spec.globalRuleRefs], ['连接操作', spec.connectorOps?.map(item => item.as || item.ops)],
  ];
  const items = facts.filter(([, value]) => value != null && String(value) !== '');
  if (!items.length) return '';
  return '<section class="settings-facts"><h3>' + t(models ? '服务信息' : '运行与权限') + '</h3><dl>' +
    items.map(([label, value]) => '<div><dt>' + t(label) + '</dt><dd>' +
      (label === '模型池' ? value.map(pool => '<a href="#/system/pools?object=' + esc(encodeURIComponent(pool.replace(/^Pool\//, ''))) + '">' + esc(pool) + '</a>').join('、') :
        esc(Array.isArray(value) ? value.join('、') : value)) + '</dd></div>').join('') + '</dl></section>';
}

function agentFields(providers, baseline) {
  return '<div class="settings-bindings">' + [false, true].map(chat =>
    '<div><label class="settings-field">' + t(chat ? '对话模型服务' : '默认模型服务') +
    providerSelect(providers, chat, chat ? baseline.chat : baseline.main) + '</label>' +
    '<div class="settings-model-hint" ' + (chat ? 'data-chat-hint' : 'data-default-hint') + '></div></div>').join('') + '</div>';
}

function providerHint(services, value, chat) {
  if (!value) return t(chat ? '按会话规则自动选择 HTTP 模型服务。' : '未指定默认模型服务');
  const row = services.find(p => value === p.name || value === providerRef(p));
  if (!row) return value.startsWith('Alias/') ? '<a href="#/system/aliases?q=' + esc(encodeURIComponent(value)) + '">' + t('查看别名指向') + '</a>' : t('当前目录中未找到此服务');
  const type = row.spec.kind || row.spec.type || row.spec.connector;
  if (!row.model || (chat && !isChatModel(row.spec))) {
    const ref = objRoute('Provider', row.scope || 'global', row.name);
    return '<a href="#/' + esc(ref) + '">' + esc(type || row.name) + '</a> · ' + t('该引用不在可选模型服务中');
  }
  const href = listRoute('system/models', { object: (row.scope || 'global') + '/' + row.name });
  return icon('system/models') + '<a href="#/' + esc(href) + '">' +
    esc(row.spec.config?.defaultModel || tr('未设置默认模型')) + '</a>' + (type ? ' · ' + esc(type) : '');
}

function serviceList(providers) {
  if (!providers.length) return '<p class="settings-help">' + t('暂无模型 Provider') + '</p>';
  const action = (index, chat) => btn(chat ? '对话' : '默认', {
    attrs:'data-pick-service="' + index + '" data-binding="' + (chat ? 'chat' : 'main') + '" aria-pressed="false"',
  });
  return '<section class="settings-services"><header><h3>' + t('可选模型服务') + ' · ' + providers.length + '</h3>' +
    filterSearch({ label: tr('搜索服务或模型'), attrs: 'data-service-search' }) + '</header><ul>' +
    providers.map((row, i) => {
      const { spec } = row;
      const models = configuredModels(spec.config || {});
      const type = [...new Set([spec.kind || spec.type, spec.connector?.split('/').pop()].filter(Boolean))].join(' · ');
      const more = models.filter(name => name !== spec.config?.defaultModel);
      const href = listRoute('system/models', { object: (row.scope || 'global') + '/' + row.name });
      return '<li data-service-row><div><a href="#/' + esc(href) + '">' + esc(row.name) + '</a><small>' +
        esc(type) + '</small></div><div><span class="mono">' + esc(spec.config?.defaultModel || tr('未设置默认模型')) + '</span>' +
        (more.length ? '<details><summary>' + t('其他模型') + ' · ' + more.length + '</summary>' + esc(more.join('、')) + '</details>' : '') +
        '</div><div role="group" aria-label="' + esc(row.name) + '">' + action(i, false) +
        (isChatModel(spec) ? action(i, true) : '') + '</div></li>';
    }).join('') + '</ul><p data-service-empty hidden>' + t('没有匹配的对象') + '</p></section>';
}

function bindServices(root, providers, main, chat, update) {
  const search = root.querySelector('[data-service-search]');
  if (!search) return () => {};
  const list = Array.from(root.querySelectorAll('[data-service-row]'));
  search.oninput = () => {
    const q = search.value.trim().toLowerCase();
    list.forEach(item => { item.hidden = !item.textContent.toLowerCase().includes(q); });
    root.querySelector('[data-service-empty]').hidden = list.some(item => !item.hidden);
  };
  // Enter in the local filter must never submit a pending Agent edit.
  search.onkeydown = event => { if (event.key === 'Enter') event.preventDefault(); };
  const actions = Array.from(root.querySelectorAll('[data-pick-service]'), button => {
    const field = button.dataset.binding === 'chat' ? chat : main;
    const row = providers[Number(button.dataset.pickService)];
    const value = [...field.options].some(o => o.value === row.name) ? row.name : providerRef(row);
    button.onclick = () => { field.value = value; update(); };
    return () => {
      button.disabled = field.disabled;
      button.setAttribute('aria-pressed', String(field.value === value));
    };
  });
  return () => actions.forEach(sync => sync());
}

export async function mountQuickSettings(host, ctx, section, writable) {
  const models = section === 'models';
  const kind = models ? 'Provider' : 'Agent';
  const current = () => host.isConnected && !ctx.signal?.aborted;
  const retry = (target, message, action) => {
    target.innerHTML = '<div class="settings-empty" role="status">' + t(message) +
      '<button class="btn btn-secondary sm" type="button">' + t('重新读取') + '</button></div>';
    target.querySelector('button').onclick = action;
  };
  const reload = () => void mountQuickSettings(host, ctx, section, writable);
  host.innerHTML = '<p class="workspace-document small faint" role="status">' + t('读取中…') + '</p>';
  try {
    const [{ providers, services = [], partial }, agents, catalog] = await Promise.all([
      modelProviders(ctx.api, ctx.signal).catch(() => ({ providers: [], partial: true })),
      !models && ctx.api.request('v1/objects/Agent?scope=', { signal: ctx.signal }),
      models && writable && ctx.api.modelProfiles?.().catch(() => null),
    ]);
    if (!current()) return;
    const profiles = profileList(catalog?.data?.profiles);
    const rows = models ? providers : (agents?.data?.objects || []);
    if ((!models && !agents?.ok) || (models && partial && !rows.length)) return retry(host, '设置暂不可读', reload);
    if (!rows.length) {
      host.innerHTML = '<div class="settings-empty">' + icon(models ? 'system/models' : 'agent-design') +
        t(models ? '暂无模型 Provider' : '暂无 Agent') + '<a class="btn btn-secondary sm" href="#/obj/' + kind + '">' +
        t('打开对象工作台') + '</a></div>' + profiles;
      return;
    }
    const directory = settingsDirectory(host, section, rows, paint);
    const config = directory.panel;
    if (profiles) host.insertAdjacentHTML('beforeend', profiles);
    if (partial) host.insertAdjacentHTML('afterbegin', '<p class="settings-warning" role="status">' +
      t('部分模型服务读取失败，已保留当前引用。') + '</p>');
    const drafts = new Map();
    let revision = 0;
    async function paint(index) {
      const selection = ++revision;
      const row = rows[index];
      const valid = () => current() && revision === selection;
      config.textContent = tr('读取中…');
      try {
        const draft = drafts.get(row);
        // Keep the original document and revision together while switching between drafts.
        const read = draft?.read || row.response || await ctx.api.object(kind, row.scope, row.name, { editor: true, signal: ctx.signal });
        if (!valid()) return;
        const doc = read?.ok && parseScheme(read.data.content);
        if (!doc) throw new Error('read');
        const spec = doc.spec || {};
        const canSave = writable && read.data.editable !== false;
        const identity = objRoute(kind, row.scope, row.name);
        const ref = [kind, row.scope || 'global', row.name].join('/');
        const route = listRoute(identity, { from: 'system/' + section });
        const baseline = {
          main: String((models ? spec.config?.defaultModel : spec.defaultProvider) ?? ''),
          chat: String(spec.chatProvider ?? ''),
          compact: String(spec.contextCompactTokens ?? ''),
        };
        const initial = draft?.values || baseline;
        const help = models ? '未在任务或会话中指定模型时，使用这个模型名。' : '对话服务仅用于会话，工作流仍按执行配置选择模型。';
        const modelField = () => '<label class="settings-field">' + t('默认模型') +
          '<input class="inp" required data-quick-value list="settings-model-options" value="' + esc(initial.main) + '">' +
          '<datalist id="settings-model-options">' + options(configuredModels(spec.config).map(model => ({ value: model, label: model }))) +
          '</datalist></label><p class="settings-help">' + t(help) + '</p><div data-model-discovery></div>';
        const pool = !models && spec.selections?.some(item => item.purpose === 'model');
        config.innerHTML = '<div class="settings-object-heading"><div class="settings-identity"><span>' +
          icon(models ? 'system/models' : 'agent-design') + '</span><div><h2>' + esc(row.name) +
          '</h2><code class="settings-ref small faint">' + esc(ref) + '</code></div></div>' +
          actionBar('model-actions', [
            { label:'查看 Scheme', attrs:'data-settings-scheme' },
            { label:canSave ? '编辑完整配置' : '查看完整配置', route:canSave ? listRoute(identity + '/edit', { from: 'system/' + section }) : route },
          ]) + '</div>' +
          '<form data-quick-form><section class="settings-model-section"><h3>' + t(models ? '模型选择' : '模型服务') + '</h3>' +
          (models ? modelField() : agentFields(providers, baseline) +
            '<p class="settings-help">' + t(pool ? '已配置模型池，使用模型池的工作节点按选择器分配服务。' : help) + '</p>' +
            '<label class="settings-field">' + t('上下文压缩阈值（token）') +
            '<input class="inp" type="number" min="1" step="1" placeholder="800000" data-quick-compact value="' + esc(initial.compact) + '"></label>' +
            '<p class="settings-help">' + t('支持压缩的工作流执行器默认在 800,000 token 时压缩上下文。单次输出上限独立设置。') + '</p>') +
          '</section>' + (models ? '' : serviceList(providers)) + factsHtml(spec, models) +
          '<div class="settings-actions"><span class="small faint" data-quick-note role="status"></span>' +
          (canSave ? actionBar('model-save', [
            { label:'撤销修改', variant:'ghost', attrs:'data-quick-reset' },
            { label:'预览变更', attrs:'data-settings-preview disabled' },
            { label:'保存', type:'submit', variant:'primary', attrs:'data-quick-save disabled' },
          ]) : '') +
          '</div></form>';
        const find = selector => config.querySelector(selector);
        const main = find('[data-quick-value]'), chat = find('[data-quick-chat]');
        const compact = find('[data-quick-compact]');
        if (chat) { main.value = initial.main; chat.value = initial.chat; }
        const save = find('[data-quick-save]'), reset = find('[data-quick-reset]'), preview = find('[data-settings-preview]');
        const note = find('[data-quick-note]');
        let editing = false;
        const values = () => ({ main: main.value.trim(), chat: chat?.value || '', compact: compact?.value || '' });
        const fields = next => models ? [
          { path: 'spec.config.defaultModel', label: '默认模型', value: baseline.main, next: next?.main },
        ] : [
          { path: 'spec.defaultProvider', label: '默认模型服务', value: baseline.main || undefined, next: next?.main || undefined },
          { path: 'spec.chatProvider', label: '对话模型服务', value: baseline.chat || undefined, next: next?.chat || undefined },
          { path: 'spec.contextCompactTokens', label: '上下文压缩阈值（token）', value: baseline.compact || undefined, next: next?.compact || undefined },
        ];
        const projection = v => ({ spec: models ? { config: { defaultModel: v.main } } :
          { defaultProvider: v.main || undefined, chatProvider: v.chat || undefined, contextCompactTokens: v.compact ? Number(v.compact) : undefined } });
        find('[data-settings-scheme]').onclick = () => void showSettingsScheme({
          title: models ? '模型服务 Scheme' : 'Agent Scheme', ref, description: tr(help),
          fields: [...fields(), ...(models ? [
            { path: 'spec.config', label: tr('支持的参数'), value: find('[data-model-discovery]')?.dataset.parameters },
            { path: 'spec.config.models', label: tr('可选模型'), value: Array.from(config.querySelectorAll('datalist option'), o => o.value) },
            { path: 'spec.connector', label: tr('连接器'), value: spec.connector },
            { path: 'spec.auth.scheme', label: tr('授权方式'), value: spec.auth?.scheme },
          ] : [])],
          document: projection(baseline), route, editable: canSave,
        });
        if (models) void modelPicker(config, ctx.api, row, valid, canSave);
        const update = () => {
          const next = values();
          const changed = fields(next).filter(f => f.value !== f.next).length;
          main.disabled = !canSave || editing;
          if (chat) {
            chat.disabled = compact.disabled = !canSave || editing;
            syncServices();
            find('[data-default-hint]').innerHTML = providerHint(services, next.main, false);
            find('[data-chat-hint]').innerHTML = providerHint(services, next.chat, true);
          }
          if (!save) { note.textContent = tr('只读'); return; }
          if (changed) drafts.set(row, { read, values: next });
          else drafts.delete(row);
          host.toggleAttribute('data-settings-dirty', drafts.size > 0);
          directory.dirty(!!changed);
          reset.hidden = !changed;
          reset.disabled = editing;
          const invalid = compact && (!compact.validity.valid || (next.compact && !Number.isSafeInteger(Number(next.compact))));
          save.disabled = preview.disabled = editing || !changed || !!invalid || (models && !next.main);
          if (invalid) { note.textContent = tr('请输入正整数或留空使用默认值'); return; }
          note.textContent = editing ? tr('保存中…') : changed ? changed + ' ' + tr('项修改未保存') :
            tr('版本号') + ' ' + (read.data.resourceVersion ?? '—');
        };
        const syncServices = bindServices(config, providers, main, chat, update);
        update();
        if (!save) return;
        main.addEventListener('input', update);
        chat?.addEventListener('input', update);
        compact?.addEventListener('input', update);
        reset.onclick = () => {
          main.value = baseline.main;
          if (chat) chat.value = baseline.chat;
          if (compact) compact.value = baseline.compact;
          update();
        };
        preview.onclick = () => {
          const next = values();
          void showSettingsScheme({ ref, compare: true, description: tr(help), fields: fields(next), document: projection(next) });
        };
        find('form').onsubmit = async event => {
          event.preventDefault();
          if (save.disabled || !main.reportValidity()) return;
          const next = values();
          const updated = { ...doc.spec };
          if (models) updated.config = { ...doc.spec?.config, defaultModel: next.main };
          else {
            if (next.compact !== baseline.compact) {
              if (next.compact) updated.contextCompactTokens = Number(next.compact);
              else delete updated.contextCompactTokens;
            }
            for (const [key, prop] of [['main', 'defaultProvider'], ['chat', 'chatProvider']]) {
              if (next[key] === baseline[key]) continue;
              if (next[key]) updated[prop] = next[key];
              else delete updated[prop];
            }
          }
          const content = dumpYaml({ ...doc, spec: updated });
          if (!content) { note.textContent = tr('保存失败'); return; }
          editing = true;
          directory.lock(true);
          update();
          let message = tr('保存失败');
          try {
            const response = await ctx.api.apply({ kind, scope: row.scope, name: row.name, resourceVersion: read.data.resourceVersion,
              content, fieldManager: 'console:quick-settings', reasonRef: 'settings:' + section });
            if (!valid()) return;
            if (response?.ok) {
              if (models) main.value = next.main;
              Object.assign(baseline, next);
              doc.spec = updated;
              read.data = { ...read.data, resourceVersion: response.data.rv, content };
              if (models) row.spec = updated;
              message = tr('Scheme 已保存');
            } else if (response?.status === 409) message = tr('版本已变化，请刷新后再保存');
          } catch { /* keep the draft and the original revision */ }
          finally {
            editing = false;
            if (valid()) {
              directory.lock(false);
              update();
              note.textContent = message;
            }
          }
        };
      } catch {
        if (valid()) retry(config, 'Scheme 暂不可读', () => void paint(index));
      }
    }
    await directory.start();
  } catch {
    if (current()) retry(host, '设置暂不可读', reload);
  }
}
