/* issue191-events-twocol.test.mjs —— #191 事件流左右双栏机械回归：
 * 左=类型清单 rail（计数+「全部」首项+级别/作用域下拉），右=事件流；
 * 「异常置顶」教条横幅退役（置顶=行为，不是口号）；三行 fchip 平铺退役。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { eventTypeRailModel, eventTypeRailHtml, sortEventGroups, groupEventRows } from '../src/screens/events.js';

const read = (p) => readFileSync(fileURLToPath(new URL('../src/' + p, import.meta.url)), 'utf8');
const rows = [
  { eventId: 'e1', type: 'Escalate', level: 'error', scope: 'global', involved: 'Workflow/global/w' },
  { eventId: 'e2', type: 'DocApplied', level: 'info', scope: 'global', involved: 'Workflow/global/w' },
  { eventId: 'e3', type: 'Escalate', level: 'error', scope: 'global', involved: 'Workflow/global/w2' },
];

test('#191 类型 rail 模型：频次降序+计数+on 选中态；「全部」首项', () => {
  const m = eventTypeRailModel(rows, [], 'Escalate');
  assert.deepEqual(m.items.map((x) => x.type), ['Escalate', 'DocApplied'], '频次降序');
  assert.equal(m.items[0].count, 2);
  assert.equal(m.items[0].on, true);
  assert.equal(m.items[1].on, false);
  assert.equal(m.total, 3, '「全部」计数=总行数');
  const html = eventTypeRailHtml(m);
  assert.match(html, /data-ev-rail/, 'rail 容器在场');
  assert.match(html, /data-act="ev-type" data-type=""/, '「全部」项在场');
  assert.match(html, /ev-rail-count/, '计数 chip 在场');
});

test('#191 教条横幅退役：events.js 不再渲染 priorityNoteHtml；置顶=排序行为保留', () => {
  const src = read('screens/events.js');
  assert.ok(!src.includes('priorityNoteHtml('), '屏头教条声明条不再渲染（保留排序行为本身）');
  const groups = sortEventGroups(groupEventRows(rows), 'level');
  assert.equal(String(groups[0].level), 'error', 'error 置顶行为不变');
});

test('#191 fchip 平铺退役：类型/作用域/级别改 rail+下拉', () => {
  const src = read('screens/events.js');
  assert.match(src, /ev-layout/, '双栏布局容器在场');
  /* #209 起级别改辅助轴 tab（≤3 层），作用域/排序随公用水位行——旧「下拉」词形退役。 */
  assert.match(src, /data-act="ev-level" data-lv/, '级别辅助=tab');
  assert.match(src, /data-evsel="scope"/, '作用域收公用水位行');
  assert.match(src, /data-evsel="sort"/, '排序收公用水位行');
  const css = read('../styles/screens.css');
  assert.match(css, /\.cc-app \.ev-layout/, '双栏样式在场');
});
