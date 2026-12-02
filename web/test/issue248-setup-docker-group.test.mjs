/* issue248-setup-docker-group.test.mjs —— #248 装出来的实例必须可自管（execReady=true）。
 * 验收锚：① 安装步骤里的 selfcheck 结论投影为「新实例可自管：是/否」；
 * ② 模拟执行不能把 mock 的 done 冒充已验证；③ 安装结果页真的渲染这条结论。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { selfManageOf, selfManageHtml, setupModelOf } from '../src/screens/setup.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const SRC = readFileSync(new URL('../src/screens/setup.js', import.meta.url), 'utf8');

const MODEL = {
  initialized: true, phase: 'Done', execMode: 'docker',
  steps: [
    { id: 'cored/pull', status: 'done' },
    { id: 'cored/up', status: 'done' },
    { id: 'cored/health', status: 'done' },
    { id: 'cored/selfcheck', status: 'done', detail: '新实例可自管：是（http://127.0.0.1:36711/v1/setup/state execReady=true）' },
  ],
};

test('#248 自管自检结论：done/execReady → 是', () => {
  const r = selfManageOf(MODEL);
  assert.equal(r.known, true);
  assert.equal(r.ok, true);
  assert.match(r.detail, /execReady=true/);
  const html = selfManageHtml(MODEL);
  assert.match(html, /data-cc-setup-selfmanage="yes"/);
  assert.match(html, /新实例可自管/);
  assert.match(html, /是/);
});

test('#248 execReady=false → 否，且带原因', () => {
  const m = {
    initialized: true, phase: 'Failed', execMode: 'docker',
    steps: [{ id: 'cored/selfcheck', status: 'failed', detail: '连不上 Docker Engine——检查 docker 服务与 socket 挂载' }],
  };
  const r = selfManageOf(m);
  assert.equal(r.known, true);
  assert.equal(r.ok, false);
  const html = selfManageHtml(m);
  assert.match(html, /data-cc-setup-selfmanage="no"/);
  assert.match(html, /否/);
  assert.match(html, /连不上 Docker Engine/);
});

test('#248 模拟执行/步骤未收口不能冒充已验证', () => {
  assert.equal(selfManageOf({ execMode: 'mock', steps: [{ id: 'cored/selfcheck', status: 'done' }] }).known, false);
  assert.equal(selfManageOf({ execMode: 'docker', steps: [{ id: 'cored/selfcheck', status: 'pending' }] }).known, false);
  assert.equal(selfManageOf({ execMode: 'docker', steps: [] }).known, false);
  assert.equal(selfManageHtml({ execMode: 'mock', steps: [{ id: 'cored/selfcheck', status: 'done' }] }), '');
});

test('#248 state 模型保留 steps 供结论投影', () => {
  assert.equal(setupModelOf(MODEL).steps.length, 4);
});

test('#248 入口接线：安装结果页渲染自管结论', () => {
  assert.match(SRC, /selfManageHtml\(m\)/);
  assert.match(SRC, /data-cc-setup-selfmanage/);
});
