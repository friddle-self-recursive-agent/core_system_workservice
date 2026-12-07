// issue325-login-entries.test.mjs —— #325 登录页三入口词形锚测（token/账号密码/SSO 并列）。
import test from 'node:test';
import assert from 'node:assert/strict';

import { loginScreenHtml } from '../src/screens/login.js';

test('登录页三入口并列（#325：按用户选择路由，不猜）', () => {
  const html = loginScreenHtml();
  assert.match(html, /data-sso-login/);          // ① SSO 入口
  assert.match(html, /data-login-token/);        // ② token 入口（既有 builtin 面）
  assert.match(html, /data-login-password/);     // ③ 账号密码入口（users 存储密码面）
  assert.match(html, /data-login-pw-user/);
  assert.match(html, /data-login-pw\b/);
});

test('无用户提示词形在案（503 → 「未设置用户，先用 token」）', async () => {
  const src = await import('node:fs').then(fs => fs.readFileSync(new URL('../src/screens/login.js', import.meta.url), 'utf8'));
  assert.match(src, /未设置用户/);
  assert.match(src, /先用 token/);
});

test('SSO 跳转透传 next（登录后回原视图）', async () => {
  const src = await import('node:fs').then(fs => fs.readFileSync(new URL('../src/screens/login.js', import.meta.url), 'utf8'));
  assert.match(src, /'\/#' \+ next/);
});
