import { modelReasons, discoveryText } from './model-discovery.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

const reasons = {
  ...modelReasons,
  'manual-ok': '手动标记', 'manual-broken': '手动标记',
  'model-confirmed': '模型已返回本次测试的校验码',
  'model-gateway': '模型网关异常，请检查代理和上游连接',
  'model-timeout': '模型响应超时', 'model-invalid-response': '模型回执未通过校验',
  'authorization-required': '授权被拒绝，请重新登录',
  'call-failed': '连接器调用失败', 'call-succeeded': '最近一次调用成功',
  'missing-binding': '缺少有效的执行绑定', 'missing-credential': '缺少有效凭据',
  'probe-failed': '测试失败', 'binding-checked': '已检查绑定', disabled: '已停用',
  'ready': '已就绪', 'not-ready': '尚未就绪', 'ssh-reachable': 'SSH 可连接',
  'authorized-and-verified': '授权已验证', 'read-write-verified': '读写已验证',
};
const nameOf = ref => String(ref || '').split('/').pop();
const button = (action, text, buttonClass = 'btn-ghost', disabled = false) =>
  '<button type="button" class="btn sm ' + buttonClass + '" data-health-action="' + action + '"' +
  (disabled ? ' disabled' : '') + '>' + esc(tr(text)) + '</button>';

export function providerHealthHtml(data, selected = '') {
  const obs = data.observation || {};
  const missing = !obs.status || obs.reason === 'unchecked';
  const expired = obs.reason === 'expired';
  const ok = obs.status === 'ok';
  const label = missing ? tr('未检测') : expired ? tr('已过期') : ok ? 'OK' : 'Broken';
  const detail = missing ? '' : [
    reasons[obs.reason] && tr(reasons[obs.reason]), nameOf(obs.agent), obs.actor,
    obs.checkedAt && new Date(obs.checkedAt).toLocaleString(),
  ].filter(Boolean).join(' · ');
  const route = data.probe?.agent || selected || obs.agent;
  const routes = data.routes || [];
  let controls = '';
  if (data.canManage) {
    if (data.op && routes.length) {
      const options = routes.map(r => '<option value="' + esc(r.agent) + '"' +
        (route === r.agent ? ' selected' : '') + '>' +
        esc(nameOf(r.agent) + ' · ' + (nameOf(r.proxy) || tr('未指定代理'))) + '</option>').join('');
      controls = '<div class="row"><select class="form-select form-select-sm w-auto mw-100" aria-label="' +
        esc(tr('测试使用的 Agent 和代理')) + '"><option value="">' + esc(tr('选择 Agent 和代理')) +
        '</option>' + options + '</select>' + button('test', '测试连接', 'btn-primary',
          !routes.some(r => r.agent === route)) + '</div><div class="small faint">' +
        esc(tr('仅测试选中的路径。点击后会调用一次模型，消耗少量 Token。')) + '</div>';
    } else {
      controls = '<span class="small faint">' + esc(tr(data.op ? '不支持测试，缺少绑定的 Agent' :
        '不支持测试，连接器未提供可用的测试接口')) + '</span>';
    }
  }
  const m = data.canManage && data.modelOptions;
  if (m) {
    const ids = m.discovery?.models || m.configured || [];
    controls += '<div class="row"><strong>' + esc(m.profile) + '</strong>' +
      (m.state === 'available' ? button('models', '检查模型列表') : '') +
      '<span class="small">' + esc(discoveryText(m)) + '</span></div>' +
      (m.install ? '<code>' + esc(m.install) + '</code>' : '') +
      (ids.length ? '<details><summary>' + esc(tr(m.discovery?.models ? '探测到的模型' : '已配置模型')) +
        '</summary>' + ids.map(esc).join(' · ') + '</details>' : '');
  }
  return '<div class="workspace-section-heading"><div class="row"><h2>' + esc(tr('连接状态')) +
    '</h2><span class="chip ' + (missing || expired ? '' : ok ? 'ok' : 'bad') + '">' + esc(label) +
    '</span><span class="small faint">' + esc(detail) + '</span></div><div class="row">' +
    (data.canManage ? button('ok', '标记 OK') + button('broken', '标记 Broken') : '') +
    button('refresh', '刷新') + '</div></div>' +
    (controls ? '<div class="workspace-document workspace-stack">' + controls + '</div>' : '') +
    '<div data-health-message role="status"></div>';
}

export async function mountProviderHealth(el, ctx, ref) {
  const host = el.querySelector('[data-provider-health]');
  if (!host || !ctx.api?.providerHealth) return;
  let current, selected = '', busy = false;
  const draw = (message = '', pending = false) => {
    host.innerHTML = current ? providerHealthHtml(current, selected) :
      '<div class="workspace-section-heading"><span data-health-message role="status"></span>' +
      button('refresh', '刷新') + '</div>';
    if (pending) {
      host.querySelectorAll('button,select').forEach(e => { e.disabled = true; });
      const badge = host.querySelector('.chip');
      if (badge) {
        badge.textContent = tr('上次结果') + ' · ' + badge.textContent;
        badge.className = 'chip';
      }
    }
    const msg = host.querySelector('[data-health-message]');
    msg.textContent = message;
    if (message) msg.className = 'workspace-document small';
  };
  async function run(action) {
    if (busy) return;
    let body;
    if (action !== 'refresh') {
      body = { action, revision: current.revision };
      if (action === 'test') {
        const route = current.routes?.find(r => r.agent === host.querySelector('select')?.value);
        if (!route) return;
        body.agent = route.agent;
        body.agentRevision = route.revision;
      }
    }
    busy = true;
    host.setAttribute('aria-busy', 'true');
    draw(tr(action === 'test' ? '正在提交测试…' : action === 'models' ? '正在检查模型目录…' : action === 'refresh' ? '正在读取连接状态…' : '正在保存…'), true);
    try {
      let res = await ctx.api.providerHealth(ref.scope, ref.name, body);
      let expected = '';
      const deadline = Date.now() + 155000;
      while (res.ok && res.data?.observation) {
        current = res.data;
        const job = current.probe;
        if (job?.error) return draw(job.error);
        if (!job) {
          if ((expected && current.observation.testId !== expected) || (action === 'test' && !expected)) {
            return draw(tr('未收到本次测试回执，请刷新确认'));
          }
          return draw();
        }
        if (expected && expected !== job.id) return draw(tr('已有新测试，请刷新'));
        expected = job.id;
        if (Date.now() > deadline) return draw(tr('等待超时，请刷新查看结果'));
        draw(tr('正在等待模型回执…') + ' ' + nameOf(job.agent), true);
        await new Promise(resolve => setTimeout(resolve, 2000));
        if (!host.isConnected) return;
        res = await ctx.api.providerHealth(ref.scope, ref.name);
      }
      draw(res.error || tr('未收到有效状态，请刷新'));
    } catch {
      draw(tr('未收到有效状态，请刷新'));
    } finally {
      busy = false;
      host.removeAttribute('aria-busy');
    }
  }
  host.addEventListener('change', e => {
    if (!busy && e.target.matches('select')) {
      selected = e.target.value;
      host.querySelector('[data-health-action="test"]').disabled = !selected;
    }
  });
  host.addEventListener('click', e => {
    const action = e.target.closest('[data-health-action]')?.dataset.healthAction;
    if (action) void run(action);
  });
  await run('refresh');
}

// A connector can serve multiple accounts. Keep their observations and controls separate.
export async function mountConnectorHealth(el, ctx, ref) {
  const host = el.querySelector('[data-connector-health]');
  if (!host || !ctx.api?.connectorProviders) return;
  const res = await ctx.api.connectorProviders(ref.name);
  const names = res.data?.providers;
  if (!res.ok || !Array.isArray(names) || !names.length) {
    host.hidden = false;
    host.textContent = res.error || tr('未找到绑定的全局 Provider，无法测试连接');
    return;
  }
  host.hidden = false;
  host.innerHTML = names.map(name =>
    '<div class="workspace-surface"><div class="workspace-section-heading"><a class="lk" href="#/obj/Provider/global/' +
    esc(encodeURIComponent(name)) + '">Provider · ' + esc(name) + '</a></div>' +
    '<div data-provider-health aria-live="polite"></div></div>').join('');
  await Promise.all(Array.from(host.children, (entry, i) =>
    mountProviderHealth(entry, ctx, { scope: 'global', name: names[i] })));
}
