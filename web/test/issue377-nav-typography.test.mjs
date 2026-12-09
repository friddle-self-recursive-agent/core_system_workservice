// issue377-nav-typography.test.mjs —— #377 侧栏三层导航视觉规格成体系（CSS 锚断言）：
// 一级组头=大字号+粗体；二级条目=中字号+次粗+一级缩进；三级叶子=小字号+常规+两级缩进；
// 缩进步进统一 --sp-3（12px/级）；级间留白（组头 margin-top）。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const css = readFileSync(fileURLToPath(new URL('../styles/base.css', import.meta.url)), 'utf8');

test('#377 一级分组头（nav-section-h/nav-sub-h）：字号大一级+粗体+级间留白', () => {
  assert.match(css, /\.nav-section-h \{[^}]*font-size: var\(--fs-body\)[^}]*font-weight: 700/);
  assert.match(css, /\.nav-sub-h \{[^}]*font-size: var\(--fs-small\)[^}]*font-weight: 600/);
  assert.match(css, /\.nav-sub-h \{[^}]*margin-top: var\(--sp-2\)/);
});

test('#377 二/三级条目：字号递减、缩进 --sp-3 步进、行高一致', () => {
  assert.match(css, /\.nav-item \{[^}]*font-size: var\(--fs-small\)[^}]*line-height: 1\.4/);
  assert.match(css, /\.nav-item\.l2 \{ padding-left: var\(--sp-3\); \}/);
  assert.match(css, /\.nav-item\.l3 \{[^}]*padding-left: calc\(var\(--sp-3\) \* 2\)[^}]*font-size: var\(--fs-micro\)[^}]*font-weight: 400/);
});
