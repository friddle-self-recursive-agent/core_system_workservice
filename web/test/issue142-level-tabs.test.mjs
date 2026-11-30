/* issue142-level-tabs.test.mjs —— #157 收口回归（原 #142 tab 行硬约束随 tab 退役改写）：
 * ① [data-level-tabs] / level-tab 整排退场——渲染后的 shellHtml 顶栏零 tab 元素；
 * ② 工作台切换入口收进品牌行下拉（data-workbench-menu），按钮词形反映当前工作台；
 * ③ 页面名/面包屑永不进切换入口（继承 #142 硬约束）——main.js 不再调 crumbLabel；
 * ④ #138 双标题退场：页面名只由屏内 screenHead 出一份。
 * 源码断言（与 issue116-nav.test.mjs 同族）：隔离作用域求值，不引 jsdom/不触发挂载副作用。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const root = new URL('../../', import.meta.url); // worktree 根
const read = (p) => readFileSync(new URL(p, root), 'utf8');
const stripComments = (s) => s.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');

const MAIN = stripComments(read('web/src/main.js'));
const shellSrc = MAIN.match(/function shellHtml\(\) \{[\s\S]*?\n\}/);
assert.ok(shellSrc, 'shellHtml 源码应可定位');

/** 隔离作用域跑真实 shellHtml（依赖全部桩注入）——拿到真实渲染 HTML 做顶栏断言。 */
function shell() {
  const build = new Function(
    'BRAND', 'tr', 'esc', 'workbenchLabel', 'curLevel', 'sideCollapsed',
    'sidebarHtml', 'sideFootHtml', 'langToggleHtml', 'workbenchMenuHtml',
    shellSrc[0] + '\nreturn shellHtml();');
  return build(
    'Fio', (s) => s, (s) => String(s),
    (l) => ({ sys: '系统工作台', devops: 'devops 工作台', dev: 'dev 工作台', deploy: '部署视图' }[l] || ''),
    'sys', false, () => '<nav class="side-nav l2"></nav>', () => '<div class="side-foot"></div>',
    () => '<span class="lang-toggle"></span>', () => '<div class="wb-menu" data-workbench-menu hidden></div>');
}

test('#157 顶栏零 level-tab 元素（shellHtml 渲染后断言）', () => {
  const html = shell();
  assert.equal((html.match(/level-tab/g) || []).length, 0, '顶栏不得残留任何 level-tab');
  assert.ok(!html.includes('data-level-tabs'), '[data-level-tabs] 容器应整排退役');
  assert.ok(!MAIN.includes('function levelTabsHtml()'), 'levelTabsHtml 应随 tab 行退役');
  assert.ok(!MAIN.includes('levelTabsHtml('), 'main.js 不应再调用 levelTabsHtml');
  const topbar = html.match(/<header class="topbar">[\s\S]*?<\/header>/);
  assert.ok(topbar, 'topbar 应可定位');
  assert.ok(!topbar[0].includes('level-tab'), 'topbar 内零 tab');
  assert.ok(topbar[0].includes('topbar-right'), 'topbar 仅保留右侧连接灯/语言切换');
});

test('#157 工作台切换收进品牌行下拉：按钮词形 + 菜单容器在场', () => {
  const html = shell();
  assert.ok(html.includes('data-workbench-toggle'), '品牌行切换按钮在场');
  assert.ok(html.includes('data-workbench-label'), '当前工作台词形位在场');
  assert.ok(html.includes('data-workbench-menu'), '下拉菜单容器在场');
  assert.ok(html.includes('aria-expanded="false"'), '下拉初始收起');
  assert.match(MAIN, /const WORKBENCH_LABEL = Object\.freeze\(\{ sys: '系统工作台', devops: 'devops 工作台'/);
  assert.match(MAIN, /function workbenchMenuItemsHtml\(\)/);
  assert.match(MAIN, /function workbenchMenuHtml\(\)/);
  assert.match(MAIN, /navTree\(\)\.map\(/, '菜单唯一数据源=一级 NAV_TREE');
});

test('#157 页面名/深链词形不进切换入口（#142 硬约束继承）', () => {
  assert.ok(!MAIN.includes('crumbLabel('), 'main.js 不应再调用 crumbLabel');
  assert.ok(!MAIN.includes('data-topbar-crumb'), '顶栏面包屑节点应退场');
  const menuSrc = MAIN.match(/function workbenchMenuItemsHtml\(\) \{[\s\S]*?\n\}/);
  assert.ok(menuSrc, '菜单项源码应可定位');
  for (const pageLabel of ['SRE 服务监控', '运行详情', '文档编辑器', '任务详情', '工作流']) {
    assert.ok(!menuSrc[0].includes(pageLabel), '页面级词形混入下拉菜单: ' + pageLabel);
  }
});

test('#142/#138 devops-sre 双标题退场：页面名只留屏内一份 screenHead', () => {
  const sre = read('web/src/screens/devops-sre.js');
  const sreShell = sre.match(/export function sreShellHtml\(\) \{[\s\S]*?\n\}/);
  assert.ok(sreShell, 'sreShellHtml 源码应可定位');
  assert.equal((sreShell[0].match(/screenHead\(/g) || []).length, 1, 'sreShellHtml 只应有一份屏头');
  const render = sre.match(/export function renderSreHtml\([^)]*\) \{[\s\S]*?\n\}/);
  assert.ok(render, 'renderSreHtml 源码应可定位');
  assert.equal((render[0].match(/screenHead\(/g) || []).length, 0, 'renderSreHtml 屏内零屏头（壳层唯一）');
  const css = read('web/styles/base.css');
  assert.ok(!css.includes('.topbar-crumb'), '顶栏面包屑样式应随节点退场');
  assert.ok(!css.includes('.level-tab'), '顶栏 tab 样式应随 tab 行退场');
});
