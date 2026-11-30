/* issue116-nav.test.mjs —— #116 导航/路由接线的机械回归：
 * ① devops 工作台 level 与 devops-sre 侧栏条目；② SRE 路由注册（复用已交付模块）；
 * ③ 左栏整栏收起（localStorage 记忆 + CSS 窄条 + hover title）；④ 品牌行工作台切换。
 * 源码断言（与 brand.test.mjs 同族）——不依赖 DOM，bundle 不 minify 故标记原样落产物。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const root = new URL('../../', import.meta.url); // worktree 根
const read = (p) => readFileSync(new URL(p, root), 'utf8');

test('#116 devops 工作台 level 声明 + devops-sre 侧栏入口', () => {
  const main = read('web/src/main.js');
  assert.match(main, /level: 'devops', label: 'devops 工作台'/);
  assert.match(main, /home: 'devops-sre'/);
  assert.match(main, /\['devops-sre', 'SRE 服务监控', '◉'\]/);
});

test('#116 devops-sre 路由接线（模块已交付，不再落未知路径）', () => {
  const main = read('web/src/main.js');
  assert.match(main, /import \* as devopsSre from '\.\/screens\/devops-sre\.js'/);
  assert.match(main, /import \{ SRE_ROUTE \} from '\.\/screens\/devops-sre-status\.js'/);
  assert.match(main, /\.route\(SRE_ROUTE, screenOf\(devopsSre\.render\)\)/);
  const status = read('web/src/screens/devops-sre-status.js');
  assert.match(status, /export const SRE_ROUTE = 'devops-sre'/);
  assert.match(status, /defaultOn: true/);
  assert.match(status, /mountGate: 'page-mount\/BIZ-WF-3'/);
});

test('#116 左栏整栏收起：toggle + localStorage 记忆 + 窄条 CSS + hover title', () => {
  const main = read('web/src/main.js');
  assert.match(main, /localStorage\.getItem\('cc\.sideCollapsed'\)/);
  assert.match(main, /localStorage\.setItem\('cc\.sideCollapsed'/);
  assert.match(main, /data-side-collapse/);
  assert.match(main, /classList\.toggle\('side-collapsed', sideCollapsed\)/);
  assert.match(main, /class="nav-item l2" title="/); // 收起态 hover 浮出词形
  const css = read('web/styles/base.css');
  assert.match(css, /--side-w-collapsed:/);
  assert.match(css, /\.side-collapsed \.sidebar \{ width: var\(--side-w-collapsed\)/);
});

test('#116 品牌行工作台切换：sys ↔ devops + cc.level 记忆 + 副标题现译', () => {
  const main = read('web/src/main.js');
  assert.match(main, /data-workbench-toggle/);
  assert.match(main, /data-workbench-label/);
  assert.match(main, /const WORKBENCH_LABEL = Object\.freeze\(\{ sys: '系统工作台', devops: 'devops 工作台'/);
  /* #139：品牌行切换扩成 sys→devops→dev 三态轮转（order 数组取下一档），旧二元翻转词退役。 */
  assert.match(main, /const order = \['sys', 'devops', 'dev'\];/);
  assert.match(main, /order\[\(i \+ 1\) % order\.length\]/);
  assert.match(main, /localStorage\.setItem\('cc\.level', curLevel\)/);
  assert.match(main, /function paintWorkbenchLabel\(\)/);
});

test('#116 新增词形有 EN 译（缺译回退语义不破坏）', () => {
  const en = JSON.parse(read('web/src/core/locales/en.json'));
  for (const k of ['devops 工作台', '切换工作台', '展开左栏', '收起左栏', '部署视图']) {
    assert.ok(typeof en[k] === 'string' && en[k].length > 0, k + ' 应有 EN 译');
  }
});
