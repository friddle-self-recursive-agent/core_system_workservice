/* issue249-setup-network.test.mjs —— #249 自安装模板支持 extraHosts/env 注入。
 * 验收锚：① 组件模型/规格行能看见 extraHosts 与额外网络；② 第 4 步有网络配置面板，
 * 缺省空、安装前可改，值会合并进自装组件并先过服务端复验；③ extraHosts/代理 env 的
 * 词形与后端 JSON 字段同形（不是页面另造一套）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  componentSpecOf, componentSpecLineHtml, networkConfigOf, networkConfigHtml,
  splitListText, splitEnvText, mergeNetworkConfig, applyNetworkConfig, setupModelOf,
} from '../src/screens/setup.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const SRC = readFileSync(new URL('../src/screens/setup.js', import.meta.url), 'utf8');

const SELF = {
  name: 'cored', image: 'ghcr.io/x/cored:1', selfInstall: true, builtin: true,
  networkMode: 'host', ports: [36711], containerPort: 36711,
  env: ['TZ=Asia/Shanghai', 'CORE_SYSTEM_ADDR=0.0.0.0:36711'],
  extraHosts: ['magpie.tools.<yicoson-domain>:127.0.0.1'],
  extraNetworks: ['core-net'],
};

test('#249 组件规格模型保留 extraHosts / extraNetworks（与后端 JSON 同形）', () => {
  const x = componentSpecOf(SELF);
  assert.deepEqual(x.extraHosts, ['magpie.tools.<yicoson-domain>:127.0.0.1']);
  assert.deepEqual(x.extraNetworks, ['core-net']);
  assert.match(componentSpecLineHtml(SELF), /hosts 1/);
  assert.match(componentSpecLineHtml(SELF), /附加网络 core-net/);
  assert.deepEqual(componentSpecOf({}).extraHosts, [], '缺席=空，不冒充已配置');
});

test('#249 网络配置面板：三项都可编辑，缺省空，带稳定锚点', () => {
  const html = networkConfigHtml([SELF]);
  assert.match(html, /data-cc-setup-network="1"/);
  assert.match(html, /data-net="extraHosts"/);
  assert.match(html, /data-net="env"/);
  assert.match(html, /data-net="extraNetworks"/);
  assert.match(html, /magpie\.tools\.yicoson\.cn:127\.0\.0\.1/);
  assert.match(html, /网络配置（内网端点\/宿主代理）/);
  assert.match(html, /缺省空/);
  assert.match(html, /HTTPS_PROXY=/);
  assert.equal(networkConfigHtml([{ name: 'nginx' }]), '', '没有自装模板不出网络面板');

  const empty = networkConfigHtml([{ name: 'cored', selfInstall: true }]);
  assert.match(empty, /data-net="extraHosts"[^>]*><\/textarea>/);
  assert.match(empty, /data-net="env"[^>]*><\/textarea>/);
  assert.match(empty, /data-net="extraNetworks"[^>]*><\/textarea>/);
});

test('#249 页面填的值合并进自装组件：同 key/host 覆盖，网络去重', () => {
  assert.deepEqual(splitListText('a:1\nb:2, c:3'), ['a:1', 'b:2', 'c:3']);
  assert.deepEqual(splitEnvText('NO_PROXY=127.0.0.1,localhost\nHTTPS_PROXY=x'),
    ['NO_PROXY=127.0.0.1,localhost', 'HTTPS_PROXY=x'], 'env 值里的逗号不能被拆坏');

  const merged = mergeNetworkConfig(SELF, {
    extraHosts: 'magpie.tools.<yicoson-domain>:127.0.0.2\nnew.internal:10.0.0.9',
    env: 'HTTPS_PROXY=http://127.0.0.1:7890\nNO_PROXY=127.0.0.1,localhost',
    extraNetworks: 'core-net\nedge-net',
  });
  assert.deepEqual(merged.extraHosts, ['magpie.tools.<yicoson-domain>:127.0.0.2', 'new.internal:10.0.0.9']);
  assert.ok(merged.env.includes('HTTPS_PROXY=http://127.0.0.1:7890'));
  assert.ok(merged.env.includes('NO_PROXY=127.0.0.1,localhost'));
  assert.ok(merged.env.includes('TZ=Asia/Shanghai'), '既有 env 不能被页面覆盖丢失');
  assert.equal(merged.env.filter((e) => e.startsWith('TZ=')).length, 1);
  assert.deepEqual(merged.extraNetworks, ['core-net', 'edge-net']);

  const comps = [{ name: 'nginx', image: 'nginx:alpine' }, SELF];
  const next = applyNetworkConfig(comps, { extraHosts: 'x:1.2.3.4' });
  assert.equal(next[0], comps[0], '普通组件不受影响');
  assert.deepEqual(next[1].extraHosts, ['magpie.tools.<yicoson-domain>:127.0.0.1', 'x:1.2.3.4']);
});

test('#249 networkConfigOf 只取自装/cored 组件', () => {
  const n = networkConfigOf([{ name: 'nginx' }, SELF]);
  assert.equal(n.name, 'cored');
  assert.deepEqual(n.extraHosts, ['magpie.tools.<yicoson-domain>:127.0.0.1']);
  assert.equal(networkConfigOf([{ name: 'nginx' }]).name, '');
});

test('#249 state 模型不丢网络字段（组件原样透传给渲染）', () => {
  const m = setupModelOf({ initialized: true, components: [SELF] });
  assert.deepEqual(m.components[0].extraHosts, ['magpie.tools.<yicoson-domain>:127.0.0.1']);
});

test('#249 入口接线：第 4 步渲染面板 + 输入记账 + 提交前合并并复验', () => {
  assert.match(SRC, /networkConfigHtml\(r\.components \|\| \[\], WIZ\.networkDraft\)/, '第 4 步渲染网络面板');
  assert.match(SRC, /getAttribute\('data-net'\)/, '网络输入有文档级记账（重绘不丢）');
  assert.match(SRC, /applyNetworkConfig\(draft, WIZ\.networkDraft\)/, '校验前合并页面网络配置');
  assert.match(SRC, /applyNetworkConfig\(draft, WIZ\.networkDraft\)/, '提交前合并页面网络配置');
  assert.match(SRC, /netDirty/, '网络配置改动也会先过服务端复验');
});
