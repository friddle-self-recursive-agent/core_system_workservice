// issue393-runs-search.test.mjs —— issue #393 运行记录搜索恒 0 条回归：
// ① filterRunsOf 本地词形补 title（服务端 q 下推同词形，title 命中行不被本地过滤吃掉）；
// ② api.workflowRunsPage 把 q 词形带上请求 URL（搜索词服务端下推——窗口外 run
//    （run 29768/daily-page-audit）也可搜到，不再恒 0 条）。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { filterRunsOf } from '../src/screens/issue125-ui.js';
import { createApi } from '../src/core/api.js';

function withFetchCapture() {
  const seen = [];
  const orig = globalThis.fetch;
  globalThis.fetch = async (url, opts) => {
    seen.push({ url: String(url), opts: opts || {} });
    return { ok: true, status: 200, text: async () => '{"runs":[]}' };
  };
  return { seen, restore: () => { globalThis.fetch = orig; } };
}

test('#393 filterRunsOf：title 词形命中（与服务端 q 下推同词形）', () => {
  const rows = [
    { workflow: 'verify-flow', run: 29768, title: '页面审计 daily-page-audit', status: 'converged' },
    { workflow: 'bug-lifecycle', run: 29776, involved: 'Repository/global/core_system#391', status: 'failed' },
  ];
  assert.deepEqual(filterRunsOf(rows, '', '29768').map((r) => r.run), [29768], 'run 号词形命中');
  assert.deepEqual(filterRunsOf(rows, '', 'daily-page-audit').map((r) => r.run), [29768], 'workflow 名词形命中');
  assert.deepEqual(filterRunsOf(rows, '', 'core_system#391').map((r) => r.run), [29776], 'involved 锚命中');
  assert.deepEqual(filterRunsOf(rows, '', 'no-such').length, 0, '不匹配词诚实零行');
});

test('#393 workflowRunsPage 搜索词下推：q 词形随请求 URL（run 号/workflow 名两个入口）', async () => {
  const fc = withFetchCapture();
  try {
    const api = createApi();
    await api.workflowRunsPage({ limit: 100, q: 'daily-page-audit' });
    await api.workflowRunsPage({ limit: 100, q: '29768' });
    await api.workflowRunsPage({ limit: 100 });
    const urls = fc.seen.map((s) => s.url);
    assert.match(urls[0], /v1\/workflows\/runs\?source=store&limit=100&q=daily-page-audit$/, 'workflow 名搜索词随 q 下推');
    assert.match(urls[1], /q=29768$/, 'run 号搜索词随 q 下推');
    assert.ok(!urls[2].includes('q='), '空词=零 q 键（全量窗口口径不变）');
  } finally { fc.restore(); }
});
