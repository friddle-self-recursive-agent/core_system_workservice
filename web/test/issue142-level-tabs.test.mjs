/* issue142-level-tabs.test.mjs —— #142 硬约束回归：
 * ① [data-level-tabs] 的子元素数恒等于一级 NAV_TREE 数（对每个 curLevel 都成立）；
 * ② 页面名/深链词形永不进 tab 行；shellHtml 的 tab 容器只放 levelTabsHtml()；
 * ③ 顶栏面包屑退场（#138 双标题同源）——当前页名只由屏内 screenHead 出一份。
 * 源码断言（与 issue116-nav.test.mjs 同族）：抽 NAV_TREE/levelTabsHtml 原文在隔离作用域求值，
 * 不引入 jsdom、不触发 main.js 的 CSS import 与挂载副作用。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const root = new URL('../../', import.meta.url); // worktree 根
const read = (p) => readFileSync(new URL(p, root), 'utf8');
const stripComments = (s) => s.replace(/\/\*[\s\S]*?\*\//g, '').replace(/^\s*\/\/.*$/gm, '');

const MAIN = stripComments(read('web/src/main.js'));
const treeSrc = MAIN.match(/const NAV_TREE = \[[\s\S]*?\n\];/);
const tabsSrc = MAIN.match(/function levelTabsHtml\(\) \{[\s\S]*?\n\}/);
assert.ok(treeSrc, 'NAV_TREE 源码应可定位');
assert.ok(tabsSrc, 'levelTabsHtml 源码应可定位');

/** 在隔离作用域跑真实的 NAV_TREE + levelTabsHtml（依赖仅 tr/esc/curLevel/navTree）。 */
function tabsAt(level) {
  const build = new Function('tr', 'esc', 'BRAND', 'DEFAULT_CHAT_AGENT', 'curLevel',
    treeSrc[0].replace(/DEV_ROUTE/g, '"dev-overview"') + '\nfunction navTree() { return NAV_TREE; }\n' + tabsSrc[0] +
    '\nreturn { NAV_TREE, levelTabsHtml };');
  const ctx = build((s) => s, (s) => String(s), 'Fio', 'core-headless', level);
  return { tree: ctx.NAV_TREE, html: ctx.levelTabsHtml() };
}

test('#142 tab 行子元素数 === 一级 NAV_TREE 长度（任意工作台均成立）', () => {
  for (const sec of tabsAt('sys').tree) {
    const { tree, html } = tabsAt(sec.level);
    const tabs = html.match(/<button class="level-tab/g) || [];
    assert.equal(tabs.length, tree.length, 'tab 行数必须等于一级 NAV_TREE 数（level=' + sec.level + '）');
    assert.equal((html.match(/data-level="/g) || []).length, tree.length, '每个 tab 恰有一个 data-level');
    for (const level of tree) assert.ok(html.includes('data-level="' + level.level + '"'), '工作台 tab 缺失: ' + level.level);
  }
});

test('#142 页面名/深链词形不进 tab 行（面包屑输出永不入容器）', () => {
  const { html } = tabsAt('devops');
  for (const pageLabel of ['SRE 服务监控', '运行详情', '文档编辑器', '任务详情', '工作流']) {
    assert.ok(!html.includes(pageLabel), '页面级词形混入 tab 行: ' + pageLabel);
  }
  assert.ok(!MAIN.includes('crumbLabel('), 'main.js 不应再调用 crumbLabel');
  assert.ok(!MAIN.includes('data-topbar-crumb'), '顶栏面包屑节点应退场');
});

test('#142 shellHtml 的 tab 容器唯一数据源=levelTabsHtml()', () => {
  const shell = MAIN.match(/function shellHtml\(\) \{[\s\S]*?\n\}/);
  assert.ok(shell, 'shellHtml 源码应可定位');
  assert.match(shell[0], /<nav class="level-tabs" data-level-tabs>' \+ levelTabsHtml\(\) \+ '<\/nav>'/);
  assert.ok(!shell[0].includes('crumb'), 'tab 容器相邻位置不得排面包屑');
  // 所有动态重绘入口（工作台切换/语言切换/paintNav）也只调 levelTabsHtml()
  assert.ok((MAIN.match(/tabs\.innerHTML = levelTabsHtml\(\)/g) || []).length >= 3);
});

test('#142/#138 devops-sre 双标题退场：页面名只留屏内一份 screenHead', () => {
  const sre = read('web/src/screens/devops-sre.js');
  const shell = sre.match(/export function sreShellHtml\(\) \{[\s\S]*?\n\}/);
  assert.ok(shell, 'sreShellHtml 源码应可定位');
  assert.equal((shell[0].match(/screenHead\(/g) || []).length, 1, 'sreShellHtml 只应有一份屏头');
  const render = sre.match(/export function renderSreHtml\([^)]*\) \{[\s\S]*?\n\}/);
  assert.ok(render, 'renderSreHtml 源码应可定位');
  assert.equal((render[0].match(/screenHead\(/g) || []).length, 0, 'renderSreHtml 屏内零屏头（壳层唯一）');
  const css = read('web/styles/base.css');
  assert.ok(!css.includes('.topbar-crumb'), '顶栏面包屑样式应随节点退场');
});
