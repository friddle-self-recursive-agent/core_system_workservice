/* tui01-nav-pending.test.mjs —— T-UI-01（2026-12-04）机械回归：
 * ① 待处理计数单一事实源（pending-counts.js：GET /v1/inbox 口径 + 30s 缓存共享）；
 * ② 侧栏重组压减（19 项 → ~8 组，路由词零变化，子组折叠复用 foldState 形态）；
 * ③ #/docs、#/obj 默认 scope=all（无显式投影不再落字母序首个 scope）；
 * ④ Provider 只读页带「编辑」入口（复用 #/obj/Provider/<scope>/<name> 路由）；
 * ⑤ 全站零「（降级）」「（规则 1）」黑话展示。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  pendingCountOf, inboxTotalOf, pendingCountsOf, fetchPendingInbox, invalidatePendingCounts,
  rememberPendingInbox, cachedPendingInbox,
} from '../src/core/pending-counts.js';

const root = new URL('../../', import.meta.url);
const read = (p) => readFileSync(new URL(p, root), 'utf8');

test('T-UI-01 pendingCountOf：approvals.items.length 优先，缺席回退 approvals.pending，缺席=0', () => {
  assert.equal(pendingCountOf(null), 0);
  assert.equal(pendingCountOf({}), 0);
  // #543：唯一口径=服务端投影行数 items.length；items 缺席回退 pending（同投影计数面）。
  assert.equal(pendingCountOf({ approvals: { items: [{}, {}, {}], pending: 3, count: 9 }, classes: { ApprovalNeeded: 4 } }), 3);
  assert.equal(pendingCountOf({ approvals: { pending: 3, count: 9 }, classes: { ApprovalNeeded: 4 } }), 3);
  // #543 明示：approvals.count=判定账全集、classes.NeedsHuman/reports=观测报告——不进待办。
  assert.equal(pendingCountOf({ approvals: { count: 5 }, classes: { ApprovalNeeded: 4, DocReview: 2 } }), 0);
  assert.equal(pendingCountOf({ count: 7, classes: { DocReview: 2 } }), 0);
  assert.equal(inboxTotalOf({ count: 6 }), 6);
  assert.equal(inboxTotalOf(null), 0);
  assert.deepEqual(pendingCountsOf({ approvals: { pending: 2 }, count: 5 }), { pending: 2, total: 5 });
});

test('T-UI-01 fetchPendingInbox：读 api.inbox，30s 缓存共享（第二次零请求），失败保留旧值', async () => {
  invalidatePendingCounts();
  let calls = 0;
  const api = { inbox: async () => { calls++; return { ok: true, data: { count: 6, approvals: { pending: 6 }, classes: { ApprovalNeeded: 6 } } }; } };
  const a = await fetchPendingInbox(api);
  const b = await fetchPendingInbox(api);
  assert.equal(calls, 1, '同一 TTL 窗口共享同一响应');
  assert.deepEqual(pendingCountsOf(a), { pending: 6, total: 6 });
  assert.deepEqual(pendingCountsOf(b), { pending: 6, total: 6 });
  const bad = { inbox: async () => { throw new Error('boom'); } };
  const c = await fetchPendingInbox(bad);
  assert.deepEqual(pendingCountsOf(c), { pending: 6, total: 6 }, '拉取失败=保留旧缓存，');
});

test('审批后到达的旧请求不会恢复已处理的提醒，缓存过期后可再次读取', async () => {
  invalidatePendingCounts();
  let finish;
  const request = fetchPendingInbox({ inbox: () => new Promise(resolve => { finish = resolve; }) });
  rememberPendingInbox({ approvals: { pending: 0 } });
  finish({ ok: true, data: { approvals: { pending: 1 } } });
  assert.equal(pendingCountOf(await request), 0);
  assert.equal(pendingCountOf(cachedPendingInbox()), 0);
  const now = Date.now;
  try {
    let calls = 0;
    const api = { inbox: async () => ({ ok: true, data: { approvals: { pending: ++calls } } }) };
    Date.now = () => now() + 31000;
    assert.equal(pendingCountOf(await fetchPendingInbox(api)), 1);
    Date.now = () => now() + 62000;
    assert.equal(pendingCountOf(await fetchPendingInbox(api)), 2);
  } finally {
    Date.now = now;
    invalidatePendingCounts();
  }
});

test('系统、对象和运行时按使用场景归组，秘密管理与 Alias 相邻', () => {
  const main = read('web/src/main.js');
  const treeSrc = main.match(/const NAV_TREE = \[[\s\S]*?\n  \},\n/);
  assert.ok(treeSrc);
  const routes = group => [...group.matchAll(/\['([^']+)', '/g)].map(match=>match[1]);
  assert.deepEqual(routes(treeSrc[0].split('{ label:')[0]).slice(0,2), ['home','tasks']);
  const groups = Object.fromEntries([...treeSrc[0].matchAll(/\{ label: '([^']+)', icon: '[^']+', items: \[([\s\S]*?)\n      \] \}/g)]
    .map(([,name,items])=>[name,routes(items)]));
  assert.deepEqual(groups['系统管理'],['concepts','designdoc','work-traces']);
  assert.deepEqual(groups['对象编辑'],['obj','chatlist','tree','workflow-design','system/providers','secrets','aliases']);
  assert.deepEqual(groups['运行时'],['workflows','activity/events','activity/reports','activity/approvals','activity/sessions']);
  assert.match(treeSrc[0], /\['chatlist', '会话列表',/);
  assert.doesNotMatch(treeSrc[0], /\['(?:welcome|skills|providers|connectors|report|builtins)',/);
  for(const route of ['approvals','chatlist','agent-design','proposals','tags','builtins','events']) {
    assert.ok(main.includes(".route('" + route + "'"),route+' 深链必须保留');
  }
  assert.match(treeSrc[0], /label: '设置', icon: '⚙', items: Object\.entries\(SETTINGS_SECTIONS\)/);
  assert.doesNotMatch(treeSrc[0], /label: '(?:常用|更多)'/);
  /* 豆腐块字形清零（💬⑃⧉ 在无 emoji 字体的环境渲染为 ▯）。 */
  assert.ok(!/💬|⑃|⧉/.test(treeSrc[0]), 'NAV 内零豆腐块字形');
});

test('T-UI-01 全站源码零豆腐块字形 / 零黑话展示', () => {
  const files = ['src/main.js', 'src/screens/home.js', 'src/screens/objects.js',
    'src/core/ux11.js', 'src/screens/welcome.js'];
  for (const f of files) {
    const s = read('web/' + f);
    assert.ok(!/💬|⑃|⧉/.test(s), f + ' 零豆腐块字形');
    assert.ok(!s.includes('（降级）'), f + ' 零「（降级）」展示');
    assert.ok(!s.includes('（规则 1）'), f + ' 零「（规则 1）」展示');
    assert.ok(!s.includes('原首页对话入口'), f + ' 零内部黑话展示');
  }
});

test('对象编辑的会话列表和运行时的 Agent 会话各自只选中自己的入口', () => {
  const src = read('web/src/main.js');
  const code = src.slice(src.indexOf('function navRouteOf('), src.indexOf('function navItemHtml('));
  const router = { current: { route: 'activity', params: { dimension: 'sessions' } } };
  const active = Function('router', code + '\nreturn activeNavRoute;')(router);
  for (const route of ['chatlist', 'chat', 'session']) {
    assert.equal(active('chatlist', route), true);
    assert.equal(active('activity/sessions', route), false);
  }
  for (const current of [router.current, { route: 'headless', params: {} }, { route: 'doc', params: { kind: 'SessionLog' } }]) {
    router.current = current;
    assert.equal(active('activity/sessions'), true);
    assert.equal(active('chatlist'), false);
    assert.equal(active('activity/events'), false);
  }
});
