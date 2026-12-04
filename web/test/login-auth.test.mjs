// login-auth.test.mjs —— T-SEC-01 登录页 token/next 词形纯函数机械直测。
import test from 'node:test';
import assert from 'node:assert/strict';

import { loginNextFromHash, nextToHash, loginErrorFromHash, subjectFromMe } from '../src/screens/login.js';

test('loginNextFromHash 取合法 next', () => {
  assert.equal(loginNextFromHash('#/login?next=%2Fobjects'), '/objects');
  assert.equal(loginNextFromHash('#/login'), '');
  assert.equal(loginNextFromHash('#/login?next=//evil.com'), ''); // 防外跳
  assert.equal(loginNextFromHash('#/login?next=https://x'), '');
});

test('nextToHash 视图词 → hash 路由词', () => {
  assert.equal(nextToHash('/objects'), '#/objects');
  assert.equal(nextToHash('/objects?scope=global'), '#/objects?scope=global');
  assert.equal(nextToHash(''), '#/home');
  assert.equal(nextToHash('//evil.com'), '#/home');
});

test('loginErrorFromHash 既有词形不回归', () => {
  assert.equal(loginErrorFromHash('#/login?error=x%20y'), 'x y');
});

test('subjectFromMe 只挑权限字段', () => {
  const s = subjectFromMe({ user: 'u', display: 'U', roles: ['r'], groups: ['g'], extra: 1 });
  assert.deepEqual(s, { user: 'u', roles: ['r'], groups: ['g'] });
});
