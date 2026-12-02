/* network.js —— 全局「镜像源 / 网络代理」配置页（issue #250）。
 *
 * 用户要的两件事在控制台里此前没有入口：global 镜像源、global 网络代理（宿主 mihomo）。
 * 本页把两件事收敛到一处：
 *   ① Provider/global/<name> kind=network：proxy{http,https,noProxy} / dns.servers /
 *      mirror{dockerRegistry,npm,go,apt}；一键「用宿主 mihomo」填 http://127.0.0.1:7890；
 *   ② MirrorSource/global/<name>：dockerRegistry/npm/go/apt（独立 Kind）。
 * 写入仍走唯一 apply 通路（rv 乐观锁）；安装器消费见 internal/setup/network.go。
 */

import { esc } from '../core/format.js';
import { chip, screenHead, objRoute } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import {
  MIHOMO_PROXY, DEFAULT_NO_PROXY, listOf, networkFieldsOf, mirrorFieldsOf,
  networkProviderYaml, mirrorSourceYaml, networkRowsOf, proxyEnvPreview, objectRowsOf,
} from './network-config.js';

export const NETWORK_ROUTE = 'network';

/** 快照 objects 归一化后的 Provider/MirrorSource refs（#252：dict 形状不再被当成空）。 */
export function networkRefsOf(store) {
  if (!store) return [];
  const raw = typeof store.get === 'function' ? store.get('objects') : null;
  let rows = objectRowsOf(raw);
  if (!rows.length && typeof store.objects === 'function') rows = store.objects();
  return rows.filter((r) => r && (r.kind === 'Provider' || r.kind === 'MirrorSource'));
}

/** 页面行：refs + docCache 正文合并（快照 refs 只带键/rv，正文懒取）。 */
export function networkObjectsOf(store) {
  return networkRefsOf(store).map((r) => {
    const cached = store && typeof store.cachedDoc === 'function'
      ? store.cachedDoc(r.kind, r.scope || 'global', r.name, r.rv) : null;
    return Object.assign({}, r, {
      scope: r.scope || 'global',
      content: (cached && cached.content) || r.content || '',
    });
  });
}

/** 还没正文也不在 docCache 的 refs（首屏先取正文再判定，避免把「没读」谎报成「没有」）。 */
function missingDocsOf(store) {
  return networkRefsOf(store).filter((r) => {
    if (String(r.content || '').trim()) return false;
    if (!store || typeof store.cachedDoc !== 'function') return false;
    return !store.cachedDoc(r.kind, r.scope || 'global', r.name, r.rv);
  });
}

function field(label, key, value, hint = '') {
  return '<div><div class="small faint">' + esc(tr(label)) + '</div>' +
    '<input class="inp mono" data-net-field="' + esc(key) + '" value="' + esc(String(value || '')) + '" style="width:100%" />' +
    (hint ? '<div class="small faint">' + esc(tr(hint)) + '</div>' : '') + '</div>';
}

function providerRowHtml(r) {
  const f = r.fields;
  const env = proxyEnvPreview(f);
  return '<div class="mini-row" data-net-provider-row="' + esc(r.name) + '">' +
    '<span class="mr-main"><span class="lk" data-go="' + esc(objRoute('Provider', r.scope, r.name)) + '">' +
    esc('Provider / ' + r.name) + '</span> ' + chip(tr('网络出口'), 'ok') + ' ' +
    chip('rv=' + String(r.rv || 0), 'mute') +
    '<div class="mr-sub small">' + esc(f.proxyHttps || f.proxyHttp || tr('未填代理地址')) +
    (f.dockerRegistry ? ' · mirror ' + esc(f.dockerRegistry) : '') + '</div>' +
    (env.length ? '<div class="mr-sub small mono" data-net-env-preview="' + esc(r.name) + '">' + esc(env.join('  ')) + '</div>' : '') +
    '</span><span class="w-ev-time"><button type="button" class="btn btn-chip sm" data-net-edit-provider="' +
    esc(r.name) + '">' + esc(tr('编辑')) + '</button></span></div>';
}

function mirrorRowHtml(r) {
  const f = r.fields;
  return '<div class="mini-row" data-net-mirror-row="' + esc(r.name) + '">' +
    '<span class="mr-main"><span class="lk" data-go="' + esc(objRoute('MirrorSource', r.scope, r.name)) + '">' +
    esc('MirrorSource / ' + r.name) + '</span> ' + chip(tr('镜像源'), 'ok') + ' ' +
    chip('rv=' + String(r.rv || 0), 'mute') +
    '<div class="mr-sub small">' + esc(f.dockerRegistry || tr('未填 registry mirror')) +
    (f.npm ? ' · npm ' + esc(f.npm) : '') + '</div>' +
    '</span><span class="w-ev-time"><button type="button" class="btn btn-chip sm" data-net-edit-mirror="' +
    esc(r.name) + '">' + esc(tr('编辑')) + '</button></span></div>';
}

/** 页面纯函数（机械直测）：在册行 + 两个表单 + 安装器消费说明。 */
export function networkScreenHtml(objs) {
  const { providers, mirrors } = networkRowsOf(objs);
  const pRows = providers.map(providerRowHtml).join('') ||
    '<div class="small faint" data-net-provider-empty>' + esc(tr('还没有 network Provider——用下面表单建 Provider/global/host-mihomo。')) + '</div>';
  const mRows = mirrors.map(mirrorRowHtml).join('') ||
    '<div class="small faint" data-net-mirror-empty>' + esc(tr('还没有 MirrorSource——用下面表单建 MirrorSource/global/usalong。')) + '</div>';
  return '<div class="view-inner" data-cc-network="1">' +
    screenHead(tr('镜像源 / 网络代理'), tr('全局配置：安装容器走哪个网络出口、拉镜像走哪个镜像源')) +
    '<section class="card" style="margin-bottom:12px"><div class="card-h"><span class="h-title">' +
    esc(tr('全局网络出口（Provider kind=network）')) + '</span><span class="h-right">' +
    chip(tr('在册 ') + providers.length, 'mute') + '</span></div><div class="card-b">' +
    '<div class="small faint" style="margin-bottom:8px">' + esc(tr('新建安装任务时，安装容器自动注入 HTTP_PROXY / HTTPS_PROXY / NO_PROXY；组件自己声明的同名 env 优先，不覆盖。')) + '</div>' +
    pRows +
    '<div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(210px,1fr));gap:10px;margin-top:12px">' +
    field('对象名', 'name', 'host-mihomo') +
    field('HTTP 代理', 'proxyHttp', MIHOMO_PROXY) +
    field('HTTPS 代理', 'proxyHttps', MIHOMO_PROXY) +
    field('NO_PROXY（逗号分隔）', 'noProxy', DEFAULT_NO_PROXY.join(',')) +
    field('DNS servers（逗号分隔）', 'dnsServers', '223.5.5.5,119.29.29.29') +
    field('Docker registry mirror', 'dockerRegistry', '') +
    field('npm registry', 'npm', '') +
    field('Go module proxy', 'go', '') +
    field('apt mirror', 'apt', '') +
    '</div>' +
    '<div style="margin-top:10px;display:flex;gap:8px;align-items:center;flex-wrap:wrap">' +
    '<button type="button" class="btn acc" data-net-provider-save>' + esc(tr('保存 network Provider')) + '</button>' +
    '<button type="button" class="btn btn-secondary sm" data-net-mihomo>' + esc(tr('用宿主 mihomo（127.0.0.1:7890）')) + '</button>' +
    '<span class="small faint" data-net-provider-msg></span></div>' +
    '</div></section>' +
    '<section class="card" data-net-mirror-card><div class="card-h"><span class="h-title">' +
    esc(tr('镜像源（MirrorSource，独立 Kind）')) + '</span><span class="h-right">' +
    chip(tr('在册 ') + mirrors.length, 'mute') + '</span></div><div class="card-b">' +
    '<div class="small faint" style="margin-bottom:8px">' + esc(tr('安装器拉镜像时优先走独立 MirrorSource（其次 network Provider 内嵌 mirror）；只改写 Docker Hub 引用，ghcr/quay 等其它 registry 原样保留。')) + '</div>' +
    mRows +
    '<div style="display:grid;grid-template-columns:repeat(auto-fit,minmax(210px,1fr));gap:10px;margin-top:12px">' +
    field('对象名', 'mirrorName', 'usalong') +
    field('Docker registry mirror', 'mirrorDocker', '') +
    field('npm registry', 'mirrorNpm', '') +
    field('Go module proxy', 'mirrorGo', '') +
    field('apt mirror', 'mirrorApt', '') +
    '</div>' +
    '<div style="margin-top:10px;display:flex;gap:8px;align-items:center">' +
    '<button type="button" class="btn acc" data-net-mirror-save>' + esc(tr('保存 MirrorSource')) + '</button>' +
    '<span class="small faint" data-net-mirror-msg></span></div>' +
    '</div></section></div>';
}

export function render(el, ctx) {
  const store = ctx && ctx.store;
  const missing = missingDocsOf(store);
  if (missing.length) {
    el.innerHTML = '<div class="view-inner" data-cc-network="1">' +
      screenHead(tr('镜像源 / 网络代理'), tr('全局配置：安装容器走哪个网络出口、拉镜像走哪个镜像源')) +
      '<div class="small faint" data-net-loading="1">' + esc(tr('正在载入对象正文…')) + '</div></div>';
    Promise.all(missing.map(async (r) => {
      const res = await ctx.api.object(r.kind, r.scope || 'global', r.name);
      const content = res.ok && res.data && res.data.content != null ? String(res.data.content) : '';
      if (store && typeof store.cacheDoc === 'function') {
        store.cacheDoc(r.kind, r.scope || 'global', r.name, r.rv, content);
      }
    })).then(() => { if (el.isConnected) render(el, ctx); });
    return;
  }
  el.innerHTML = networkScreenHtml(networkObjectsOf(store));
  const val = (k) => String((el.querySelector('[data-net-field="' + k + '"]') || {}).value || '').trim();
  const set = (k, v) => {
    const n = el.querySelector('[data-net-field="' + k + '"]');
    if (n) n.value = String(v == null ? '' : v);
  };
  const flush = async (okMsg, msgSel) => {
    if (ctx.store && typeof ctx.store.clearDocCache === 'function') ctx.store.clearDocCache();
    const r = await ctx.api.snapshot();
    if (r.ok && r.data) ctx.store.init(r.data);
    if (el.isConnected) render(el, ctx);
    const msg = el.querySelector(msgSel);
    if (msg) msg.textContent = okMsg;
  };

  el.querySelector('[data-net-mihomo]')?.addEventListener('click', () => {
    set('proxyHttp', MIHOMO_PROXY);
    set('proxyHttps', MIHOMO_PROXY);
    set('noProxy', DEFAULT_NO_PROXY.join(','));
  });

  el.querySelector('[data-net-provider-save]')?.addEventListener('click', async () => {
    const msg = el.querySelector('[data-net-provider-msg]');
    const name = val('name');
    if (!name) { if (msg) msg.textContent = tr('对象名必填'); return; }
    const fields = {
      proxyHttp: val('proxyHttp'), proxyHttps: val('proxyHttps'), noProxy: listOf(val('noProxy')),
      dnsServers: listOf(val('dnsServers')), dockerRegistry: val('dockerRegistry'),
      npm: val('npm'), go: val('go'), apt: val('apt'),
    };
    let rv = 0;
    const cur = await ctx.api.object('Provider', 'global', name);
    if (cur.ok && cur.data && cur.data.resourceVersion != null) rv = Number(cur.data.resourceVersion) || 0;
    if (msg) msg.textContent = tr('正在保存 network Provider…');
    const r = await ctx.api.apply({
      kind: 'Provider', scope: 'global', name, resourceVersion: rv,
      content: networkProviderYaml(name, fields), fieldManager: 'console:network',
      reasonRef: 'network-provider:' + name,
    });
    if (!r.ok) { if (msg) msg.textContent = tr('保存失败：') + String(r.error || r.status); return; }
    await flush(tr('network Provider 已保存生效 (rv=') + String((r.data && r.data.rv) != null ? r.data.rv : '?') + tr(')'), '[data-net-provider-msg]');
  });

  el.querySelector('[data-net-mirror-save]')?.addEventListener('click', async () => {
    const msg = el.querySelector('[data-net-mirror-msg]');
    const name = val('mirrorName');
    if (!name) { if (msg) msg.textContent = tr('对象名必填'); return; }
    const fields = { dockerRegistry: val('mirrorDocker'), npm: val('mirrorNpm'), go: val('mirrorGo'), apt: val('mirrorApt') };
    let rv = 0;
    const cur = await ctx.api.object('MirrorSource', 'global', name);
    if (cur.ok && cur.data && cur.data.resourceVersion != null) rv = Number(cur.data.resourceVersion) || 0;
    if (msg) msg.textContent = tr('正在保存 MirrorSource…');
    const r = await ctx.api.apply({
      kind: 'MirrorSource', scope: 'global', name, resourceVersion: rv,
      content: mirrorSourceYaml(name, fields), fieldManager: 'console:network',
      reasonRef: 'mirror-source:' + name,
    });
    if (!r.ok) { if (msg) msg.textContent = tr('保存失败：') + String(r.error || r.status); return; }
    await flush(tr('MirrorSource 已保存生效 (rv=') + String((r.data && r.data.rv) != null ? r.data.rv : '?') + tr(')'), '[data-net-mirror-msg]');
  });

  el.querySelectorAll('[data-net-edit-provider]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const name = btn.getAttribute('data-net-edit-provider');
      const r = await ctx.api.object('Provider', 'global', name);
      if (!r.ok || !r.data) { const msg = el.querySelector('[data-net-provider-msg]'); if (msg) msg.textContent = tr('读取失败'); return; }
      const f = networkFieldsOf(r.data.content || '');
      set('name', name);
      set('proxyHttp', f.proxyHttp); set('proxyHttps', f.proxyHttps); set('noProxy', f.noProxy.join(','));
      set('dnsServers', f.dnsServers.join(',')); set('dockerRegistry', f.dockerRegistry);
      set('npm', f.npm); set('go', f.go); set('apt', f.apt);
      const msg = el.querySelector('[data-net-provider-msg]'); if (msg) msg.textContent = tr('已载入 ') + name + tr('，改完点保存');
    });
  });

  el.querySelectorAll('[data-net-edit-mirror]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const name = btn.getAttribute('data-net-edit-mirror');
      const r = await ctx.api.object('MirrorSource', 'global', name);
      if (!r.ok || !r.data) { const msg = el.querySelector('[data-net-mirror-msg]'); if (msg) msg.textContent = tr('读取失败'); return; }
      const f = mirrorFieldsOf(r.data.content || '');
      set('mirrorName', name);
      set('mirrorDocker', f.dockerRegistry); set('mirrorNpm', f.npm); set('mirrorGo', f.go); set('mirrorApt', f.apt);
      const msg = el.querySelector('[data-net-mirror-msg]'); if (msg) msg.textContent = tr('已载入 ') + name + tr('，改完点保存');
    });
  });

  el.querySelectorAll('[data-go]').forEach((n) => {
    n.addEventListener('click', () => { const p = n.getAttribute('data-go'); if (p && ctx.router) ctx.router.go(p); });
  });
}
