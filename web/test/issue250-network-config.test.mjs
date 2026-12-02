/* issue250-network-config.test.mjs —— 「镜像源 / 网络代理」全局配置页机械验收：
 * ①Provider kind=network YAML 字段（proxy/dns/mirror）与一键 mihomo；
 * ②MirrorSource 独立 Kind 的 YAML 字段；
 * ③页面投影只挑 network Provider / 全部 MirrorSource，安装 env 预览同源；
 * ④三个界面的入口词形：网络页路由、Provider 抽屉 kind 选择、对象工作台 network 分支。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  MIHOMO_PROXY, DEFAULT_NO_PROXY, listOf, providerKindOf, networkFieldsOf, mirrorFieldsOf,
  networkProviderYaml, mirrorSourceYaml, networkRowsOf, proxyEnvPreview,
} from '../src/screens/network-config.js';
import { networkScreenHtml, NETWORK_ROUTE } from '../src/screens/network.js';

const SRC = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');

test('#250 ①network Provider YAML：kind=network + proxy/dns/mirror + 默认 noProxy', () => {
  const yaml = networkProviderYaml('host-mihomo', {
    proxyHttp: MIHOMO_PROXY, proxyHttps: MIHOMO_PROXY,
    noProxy: DEFAULT_NO_PROXY.join(','), dnsServers: ['223.5.5.5'],
    dockerRegistry: 'https://usalong.example.com',
  });
  assert.match(yaml, /^kind: Provider/m);
  assert.match(yaml, /  name: host-mihomo/);
  assert.match(yaml, /  kind: network/);
  assert.match(yaml, /      http: "http:\/\/127\.0\.0\.1:7890"/);
  assert.match(yaml, /      noProxy: \["localhost", "127\.0\.0\.1", "::1"\]/);
  assert.match(yaml, /      servers: \["223\.5\.5\.5"\]/);
  assert.match(yaml, /      dockerRegistry: "https:\/\/usalong\.example\.com"/);
  assert.doesNotMatch(yaml, /secret:|apiKey|token/i, 'network 配置不存明文凭据');
});

test('#250 ①Provider 类型解析与字段回填（坏 YAML 不炸）', () => {
  const net = 'kind: Provider\nspec:\n  kind: network\n  config:\n    proxy:\n      http: http://127.0.0.1:7890\n      https: http://127.0.0.1:7891\n      noProxy: localhost,127.0.0.1\n    dns: {servers: [223.5.5.5]}\n    mirror: {dockerRegistry: https://m.example.com}\n';
  assert.equal(providerKindOf(net), 'network');
  const f = networkFieldsOf(net);
  assert.equal(f.proxyHttp, 'http://127.0.0.1:7890');
  assert.equal(f.proxyHttps, 'http://127.0.0.1:7891');
  assert.deepEqual(f.noProxy, ['localhost', '127.0.0.1']);
  assert.deepEqual(f.dnsServers, ['223.5.5.5']);
  assert.equal(f.dockerRegistry, 'https://m.example.com');
  assert.equal(providerKindOf('kind: Provider\nspec: {kind: openai}\n'), 'openai');
  assert.equal(providerKindOf('::: not yaml'), 'openai', '坏 YAML 回退既有解释，不抛');
  assert.deepEqual(listOf('a, b，c; d'), ['a', 'b', 'c', 'd']);
});

test('#250 ②MirrorSource 独立 Kind YAML/字段', () => {
  const yaml = mirrorSourceYaml('usalong', {
    dockerRegistry: 'https://usalong.example.com', npm: 'https://registry.npmmirror.com',
    go: 'https://goproxy.cn,direct', apt: 'https://mirrors.aliyun.com',
  });
  assert.match(yaml, /^kind: MirrorSource/m);
  assert.match(yaml, /  name: usalong/);
  assert.match(yaml, /  dockerRegistry: "https:\/\/usalong\.example\.com"/);
  assert.match(yaml, /  npm: "https:\/\/registry\.npmmirror\.com"/);
  const f = mirrorFieldsOf(yaml);
  assert.equal(f.dockerRegistry, 'https://usalong.example.com');
  assert.equal(f.go, 'https://goproxy.cn,direct');
});

test('#250 ③页面投影：只列 network Provider + 全部 MirrorSource，env 预览=安装器注入口径', () => {
  const objs = [
    { kind: 'Provider', scope: 'global', name: 'openai-default', rv: 3, content: 'kind: Provider\nspec: {kind: openai}\n' },
    { kind: 'Provider', scope: 'global', name: 'host-mihomo', rv: 2, content: networkProviderYaml('host-mihomo', { proxyHttp: MIHOMO_PROXY }) },
    { kind: 'MirrorSource', scope: 'global', name: 'usalong', rv: 4, content: mirrorSourceYaml('usalong', { dockerRegistry: 'https://usalong.example.com' }) },
  ];
  const rows = networkRowsOf(objs);
  assert.deepEqual(rows.providers.map((r) => r.name), ['host-mihomo']);
  assert.deepEqual(rows.mirrors.map((r) => r.name), ['usalong']);
  assert.deepEqual(proxyEnvPreview({ proxyHttp: MIHOMO_PROXY, noProxy: 'localhost,127.0.0.1' }),
    ['HTTP_PROXY=' + MIHOMO_PROXY, 'HTTPS_PROXY=' + MIHOMO_PROXY, 'NO_PROXY=localhost,127.0.0.1']);
  assert.deepEqual(proxyEnvPreview({}), []);
  const html = networkScreenHtml(objs);
  assert.match(html, /data-cc-network="1"/);
  assert.match(html, /data-net-provider-row="host-mihomo"/);
  assert.match(html, /data-net-mirror-row="usalong"/);
  assert.match(html, /data-net-provider-save/);
  assert.match(html, /data-net-mirror-save/);
  assert.match(html, /data-net-mihomo/);
  assert.match(html, /HTTP_PROXY \/ HTTPS_PROXY \/ NO_PROXY/, '说明安装器会自动注入');
});

test('#250 ④入口词形：路由/Provider 抽屉 kind/对象工作台 network 分支（#261 后一级导航由 Skill 面接管）', () => {
  assert.equal(NETWORK_ROUTE, 'network');
  const main = SRC('../src/main.js');
  assert.match(main, /\.route\('network', screenOf\(network\.render\)\)/);
  assert.doesNotMatch(main, /\['network', '镜像源 \/ 网络代理'/);
  assert.match(main, /\['skills', 'Skill'/);
  const studio = SRC('../src/screens/workflow-studio.js');
  assert.match(studio, /data-prov-kind/);
  assert.match(studio, /data-prov-network/);
  assert.match(studio, /networkProviderYaml\(providerName/);
  const objects = SRC('../src/screens/objects.js');
  assert.match(objects, /data-prov-new="kind"/);
  assert.match(objects, /data-prov-new-network/);
  assert.match(objects, /networkProviderYaml\(name/);
});
