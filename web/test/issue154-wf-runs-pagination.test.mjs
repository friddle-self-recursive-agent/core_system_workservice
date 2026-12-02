/* issue154-wf-runs-pagination.test.mjs —— #154 workflows 运行记录重排机械回归：
 * 一层 workflow tab（名称+运行中徽标，「全部」不过滤）/ 真分页（页大小 25/50、越界收敛、URL 词形）/
 * attention 横幅退役改行内语义色+原因人话。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { wfTabNames, wfTabsHtml, wfPagerHtml, wfPageSlice, wfRunsQuery, wfRunRowHtml, wfRunningCount } from '../src/screens/workflow-runs-ui.js';

const read = (p) => readFileSync(fileURLToPath(new URL('../src/' + p, import.meta.url)), 'utf8');
const merged = [
  { workflow: 'wf-a', run: 1, status: 'running', phase: 'Executing', attentionReasons: ['相位 Executing 停留 15m'] },
  { workflow: 'wf-a', run: 2, status: 'success' },
  { workflow: 'wf-b', run: 3, status: 'suspended' },
];

test('#154 workflow tab：去重名单+「全部」首项+运行中徽标', () => {
  assert.deepEqual(wfTabNames(merged), ['wf-a', 'wf-b']);
  const html = wfTabsHtml(wfTabNames(merged), 'wf-a', (n) => wfRunningCount(merged, n), () => 1);
  assert.match(html, /class="wf-rail"/, '左栏 rail 在场（用户令：左 workflow 右 run）');
  assert.match(html, /data-wf-tab=""/, '「全部」条目在场');
  assert.match(html, /wf-rail-item on" data-wf-tab="wf-a/, '当前选中态');
  assert.match(html, /运行中 1/, '运行中计数徽标在场');
  assert.match(html, /wf-rail-count/, '右栏计数（该 workflow run 数）在场');
  assert.equal(wfRunningCount(merged, 'wf-a'), 1);
});

test('#154 真分页：切片/越界收敛/页大小/URL 词形', () => {
  const many = Array.from({ length: 60 }, (_, i) => ({ workflow: 'wf-a', run: i + 1, status: 'success' }));
  const p1 = wfPageSlice(many, 1, 25);
  assert.equal(p1.rows.length, 25);
  assert.equal(p1.pages, 3);
  assert.equal(wfPageSlice(many, 99, 25).page, 3, '越界收敛末页');
  assert.equal(wfPageSlice(many, 2, 50).rows.length, 10, '页大小 50 生效');
  assert.equal(wfRunsQuery('wf-a', 2, 50), '?wf=wf-a&page=2&size=50', '深链词形');
  assert.equal(wfRunsQuery('', 1, 25), '', '默认态=空串');
  const pager = wfPagerHtml(2, 3, 60, 25, 'wf-a');
  assert.match(pager, /data-wf-page="next"/);
  assert.match(pager, /第 2 \/ 3 页 · 共 60 条/, '计数词形在场');
  assert.match(pager, /data-wf-size/, '页大小可选');
  /* 2026-12-02 R-ENG-7 拆分：列表屏搬到 workflow-list-screen.js（workflows.js 767 行），
   * 判据跟着屏体走——两文件合并读仍要求真分页接线、硬截 50 不复活。 */
  const listSrc = read('screens/workflow-list-screen.js');
  assert.match(listSrc, /wfPageSlice\(/, '列表屏真分页接线（拆件 workflow-list-screen.js）');
  assert.doesNotMatch(listSrc + read('screens/workflows.js'), /slice\(0, 50\)/, '硬截 50 退役');
});

test('#154 attention 横幅退役：行内语义色+原因人话随行', () => {
  const src = read('screens/workflows.js');
  assert.ok(!src.includes('wf-attn-banner'), '列表屏关注横幅退役（行为改行内标注）');
  const row = wfRunRowHtml(merged[0]);
  assert.match(row, /class="wf-attn" title="/, '行语义色+title 原因');
  assert.match(row, /相位 Executing 停留 15m/, '原因人话随行在场');
  const clean = wfRunRowHtml(merged[1]);
  assert.ok(!clean.includes('wf-attn'), '正常行零标注');
});
