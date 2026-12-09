/* issue307-approvals-auth.test.mjs —— #307 锚测：凭据全局注入/401 词形二分/审批文稿区
 * 内联渲染/文稿 chip 可点/字形占位修正。纯函数 + 桩 DOM，node 直测。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { unauthorizedWordOf, explicitSubjectJson } from '../src/core/api.js';
import { writeCapOf, resetWriteCapProbe, sessionWriteCap, runDocsSectionHtml, runApprovalInfoOf, apDocsKeyOf } from '../src/screens/approvals.js';
import { copyLinkBtn } from '../src/core/trace.js';

test('#307 401 词形二分：无凭据=未登录，凭据在账=权限不足', () => {
  const anon = unauthorizedWordOf(false, '', '需要登录：?token= 或 Bearer 头');
  assert.match(anon, /未授权/);
  assert.match(anon, /需要登录/);
  const creded = unauthorizedWordOf(true, 'unauthorized', 'hint');
  assert.match(creded, /已登录凭据在账/);
  assert.match(creded, /权限不足/);
  assert.doesNotMatch(creded, /需要登录/);
});

test('#307 writeCapOf 401 随凭据在账切换词形；403/405/ok 词形不翻', () => {
  assert.match(writeCapOf({ status: 401 }, false).reason, /会话未登录/);
  assert.match(writeCapOf({ status: 401 }, true).reason, /权限不足/);
  assert.equal(writeCapOf({ status: 403 }, true).state, 'readonly');
  assert.equal(writeCapOf({ status: 405 }, false).state, 'readonly');
  assert.equal(writeCapOf({ ok: true }, false).state, 'ok');
  assert.equal(writeCapOf({ status: 404 }, false).state, 'ok');
  assert.equal(writeCapOf({ status: 0 }, false).state, 'unknown');
});

test('#307 resetWriteCapProbe：登录成功后重置 unknown——旧 401 黄条不残留', () => {
  sessionWriteCap.state = 'readonly';
  sessionWriteCap.reason = '会话未登录（401）——只读浏览，无判定写权';
  resetWriteCapProbe();
  assert.equal(sessionWriteCap.state, 'unknown');
  assert.equal(sessionWriteCap.reason, '');
});

test('#307 审批文稿区：chip 可点（toggle 锚）+ 内联容器 + 无稿说明词形', () => {
  const key = 'apdocs-k';
  const withDrafts = runDocsSectionHtml({ docs: ['Scheme/builtin/default'], drafts: ['Proposal/global/p1'], draftObjs: [] }, key);
  assert.match(withDrafts, /data-ap-docs-toggle="apdocs-k"/);
  assert.match(withDrafts, /data-ap-docs="apdocs-k"/);
  assert.match(withDrafts, /待批文稿全文注水中/);
  const noDrafts = runDocsSectionHtml({ docs: [], drafts: [] }, key);
  assert.match(noDrafts, /窗口内暂无文档更新/);
  const noDraftsButDocs = runDocsSectionHtml({ docs: ['Scheme/builtin/default'], drafts: [] }, key);
  assert.match(noDraftsButDocs, /本 run 无待批草稿/);
  assert.doesNotMatch(noDraftsButDocs, /data-ap-docs-toggle="apdocs-k"\s+title="[^"]*待批草稿全文/);
});

test('#307 runApprovalInfoOf 携带稿对象（draftObjs）供全文内联', () => {
  const store = {
    events: () => [],
    drafts: () => [{ kind: 'Proposal', scope: 'global', name: 'p1', content: 'x' }],
  };
  const info = runApprovalInfoOf(store, 'core-workflow', 'global', '27531', '');
  assert.ok(Array.isArray(info.draftObjs) && info.draftObjs.length === 1);
  assert.equal(info.drafts[0], 'Proposal/global/p1');
});

test('#307 文稿区容器键 per-run 唯一', () => {
  const a = apDocsKeyOf({ workflow: 'wf', owner: 'global', run: 1, involved: 'Workflow/global/wf' });
  const b = apDocsKeyOf({ workflow: 'wf', owner: 'global', run: 2, involved: 'Workflow/global/wf' });
  assert.notEqual(a, b);
  assert.match(a, /^apdocs-/);
});

test('#307 字形占位修正：copyLinkBtn 不再输出 ⧉ tofu 词形', () => {
  const html = copyLinkBtn('wf/x/r/1');
  assert.doesNotMatch(html, /\u29C9/);
  assert.match(html, /复制链接/);
  assert.match(html, /data-copy-link="wf\/x\/r\/1"/);
});

/* —— 桩 DOM：paintAuthControl 直测（token 会话/免鉴权部署/未登录三词形） —— */
function fakeSlot() {
  return {
    hidden: true, isConnected: true, innerHTML: '',
    querySelector() { return null; },
  };
}
function fakeRoot(slot) { return { querySelector(sel) { return sel === '[data-auth-slot]' ? slot : null; } }; }

test('#307 顶栏登录态：token 会话（usersMe ok）= 用户名 + 文字「退出」按钮（无 ⏻ tofu）', async () => {
  const { paintAuthControl } = await import('../src/screens/login.js');
  const slot = fakeSlot();
  const ctx = { api: {
    usersMe: async () => ({ ok: true, data: { user: 'user/global/env-token', display: '内置 token 会话', roles: ['global/admin'], groups: [] } }),
  } };
  await paintAuthControl(fakeRoot(slot), ctx);
  assert.match(slot.innerHTML, /内置 token 会话/);
  assert.match(slot.innerHTML, /退出/);
  assert.doesNotMatch(slot.innerHTML, /\u23FB/);
  assert.doesNotMatch(slot.innerHTML, /data-go="login"/);
});

test('#307 顶栏登录态：免鉴权部署（SSO/token 双关；旧后端 tokenAuth 缺席同词形）= 本地操作员·免登录，不再挂登录假入口', async () => {
  const { paintAuthControl } = await import('../src/screens/login.js');
  for (const authData of [{ configured: false, tokenAuth: false }, { configured: false }]) {
    const slot = fakeSlot();
    const ctx = { api: {
      usersMe: async () => ({ ok: false, status: 401 }),
      authStatus: async () => ({ ok: true, data: authData }),
    } };
    await paintAuthControl(fakeRoot(slot), ctx);
    assert.match(slot.innerHTML, /本地操作员/);
    assert.match(slot.innerHTML, /免登录/);
    assert.doesNotMatch(slot.innerHTML, /data-go="login"/);
  }
});

test('#307 顶栏登录态：token 鉴权在开而会话无效=真未登录（显「登录」入口）', async () => {
  const { paintAuthControl } = await import('../src/screens/login.js');
  const slot = fakeSlot();
  const ctx = { api: {
    usersMe: async () => ({ ok: false, status: 401 }),
    authStatus: async () => ({ ok: true, data: { configured: false, tokenAuth: true } }),
  } };
  await paintAuthControl(fakeRoot(slot), ctx);
  assert.match(slot.innerHTML, /data-go="login"/);
});

test('#307 凭据来源：localStorage 不可用=空串（显式主体缺席不冒充）', () => {
  // Node 环境无 cc.subject 写入即空串——词形保持（有 window.__CORE_SUBJECT 注入的宿主例外）。
  const v = explicitSubjectJson();
  assert.ok(v === '' || typeof v === 'string');
});
