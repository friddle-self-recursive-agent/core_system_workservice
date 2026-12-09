/* issue209-event-ops.test.mjs —— #209 事件管控一级 tab 机械回归：
 * ① 一级入口=「事件管控」（事件注入/提 event 从散落页拆出；旧「系统底层·事件流」条目退场）；
 * ② R-UX-11 标准页面：标题下公用水位行（搜索/排序/作用域/过滤回执唯一位置）+ 左栏类型 rail
 *    与来源/级别 tab（≤3 层）+ 右栏事件流（左右双栏）；
 * ③ 发事件表单：type=scheme.eventTypes 词表直出，字段 type/involved/level/dedupKey；
 * ④ 事件流按 type/source/level 过滤（URL 深链回放），source 词=human/agent/connector/system。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import {
  EVENT_SOURCES, parseEventQuery, eventListRoute, filterEventRows,
  eventSourceTabsHtml, eventSourceOptions, eventLevelTabsHtml, eventWaterRowHtml, eventPublishFormHtml,
} from '../src/screens/events.js';

const read = (p) => readFileSync(fileURLToPath(new URL('../src/' + p, import.meta.url)), 'utf8');
const readWeb = (p) => readFileSync(fileURLToPath(new URL('../' + p, import.meta.url)), 'utf8');

test('#209 ①：一级入口「事件管控」在册，事件流不再单独成组条目', () => {
  const main = read('main.js');
  assert.match(main, /\['events', '事件管控', '⚡'\]/, '常用组条目=事件管控');
  /* #280 三层重构后：事件管控归 L2 次高频折叠组（#391 前=「工作面」、后=「常用」）；旧「事件流」条目退场（全树零残留）。 */
  const treeSrc = main.match(/const NAV_TREE = \[[\s\S]*?\n  \},\n/);
  assert.ok(treeSrc, 'NAV_TREE sys 段应可定位');
  assert.ok(!treeSrc[0].includes("'事件流'"), '侧栏不再挂事件流条目（独立事件管控页）');
});

test('#209 ②：公用水位行收搜索/排序/作用域/过滤回执，且事件流页只有这一处', () => {
  const state = { type: 'Escalate', source: 'human', level: 'error', q: 'hang', object: 'Workflow/global/w', scope: 'global', sort: 'level' };
  const html = eventWaterRowHtml(state, { count: 2, total: 9 }, ['global', 'systems/ops']);
  assert.match(html, /data-ev-water/, '水位行容器在场');
  assert.match(html, /id="ev-q"/, '搜索框在水位行');
  assert.match(html, /data-evsel="sort"/, '排序在水位行');
  assert.match(html, /data-evsel="scope"/, '作用域在水位行');
  assert.match(html, /data-act="ev-source" data-source=""/, '来源过滤回执可清除');
  assert.match(html, /data-act="ev-level" data-lv=""/, '级别过滤回执可清除');
  assert.match(html, /data-act="ev-clear"/, '一键清空过滤');
  assert.match(html, /显示 2 \/ 共 9/, '计数=过滤后/全窗');
  const src = read('screens/events.js');
  assert.equal((src.match(/id="ev-q"/g) || []).length, 1, '搜索框唯一位置（不自造第二位置）');
});

test('#209 ②：左栏类型 rail + 来源/级别 tab（辅助轴 ≤3 层）', () => {
  const src = read('screens/events.js');
  assert.match(src, /ev-layout/, '左右双栏容器在场');
  assert.match(src, /eventTypeRailHtml/, '左栏类型 rail');
  assert.match(src, /eventSourceTabsHtml\(state\.source, sourceOptions\)/, '来源 tab 接线（观测源计数）');
  assert.match(src, /eventLevelTabsHtml\(state\.level\)/, '级别 tab 接线');
  const source = eventSourceTabsHtml('agent');
  assert.match(source, /data-act="ev-source" data-source="agent"/);
  assert.match(source, /代理/, '来源主词人话（agent=代理）');
  for (const s of ['human', 'agent', 'connector', 'system', 'apply', 'core']) assert.ok(EVENT_SOURCES.includes(s), s + ' 在来源词表');
  const opts = eventSourceOptions([
    { source: 'human' }, { source: 'human' }, { source: 'apply' }, { source: 'wildsrc' },
  ]);
  assert.deepEqual(opts.map((x) => x.value), ['human', 'apply', 'wildsrc'], '固定词汇先行+野源附尾，不藏来源');
  assert.equal(opts[0].count, 2, '来源 tab 带计数');
  assert.match(eventSourceTabsHtml('human', opts), /人工<span class="ev-tab-count mono">2<\/span>/, '计数进 tab');
  const level = eventLevelTabsHtml('error');
  assert.match(level, /data-act="ev-level" data-lv="error"/);
  const css = readWeb('styles/screens.css');
  for (const cls of ['.ev-water', '.ev-tab-row', '.ev-pub-grid']) assert.match(css, new RegExp(cls.replace('.', '\\.cc-app \\.')), cls + ' 样式在场');
});

test('#209 ③：发事件表单 type 词表直出（声明序），四字段与注入契约同词形', () => {
  const html = eventPublishFormHtml(['DocApplied', 'Escalate']);
  assert.match(html, /data-ev-pub/, '表单卡在场');
  assert.match(html, /<option value="DocApplied">DocApplied<\/option><option value="Escalate">Escalate<\/option>/, 'type=词表直出且保声明序');
  for (const f of ['type', 'involved', 'level', 'dedupKey']) assert.match(html, new RegExp('data-pub-field="' + f + '"'), f + ' 字段在场');
  assert.match(html, /data-pub-submit/, '提交按钮在场');
  assert.match(html, /来源=人工（服务端判定）/, '来源恒服务侧判定（前端不冒充 source 参数）');
  const empty = eventPublishFormHtml([]);
  assert.match(empty, /类型词表未注入/, '词表缺席=诚实词形');
  assert.match(empty, /data-pub-submit disabled/, '词表缺席=提交禁用（不编造类型）');
  const src = read('screens/events.js');
  assert.match(src, /ctx\.api\.eventPub\(payload\)/, '注入动作统一走 api.eventPub（#351 双通路单点）');
  /* #351：直连/回退双通路与主体声明下沉 api.js（eventPub 内建 v1/events 优先 →
   * 宿主 event-pub 回退 404/405 判据）——events.js 不再各自实现一份。 */
  const apiSrc = read('core/api.js');
  assert.match(apiSrc, /request\('v1\/events', \{ method: 'POST'/, '直连部署直发 POST /v1/events');
  assert.match(apiSrc, /subject: consoleSubjectOf\(\)/, '直连部署携带 console 本地信任主体');
  assert.match(apiSrc, /\/core-console\/event-pub/, '插件代理部署回退宿主 event-pub 注入通路');
  assert.match(src, /\['involved', 'level', 'dedupKey'\]/, '可选字段=involved/level/dedupKey');
});

test('#209 ④：type/source/level 过滤与 URL 深链回放', () => {
  const state = parseEventQuery('#/events?type=Escalate&source=human&level=error&sort=time-desc');
  assert.equal(state.type, 'Escalate');
  assert.equal(state.source, 'human');
  assert.equal(state.level, 'error');
  assert.equal(eventListRoute(state), 'events?type=Escalate&level=error&source=human&sort=time-desc');
  const rows = [
    { eventId: 'e1', type: 'Escalate', source: 'human', level: 'error' },
    { eventId: 'e2', type: 'Escalate', source: 'agent', level: 'error' },
    { eventId: 'e3', type: 'DocApplied', source: 'human', level: 'info' },
  ];
  assert.deepEqual(filterEventRows(rows, { source: 'human' }).map((e) => e.eventId), ['e1', 'e3']);
  assert.deepEqual(filterEventRows(rows, { type: 'Escalate', source: 'agent', level: 'error' }).map((e) => e.eventId), ['e2']);
  assert.deepEqual(filterEventRows(rows, { source: 'connector' }), [], '零命中=空集不编造');
});

test('#209 回归：#191 双栏页 hasFilter 判据在场（零 ReferenceError）', () => {
  const src = read('screens/events.js');
  assert.match(src, /const hasFilter = !!\(state\.type \|\| state\.source/, '过滤判据必须在渲染前定义（#191 引入的未定义引用回归）');
  assert.match(src, /state\.source/, 'hasFilter 覆盖来源轴');
});
