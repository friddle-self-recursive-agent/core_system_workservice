/* issue543-pending-parity.test.mjs —— #543 五处待审数字同源收口（复发性劈叉回归锚）：
 * ① 同一时刻五处同值：侧栏徽标（approvalBadge→pendingCountOf）== 审批页权限 tab +
 *    工作流 tab（permAll/wfAll 长度）== 总览胶囊（welcome pendingCountOf）==
 *    GET /v1/inbox approvals.items.length（pendingItems 行集权威）；
 * ② 判定后五处同步递减：出队一行 → badge/tab/胶囊/inbox 同减，30s TTL 内无旧值复活；
 * ③ 竞态锚：旧 snapshot 晚到（asOf 更早）不覆盖新账——rememberPendingInbox 代次闸
 *    + fetchPendingInbox 响应回写同闸（notification.md §6 规则 7 判定句③）；
 * ④ 域判别同形：attention 占位行与真详情行同 key 词形 → 同 domain/scope——tab 计数
 *    不因本地详情缺席而与投影分家（R-ENG-20 badge/tab/API 字段同源同值）。
 * 文档依据：core_design concepts/notification.md §6 规则 7 + rule_eng.md R-ENG-20。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  pendingCountOf, rememberPendingInbox, cachedPendingInbox, invalidatePendingCounts,
  fetchPendingInbox, inboxNotOlderThan, inboxAsOfOf,
} from '../src/core/pending-counts.js';
import { pendingItems, domainOf, pendingItemScope } from '../src/screens/approvals.js';
import { render as approvalsRender } from '../src/screens/approvals.js';
import { render as welcomeRender } from '../src/screens/welcome.js';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const WEB = fileURLToPath(new URL('../', import.meta.url));
const read = (p) => readFileSync(new URL(p.replace(/^web\//, ''), new URL('file://' + WEB)), 'utf8');

function ctxOf(tag) {
  const drafts = [
    { kind: 'Workflow', scope: 'global', name: tag + '-live', fieldManager: 'agent:probe' },
  ];
  const runs = [{ workflow: 'wf-a', run: 1, status: 'suspended', phase: 'AwaitingApproval', ownerScope: 'svc-a' }];
  const proposals = [{ name: tag + '-prop', scope: 'global', status: 'submitted' }];
  const events = [{ id: tag + '-ev', type: 'ApprovalNeeded', involved: 'Goal/global/n', scope: 'svc-a' }];
  const store = {
    drafts: () => drafts, runs: () => runs, proposals: () => proposals, events: () => events,
    objects: () => [], tasks: () => [], sessions: () => [],
    inbox: () => cachedPendingInbox(),
  };
  // 渲染面的异步注水钩子（diff/hydrate/loop 现读）全部诚实缺席态——测试只取计数面。
  const api = {
    draft: async () => ({ ok: false, status: 404 }),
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

/** 服务端投影行集（inbox.approvals.items——与本地详情 key 同形的权威账）。 */
function serverRows(tag, n) {
  const all = [
    { key: 'draft|Workflow|global|' + tag + '-live', scope: 'global', name: tag + '-live', kind: 'Workflow', title: '草稿待审', link: '#/approvals' },
    { key: 'run|wf-a#1', scope: 'svc-a', name: 'wf-a', kind: 'workflow', run: 1, title: 'run 闸待批', link: '#/approvals' },
    { key: 'proposal|global|' + tag + '-prop', scope: 'global', name: tag + '-prop', kind: 'Proposal', title: '提案待批', link: '#/approvals' },
    { key: 'ev|' + tag + '-ev', scope: 'svc-a', name: 'n', kind: 'event', title: '审批待办', link: '#/approvals' },
  ];
  return all.slice(0, n);
}

test('#543 ①五处同值：badge==权限tab+工作流tab==总览胶囊==inbox approvals.items.length', () => {
  invalidatePendingCounts();
  const restore = fakeDom();
  try {
    const tag = 'p543a';
    const ctx = ctxOf(tag);
    // 服务端投影=唯一权威账（4 行：1 权限稿 + 1 run + 1 提案 + 1 事件）。
    rememberPendingInbox({ asOf: '2026-12-20T10:00:00Z', count: 4, approvals: { items: serverRows(tag, 4), pending: 4, count: 9 } });
    const items = pendingItems(ctx);
    const n = pendingCountOf(cachedPendingInbox());
    assert.equal(items.length, 4, 'pendingItems=服务端投影行数（权威账）');
    assert.equal(n, 4);
    // 侧栏徽标与审批页/总览读同一 pendingCountOf —— 值必须等于投影行数。
    assert.equal(n, cachedPendingInbox().approvals.items.length, 'badge 值==inbox items.length');
    // tab 计数（提案+权限+工作流）=同一行集按域拆分的长度和——分家即劈叉回归。
    const prop = items.filter((it) => domainOf(it) === 'proposal');
    const perm = items.filter((it) => domainOf(it) === 'permission');
    const wf = items.filter((it) => domainOf(it) === 'workflow');
    assert.equal(prop.length + perm.length + wf.length, items.length, '三域合计=清单全长（零失域行）');
    assert.equal(prop.length, 2, '提案域=草稿+提案（key 词形判域）');
    assert.equal(perm.length, 0, '权限域=授权申请（本账无授权申请）');
    assert.equal(wf.length, 2, '工作流域=run+事件');
    // 总览胶囊：系统视角读同一缓存账同一函数。
    const elW = fakeEl(), elA = fakeEl();
    welcomeRender(elW, ctx);
    approvalsRender(elA, ctx);
    const pill = /class="dash-pill[^>]*data-go="approvals"[^>]*>[\s\S]*?<b class="mono">(\d+)<\/b>/.exec(elW.innerHTML);
    assert.ok(pill, '总览胶囊在册');
    assert.equal(Number(pill[1]), 4, '总览胶囊==投影行数');
    const apN = /data-ap-count[^>]*>[\s\S]*?<b>(\d+)<\/b>/.exec(elA.innerHTML);
    assert.ok(apN, '审批页计数锚在册');
    assert.equal(Number(apN[1]), 4, '审批页计数==投影行数');
  } finally { restore(); invalidatePendingCounts(); }
});

test('#543 ②判定后五处同步递减，30s TTL 内无旧值复活', () => {
  invalidatePendingCounts();
  const restore = fakeDom();
  try {
    const tag = 'p543b';
    const ctx = ctxOf(tag);
    rememberPendingInbox({ asOf: '2026-12-20T10:00:00Z', approvals: { items: serverRows(tag, 4), pending: 4 } });
    assert.equal(pendingItems(ctx).length, 4);
    // 判定一件（事件行出队）→ 服务端新账 3 行；TTL 未过期时 snapshot 旧账回写不得复活 4。
    rememberPendingInbox({ asOf: '2026-12-20T10:01:00Z', approvals: { items: serverRows(tag, 3), pending: 3 } });
    assert.equal(pendingItems(ctx).length, 3, '新账生效');
    assert.equal(pendingCountOf(cachedPendingInbox()), 3, 'badge/tab/胶囊读同一新账');
    // 30s 内旧 snapshot（更早 asOf，含已判定行）晚到——必须被代次闸拦下。
    rememberPendingInbox({ asOf: '2026-12-20T09:59:00Z', approvals: { items: serverRows(tag, 4), pending: 4 } });
    assert.equal(pendingCountOf(cachedPendingInbox()), 3, '旧 snapshot 不复活（30s 内无旧值）');
    assert.equal(pendingItems(ctx).length, 3, '清单不复活已判定行');
  } finally { restore(); invalidatePendingCounts(); }
});

test('#543 ③代次闸纯函数：asOf 可比判新旧，无时间证据保守放行', () => {
  const fresh = { asOf: '2026-12-20T10:01:00Z', approvals: { items: [] } };
  const stale = { asOf: '2026-12-20T09:59:00Z', approvals: { items: [{}] } };
  assert.equal(inboxNotOlderThan(stale, fresh), false, 'asOf 早于当前账=旧（拒绝）');
  assert.equal(inboxNotOlderThan(fresh, stale), true, 'asOf 晚于当前账=新（放行）');
  assert.equal(inboxNotOlderThan(fresh, null), true, '无当前缓存=放行（首帧必进）');
  assert.equal(inboxNotOlderThan(null, fresh), false, '无效载荷=拒绝');
  // 双方都无 asOf：回退本地收件时刻（__at 内部标记）——同刻并列放行、早于拒绝。
  const a = { approvals: { items: [] }, __at: 1000 };
  const b = { approvals: { items: [{}] }, __at: 900 };
  assert.equal(inboxNotOlderThan(b, a), false, '本地时刻早于缓存=旧');
  assert.equal(inboxNotOlderThan(a, b), true, '本地时刻晚于缓存=新');
  assert.equal(inboxAsOfOf({ asOf: '2026-12-20T10:00:00Z' }), Date.parse('2026-12-20T10:00:00Z'));
  assert.equal(inboxAsOfOf({}), 0, '无 asOf 且无回退=0');
});

test('#543 ③fetchPendingInbox 响应回写同闸：晚到旧响应不覆盖判定后新账', async () => {
  invalidatePendingCounts();
  try {
    let resolveOld;
    const oldReq = fetchPendingInbox({ inbox: () => new Promise((r) => { resolveOld = r; }) });
    // 判定动作先落新账（新 asOf）。
    rememberPendingInbox({ asOf: '2026-12-20T10:01:00Z', approvals: { items: [], pending: 0 } });
    // 在途旧响应此刻才回来（asOf 更早、行数更多）——同闸拒绝，不得复活旧数。
    resolveOld({ ok: true, data: { asOf: '2026-12-20T09:59:00Z', approvals: { items: [{}], pending: 1 } } });
    const got = await oldReq;
    assert.equal(pendingCountOf(got), 0, '晚到旧响应被代次闸拦下');
    assert.equal(pendingCountOf(cachedPendingInbox()), 0, '缓存保持判定后新账');
  } finally { invalidatePendingCounts(); }
});

test('#543 ④域/scope 同形：attention 占位行与真详情行同 key 同域同 scope', () => {
  const placeholder = { kind: 'attention', key: 'draft|Workflow|global|d1', attention: { scope: 'global', title: '草稿待审' } };
  const detail = { kind: 'draft', key: 'draft|Workflow|global|d1', draft: { kind: 'Workflow', scope: 'global', name: 'd1' } };
  assert.equal(domainOf(placeholder), 'proposal', '占位行按 key 词形判域');
  assert.equal(domainOf(detail), 'proposal', '详情行同域');
  assert.equal(pendingItemScope(placeholder), 'global');
  assert.equal(pendingItemScope(detail), 'global', '详情行 scope 与投影行一致（key 段位=构造单点）');
  const runPh = { kind: 'attention', key: 'run|wf-a#1', attention: { scope: 'svc-a' } };
  assert.equal(domainOf(runPh), 'workflow', 'run 词形=工作流域');
  const runDetail = { kind: 'run', key: 'run|wf-a#1', run: { workflow: 'wf-a', run: 1, ownerScope: 'svc-a' } };
  assert.equal(domainOf(runDetail), 'workflow');
  assert.equal(pendingItemScope(runDetail), 'svc-a');
  // 真 kind 行 key 词形判据：显式 kind 优先不受影响（兼容旧夹具）。
  assert.equal(domainOf({ kind: 'bind', key: '' }), 'workflow');
  assert.equal(pendingItemScope({ kind: 'bind', key: '' }), 'global');
});

test('#543 源码锚：badge/快照回写/响应回写三面同闸在册（词形锚）', () => {
  const pc = read('web/src/core/pending-counts.js');
  assert.match(pc, /inboxNotOlderThan\(inbox, cache\.inbox\)/, 'rememberPendingInbox 代次闸在册');
  assert.match(pc, /if \(inflight === request\) rememberPendingInbox\(data\)/, 'fetch 响应回写走同一闸');
  assert.doesNotMatch(pc, /classes\.ApprovalNeeded/, '第二口径（classes 回退）已退役——pendingCountOf 零 classes 读');
  const model = read('web/src/screens/approvals-model.js');
  assert.match(model, /\^\(draft\|proposal\)\\\|/, '提案域 key 词形在册');
  assert.match(model, /\^authreq\\\|/, '权限域 key 词形在册');
});
