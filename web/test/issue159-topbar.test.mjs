/* issue159-topbar.test.mjs —— #159 顶栏右区收纳的机械回归：
 * 连接态只留绿点（文字进 tooltip）/ 语言地球 icon 弹层 / 主题三态 icon 弹层 /
 * 深色 token 全屏覆盖（含宿主整页底与首页硬白卡收口）。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  THEMES, getTheme, setTheme, resolveTheme, systemPrefersDark, applyTheme, watchSystemTheme,
} from '../src/core/theme.js';

const SRC = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');
const MAIN = SRC('../src/main.js');
const COMPONENTS = SRC('../styles/components.css');
const THEME_CSS = SRC('../styles/theme-dsh.css');

test('#159 主题三态：解析口径 + 未知值忽略 + 选择记忆', () => {
  assert.deepEqual(THEMES, ['light', 'dark', 'system']);
  assert.equal(resolveTheme('dark', false), 'dark', '深色恒深');
  assert.equal(resolveTheme('light', true), 'light', '浅色恒浅');
  assert.equal(resolveTheme('system', true), 'dark', '跟随系统 + 系统深=深');
  assert.equal(resolveTheme('system', false), 'light', '跟随系统 + 系统浅=浅');

  const before = getTheme();
  setTheme('bogus');
  assert.equal(getTheme(), before, '未注册值不污染内存态');
  setTheme('dark');
  assert.equal(getTheme(), 'dark');
  setTheme(before);
});

test('#159 applyTheme 写容器 data-theme；无 DOM 环境安全降级', () => {
  const root = { dataset: {} };
  assert.equal(applyTheme(root, 'dark'), 'dark');
  assert.equal(root.dataset.theme, 'dark');
  assert.equal(applyTheme(root, 'light'), 'light');
  assert.equal(root.dataset.theme, 'light');
  assert.doesNotThrow(() => applyTheme(null, 'dark'));
  assert.doesNotThrow(() => applyTheme(undefined, 'system'));
});

test('#159 跟随系统：无 matchMedia 安全降级，订阅变化即时通知且可退订', () => {
  assert.equal(systemPrefersDark(null), false);
  const noop = watchSystemTheme(() => { throw new Error('无 matchMedia 不应触发'); }, null);
  noop();

  let handler;
  const mq = {
    matches: false,
    addEventListener: (_type, h) => { handler = h; },
    removeEventListener: (_type, h) => { if (h === handler) handler = undefined; },
  };
  const seen = [];
  const un = watchSystemTheme((dark) => seen.push(dark), { matchMedia: () => mq });
  mq.matches = true;
  handler();
  assert.deepEqual(seen, [true], '系统切深即时通知');
  un();
  mq.matches = false;
  if (handler) handler();
  assert.deepEqual(seen, [true], '退订后不再通知');
});

test('#159 顶栏结构：无常驻连接文字，绿点 + 语言/主题 icon 弹层均键盘可达', () => {
  assert.ok(!MAIN.includes('data-conn-label-top'), '连接文字节点退场');
  assert.ok(!MAIN.includes('实时（WS patch）'), 'WS patch 文字退场');
  assert.match(MAIN, /data-conn-lamp-top/, '绿点独留');
  assert.match(MAIN, /<button class="lamp off" type="button" data-conn-lamp-top>/, '绿点=可聚焦 button（键盘可达）');
  assert.match(MAIN, /lamp\.title = tip/, '状态词收进 hover tooltip');
  assert.match(MAIN, /iconControlHtml\('lang'/, '语言地球 icon 触发');
  assert.match(MAIN, /iconControlHtml\('theme'/, '主题 icon 触发');
  assert.match(MAIN, /aria-haspopup="menu"/);
  assert.match(MAIN, /role="menuitemradio"/);
  assert.match(MAIN, /aria-checked=/);
  assert.match(MAIN, /ev\.key !== 'Escape'/, 'Esc 收起弹层');
  assert.match(MAIN, /topRight\.innerHTML = topbarRightInnerHtml\(\)/, '重渲染只换内层，不嵌套 .topbar-right');
  for (const label of ['浅色', '深色', '跟随系统']) {
    assert.ok(MAIN.includes("'" + label + "'"), label + ' 三选在场');
  }
  assert.match(COMPONENTS, /\.cc-app \.topbar-menu-item:focus-visible/, '键盘焦点可见');
});

test('#159 深色覆盖：容器 token + 整页背景 + 首页硬白卡收口', () => {
  assert.match(THEME_CSS, /\.cc-app\[data-theme="dark"\]/, '暗色 token 覆盖在容器上');
  assert.match(THEME_CSS, /html\[data-cc-theme="dark"\]/, '整页底色不漏白');
  assert.match(THEME_CSS, /--bg: #16181d/, '页面底色 token 覆盖');
  assert.match(THEME_CSS, /--panel: #1f2128/, '卡片底色 token 覆盖');
  /* #385：.home-build 随首页版本行退役退场——版本唯一展示=侧栏底角 side-foot 版本钮。 */
  const home = SRC('../styles/home.css');
  for (const sel of ['.home-box', '.home-recent-chip', '.home-entry']) {
    const start = home.indexOf(sel + ' {');
    assert.ok(start >= 0, sel);
    assert.match(home.slice(start, home.indexOf('}', start)), /background: var\(--panel\)/, sel);
  }
});
