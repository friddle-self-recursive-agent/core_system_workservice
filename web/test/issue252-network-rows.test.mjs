/* issue252-network-rows.test.mjs —— #252 验收：镜像源/网络代理页永「在册 0」。
 * 快照 objects 是 {Kind:[refs]} dict，refs 只带键/rv（正文懒取）。页面必须先归一化
 * 形状再判定在册；空态只能来自「归一化后确实没有行」。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  MIHOMO_PROXY, networkProviderYaml, mirrorSourceYaml, networkRowsOf, objectRowsOf,
} from '../src/screens/network-config.js';
import { networkScreenHtml, networkRefsOf, networkObjectsOf, render } from '../src/screens/network.js';
import { createStore } from '../src/core/store.js';

const providerContent = networkProviderYaml('host-mihomo', { proxyHttp: MIHOMO_PROXY });
const mirrorContent = mirrorSourceYaml('usalong', { dockerRegistry: 'https://usalong.example.com' });

test('#252 networkRowsOf 接受 {Kind:[refs]} 快照 dict（不再当空数组）', () => {
  const snapshot = {
    Provider: [
      { kind: 'Provider', scope: 'global', name: 'host-mihomo', resourceVersion: 2, content: providerContent },
      { kind: 'Provider', scope: 'global', name: 'openai-default', resourceVersion: 3, content: 'kind: Provider\nspec: {kind: openai}\n' },
    ],
    MirrorSource: [
      { kind: 'MirrorSource', scope: 'global', name: 'usalong', resourceVersion: 4, content: mirrorContent },
    ],
  };
  const rows = networkRowsOf(snapshot);
  assert.deepEqual(rows.providers.map((r) => r.name), ['host-mihomo']);
  assert.deepEqual(rows.mirrors.map((r) => r.name), ['usalong']);
  const html = networkScreenHtml(snapshot);
  assert.match(html, /data-net-provider-row="host-mihomo"/);
  assert.match(html, /data-net-mirror-row="usalong"/);
  assert.match(html, /在册 1/, '页头在册数与列表同源');
  assert.doesNotMatch(html, /data-net-provider-empty/);
});

test('#252 networkRowsOf 接受 {key: row} 对象字典（key 可推 kind）', () => {
  const dict = {
    'Provider/global/host-mihomo': { name: 'host-mihomo', scope: 'global', resourceVersion: 5, content: providerContent },
    Provider: { name: 'openai-default', scope: 'global', content: 'kind: Provider\nspec: {kind: openai}\n' },
    'MirrorSource/global/usalong': { name: 'usalong', scope: 'global', content: mirrorContent },
  };
  const rows = networkRowsOf(dict);
  assert.deepEqual(rows.providers.map((r) => r.name), ['host-mihomo']);
  assert.deepEqual(rows.mirrors.map((r) => r.name), ['usalong']);
});

test('#252 objectRowsOf 归一化 resourceVersion→rv 且不丢 kind', () => {
  const rows = objectRowsOf({
    Provider: [{ name: 'host-mihomo', scope: 'global', resourceVersion: 7 }],
  });
  assert.equal(rows.length, 1);
  assert.equal(rows[0].kind, 'Provider');
  assert.equal(rows[0].rv, 7);
});

test('#252 networkRefsOf 读快照 dict；networkObjectsOf 合并 docCache 正文', () => {
  const snapshot = {
    Provider: [{ name: 'host-mihomo', scope: 'global', resourceVersion: 9 }],
    MirrorSource: [{ name: 'usalong', scope: 'global', resourceVersion: 2 }],
    Task: [{ name: 'ignored', scope: 'global' }],
  };
  const cache = { 'Provider|global|host-mihomo': providerContent, 'MirrorSource|global|usalong': mirrorContent };
  const store = {
    get: (p) => (p === 'objects' ? snapshot : undefined),
    objects: () => [],
    cachedDoc: (kind, scope, name) => {
      const c = cache[kind + '|' + scope + '|' + name];
      return c == null ? null : { rv: 0, content: c };
    },
  };
  const refs = networkRefsOf(store);
  assert.deepEqual(refs.map((r) => r.kind + '/' + r.name), ['Provider/host-mihomo', 'MirrorSource/usalong']);
  const rows = networkRowsOf(networkObjectsOf(store));
  assert.deepEqual(rows.providers.map((r) => r.name), ['host-mihomo']);
  assert.deepEqual(rows.mirrors.map((r) => r.name), ['usalong']);
});

test('#252 真没有行才显示空态', () => {
  const html = networkScreenHtml({});
  assert.match(html, /data-net-provider-empty/);
  assert.match(html, /data-net-mirror-empty/);
  assert.match(html, /在册 0/);
});

test('#252 真实 store 路径：快照 refs 无正文时先懒取正文，再按 kind=network 判定在册', async () => {
  const store = createStore();
  store.init({
    objects: {
      Provider: [
        { kind: 'Provider', scope: 'global', name: 'host-mihomo', resourceVersion: 9 },
        { kind: 'Provider', scope: 'global', name: 'openai-default', resourceVersion: 3 },
      ],
      MirrorSource: [
        { kind: 'MirrorSource', scope: 'global', name: 'usalong', resourceVersion: 4 },
      ],
    },
  });
  const fetched = [];
  const ctx = {
    store,
    api: {
      object: async (kind, scope, name) => {
        fetched.push(kind + '/' + name);
        const content = kind === 'MirrorSource' ? mirrorContent
          : name === 'host-mihomo' ? providerContent
            : 'kind: Provider\nspec: {kind: openai}\n';
        return { ok: true, data: { content, resourceVersion: 0 } };
      },
    },
  };
  const el = {
    innerHTML: '', isConnected: true,
    querySelector: () => null, querySelectorAll: () => [], addEventListener: () => {},
  };
  render(el, ctx);
  assert.match(el.innerHTML, /data-net-loading="1"/, '首帧先说明正在取正文，不冒充空态');
  await new Promise((r) => setTimeout(r, 0));
  assert.deepEqual(fetched.sort(),
    ['MirrorSource/usalong', 'Provider/host-mihomo', 'Provider/openai-default']);
  assert.match(el.innerHTML, /data-net-provider-row="host-mihomo"/);
  assert.doesNotMatch(el.innerHTML, /data-net-provider-row="openai-default"/, '非 network Provider 不混入');
  assert.match(el.innerHTML, /data-net-mirror-row="usalong"/);
  assert.match(el.innerHTML, /在册 1/);
  assert.doesNotMatch(el.innerHTML, /data-net-provider-empty/);
});
