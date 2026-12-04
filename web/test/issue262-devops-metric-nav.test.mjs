/* issue262-devops-metric-nav.test.mjs —— #262 magpie-metric 归 devops 工作台：
 * ① NAV_TREE 归属：sys 侧栏无「LLM 指标」，devops items 有且唯一；
 * ② 老深链 #/magpie-metric 路由保留，paintNav 按 NAV_TREE 切到 devops；
 * ③ devops tab 条（SRE 页与 LLM 指标页同源）——active/aria 词形；
 * ④ 归属表文档存在（面 ↔ 工作台），避免后续继续随手塞。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { DEVOPS_TABS, devopsTabsHtml } from '../src/screens/devops-tabs.js';
import { sreShellHtml } from '../src/screens/devops-sre.js';
import { magpieMetricHtml } from '../src/screens/magpie-metric.js';

const SRC = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');
const MAIN = SRC('../src/main.js');

function navTreeOf(src = MAIN) {
  const treeSrc = src.match(/const NAV_TREE = \[[\s\S]*?\n\];/);
  assert.ok(treeSrc, 'NAV_TREE 源码应可定位');
  return new Function('BRAND', 'DEV_ROUTE', treeSrc[0] + '\nreturn NAV_TREE;')('Fio', 'dev-overview');
}

/* T-UI-01（2026-12-04）侧栏重组：items 含可折叠组对象 {label,items:[…]}——
 * 扁平化取路由条目后再断言（组内条目与平铺条目同判）。 */
const rowsOf = (sec) => [...sec.items, ...((sec.sub && sec.sub.items) || [])]
  .flatMap((e) => (Array.isArray(e) ? [e] : ((e && e.items) || []).filter(Array.isArray)));

test('#262 ①NAV_TREE：sys 侧栏无 LLM 指标，devops 侧栏有且唯一', () => {
  const tree = navTreeOf();
  const sys = tree.find((s) => s.level === 'sys');
  const devops = tree.find((s) => s.level === 'devops');
  assert.ok(sys && devops, 'sys/devops 工作台均应存在');

  const sysRows = rowsOf(sys);
  assert.ok(!sysRows.some(([r]) => r === 'magpie-metric'), 'sys 侧栏不应再挂 magpie-metric');
  assert.ok(!sysRows.some(([, label]) => label === 'LLM 指标'), 'sys 侧栏搜不到「LLM 指标」');

  const hits = tree.flatMap(rowsOf).filter(([r]) => r === 'magpie-metric');
  assert.equal(hits.length, 1, 'magpie-metric 导航项应唯一');
  assert.deepEqual(hits[0], ['magpie-metric', 'LLM 指标', '◎']);
  /* 2026-12-04：工作台首页=devops-home（Chat+能干啥）；SRE 监控仍是域内第一入口之一。 */
  assert.equal(devops.home, 'devops-home');
  assert.ok(devops.items.some(([r]) => r === 'magpie-metric'), 'devops items 应含 LLM 指标');
});

test('#262 ②老深链保留 + 归属切 devops 的数据源', () => {
  /* #260 分块后屏一律走 lazyScreen：路由词仍在，加载器指向 magpie-metric 屏模块。 */
  assert.match(MAIN, /magpieMetric: \(\) => import\('\.\/screens\/magpie-metric\.js'\)/, '屏懒加载器在册');
  assert.match(MAIN, /\.route\('magpie-metric', lazyScreen\('magpieMetric'\)\)/, '路由词保留可深链');
  const paint = MAIN.match(/function paintNav\(route\) \{[\s\S]*?\n\}/);
  assert.ok(paint, 'paintNav 源码应可定位');
  assert.match(paint[0], /navTree\(\)\.find/, 'paintNav 按 NAV_TREE 找归属工作台');
  assert.match(paint[0], /s\.items\.some/, '归属判定含一级 items（devops 侧栏）');
  /* 先切工作台/重绘侧栏，再统一上 active——否则旧深链切域后新树丢失高亮。 */
  assert.ok(paint[0].indexOf('tree.innerHTML = sidebarHtml()') < paint[0].indexOf("classList.toggle('active'"),
    'paintNav 应先重绘目标工作台侧栏，再上 active');

  const tree = navTreeOf();
  const owner = tree.find((s) => rowsOf(s).some(([r]) => r === 'magpie-metric'));
  assert.equal(owner.level, 'devops', '#/magpie-metric 归属 devops，而不是 sys');
});

test('#262 ③devops tab 条：SRE 与 LLM 指标同源、active/aria 正确', () => {
  assert.deepEqual(DEVOPS_TABS.map((t) => t.route), ['devops-home', 'devops-sre', 'magpie-metric']);
  const sreTabs = devopsTabsHtml('devops-sre');
  assert.match(sreTabs, /data-devops-tabs/);
  const tabTag = (html, route) => html.match(new RegExp('<button[^>]*data-devops-tab="' + route + '"[^>]*>'))[0];
  assert.match(tabTag(sreTabs, 'devops-sre'), /aria-selected="true"/);
  assert.match(tabTag(sreTabs, 'magpie-metric'), /aria-selected="false"/);
  assert.match(sreTabs, /data-go="magpie-metric"/);

  const metricTabs = devopsTabsHtml('magpie-metric');
  assert.match(tabTag(metricTabs, 'magpie-metric'), /aria-selected="true"/);
  assert.equal((metricTabs.match(/aria-selected="true"/g) || []).length, 1, '只允许一个 active tab');

  assert.match(sreShellHtml(), /data-devops-tabs/, 'SRE 页头带 devops tab');
  const view = {
    state: 'ok',
    view: {
      system: 'llm-metric-system', instanceName: 'magpie-metric-system-instance', scope: 'llm-metric',
      deployment: {}, installPlan: [], metricEndpoint: 'v1/connectops/magpie/metric-query',
    },
  };
  const metricHtml = magpieMetricHtml(view);
  assert.match(metricHtml, /data-mm-install/, 'LLM 指标页保留一键安装');
  assert.match(metricHtml, /data-mm-query-btn/, 'LLM 指标页保留 metric-query');
  assert.match(metricHtml, /data-devops-tabs/, 'LLM 指标页带同一 tab 条');
  assert.match(tabTag(metricHtml, 'magpie-metric'), /aria-selected="true"/);
});

test('#262 ④归属表文档：面 ↔ 工作台 判据可查', () => {
  const doc = SRC('../../docs/workbench-ownership.md');
  assert.match(doc, /面 ↔ 工作台 归属表/);
  assert.match(doc, /\| `magpie-metric` \| `devops` \|/);
  assert.match(doc, /\| `network` \| 无侧栏归属/);
  assert.match(doc, /\| `setup` \| 无侧栏归属/);
});
