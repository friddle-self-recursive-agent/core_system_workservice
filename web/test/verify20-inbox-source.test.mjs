/* verify20 —— #20 收件箱计数/清单/死稿同源复核：
 * 同一时刻渲染 welcome 与 approvals，两页计数必须相等且等于 pendingItems 长度；
 * 死稿出队后两页同减、welcome「最近需要的审批」区不再露出死稿行。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { pendingItems, draftKey, dequeueDeadDraft } from '../src/screens/approvals.js';
import { render as approvalsRender } from '../src/screens/approvals.js';
import { inboxCountOf, render as welcomeRender } from '../src/screens/welcome.js';

function ctxOf(tag) {
  const drafts = [
    { kind: 'Workflow', scope: 'global', name: tag + '-live', fieldManager: 'agent:probe' },
    { kind: 'DocReview', scope: 'global', name: tag + '-dead', fieldManager: 'agent:probe' },
  ];
  const runs = [{ workflow: 'wf-a', run: 1, status: 'suspended' }];
  const proposals = [{ name: tag + '-prop', scope: 'global', status: 'submitted' }];
  const events = [{ id: tag + '-ev', type: 'ApprovalNeeded', involved: 'Goal/global/n' }];
  const store = {
    drafts: () => drafts, runs: () => runs, proposals: () => proposals, events: () => events,
    objects: () => [], tasks: () => [], sessions: () => [],
    inbox: () => ({ total: 52, items: Array.from({ length: 52 }, (_, i) => ({ digest: '陈旧行 ' + i })) }),
  };
  const api = {
    draft: async () => ({ ok: true, data: { content: '' } }),
    object: async () => ({ ok: false, status: 404 }),
    approvals: async () => ({ ok: true, data: { approvals: [] } }),
    loopCurrent: async () => ({ ok: true, data: {} }),
    sessions: async () => ({ ok: true, data: { items: [] } }),
    eventPub: async () => ({ ok: true }),
  };
  return { store, api, params: {}, go: () => {} };
}

function fakeEl() {
  return {
    innerHTML: '', isConnected: true,
    querySelector: () => null, querySelectorAll: () => [],
    addEventListener: () => {}, getAttribute: () => null,
  };
}

function fakeDom() {
  const prev = { document: globalThis.document, CSS: globalThis.CSS, location: globalThis.location };
  globalThis.document = { querySelector: () => null, querySelectorAll: () => [] };
  globalThis.CSS = { escape: (s) => String(s) };
  globalThis.location = { hash: '#/welcome' };
  return () => {
    if (prev.document === undefined) delete globalThis.document; else globalThis.document = prev.document;
    if (prev.CSS === undefined) delete globalThis.CSS; else globalThis.CSS = prev.CSS;
    if (prev.location === undefined) delete globalThis.location; else globalThis.location = prev.location;
  };
}

function welcomeInboxNum(html) {
  /* #383：大数字统计卡退役——收件箱计数改读顶部窄条胶囊（同一 pendingCountOf/inboxCountOf 单源）。 */
  const m = /class="dash-pill[^>]*data-go="inbox"[^>]*>[\s\S]*?<b class="mono">(\d+)<\/b>/.exec(html);
  assert.ok(m, 'welcome 收件箱计数胶囊在册');
  return Number(m[1]);
}

function approvalsNum(html) {
  const m = /data-ap-count[^>]*>[\s\S]*?<b>(\d+)<\/b>/.exec(html);
  assert.ok(m, 'approvals 待你处理计数在册');
  return Number(m[1]);
}

test('#20 同一时刻两页数字相同且=pendingItems 长度（raw inbox 52 不冒充待办）', () => {
  const restore = fakeDom();
  try {
    const ctx = ctxOf('v20-parity');
    const elW = fakeEl(), elA = fakeEl();
    welcomeRender(elW, ctx);
    approvalsRender(elA, ctx);
    const expect = pendingItems(ctx).length;
    assert.equal(expect, 5, '2 稿 + 1 run + 1 提案 + 1 事件');
    assert.equal(welcomeInboxNum(elW.innerHTML), expect);
    assert.equal(approvalsNum(elA.innerHTML), expect);
    assert.equal(inboxCountOf(ctx), expect);
  } finally { restore(); }
});

test('#20 死稿出队：两页计数同减，welcome 审批区不再露出死稿行', () => {
  const restore = fakeDom();
  try {
    const ctx = ctxOf('v20-dead');
    const dead = ctx.store.drafts().find((d) => d.name.endsWith('-dead'));
    const elW1 = fakeEl(), elA1 = fakeEl();
    welcomeRender(elW1, ctx);
    approvalsRender(elA1, ctx);
    const before = pendingItems(ctx).length;
    assert.match(elW1.innerHTML, /v20-dead-dead/, '出队前死稿在 welcome 审批区');

    dequeueDeadDraft(dead);
    assert.ok(!pendingItems(ctx).some((it) => it.key === draftKey(dead)), '清单除名');

    const elW2 = fakeEl(), elA2 = fakeEl();
    welcomeRender(elW2, ctx);
    approvalsRender(elA2, ctx);
    assert.equal(welcomeInboxNum(elW2.innerHTML), before - 1, 'welcome 数字同减');
    assert.equal(approvalsNum(elA2.innerHTML), before - 1, 'approvals 数字同减');
    assert.equal(welcomeInboxNum(elW2.innerHTML), approvalsNum(elA2.innerHTML), '两页仍一致');
    assert.doesNotMatch(elW2.innerHTML, /v20-dead-dead/, 'welcome 审批区不再挂「草稿不存在」死行');
  } finally { restore(); }
});
