import { configuredModels, modelPicker, profileList } from './model-discovery.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listRoute } from '../core/paged-list.js';
import { objRoute } from '../render/chips.js';
import { loadYaml } from '../render/md.js';
import { schemeApplyEdits } from './editor-detail.js';
import { schemeButton, schemePreviewButton, showSettingsScheme } from './settings-scheme-view.js';

async function modelProviders(api, signal) {
  const catalog = await api.listObjects('Provider', 'global');
  if (!catalog?.ok) throw new Error('provider catalogue');
  const reads = await Promise.allSettled((catalog.data?.objects || []).map(async ({ name, scope }) => {
    const response = await api.object('Provider', scope, name, { editor: true, signal });
    const spec = response?.ok ? loadYaml(response.data.content)?.spec : null;
    const model = ['llm', 'openai'].includes(spec?.kind || spec?.type) ||
      (['cli', 'generic', undefined].includes(spec?.kind || spec?.type) &&
       /^(?:ConnectorOps\/global\/)?(?:connectops-)?(?:agent-)?(?:opencode|codex|dsh|cursor|deepseek|glm|magpie)$/.test(spec?.connector));
    return model ? { name, scope, response, spec } : null;
  }));
  return reads.flatMap((read) => read.value ? [read.value] : []);
}

function options(rows, selected) {
  return rows.map(({ value, label }) => '<option value="' + esc(value) + '"' +
    (value === selected ? ' selected' : '') + '>' + esc(label) + '</option>').join('');
}

export async function mountQuickSettings(host, ctx, section, writable) {
  const models = section === 'models';
  const kind = models ? 'Provider' : 'Agent';
  const path = models ? 'spec.config.defaultModel' : 'spec.defaultProvider';
  const label = models ? '默认模型' : '默认模型服务';
  const help = models ? '未在任务或会话中指定模型时，使用这个模型名。' : '这个 Agent 默认从所选模型服务发起模型调用。';
  const current = () => host.isConnected && !ctx.signal?.aborted;
  const status = (message) => {
    host.innerHTML = '<p class="workspace-document small faint" role="status">' + esc(tr(message)) + '</p>';
  };
  status('读取中…');
  try {
    const [providers, agents, catalog] = await Promise.all([
      modelProviders(ctx.api, ctx.signal),
      !models && ctx.api.request('v1/objects/Agent?scope=', { signal: ctx.signal }),
      models && writable && ctx.api.modelProfiles?.().catch(() => null),
    ]);
    if (!current()) return;
    const profiles = profileList(catalog?.data?.profiles);
    const rows = models ? providers : (agents?.data?.objects || []);
    if (!models && !agents?.ok) {
      status('设置暂不可读');
      return;
    }
    if (!rows.length) {
      status(models ? '暂无模型 Provider' : '暂无 Agent');
      if (profiles) host.insertAdjacentHTML('beforeend', profiles);
      return;
    }
    const selector = models
      ? '<label class="settings-field">' + esc(tr('模型服务')) + '<select class="inp" data-quick-object>' +
        options(rows.map((row, index) => ({ value: String(index), label: row.name }))) + '</select></label>'
      : '<div class="settings-tabs settings-subtabs" role="tablist" aria-label="' + esc(tr('选择 Agent')) + '">' +
        rows.map((row, index) => '<button type="button" class="btn btn-chip sm" role="tab" id="settings-agent-' + index +
          '" aria-controls="settings-agent-config" title="' + esc(row.scope + '/' + row.name) + '">' + esc(row.name) + '</button>').join('') + '</div>';
    host.innerHTML = '<div class="settings-quick-selector' + (models ? ' settings-model-picker' : '') + '">' + selector +
      '</div><div class="settings-quick-config" id="settings-agent-config"' +
      (models ? '' : ' role="tabpanel"') + ' data-quick-config></div>' + profiles;
    const picker = host.querySelector('[data-quick-object]');
    const config = host.querySelector('[data-quick-config]');
    const tabs = Array.from(host.querySelectorAll('[role="tab"]'));
    let revision = 0;
    async function paint(index) {
      const selection = ++revision;
      const row = rows[index];
      tabs.forEach((tab, i) => {
        tab.classList.toggle('active', i === index);
        tab.setAttribute('aria-selected', String(i === index));
        tab.tabIndex = i === index ? 0 : -1;
      });
      if (!models) config.setAttribute('aria-labelledby', tabs[index].id);
      config.textContent = tr('读取中…');
      try {
        const read = row.response || await ctx.api.object(kind, row.scope, row.name, { editor: true, signal: ctx.signal });
        if (!current() || selection !== revision) return;
        if (!read?.ok) throw new Error('read');
        const spec = row.spec || loadYaml(read.data.content)?.spec || {};
        const initial = String(models ? (spec.config?.defaultModel ?? '') : (spec.defaultProvider ?? ''));
        const identity = objRoute(kind, row.scope, row.name);
        const candidates = providers.map((provider) => ({ value: 'Provider/' + provider.scope + '/' + provider.name, label: provider.name }));
        if (initial && !candidates.some((candidate) => candidate.value === initial)) candidates.unshift({ value: initial, label: initial });
        const allowedModels = configuredModels(spec.config);
        const control = models
          ? '<input class="inp" required data-quick-value list="settings-model-options" value="' + esc(initial) + '">' +
            '<datalist id="settings-model-options">' + options(allowedModels.map((model) => ({ value: model, label: model }))) + '</datalist>'
          : '<select class="inp" required data-quick-value>' + options([{ value: '', label: tr('选择模型服务') }, ...candidates], initial) + '</select>';
        const ref = [kind, row.scope || 'global', row.name].join('/');
        const canSave = writable && read.data.editable !== false;
        const providerFor = (value) => providers.find((p) => value === ['Provider', p.scope || 'global', p.name].join('/'));
        const usageNotes = (value) => ''; // R-UX-19：配置说明 tips 退役——usageNotes 保留占位（调用面不散改）
        const fieldProjection = (value) => ({ spec: models ? { config: { defaultModel: value } } : { defaultProvider: value } });
        config.innerHTML = '<div class="settings-object-heading"><div><h2>' + esc(row.name) +
          '</h2><code class="settings-ref small faint">' + esc(ref) + '</code></div>' + schemeButton() + '</div>' +
          '<form data-quick-form><label class="settings-field">' + esc(tr(label)) + control +
          '</label><p class="settings-help">' + esc(tr(help)) + '</p>' +
          (models ? '<div data-model-discovery></div>' : '') +
          (canSave ? '<div class="settings-actions"><span class="small faint" data-quick-note role="status"></span>' +
            schemePreviewButton() +
            '<button type="submit" class="btn btn-primary sm" data-quick-save disabled>' + esc(tr('保存')) + '</button></div>' : '') +
          '</form><div data-quick-usage>' + usageNotes(initial) + '</div>';
        const field = config.querySelector('[data-quick-value]');
        const save = config.querySelector('[data-quick-save]');
        const preview = config.querySelector('[data-settings-preview]');
        field.disabled = !canSave;
        let baseline = initial;
        config.querySelector('[data-settings-scheme]').addEventListener('click', () => void showSettingsScheme({
          title: models ? '模型服务 Scheme' : 'Agent Scheme', ref, description: tr(help),
          fields: [{ path, label, value: baseline || undefined }, ...(models ? [
            { path: 'spec.config', label: tr('支持的参数'), value: config.querySelector('[data-model-discovery]')?.dataset.parameters },
            { path: 'spec.config.models', label: tr('可选模型'), value: Array.from(config.querySelectorAll('datalist option'), o => o.value) },
            { path: 'spec.connector', label: tr('连接器'), value: spec.connector },
            { path: 'spec.auth.scheme', label: tr('授权方式'), value: spec.auth?.scheme },
          ] : [])],
          document: fieldProjection(baseline),
          route: listRoute(identity, { from: 'system/' + section }),
        }));
        if (models) void modelPicker(config, ctx.api, row, () => current() && selection === revision, canSave);
        if (!save) return;
        let editing = false;
        let currentDoc = read.data;
        const update = () => {
          const unchanged = !field.value.trim() || field.value.trim() === baseline;
          save.disabled = preview.disabled = editing || unchanged;
          field.disabled = editing;
        };
        field.addEventListener('input', update);
        preview.addEventListener('click', () => {
          if (preview.disabled || !field.reportValidity()) return;
          const next = field.value.trim();
          const chosenModel = !models && providerFor(next)?.spec?.config?.defaultModel;
          void showSettingsScheme({
            ref, compare: true,
            description: chosenModel ? tr('所选服务的默认模型为 ') + chosenModel : tr(help),
            fields: [{ path, label, value: baseline || undefined, next }], document: fieldProjection(next),
          });
        });
        config.querySelector('[data-quick-form]').addEventListener('submit', async (event) => {
          event.preventDefault();
          if (save.disabled) return;
          editing = true;
          update();
          const value = field.value.trim();
          const note = config.querySelector('[data-quick-note]');
          const text = schemeApplyEdits(currentDoc.content, { [path]: { value: JSON.stringify(value) } });
          try {
            const response = await ctx.api.apply({ kind, scope: row.scope, name: row.name, resourceVersion: currentDoc.resourceVersion,
              content: text, fieldManager: 'console:quick-settings', reasonRef: 'settings:' + section });
            if (!current() || selection !== revision) return;
            if (response?.ok) {
              baseline = value;
              currentDoc = { ...currentDoc, resourceVersion: response.data.rv, content: text };
              if (models) {
                row.response = { ...read, data: currentDoc };
                row.spec = loadYaml(text)?.spec;
              }
              const usage = config.querySelector('[data-quick-usage]');
              const det = usage.querySelector('details');
              const wasOpen = det ? det.open : false;
              usage.innerHTML = usageNotes(baseline);
              const det2 = usage.querySelector('details');
              if (det2) det2.open = wasOpen;
              note.textContent = tr('Scheme 已保存');
            } else {
              note.textContent = tr(response?.status === 409 ? '版本已变化，请刷新后再保存' : '保存失败');
            }
          } catch {
            note.textContent = tr('保存失败');
          } finally {
            editing = false;
            update();
          }
        });
      } catch {
        if (current() && selection === revision) config.textContent = tr('Scheme 暂不可读');
      }
    }
    picker?.addEventListener('change', () => void paint(Number(picker.value)));
    tabs.forEach((tab, index) => {
      tab.addEventListener('click', () => void paint(index));
      tab.addEventListener('keydown', (event) => {
        const next = { ArrowRight: (index + 1) % tabs.length, ArrowLeft: (index + tabs.length - 1) % tabs.length,
          Home: 0, End: tabs.length - 1 }[event.key];
        if (next == null) return;
        event.preventDefault();
        tabs[next].focus();
        void paint(next);
      });
    });
    await paint(0);
  } catch {
    if (current()) status('设置暂不可读');
  }
}
