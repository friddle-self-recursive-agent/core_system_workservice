/* issue150-phase-tb.test.mjs —— #150 相位图纵向 TB + 节点轻弹窗机械回归：
 * 边箭头=↓ 主流向（回边 ↺）；节点点击=textarea 纯文本简述弹窗（字段卡/抽屉卡退役）；
 * 弹窗右上「详细编辑」=跳该 workflow 会话编辑（obj/Workflow/global/<name>）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { phaseGraphHtml } from '../src/screens/workflow-parts.js';

const read = (p) => readFileSync(fileURLToPath(new URL('../src/' + p, import.meta.url)), 'utf8');
const run = {
  workflow: 'gh-issue-trigger', run: 412, status: 'running', phase: 'Executing',
  phases: ['Analyzing', 'Executing', 'Reporting'],
  history: [{ from: 'Analyzing', to: 'Executing', at: '2026-11-30T10:00:00Z' }],
};

test('#150 纵向 TB：主流向箭头 ↓，回边 ↺；CSS 纵向布局在场', () => {
  const html = phaseGraphHtml(run, null);
  assert.match(html, /class="pg-edge">↓/, '主流向边=↓ 竖排词形');
  assert.ok(!/pg-edge">→/.test(html), '横向 → 箭头退役');
  const css = read('../styles/screens.css');
  assert.match(css, /\.cc-app \.pg-wrap \{ display: flex; flex-direction: column/, '纵向 TB 布局在场');
});

test('#150 节点点击=textarea 简述弹窗 + 详细编辑跳会话编辑；抽屉字段卡退役', () => {
  const src = read('screens/workflow-parts.js');
  assert.match(src, /data-pg-brief rows="6" readonly/, 'textarea 纯文本简述（只读）在场');
  assert.match(src, /data-pg-edit/, '右上「详细编辑」按钮在场');
  assert.match(src, /#\/obj\/Workflow\/global\//, '跳转=该 workflow 会话编辑界面');
  assert.ok(!src.includes('data-pg-drawer'), '抽屉字段卡退役');
  assert.match(src, /htmlModal\(\{ title: tr\('相位简述'\)/, '轻弹窗（modal 组件）非系统弹窗');
  const html = phaseGraphHtml(run, null);
  assert.match(html, /data-pg-node="Executing"/, '节点仍可点');
});
