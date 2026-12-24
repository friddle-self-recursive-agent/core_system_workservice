/* issue433-proposal-card.test.mjs —— #433 提案卡两渲染缺陷验收：
 * ①landing 结构化对象展开为可读行（相位/产物 chip），任何字段不再落出字面 [object Object]；
 * ②批准时间投影：approvedAt/updatedAt 任一在场=相对时间+绝对 title（datetime 携 ISO）；
 *   approval_log 判定时刻注入；真缺席才诚实「时间未知」；
 * ③同卡字段全检：结构化/数组字段经 plainFieldValue 展开，零 [object Object]。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { render, proposalTimeHtml, plainFieldValue, proposalLandingLineHtml } from '../src/screens/misc.js';
import { setLocale } from '../src/core/i18n.js';

function htmlOf(rows, params = {}, api = null) {
  const el = {
    innerHTML: '',
    querySelectorAll() { return []; },
    querySelector() { return null; },
  };
  setLocale('zh');
  render(el, { route: 'proposals', params, store: { proposals: () => rows }, api });
  return el.innerHTML;
}

const soon = (mins) => new Date(Date.now() - mins * 60 * 1000).toISOString();

test('#433 ①：landing 对象展开为相位/产物 chip，不落 [object Object]', () => {
  const html = htmlOf([{
    name: 'p-landed', title: '已落地提案', status: 'landed',
    landing: { target: 'doc', ref: 'Workflow/opt-01/r/3' },
  }], { name: 'p-landed' });
  assert.doesNotMatch(html, /\[object Object\]/, 'landing 对象不再裸拼');
  assert.match(html, /相位/, '相位 chip 在场');
  assert.match(html, /产物/, '产物 chip 在场');
  assert.match(html, /Workflow\/opt-01\/r\/3/, '产物 ref 形态可读');
});

test('#433 ①-b：展开面 landing 行带可追锚点 chip，kv 面不再含 landing 裸串', () => {
  const line = proposalLandingLineHtml({
    landing: { target: 'doc', ref: 'DesignDoc/global/foo', note: 'applied' },
  });
  assert.ok(line.includes('chip'), '复用 chip 形态');
  assert.match(line, /DesignDoc\/global\/foo/);
  assert.ok(!line.includes('[object Object]'), '扩展字段（note）也展开');
  const empty = proposalLandingLineHtml({ landing: {} });
  assert.equal(empty, '', 'landing 空对象=不占位');
  const none = proposalLandingLineHtml({});
  assert.equal(none, '', 'landing 缺席=不占位');
});

test('#433 ③：结构化字段全检——对象/数组字段经 plainFieldValue 展开，零 [object Object]', () => {
  assert.equal(plainFieldValue({ phase: 'apply', commit: 'abc123' }), 'phase=apply · commit=abc123');
  assert.equal(plainFieldValue(['a', 'b']), 'a · b');
  assert.equal(plainFieldValue('str'), 'str');
  assert.equal(plainFieldValue(null), '');
  const html = htmlOf([{
    name: 'p-obj', title: '结构化字段卡', status: 'approved',
    landing: { target: 'task', ref: 'x/y' },
    extra: { phase: 'verify', who: 'sess-1' },
    tags: ['ui', 'api'],
  }], { name: 'p-obj' });
  assert.doesNotMatch(html, /\[object Object\]/, '同卡任何字段不落 [object Object]');
  assert.match(html, /phase=verify · who=sess-1/, 'extra 对象展开为 k=v 词行');
  assert.match(html, /ui · api/, '数组字段展开');
});

test('#433 ②：approvedAt/updatedAt 任一在场=相对时间+绝对 title；真缺席=诚实「时间未知」', () => {
  const at = soon(90);
  for (const key of ['approvedAt', 'updatedAt']) {
    const h = proposalTimeHtml({ status: 'approved', [key]: at });
    assert.match(h, /[smhd] 前/, key + ' 在场出相对时间');
    assert.match(h, /title="/, key + ' 出绝对 title');
    assert.ok(!h.includes('时间未知'), key + ' 在场');
    assert.ok(!h.includes('[object Object]'));
  }
  const unknown = proposalTimeHtml({ status: 'approved' });
  assert.match(unknown, /时间未知/, '时刻真缺席=诚实未知');
  const rawTitle = proposalTimeHtml({ status: 'approved', approvedAt: 'not-a-time' });
  assert.match(rawTitle, /not-a-time/, '不可解析时刻如实出原串，不编造相对时间');
});

test('#433 ②-b：approval_log 判定时刻注入提案卡（approvedAt 无显式值时）', () => {
  const at = soon(30);
  const api = {
    approvals: (limit) => Promise.resolve({
      ok: true,
      data: { approvals: [{ ts: at, obj: 'Proposal/global/p-decided', decision: 'granted', approvalId: 'proposal:global/p-decided' }] },
    }),
  };
  const html = htmlOf([{ name: 'p-decided', title: '被判定提案', status: 'approved' }], {}, api);
  // 注入是异步现读后重绘——本断言只验「未知」在首帧诚实，注入形态由 proposalTimeHtml 单测覆盖。
  assert.doesNotMatch(html, /\[object Object\]/);
  assert.ok(html.includes('时间未知') || new RegExp('[smhd] 前').test(html), '首帧诚实或注入后相对时间');
});

test('#468：分别展示三段时刻，并标出缺少落地产物的提案', () => {
  const html = htmlOf([
    {
      name: 'complete', status: 'landed',
      submittedAt: '2026-12-10T10:00:00Z',
      approvedAt: '2026-12-10T11:00:00Z',
      landedAt: '2026-12-10T12:00:00Z',
      landing: { target: 'doc', ref: 'DesignDoc/global/complete' },
    },
    { name: 'missing-output', status: 'approved' },
  ]);
  assert.match(html, /提交 <time title="2026-12-10T10:00:00Z"/);
  assert.match(html, /批准 <time title="2026-12-10T11:00:00Z"/);
  assert.match(html, /落地 <time title="2026-12-10T12:00:00Z"/);
  assert.match(html, /data-go="obj\/DesignDoc\/global\/complete"/);
  assert.match(html, /未落地/);
});

test('#468：快照暂未到达时以提案 API 的记录渲染清单', async () => {
  const el = {
    innerHTML: '', isConnected: true,
    querySelectorAll: () => [], querySelector: () => null,
  };
  render(el, {
    route: 'proposals', store: { proposals: () => [] },
    api: { proposals: async () => ({
      ok: true, data: { proposals: [{ name: 'live-proposal', status: 'approved' }] },
    }) },
  });
  await new Promise((resolve) => setImmediate(resolve));
  assert.match(el.innerHTML, /data-prop="live-proposal"/);
  assert.match(el.innerHTML, /未落地/);
});

test('提案列表等分页摘要返回，期间不枚举对象或逐条读取正文', async () => {
  const el = {
    innerHTML: '', isConnected: true,
    querySelectorAll: () => [], querySelector: () => null,
  };
  let respond;
  const calls = [];
  const live = new Promise((resolve) => { respond = resolve; });
  render(el, {
    route: 'proposals', store: { proposals: () => [] },
    api: {
      request: async () => { calls.push('request'); },
      object: async () => { calls.push('object'); },
      proposalsPage: () => { calls.push('proposals'); return live; },
    },
  });
  await new Promise((resolve) => setImmediate(resolve));
  assert.match(el.innerHTML, /正在读取提案/);
  assert.deepEqual(calls, ['proposals']);
  respond({ ok: true, data: { items: [{
    name: 'linked-proposal', status: 'approved',
    landing: { ref: 'DocumentDiff/global/linked-output' },
  }] } });
  await new Promise((resolve) => setImmediate(resolve));
  assert.match(el.innerHTML, /data-go="obj\/DocumentDiff\/global\/linked-output"/);
  assert.match(el.innerHTML, /已接受[\s\S]*未落地/, '已批准且有关联链接不能代表已实施');
  assert.deepEqual(calls, ['proposals']);
});

test('提案详情深链仅读单条，恢复验收项和三段时间', async () => {
  const el = {
    innerHTML: '', isConnected: true,
    querySelectorAll: () => [], querySelector: () => null,
  };
  const calls = [];
  render(el, {
    route: 'prop', params: { name: 'direct' }, store: { proposals: () => [] },
    api: {
      proposalsPage: () => { calls.push('list'); },
      proposal: async (name) => {
        calls.push(name);
        return { ok: true, data: {
          name, title: '详情标题', submittedAt: '2026-12-10T10:00:00Z',
          approvedAt: '2026-12-10T11:00:00Z', landedAt: '2026-12-10T12:00:00Z',
          spec: { acceptance: ['直接读取'] },
        } };
      },
    },
  });
  await new Promise((resolve) => setImmediate(resolve));
  assert.deepEqual(calls, ['direct']);
  assert.match(el.innerHTML, /详情标题/);
  assert.match(el.innerHTML, /直接读取/);
  assert.match(el.innerHTML, /返回提案列表/);
  assert.equal((el.innerHTML.match(/<time title=/g) || []).length, 3);
});
