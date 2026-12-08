/* tui01-nav-pending.test.mjs —— T-UI-01（2026-12-04）机械回归：
 * ① 待处理计数单一事实源（pending-counts.js：GET /v1/inbox 口径 + 30s 缓存共享）；
 * ② 侧栏重组压减（19 项 → ~8 组，路由词零变化，子组折叠复用 foldState 词形）；
 * ③ #/docs、#/obj 默认 scope=all（无显式投影不再落字母序首个 scope）；
 * ④ Provider 只读页带「编辑」入口（复用 #/obj/Provider/<scope>/<name> 路由）；
 * ⑤ 全站零「（降级）」「（规则 1）」黑话上屏。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  pendingCountOf, inboxTotalOf, pendingCountsOf, fetchPendingInbox, invalidatePendingCounts,
} from '../src/core/pending-counts.js';

const root = new URL('../../', import.meta.url);
const read = (p) => readFileSync(new URL(p, root), 'utf8');

test('T-UI-01 pendingCountOf：approvals.pending 优先，缺席回退 classes.ApprovalNeeded，缺席=0', () => {
  assert.equal(pendingCountOf(null), 0);
  assert.equal(pendingCountOf({}), 0);
  assert.equal(pendingCountOf({ approvals: { count: 5, pending: 3 }, classes: { ApprovalNeeded: 4 } }), 3);
  assert.equal(pendingCountOf({ classes: { ApprovalNeeded: 4, DocReview: 2 } }), 4);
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
  assert.deepEqual(pendingCountsOf(c), { pending: 6, total: 6 }, '拉取失败=保留旧缓存，不冒充 0');
});

test('T-UI-01 侧栏重组：sys ~8 组、路由词零变化、子组折叠词形与「系统底层」同款', () => {
  const main = read('web/src/main.js');
  const treeSrc = main.match(/const NAV_TREE = \[[\s\S]*?\n  \},\n/);
  assert.ok(treeSrc, 'NAV_TREE sys 段应可定位');
  const routes = ['home', 'welcome', 'tasks', 'workflows', 'proposals', 'approvals', 'events',
    'docs', 'designdoc', 'obj', 'skills', 'providers', 'connectors',
    'tree', 'tags', 'issues', 'report', 'audit', 'chatlist', 'devops-usage'];
  for (const r of routes) {
    assert.match(treeSrc[0], new RegExp("\\['" + r + "', "), '路由词保留：' + r);
  }
  /* #280 三层重构：L1 平铺 ≤5 + 折叠组 3 个；#391：分组头人话词形（前形「工作面/收纳·资产/
   * 收纳·系统」——「X面」分面词与工程行话不入界面，R-UX-3）。 */
  const groups = (treeSrc[0].match(/\{ label: '/g) || []).length;
  assert.ok(groups >= 3 && groups <= 4, 'sys 折叠组应恰为 3~4 个，实得 ' + groups);
  assert.match(treeSrc[0], /label: '常用'/);
  assert.match(treeSrc[0], /label: '资料'/);
  assert.match(treeSrc[0], /label: '系统'/);
  /* #391 验收：前形分组词零残留（tree 源内零「工作面」「收纳·」词形）。 */
  assert.ok(!/label: '工作面'/.test(treeSrc[0]), '「工作面」分组头退场');
  assert.ok(!/收纳·/.test(treeSrc[0]), '「收纳·」分组头退场');
  /* #280 验收：L1=人最常用 ≤5 项平铺（approvals 徽标条目置顶）。 */
  const flat = treeSrc[0].split('{ label:')[0];
  const flatItems = (flat.match(/\['[a-z-]+',/g) || []).length;
  assert.ok(flatItems >= 1 && flatItems <= 5, 'L1 平铺项应 ≤5，实得 ' + flatItems);
  assert.match(flat, /\['approvals', '待处理', '✓'\]/, '待处理（审批）置顶 L1');
  /* #280 验收：L3 两组默认折叠；#391：折叠键随人话词形同源更名。 */
  const foldSrc = main.match(/const foldState = \{[\s\S]*?\};/);
  assert.ok(foldSrc && foldSrc[0].includes("'资料': true") && foldSrc[0].includes("'系统': true"),
    '资料/系统两组应默认收起: ' + (foldSrc && foldSrc[0]));
  /* 豆腐块字形清零（💬⑃⧉ 在无 emoji 字体的环境渲染为 ▯）。 */
  assert.ok(!/💬|⑃|⧉/.test(treeSrc[0]), 'NAV 内零豆腐块字形');
});

test('T-UI-01 全站源码零豆腐块字形 / 零黑话上屏', () => {
  const files = ['src/main.js', 'src/screens/home.js', 'src/screens/objects.js',
    'src/screens/providers-model.js', 'src/core/ux11.js', 'src/screens/welcome.js'];
  for (const f of files) {
    const s = read('web/' + f);
    assert.ok(!/💬|⑃|⧉/.test(s), f + ' 零豆腐块字形');
    assert.ok(!s.includes('（降级）'), f + ' 零「（降级）」上屏');
    assert.ok(!s.includes('（规则 1）'), f + ' 零「（规则 1）」上屏');
    assert.ok(!s.includes('原首页对话入口'), f + ' 零内部黑话上屏');
  }
});

test('T-UI-01 Provider 只读页带「编辑」入口（复用对象工作台路由）', () => {
  const s = read('web/src/screens/providers-model.js');
  assert.match(s, /chipGo\(tr\('编辑'\), 'obj\/Provider\/'/, '清单行带编辑 chip');
  assert.match(s, /tr\('在对象工作台打开该 Provider'\)/);
});
