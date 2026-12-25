import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

export const modelReasons = {
  disabled: '模型服务或连接器已停用',
  'quota-exhausted': '账户额度已耗尽',
  'rate-limited': '请求被限流，稍后重试',
  'context-limit': '上下文超限',
  'output-limit': '单次输出超限',
  'missing-credential': '缺少有效的模型凭据',
  'authorization-required': '服务拒绝授权，请检查账号',
  'invalid-endpoint': '请配置有效的 HTTPS API 地址',
  'missing-binding': '请检查连接器和账号绑定',
  'model-gateway': '模型网关不可达',
  'model-timeout': '获取模型列表超时',
  'no-models': '未返回可用的模型名称',
  'model-invalid-response': '无法识别模型列表',
  'call-failed': '连接器执行失败，请检查执行机和运行镜像',
  unsupported: '此连接器尚未提供模型列表',
};

export function discoveryText(m) {
  const report = m?.discovery;
  if (report?.reason === 'catalogue-ready') {
    return tr('已读取模型目录') + ' · ' + report.models.length + ' ' + tr('个模型') + ' · ' + tr('额度未知');
  }
  return tr(modelReasons[report?.reason || m?.state] || '尚未读取模型目录');
}

export function profileList(profiles) {
  if (!profiles?.length) return '';
  return '<details class="settings-notes"><summary>' + esc(tr('模型连接器和安装方式')) + '</summary><dl>' +
    profiles.map(p => '<div><dt>' + esc(p.title) + '</dt><dd>' +
      esc(tr(p.builtin ? '内置' : p.installed ? '已登记' : '按需安装')) + ' · ' + esc(p.auth) +
      (!p.installed ? ' <code>corectl model-bootstrap ' + esc(p.id) + ' --execute</code>' : '') +
      '</dd></div>').join('') + '</dl></details>';
}

export function configuredModels(cfg = {}) {
  return [...new Set([cfg.defaultModel, ...Object.values(cfg.models || {}), ...Object.values(cfg.modelTiers || {})]
    .filter(m => typeof m === 'string' && m))];
}

// Only the selected Provider is queried. Stale responses cannot change another
// Provider's choices, the user's draft or the resourceVersion used for Apply.
export function modelPicker(root, api, row, current, writable) {
  const host = root.querySelector('[data-model-discovery]');
  const field = root.querySelector('[data-quick-value]');
  const list = root.querySelector('datalist');
  if (!host || !field || !list) return;
  let pending = false;
  const refresh = async () => {
    if (pending || !current()) return;
    pending = true;
    const rv = row.response.data.resourceVersion;
    const declared = configuredModels(row.spec.config);
    const render = (models, message, busy = false) => {
      const options = models.map(m => '<option value="' + esc(m) + '">' + esc(m) + '</option>').join('');
      list.innerHTML = options;
      host.innerHTML = '<div class="row">' +
        (options ? '<select class="inp w-auto mw-100" data-model-pick aria-label="' + esc(tr('可选模型')) + '"' +
          (writable ? '' : ' disabled') + '><option value="">' + esc(tr('从列表选择')) + '</option>' + options + '</select>' : '') +
        (writable && api.providerHealth ? '<button type="button" class="btn btn-secondary sm" data-model-refresh' +
          (busy ? ' disabled' : '') + '>' + esc(tr('刷新模型')) + '</button>' : '') +
        '</div><p role="status" class="small faint">' + esc(message) + '</p>';
      host.querySelector('[data-model-refresh]')?.addEventListener('click', refresh);
      host.querySelector('[data-model-pick]')?.addEventListener('change', e => {
        if (!e.target.value || field.disabled) return;
        field.value = e.target.value;
        field.dispatchEvent(new field.ownerDocument.defaultView.Event('input', { bubbles: true }));
      });
    };
    const fallback = tr('仅显示已配置的模型');
    try {
      if (!writable || !api.providerHealth || !rv) return render(declared, fallback);
      render(declared, tr('正在检查模型目录…'), true);
      const res = await api.providerHealth(row.scope, row.name, { action: 'models', revision: rv });
      if (!current()) return;
      if (rv !== row.response.data.resourceVersion) return render(configuredModels(row.spec.config), tr('配置已变化，请刷新模型'));
      const m = res?.ok && res.data.revision === rv && res.data.modelOptions;
      if (!m) return render(declared, (res?.error || tr('无法读取模型目录')) + ' · ' + fallback);
      const found = m.discovery?.models || [];
      if (Array.isArray(m.parameters)) host.dataset.parameters = m.parameters.join(', ');
      const observed = res.data.observation?.reason;
      const previous = ['rate-limited','quota-exhausted','authorization-required'].includes(observed)
        ? ' · ' + tr('最近调用') + ' · ' + tr(modelReasons[observed]) : '';
      render(found.length ? found : declared, (m.profile || '') + ' · ' + discoveryText(m) + previous +
        (!found.length ? ' · ' + fallback : '') + (m.install ? ' · ' + m.install : ''));
    } catch {
      if (current()) render(declared, fallback);
    } finally { pending = false; }
  };
  return refresh();
}
