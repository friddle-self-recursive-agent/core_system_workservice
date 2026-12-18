import { SETTINGS_SECTIONS } from '../src/core/settings-sections.js';
/* issue157-workbench-dropdown.test.mjs —— #157 验收回归：
 * ① 顶栏零 level-tab 元素；② 品牌行下拉列出全部工作台（未来新增自动进菜单）；
 * ③ 当前工作台在按钮形态与菜单 active 态上反映；④ cc.level localStorage 记忆；
 * ⑤ 点选菜单项联动侧栏树并路由到工作台首页。
 * 源码断言（与 issue116/issue142 同族）：抽 NAV_TREE/WORKBENCH_LABEL/workbenchMenuItemsHtml
 * 原文在隔离作用域求值，不引入 jsdom、不触发 main.js 的 CSS import 与挂载副作用。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const root = new URL('../../', import.meta.url); // worktree 根
const read = (p) => readFileSync(new URL(p, root), 'utf8');
const stripComments = (s) => s.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');

const MAIN = stripComments(read('web/src/main.js'));
const treeSrc = MAIN.match(/const NAV_TREE = \[[\s\S]*?\n\];/);
const labelSrc = MAIN.match(/const WORKBENCH_LABEL = Object\.freeze\(\{[^}]+\}\);/);
const menuSrc = MAIN.match(/function workbenchMenuItemsHtml\(\) \{[\s\S]*?\n\}/);
assert.ok(treeSrc, 'NAV_TREE 源码应可定位');
assert.ok(labelSrc, 'WORKBENCH_LABEL 源码应可定位');
assert.ok(menuSrc, 'workbenchMenuItemsHtml 源码应可定位');

/** 在隔离作用域跑真实的 NAV_TREE + workbenchMenuItemsHtml。 */
function menuAt(level) {
  const build = new Function('tr', 'esc', 'BRAND', 'DEFAULT_CHAT_AGENT', 'curLevel',
    'const SETTINGS_SECTIONS = ' + JSON.stringify(SETTINGS_SECTIONS) + ';\n' + treeSrc[0].replace(/DEV_ROUTE/g, '"dev-overview"') + '\n' +
    labelSrc[0] + '\n' +
    'function navTree() { return NAV_TREE; }\n' + menuSrc[0] +
    '\nreturn { NAV_TREE, workbenchMenuItemsHtml };');
  const ctx = build((s) => s, (s) => String(s), 'Fio', 'core-headless', level);
  return { tree: ctx.NAV_TREE, html: ctx.workbenchMenuItemsHtml() };
}

test('#157 顶栏零 level-tab 元素（验收硬断言）', () => {
  const shell = MAIN.match(/function shellHtml\(\) \{[\s\S]*?\n\}/);
  assert.ok(shell, 'shellHtml 源码应可定位');
  assert.ok(!shell[0].includes('level-tab'), 'shellHtml 不应含 level-tab 词位');
  assert.ok(!shell[0].includes('data-level-tabs'), 'shellHtml 不应含 data-level-tabs 容器');
  assert.ok(!MAIN.includes('function levelTabsHtml('), 'main.js 不应再定义 levelTabsHtml');
  assert.ok(!MAIN.includes('tabs.innerHTML = levelTabsHtml()'), 'main.js 不应再重绘 tab 行');
  const css = read('web/styles/base.css');
  assert.ok(!/\.cc-app \.level-tab\b/.test(css), 'CSS 中 level-tab 样式应退场');
});

test('#157 下拉列出全部工作台（sys/devops/dev/user，未来新增自动进菜单）', () => {
  const { tree, html } = menuAt('sys');
  const items = html.match(/data-level="/g) || [];
  assert.equal(items.length, tree.length, '菜单项数应恒等于一级 NAV_TREE 数');
  for (const sec of tree) {
    assert.ok(html.includes('data-level="' + sec.level + '"'), '工作台菜单项缺失: ' + sec.level);
  }
  for (const level of ['sys', 'devops', 'dev', 'user']) {
    assert.ok(html.includes('data-level="' + level + '"'), '工作台应可达: ' + level);
  }
  assert.ok(!html.includes('SRE 服务监控'), '页面级形态不进下拉菜单');
});

test('#157 当前工作台在菜单 active 态上反映', () => {
  for (const level of ['sys', 'devops', 'dev', 'user']) {
    const { html } = menuAt(level);
    const active = html.match(/class="wb-menu-item active" data-level="([^"]+)"/) || [];
    assert.equal(active.length, 2, '每个工作台应有且仅有一个 active 项（level=' + level + '）');
    assert.equal(active[1], level, 'active 项应为当前工作台');
  }
});

test('#157 未来新增工作台：按钮形态与菜单同源（未登记标签回退 NAV_TREE 形态）', () => {
  const fnSrc = MAIN.match(/function workbenchLabel\(level\) \{[\s\S]*?\n\}/);
  assert.ok(fnSrc, 'workbenchLabel 源码应可定位');
  const build = new Function('tr', 'navTree', 'WORKBENCH_LABEL',
    fnSrc[0] + '\nreturn workbenchLabel;');
  const label = build((s) => s,
    () => [{ level: 'sys', label: 'Fio' }, { level: 'future', label: '未来工作台' }],
    { sys: '系统工作台' });
  assert.equal(label('future'), '未来工作台', '未来工作台按钮形态应取 NAV_TREE 形态，不落回系统工作台');
  assert.equal(label('sys'), '系统工作台', 'sys 仍用「系统工作台」');
});

test('#157 品牌行按钮反映当前工作台 + ▾ 形态 + aria-expanded', () => {
  assert.match(MAIN, /data-workbench-toggle/);
  assert.match(MAIN, /data-workbench-label/);
  assert.match(MAIN, /<span class="wb-caret">▾<\/span>/);
  assert.match(MAIN, /aria-expanded="false"/);
  assert.match(MAIN, /function workbenchLabel\(level\)/);
  assert.match(MAIN, /function paintWorkbenchLabel\(\)/);
});

test('#157 cc.level localStorage 记忆（读+写）', () => {
  assert.match(MAIN, /localStorage\.getItem\('cc\.level'\)/);
  assert.match(MAIN, /localStorage\.setItem\('cc\.level', curLevel\)/);
});

test('#157 点选菜单项联动侧栏树并路由到工作台首页', () => {
  const handler = MAIN.match(/const lv = ev\.target\.closest\('\[data-workbench-menu\] \[data-level\]'\);[\s\S]*?return; \}/);
  assert.ok(handler, 'data-level 处理器应可定位（选择器限定在品牌行下拉菜单内）');
  assert.match(handler[0], /curLevel = (lv\.dataset\.level|next)/);
  assert.match(handler[0], /tree\.innerHTML = sidebarHtml\(\)/);
  assert.match(handler[0], /closeWorkbenchMenu\(root\)/);
  assert.match(handler[0], /router\.go\(\(sec && sec\.home\) \|\| 'home'\)/);
});

test('#157 品牌行按钮 toggle 下拉（不再轮转切换）', () => {
  const handler = MAIN.match(/const wb = ev\.target\.closest\('\[data-workbench-toggle\]'\);[\s\S]*?return; \}/);
  assert.ok(handler, 'data-workbench-toggle 处理器应可定位');
  assert.match(handler[0], /menu\.hidden = !open/);
  assert.ok(!handler[0].includes("const order = ['sys', 'devops', 'dev']"), '旧三态轮转应退役');
});
