/* doc-history-guard.test.mjs —— 设计文档不该去打对象版本账（2026-12-03 实证 404）。
 *
 * 现象：GET /core-console/api/v1/doc-history/DesignDoc/concepts%2Fagent.md?scope=core_design → 404
 * 根因：设计文档是「仓+路径」寻址（kind=DesignDoc / scope=<repo> / name=<repo 内路径>），
 *      /v1/doc-history 按 kind/scope/name 查**对象**，查不到必然 404——不是接口坏了，是问错了。
 * 判据：kind=DesignDoc 或 name 带 '/'（对象名不含斜杠）→ 视为 git 寻址，跳过对象版本账。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { isGitAddressedRef } from '../src/render/meta-header.js';

const SRC = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

test('设计文档 ref 一律判为 git 寻址（不查对象版本账）', () => {
  assert.equal(isGitAddressedRef({ kind: 'DesignDoc', scope: 'core_design', name: 'concepts/agent.md' }), true);
  // 即便 kind 不是 DesignDoc，带斜杠的名字也不是对象键
  assert.equal(isGitAddressedRef({ kind: 'Rule', scope: 'core_design', name: 'rule/rule_ux.md' }), true);
  assert.equal(isGitAddressedRef({ kind: 'DesignDoc', name: 'README.md' }), true);
});

test('对象键照旧查历史（不放宽成「全都不查」）', () => {
  assert.equal(isGitAddressedRef({ kind: 'Provider', scope: 'global', name: 'feishu' }), false);
  assert.equal(isGitAddressedRef({ kind: 'Workflow', scope: 'global', name: 'gh-issue-trigger' }), false);
  assert.equal(isGitAddressedRef(null), false);
});

test('三处调用点都挂了闸（meta-header / editor / 对象工作台）', () => {
  assert.ok(SRC('../src/render/meta-header.js').includes('isGitAddressedRef(ref)) return;'),
    'meta-header 必须在调 docHistory 前早退');
  assert.ok(SRC('../src/screens/editor.js').includes('!isGitAddressedRef(ed.ref)'),
    '编辑器历史面必须跳过设计文档');
  assert.ok(SRC('../src/screens/objects.js').includes('!isGitAddressedRef(ref)'),
    '对象工作台历史面必须跳过设计文档');
});
