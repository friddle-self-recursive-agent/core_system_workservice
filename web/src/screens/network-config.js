/* network-config.js —— 全局网络出口 / 镜像源的纯函数面（issue #250）。
 *
 * 用户裁决（2026-12-02）：镜像源=独立 Kind MirrorSource；网络代理=Provider kind=network。
 * 本文件只做「对象 YAML 组装 / 解析 / 页面投影」，不碰 DOM——对象页、Provider 抽屉、
 * 网络配置页共用同一份词形，零第二套字段名。
 */

import yaml from 'js-yaml';

export const MIHOMO_PROXY = 'http://127.0.0.1:7890';
export const DEFAULT_NO_PROXY = ['localhost', '127.0.0.1', '::1'];

/** 逗号/空白分隔的清单 → string[]（页面输入容忍中文逗号与换行）。 */
export function listOf(v) {
  return String(v == null ? '' : v)
    .split(/[\s,，;；]+/)
    .map((x) => x.trim())
    .filter(Boolean);
}

function loadObject(content) {
  try {
    const v = yaml.load(String(content || ''));
    return v && typeof v === 'object' ? v : {};
  } catch {
    return {};
  }
}

/** Provider 的 spec.kind（坏 YAML/缺省=openai——既有对象全部按 OpenAI 账号包解释）。 */
export function providerKindOf(content) {
  const o = loadObject(content);
  const kind = String((o.spec && o.spec.kind) || '').trim();
  return kind || 'openai';
}

/** network Provider 字段投影（缺失=空串/空表，页面直接绑定输入框）。 */
export function networkFieldsOf(content) {
  const o = loadObject(content);
  const cfg = (o.spec && o.spec.config) || {};
  const proxy = cfg.proxy || {};
  const dns = cfg.dns || {};
  const mirror = cfg.mirror || {};
  return {
    proxyHttp: String(proxy.http || ''),
    proxyHttps: String(proxy.https || ''),
    noProxy: listOf(Array.isArray(proxy.noProxy) ? proxy.noProxy.join(',') : proxy.noProxy),
    dnsServers: listOf(Array.isArray(dns.servers) ? dns.servers.join(',') : dns.servers),
    dockerRegistry: String(mirror.dockerRegistry || ''),
    npm: String(mirror.npm || ''),
    go: String(mirror.go || ''),
    apt: String(mirror.apt || ''),
  };
}

/** MirrorSource 字段投影。 */
export function mirrorFieldsOf(content) {
  const o = loadObject(content);
  const spec = o.spec || {};
  return {
    dockerRegistry: String(spec.dockerRegistry || ''),
    npm: String(spec.npm || ''),
    go: String(spec.go || ''),
    apt: String(spec.apt || ''),
  };
}

function q(v, def = '') {
  const s = String(v == null ? '' : v).trim();
  return JSON.stringify(s || def);
}

function listYaml(v) {
  return '[' + listOf(v).map((x) => JSON.stringify(x)).join(', ') + ']';
}

/** 组装 Provider kind=network（proxy/dns/mirror；零明文凭据）。 */
export function networkProviderYaml(name, f = {}) {
  const http = String(f.proxyHttp || '').trim();
  const https = String(f.proxyHttps || '').trim();
  const noProxy = listOf(f.noProxy);
  const dns = listOf(f.dnsServers);
  return [
    'apiVersion: core/v1',
    'kind: Provider',
    'metadata:',
    '  name: ' + String(name || '').trim(),
    '  scope: global',
    'spec:',
    '  kind: network',
    '  trustLevel: trusted',
    '  config:',
    '    proxy:',
    '      http: ' + q(http),
    '      https: ' + q(https || http),
    '      noProxy: ' + listYaml(noProxy.length ? noProxy : DEFAULT_NO_PROXY),
    '    dns:',
    '      servers: ' + listYaml(dns.length ? dns : ['223.5.5.5', '119.29.29.29']),
    '    mirror:',
    '      dockerRegistry: ' + q(f.dockerRegistry),
    '      npm: ' + q(f.npm),
    '      go: ' + q(f.go),
    '      apt: ' + q(f.apt),
    '',
  ].join('\n');
}

/** 组装 MirrorSource（dockerRegistry/npm/go/apt）。 */
export function mirrorSourceYaml(name, f = {}) {
  return [
    'apiVersion: core/v1',
    'kind: MirrorSource',
    'metadata:',
    '  name: ' + String(name || '').trim(),
    '  scope: global',
    'spec:',
    '  dockerRegistry: ' + q(f.dockerRegistry),
    '  npm: ' + q(f.npm),
    '  go: ' + q(f.go),
    '  apt: ' + q(f.apt),
    '',
  ].join('\n');
}

/**
 * 对象清单归一化：兼容三种快照形态（routing #252——页面不能因形状不符就谎报没有）：
 *   - 数组 [{kind,scope,name,content}]（GET /v1/objects、测试直喂）；
 *   - {Kind: [refs]}（/v1/snapshot.objects 的真实形态，桶键=kind）；
 *   - {key: row}（泛化对象字典，Object.values；kind 取 row.kind 或 key 的 Kind 前缀）。
 */
function refRowOf(x, kindFallback) {
  if (!x || typeof x !== 'object') return null;
  const kind = String(x.kind || kindFallback || '');
  const rvRaw = x.rv != null ? x.rv : x.resourceVersion;
  const out = Object.assign({}, x);
  if (kind) out.kind = kind;
  if (rvRaw != null) out.rv = Number(rvRaw) || 0;
  return out.kind || out.name ? out : null;
}

export function objectRowsOf(objects) {
  if (Array.isArray(objects)) return objects.map((x) => refRowOf(x)).filter(Boolean);
  if (!objects || typeof objects !== 'object') return [];
  const out = [];
  for (const [key, val] of Object.entries(objects)) {
    if (Array.isArray(val)) {
      for (const x of val) {
        const row = refRowOf(x, key);
        if (row) out.push(row);
      }
      continue;
    }
    if (val && typeof val === 'object') {
      const kindHint = String(key).includes('/') ? String(key).split('/')[0] : String(key);
      const row = refRowOf(val, kindHint);
      if (row) out.push(row);
    }
  }
  return out;
}

/** 页面状态投影：只挑 kind=network 的 Provider 与全部 MirrorSource（按名字排序）。 */
export function networkRowsOf(objects) {
  const rows = objectRowsOf(objects);
  const providers = rows
    .filter((o) => o && o.kind === 'Provider' && providerKindOf(o.content || '') === 'network')
    .map((o) => ({ name: o.name, scope: o.scope || 'global', rv: o.rv, fields: networkFieldsOf(o.content || '') }))
    .sort((a, b) => String(a.name).localeCompare(String(b.name)));
  const mirrors = rows
    .filter((o) => o && o.kind === 'MirrorSource')
    .map((o) => ({ name: o.name, scope: o.scope || 'global', rv: o.rv, fields: mirrorFieldsOf(o.content || '') }))
    .sort((a, b) => String(a.name).localeCompare(String(b.name)));
  return { providers, mirrors };
}

/** 安装器会注入的 env 预览（页面让用户看到「新建安装任务会发生什么」）。 */
export function proxyEnvPreview(f = {}) {
  const https = String(f.proxyHttps || f.proxyHttp || '').trim();
  if (!https) return [];
  const out = ['HTTP_PROXY=' + https, 'HTTPS_PROXY=' + https];
  const noProxy = listOf(f.noProxy);
  if (noProxy.length) out.push('NO_PROXY=' + noProxy.join(','));
  return out;
}
