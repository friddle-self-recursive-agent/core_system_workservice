/* issue125-ui.test.mjs —— #125 UI 小修包机械回归（纯函数零 DOM 为主）：
 * 标签默认非空选中 / 连接健康点 / 系统树折叠查找 / 开始页信息条 / 总览状态口径 /
 * 运行倒序筛选秒级耗时 / 工作流图可滚动与标题元信息一行。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { defaultTypeOf, tagListHtml } from '../src/screens/tags.js';
import {
  connectorHealthOf, connectorRowsOf, connectorRowHtml,
  treeFoldDefault, treeLeavesOf, treeFilterKinds, treeCatBarHtml,
} from '../src/screens/misc.js';
import { homeInfoCountsOf, homeInfoBarHtml, heroComposerHtml } from '../src/screens/home.js';
import { render as welcomeRender } from '../src/screens/welcome.js';
import { humanDurationOf, sortRunsDesc, filterRunsOf, wfTitleMetaHtml } from '../src/screens/issue125-ui.js';

const SRC = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');

test('#125 标签：默认落计数最高类型，0 命中折叠，选中态不再黑实底，入口词明确', () => {
  assert.equal(defaultTypeOf(['空', '甲', '乙'], new Map([['空', 0], ['甲', 5], ['乙', 2]])), '甲');
  assert.equal(defaultTypeOf(['甲'], new Map()), '甲', '全零不冒充');
  const rows = [
    { tag: 'a', type: '甲', n: 1, keys: ['K|s|a'] },
    { tag: 'b', type: '甲', n: 9, keys: ['K|s|b'] },
    { tag: 'c', type: '乙', n: 2, keys: ['K|s|c'] },
  ];
  const html = tagListHtml(rows, { 甲: '甲', 乙: '乙', 空: '空' }, {});
  assert.match(html, /class="btn btn-ghost tag-type-on sm" data-go="tags\?type=%E7%94%B2" aria-current="true"/);
  assert.ok(!html.includes('btn-primary'), '筛选位零黑实底主按钮');
  assert.match(html, /未使用的类型 \(1\)/, '0 命中收折叠组');
  assert.match(html, /data-go="tags\?type=%E7%A9%BA"/, '折叠组内入口仍在册');
  assert.match(html, /进入文档库/, '右上入口词明确');
  assert.ok(html.indexOf('#b · 9') < html.indexOf('#a · 1'), '右栏按计数降序');
});

test('#125 连接层：状态点只认真数据，异常排前，名字=主入口，工作台 hover ghost', () => {
  assert.equal(connectorHealthOf({ raw: { status: 'error' } }).state, 'bad');
  assert.equal(connectorHealthOf({ raw: { status: 'healthy' } }).state, 'ok');
  assert.equal(connectorHealthOf({ kind: 'Provider', name: 'p' }).state, 'unknown');
  const last = connectorHealthOf({ raw: { status: { state: 'degraded', lastSeenAt: new Date(Date.now() - 3600e3).toISOString() } } });
  assert.equal(last.state, 'bad');
  assert.match(last.last, /前/);
  const rows = [
    { kind: 'Provider', scope: 'global', name: 'ok-one', rv: 1, raw: { status: 'ok' } },
    { kind: 'Provider', scope: 'global', name: 'bad-one', rv: 2, raw: { status: 'failed' } },
  ];
  assert.deepEqual(connectorRowsOf(rows).map((o) => o.name), ['bad-one', 'ok-one']);
  const html = connectorRowHtml(rows[1]);
  assert.match(html, /conn-dot conn-dot-bad/);
  assert.match(html, /class="conn-name lk" data-go="doc\/Provider\/global\/bad-one"/);
  assert.match(html, /class="ws-chip conn-ghost"/);
});

test('#125 系统树：>20 叶默认折叠、组内查找、计数 chip 过滤、说明收进 ⓘ', () => {
  assert.equal(treeFoldDefault(252), true);
  assert.equal(treeFoldDefault(20), false);
  const leaves = [{ name: 'alpha' }, { name: 'beta' }];
  assert.deepEqual(treeLeavesOf(leaves, ' aLp ').map((x) => x.name), ['alpha']);
  assert.deepEqual(treeFilterKinds(['A', 'B'], 'B'), ['B']);
  assert.deepEqual(treeFilterKinds(['A', 'B'], 'X'), ['A', 'B']);
  const bar = treeCatBarHtml(['design'], false);
  assert.match(bar, /分类说明暂未读到/);
  assert.match(bar, /tree-info/);
  assert.match(bar, /无法默认隐藏运行时文档/, '笼统旧长句收进弹层后仍可查');
});

test('#125 开始页：信息条三条真实计数 + 可点路由，发送钮改暖近黑', () => {
  const store = {
    drafts: () => [{ name: 'd1' }],
    events: () => [{ id: 'e1', type: 'ApprovalNeeded' }, { id: 'e2', type: 'Note' }],
    tasks: () => [{ status: { phase: 'running' } }],
    runs: () => [{ status: 'running' }, { status: 'converged' }],
    attention: () => [{}, {}],
  };
  assert.deepEqual(homeInfoCountsOf(store), { pending: 2, running: 2, reports: 2 });
  assert.deepEqual(homeInfoCountsOf(undefined), { pending: 0, running: 0, reports: 0 });
  const html = homeInfoBarHtml(homeInfoCountsOf(store));
  assert.match(html, /待审 <b>2<\/b>/);
  assert.match(html, /进行中 <b>2<\/b>/);
  assert.match(html, /关注报告 <b>2<\/b>/);
  for (const route of ['approvals', 'tasks', 'report']) assert.ok(html.includes('data-go="' + route + '"'));
  assert.match(heroComposerHtml(), /data-home-info/, 'composer 复用同款信息条');
  assert.match(SRC('../styles/home.css'), /background: var\(--ds-btn-bg\); color: var\(--ds-btn-text\)/);
});

test('#125 总览：行动区前置、统计紧凑；#195 口径解释进 ⓘ、正文只留一句人话', () => {
  const restore = { document: globalThis.document, CSS: globalThis.CSS, location: globalThis.location };
  globalThis.document = { querySelector: () => null, querySelectorAll: () => [] };
  globalThis.CSS = { escape: (s) => String(s) };
  globalThis.location = { hash: '#/welcome' };
  try {
    const store = {
      objects: () => [], events: () => [], drafts: () => [], proposals: () => [],
      tasks: () => [], runs: () => [{ workflow: 'w', run: 1, status: 'suspended' }],
      sessions: () => [], attention: () => [], inbox: () => ({ total: 1, items: [{}] }),
    };
    const api = { loopCurrent: async () => ({ ok: true, data: {} }), sessions: async () => ({ ok: true, data: { items: [] } }) };
    const el = { innerHTML: '', isConnected: true, querySelector: () => null, querySelectorAll: () => [], addEventListener: () => {} };
    welcomeRender(el, { store, api, params: {}, go: () => {} });
    /* #383 用户裁决版式：顶部窄条计数胶囊 → 审批区置顶放大；重复大数字统计卡退役。 */
    assert.ok(el.innerHTML.indexOf('dash-action-strip') < el.innerHTML.indexOf('prio-first'), '窄条入口在审批区之前');
    assert.match(el.innerHTML, /dash-action-strip/, '旧三卡降级为窄条计数胶囊');
    assert.match(el.innerHTML, /class="dash-zone prio-first"/, '审批区置顶（prio-first 首个区块）');
    assert.ok(!el.innerHTML.includes('dash-stats compact'), '重复大数字统计卡退役（#383）');
    /* #195：挂起/进行中口径解释移出正文——页面不复读教条句。 */
    assert.ok(!el.innerHTML.includes('挂起=已暂停，等待批准或续行，不计入进行中；进行中与挂起的工作流逐条标明真实状态'), '教条解释句不再裸在正文');
  } finally {
    for (const k of Object.keys(restore)) {
      if (restore[k] === undefined) delete globalThis[k]; else globalThis[k] = restore[k];
    }
  }
});

test('#125 运行记录：倒序 + 精确筛选 + 搜索 + 秒级耗时 + 元信息一行', () => {
  const rows = [
    { workflow: 'a', run: 1, startedAt: '2026-11-29T01:00:00Z', status: 'failed' },
    { workflow: 'b', run: 2, startedAt: '2026-11-29T03:00:00Z', status: 'running' },
    { workflow: 'a', run: 3, startedAt: '2026-11-29T02:00:00Z', status: 'suspended' },
  ];
  assert.deepEqual(sortRunsDesc(rows).map((r) => r.run), [2, 3, 1]);
  assert.equal(rows[0].run, 1, '不改源数组');
  assert.deepEqual(filterRunsOf(rows, 'a').map((r) => r.run), [1, 3]);
  assert.deepEqual(filterRunsOf(rows, '', 'sus').map((r) => r.run), [3]);
  assert.equal(humanDurationOf('9m0s'), '9 分 0 秒');
  assert.equal(humanDurationOf('1h2m3.500000000s'), '1 小时 2 分 3 秒');
  assert.equal(humanDurationOf('123456789ns'), '0 分 0 秒');
  assert.equal(humanDurationOf('—'), '—', '非时长词形不冒充');
  const meta = wfTitleMetaHtml({ specSource: 'builtin', latest: { run: 7 } }, 'wf-a', { state: 'bound' }, '', []);
  assert.match(meta, /class="rh-meta-line"/);
  assert.match(meta, /data-wf-copy-link="wf-a"/);
  assert.match(meta, /来源/);
  assert.equal((meta.match(/class="rh-meta-line"/g) || []).length, 1, '多层元信息收敛一行');
  const flows = SRC('../src/screens/workflow-parts.js');
  assert.match(flows, /class="wf-graph-scroll"/, '流程图横向可滚动，出口节点不被截断');
  assert.match(SRC('../src/screens/workflows.js'), /wfTitleMetaHtml/, '标题元信息走单行渲染');
});
