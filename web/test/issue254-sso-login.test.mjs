/* issue254-sso-login.test.mjs —— #254 SSO 登录页机械验收：
 * ①#/login 页两种登录入口（authentik SSO 主按钮 + builtin token 备选）与错误词；
 * ②回执 → X-Core-Subject 主体只挑 user/roles/groups；登录记忆/退出清理；
 * ③路由/顶栏接线与 API 端点词形（源码可判定标记——部署同步闸同锚）。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  LOGIN_ROUTE, loginErrorFromHash, subjectFromMe, rememberSubject, forgetSubject, loginScreenHtml,
} from '../src/screens/login.js';
import { createApi, setSSOConfigured, explicitSubjectJson, defaultSubjectJson } from '../src/core/api.js';

const SRC = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');

test('#254 ①登录页：SSO 主路径 + builtin token 备选 + 错误词可见', () => {
  const html = loginScreenHtml('authentik state 无效/过期（重新发起登录）');
  assert.match(html, /data-cc-login="1"/);
  assert.match(html, /data-sso-login="1"/);
  assert.match(html, /authentik/);
  assert.match(html, /data-login-token="1"/);
  assert.match(html, /type="password"/);
  assert.match(html, /data-login-error="1"/);
  assert.match(html, /state 无效/);
  assert.doesNotMatch(html, /client_secret|clientSecret/i, '登录页不落任何凭据词');
  assert.equal(LOGIN_ROUTE, 'login');
});

test('#254 ②错误词解析 / 主体投影 / 登录记忆', () => {
  assert.equal(loginErrorFromHash('#/login?error=bad%20state'), 'bad state');
  assert.equal(loginErrorFromHash('#/home'), '');
  assert.equal(loginErrorFromHash('#/login?x=1'), '');
  const subj = subjectFromMe({
    user: 'user/global/friddle', display: 'friddle',
    roles: ['role/global/admin'], groups: ['fio-admin'], lastSeen: '2026-12-02T00:00:00Z',
  });
  assert.deepEqual(subj, { user: 'user/global/friddle', roles: ['role/global/admin'], groups: ['fio-admin'] });
  assert.equal(subj.display, undefined, '主体头不夹带展示字段');
  const mem = new Map();
  const prev = globalThis.localStorage;
  globalThis.localStorage = {
    getItem: (k) => (mem.has(k) ? mem.get(k) : null),
    setItem: (k, v) => mem.set(k, String(v)),
    removeItem: (k) => mem.delete(k),
  };
  try {
    rememberSubject({ user: 'user/global/friddle', roles: ['role/global/admin'] });
    const raw = JSON.parse(mem.get('cc.subject'));
    assert.equal(raw.user, 'user/global/friddle');
    assert.deepEqual(raw.roles, ['role/global/admin']);
    forgetSubject();
    assert.equal(mem.has('cc.subject'), false, '退出应清理主体（写面回缺省路径）');
  } finally {
    if (prev === undefined) delete globalThis.localStorage; else globalThis.localStorage = prev;
  }
});

test('#254 ②b SSO 已配置时未登录写面不落缺省操作员', async () => {
  const calls = [];
  const prevFetch = globalThis.fetch;
  globalThis.fetch = async (url, opts) => {
    calls.push({ url: String(url), headers: (opts && opts.headers) || {} });
    return { ok: true, status: 200, text: async () => '{}' };
  };
  try {
    assert.equal(explicitSubjectJson(), '', '无显式主体=空串（不冒充）');
    const api = createApi('');
    setSSOConfigured(false);
    await api.usersLogin('user/global/builtin-user', 'tok');
    assert.equal(calls.at(-1).headers['X-Core-Subject'], defaultSubjectJson(), '未配 SSO=单机缺省操作员路径保留');
    setSSOConfigured(true);
    await api.usersLogin('user/global/builtin-user', 'tok');
    assert.equal(calls.at(-1).headers['X-Core-Subject'], undefined, 'SSO 已配置且未登录=不落缺省主体（交服务端 401/403）');
    assert.equal(calls.at(-1).headers['Content-Type'], 'application/json', 'JSON 写面头不受影响');
  } finally {
    setSSOConfigured(false);
    if (prevFetch === undefined) delete globalThis.fetch; else globalThis.fetch = prevFetch;
  }
});

test('#254 ③路由/顶栏/API 端点接线（源码可判定）', () => {
  const main = SRC('../src/main.js');
  assert.match(main, /route\('login'/);
  assert.match(main, /data-auth-slot/);
  assert.match(main, /paintAuthControl/);
  const api = SRC('../src/core/api.js');
  assert.match(api, /usersMe:/);
  assert.match(api, /usersLogin:/);
  assert.match(api, /authLoginUrl:/);
  assert.match(api, /authLogout:/);
  assert.match(api, /authStatus:/);
  assert.match(api, /v1\/auth\/login-url/);
  assert.match(api, /X-Core-Subject/, '写面主体头保持');
  const sync = SRC('../check-deploy-sync.mjs');
  assert.match(sync, /issue: 254/, '部署同步闸应有 #254 可判定标记');
});
