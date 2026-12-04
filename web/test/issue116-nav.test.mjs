/* issue116-nav.test.mjs —— #116/#157 导航/路由接线的机械回归：
 * ① devops 工作台 level 与 devops-sre 侧栏条目；② SRE 路由注册（复用已交付模块）；
 * ③ 左栏整栏收起（localStorage 记忆 + CSS 窄条 + hover title）；
 * ④ #157 品牌行下拉工作台切换（全工作台可达 + cc.level 记忆 + 按钮词形反映当前工作台）。
 * 源码断言（与 brand.test.mjs 同族）——不依赖 DOM，bundle 不 minify 故标记原样落产物。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const root = new URL('../../', import.meta.url); // worktree 根
const read = (p) => readFileSync(new URL(p, root), 'utf8');
const stripComments = (s) => s.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');

test('#116 devops 工作台 level 声明 + devops-sre 侧栏入口', () => {
  const main = read('web/src/main.js');
  assert.match(main, /level: 'devops', label: 'devops 工作台'/);
  /* 2026-12-04：devops 工作台首页改为 Chat+能干啥（devops-home），SRE 监控降为域内页面。 */
  assert.match(main, /home: 'devops-home'/);
  assert.match(main, /\['devops-home', '工作台首页', '⌂'\]/);
  assert.match(main, /\['devops-sre', 'SRE 服务监控', '◉'\]/);
});

test('#116 devops-sre 路由接线（模块已交付，不再落未知路径）', () => {
  const main = read('web/src/main.js');
  assert.match(main, /devopsSre: \(\) => import\('\.\/screens\/devops-sre\.js'\)/);
  /* 2026-12-04：路由常量与 devops-home 常量同源导入（main.js 只静态依赖这份纯常量）。 */
  assert.match(main, /import \{ SRE_ROUTE, DEVOPS_HOME_ROUTE \} from '\.\/screens\/devops-sre-status\.js'/);
  assert.match(main, /\.route\(SRE_ROUTE, lazyScreen\('devopsSre'\)\)/);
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
  assert.match(main, /class="nav-item ' \+ cls \+ '" title="/); // 收起态 hover 浮出词形（T-UI-01 重组后 navItemHtml 统一出条目行）
  const css = read('web/styles/base.css');
  assert.match(css, /--side-w-collapsed:/);
  assert.match(css, /\.side-collapsed \.sidebar \{ width: var\(--side-w-collapsed\)/);
});

test('#157 品牌行下拉切换：全工作台可达 + cc.level 记忆 + 当前工作台词形', () => {
  const main = read('web/src/main.js');
  assert.match(main, /data-workbench-toggle/);
  assert.match(main, /data-workbench-label/);
  assert.match(main, /data-workbench-menu/);
  assert.match(main, /const WORKBENCH_LABEL = Object\.freeze\(\{ sys: '系统工作台', devops: 'devops 工作台'/);
  /* #157：三元轮转退役——菜单列全部 NAV_TREE 工作台（含此前轮转够不到的 deploy），点选直切。 */
  assert.ok(!main.includes("const order = ['sys', 'devops', 'dev'];"), '轮转切换应退役');
  assert.match(main, /localStorage\.setItem\('cc\.level', curLevel\)/);
  assert.match(main, /function paintWorkbenchLabel\(\)/);
  assert.match(main, /function workbenchMenuItemsHtml\(\)/);
  assert.match(main, /\[data-workbench-menu\] \[data-level\]/, '切换只由菜单项触发，不误伤其它屏 data-level 状态点');
});

test('#157 下拉菜单覆盖全部工作台（sys/devops/dev/deploy），未来新增自动进菜单', () => {
  const main = stripComments(read('web/src/main.js'));
  const treeSrc = main.match(/const NAV_TREE = \[[\s\S]*?\n\];/);
  const labelSrc = main.match(/const WORKBENCH_LABEL = Object\.freeze\(\{[^}]*\}\);/);
  const menuSrc = main.match(/function workbenchMenuItemsHtml\(\) \{[\s\S]*?\n\}/);
  assert.ok(treeSrc && labelSrc && menuSrc, 'NAV_TREE/WORKBENCH_LABEL/菜单项源码应可定位');

  /** 隔离作用域跑真实 NAV_TREE + workbenchMenuItemsHtml（依赖仅 tr/esc/curLevel/navTree）。 */
  const build = new Function('BRAND', 'DEFAULT_CHAT_AGENT', 'tr', 'esc', 'curLevel',
    treeSrc[0].replace(/DEV_ROUTE/g, '"dev-overview"') + '\n' + labelSrc[0] +
    '\nfunction navTree() { return NAV_TREE; }\n' + menuSrc[0] +
    '\nreturn { tree: NAV_TREE, html: workbenchMenuItemsHtml() };');
  const ctx = build('Fio', 'core-headless', (s) => s, (s) => String(s), 'devops');

  for (const sec of ctx.tree) assert.ok(ctx.html.includes('data-level="' + sec.level + '"'), '下拉菜单缺工作台: ' + sec.level);
  assert.equal((ctx.html.match(/class="wb-menu-item/g) || []).length, ctx.tree.length, '菜单项数 === 一级 NAV_TREE 长度');
  assert.ok(ctx.html.includes('class="wb-menu-item active" data-level="devops"'), '当前工作台高亮');
  assert.ok(ctx.html.includes('系统工作台'), 'sys 用「系统工作台」词形而非品牌词');
});

test('#116 新增词形有 EN 译（缺译回退语义不破坏）', () => {
  const en = JSON.parse(read('web/src/core/locales/en.json'));
  for (const k of ['devops 工作台', '切换工作台', '展开左栏', '收起左栏', '部署视图']) {
    assert.ok(typeof en[k] === 'string' && en[k].length > 0, k + ' 应有 EN 译');
  }
});
