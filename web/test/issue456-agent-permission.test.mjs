// issue456-agent-permission.test.mjs —— #456 agent 权限模式四态 UI 展示面（surface=ui）。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { permissionViewOf, permissionCardHtml } from '../src/screens/agent-permission.js';

const doc = (perm) => 'apiVersion: core/v1\nkind: Agent\nmetadata: {name: demo, scope: global}\nspec:\n' +
  (perm ? '  permission:\n' + perm : '  autoLevel: auto\n');

test('缺省 auto/1（对象未声明）', () => {
  const v = permissionViewOf(doc(null));
  assert.equal(v.mode, 'auto');
  assert.equal(v.authLevel, 1);
  assert.equal(v.declared, false);
  assert.equal(v.invalid, false);
});

test('声明 ask + 档 4 正确投影', () => {
  const v = permissionViewOf(doc('    mode: ask\n    authLevel: 4\n'));
  assert.equal(v.mode, 'ask');
  assert.equal(v.authLevel, 4);
  assert.equal(v.declared, true);
  assert.equal(v.invalid, false);
});

test('非法枚举/越界档 fail-closed 回落并标注', () => {
  const v = permissionViewOf(doc('    mode: bogus\n    authLevel: 9\n'));
  assert.equal(v.mode, 'auto');
  assert.equal(v.authLevel, 1);
  assert.equal(v.invalid, true);
});

test('卡片含 mode/authLevel 审计锚与编辑指引', () => {
  const html = permissionCardHtml(doc('    mode: pass\n    authLevel: 2\n'));
  assert.match(html, /data-agentPermission|data-agent-permission/);
  assert.match(html, /data-agent-mode="pass"/);
  assert.match(html, /data-agent-authlevel="2"/);
  assert.match(html, /Apply/);
});
