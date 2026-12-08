/* issue389-nav.test.mjs —— #389 侧栏重组机械回归（2026-12-09 用户裁决）：
 * ① 工作与流程 → 任务中心（提案/事件管控/会话/流程运行归其下）；
 * ② 新增一级入口「Workflow」——页签聚合屏，注册表/新建/清理 job/run 视图四页签在册；
 * ③ 设计文档升 L1 更名「文档」；旧路由词全保留（深链不破）。
 * 源码断言 + workflow-hub 纯函数直测（零 DOM 依赖）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { WORKFLOW_HUB_TABS, workflowHubCardsHtml } from '../src/screens/workflow-hub.js';

const read = (p) => readFileSync(fileURLToPath(new URL('../' + p, import.meta.url)), 'utf8');
const MAIN = read('src/main.js');

/** sys 段源码（NAV_TREE 首个 section，止于首个 `\n  },\n`）——与其它 nav 测试同锚。 */
const sysSrc = () => {
  const m = MAIN.match(/const NAV_TREE = \[[\s\S]*?\n  \},\n/);
  assert.ok(m, 'NAV_TREE sys 段应可定位');
  return m[0];
};

test('#389 ①：任务中心分区在册（含 tasks/workflows/proposals/events/chatlist），工作与流程词形退场', () => {
  const sys = sysSrc();
  assert.match(sys, /\{ label: '任务中心', icon: '⊞', items: \[[\s\S]*?\] \}/);
  for (const r of ['tasks', 'workflows', 'proposals', 'events', 'chatlist']) {
    assert.match(sys, new RegExp("\\['" + r + "', "), '任务中心缺路由词：' + r);
  }
  assert.ok(!sys.includes("['tasks', '工作与流程'"), '旧分区词形不应残留');
});

test('#389 ②：Workflow 一级入口在册 + 页签聚合屏路由接线', () => {
  const sys = sysSrc();
  assert.match(sys, /\['workflow', 'Workflow', '⟳'\]/, '一级入口 Workflow 应在册');
  assert.match(MAIN, /\.route\('workflow', lazyScreen\('workflow'\)\)/, 'workflow 深链应注册');
  assert.match(MAIN, /workflow: \(\) => import\('\.\/screens\/workflow-hub\.js'\)/, 'workflow 屏应动态加载');
});

test('#389 ②：四页签词表闭合——注册表/新建/清理 job/run 视图，路由全在册', () => {
  assert.deepEqual(WORKFLOW_HUB_TABS.map((t) => t.key), ['registry', 'create', 'cleanup', 'runs']);
  assert.deepEqual(WORKFLOW_HUB_TABS.map((t) => t.route),
    ['workflows', 'workflows?create=1', 'workflows', 'workflows?view=runs']);
  for (const route of ['workflows', 'workflow']) {
    assert.match(MAIN, new RegExp("\\.route\\('" + route + "'"), '路由未注册：' + route);
  }
  const html = workflowHubCardsHtml(WORKFLOW_HUB_TABS);
  assert.equal((html.match(/data-wf-hub=/g) || []).length, 4, '四张页签卡');
  assert.match(html, /data-go="workflows\?create=1"/);
  assert.match(html, /data-go="workflows\?view=runs"/);
});

test('#389 ③：设计文档升 L1 更名「文档」，收纳·资产组不再挂设计文档', () => {
  const sys = sysSrc();
  assert.match(sys, /\['designdoc', '文档', '✎'\]/, '设计文档应升 L1 更名文档');
  const asset = sys.match(/\{ label: '收纳·资产'[\s\S]*?\] \}/);
  assert.ok(asset && !asset[0].includes('designdoc'), '收纳·资产组不应再挂设计文档');
  /* 旧深链不破：designdoc/docs/proposals/wf 路由原样保留。 */
  for (const route of ['designdoc', 'docs', 'proposals', 'wf/:name', 'wf/:name/r/:n']) {
    assert.match(MAIN, new RegExp("\\.route\\('" + route.replace(/:/g, '\\:') + "'"), '旧深链应保留：' + route);
  }
});
