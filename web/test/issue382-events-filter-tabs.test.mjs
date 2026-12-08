/* issue382-events-filter-tabs.test.mjs —— #382 事件过滤多层 tab 机械回归：
 * ① 来源/级别 tab 从左侧辅助轴上提，落在作用域水位行之下的结构化 tab 块（不再散排 chips）；
 * ② 两层 tab 视觉规格统一（同高/同圆角/计数徽标同位）+ 层间分隔；
 * ③ 来源 tab 计数徽标准确、级别 tab=全部/error/fatal/warn/info，选中互斥/键盘可达；
 * ④ 类型筛选仍留在过滤条右侧已选条件区（与 tab 层联动，不丢既有词形）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import {
  eventSourceTabsHtml, eventSourceOptions, eventLevelTabsHtml, eventWaterRowHtml,
} from '../src/screens/events.js';

const read = (p) => readFileSync(fileURLToPath(new URL('../src/' + p, import.meta.url)), 'utf8');
const readWeb = (p) => readFileSync(fileURLToPath(new URL('../' + p, import.meta.url)), 'utf8');

test('#382 ①：来源/级别 tab 上提为作用域下的结构化块，不再挤左栏', () => {
  const src = read('screens/events.js');
  assert.match(src, /data-ev-filter-tabs/, '结构化 tab 块容器在场');
  assert.match(src, /eventSourceTabsHtml\(state\.source, sourceOptions\)/, '来源 tab 接线（观测源计数）');
  assert.match(src, /eventLevelTabsHtml\(state\.level\)/, '级别 tab 接线');
  assert.ok(!src.includes('ev-rail-aux'), '左栏辅助轴退役（tab 不再散排左栏）');
  /* 渲染层级：水位行（含作用域）→ tab 块 → 双栏；顺序不可颠倒。 */
  assert.match(src, /water \+ filterTabs \+ twoCol/, '作用域水位行下紧跟 tab 块');
});

test('#382 ②：两层 tab 视觉规格统一（同高/同圆角/计数徽标同位/层间分隔）', () => {
  const css = readWeb('styles/screens.css');
  assert.match(css, /\.cc-app \.ev-filter-tabs\s*\{[^}]*flex-direction: column/, 'tab 块纵向分层');
  assert.match(css, /\.cc-app \.ev-tab-row \.fchip\.ev-tab\s*\{[^}]*height: 28px[^}]*align-items: center/, 'tab 同高同对齐');
  assert.match(css, /\.cc-app \.ev-tab-count\s*\{[^}]*height: 18px[^}]*border-radius: var\(--rad-pill\)/, '计数徽标同位同圆角');
  assert.match(css, /\.cc-app \.ev-tab-row \+ \.ev-tab-row\s*\{[^}]*border-top/, '层间分隔（层次感）');
  const source = eventSourceTabsHtml('', eventSourceOptions([{ source: 'human' }]));
  assert.match(source, /class="fchip ev-tab"/, 'tab 带统一 tab class');
});

test('#382 ③：来源计数徽标准确、级别五档、选中互斥与键盘可达', () => {
  const opts = eventSourceOptions([
    { source: 'human' }, { source: 'human' }, { source: 'agent' }, { source: 'timer' },
  ]);
  assert.deepEqual(opts.map((x) => x.value), ['human', 'agent', 'timer'], '固定词先行+野源(timer)附尾');
  const source = eventSourceTabsHtml('human', opts);
  assert.match(source, /人工<span class="ev-tab-count mono">2<\/span>/, '来源计数准确');
  assert.equal((source.match(/aria-pressed="true"/g) || []).length, 1, '来源选中互斥（仅一个 on）');
  assert.match(source, /aria-pressed="true" data-act="ev-source" data-source="human"/, '选中态落在当前来源');
  assert.match(source, /role="button" tabindex="0"/, 'tab 键盘可达（role/focusable）');
  const level = eventLevelTabsHtml('error');
  for (const v of ['error', 'fatal', 'warn', 'info']) assert.match(level, new RegExp('data-act="ev-level" data-lv="' + v + '"'), v + ' 档在场');
  assert.equal((level.match(/aria-pressed="true"/g) || []).length, 1, '级别选中互斥');
  const src = read('screens/events.js');
  assert.match(src, /\[data-ev-filter-tabs\] \[role="button"\]/, 'tab 块绑定键盘事件');
  assert.match(src, /ev\.key === 'Enter' \|\| ev\.key === ' '/, 'Enter/Space 同 click');
});

test('#382 ④：类型筛选仍在过滤条右侧已选条件区（与 tab 层联动）', () => {
  const html = eventWaterRowHtml({ type: 'ServiceSessionCompleted', source: 'human', level: 'error', sort: 'level' },
    { count: 1, total: 10 }, ['global']);
  assert.match(html, /data-ev-water/, '水位行在场');
  assert.match(html, /data-evsel="scope"/, '作用域下拉在水位行（tab 挂其下）');
  assert.match(html, /ev-water-chips/, '已选条件区在场');
  assert.match(html, /data-act="ev-type" data-type=""/, '类型 chip 可清除（右侧保留）');
  assert.match(html, /类型：ServiceSessionCompleted/, '类型筛选词形保留');
});
