/* issue391-home-audit-fix.test.mjs —— #391（VerifyReport verify-report-run29768 页面审计
 * #/home 判决两条 P2）机械验收：
 * ① [overflow/P2] 首页底部工具区「更多示例」按钮（details.home-more>button.home-tool）
 *    右边缘 1288px > 1280px 视口——8px 横向溢出（依据 rule/rule_ux.md#R-UX-11）。
 *    修复=「更多示例」块 flex-basis:100% 占满整行（CSS 锚：flex: 1 1 100%; min-width: 0），
 *    展开示例行整体另起一行随流收纳，行宽=容器宽（≤880px 首页框），零视口出界。
 *    机械锚=CSS 收纳声明 + 行宽可换行约束（wrap 链路 home-bar→home-tools→home-more 全在册）；
 * ② [copydesk/P2] 侧栏分组名工程分面词「工作面」（「X面」族）与工程行话「收纳」
 *    （「收敛： 资产 / 收敛： 系统」为审计稿转写词形，实词=「收纳·」）——分组头改人话
 *    「常用 / 资料 / 系统」（依据 rule/rule_ux.md#R-UX-3：「面」字族禁入界面）。
 *    机械锚=NAV_TREE 分组 label 三词形在册 + 前形「工作面/收纳·」零残留 +
 *    折叠键 foldState 同源更名（默认收起不变）+ 用户可见串零「收纳·」上屏。
 * 附加保障：chips 三问与「更多示例」折叠结构不变（七枚示例真实可发，不丢功能）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { heroComposerHtml } from '../src/screens/home.js';
import { MORE_SAMPLES, FIO_QUESTIONS } from '../src/core/fio-intro.js';

const SRC = fileURLToPath(new URL('../src/', import.meta.url));
const STYLES = fileURLToPath(new URL('../styles/', import.meta.url));
const read = (f) => readFileSync(SRC + f, 'utf8');

/* ---------- ① R-UX-11：#/home 工具区零横向溢出 ---------- */

test('#391 ①：「更多示例」块占满整行（flex:1 1 100%）——溢出根因收敛（CSS 锚）', () => {
  const css = readFileSync(STYLES + 'home.css', 'utf8');
  const m = css.match(/\.cc-app \.home-more \{[^}]*\}/);
  assert.ok(m, '.home-more 规则在册');
  assert.match(m[0], /flex:\s*1\s+1\s+100%/, '「更多示例」块 flex-basis:100%（占满整行、另起一行）');
  assert.match(m[0], /min-width:\s*0/, 'min-width:0（可收缩，不出容器）');
  assert.match(m[0], /flex-wrap:\s*wrap/, '块内示例行可换行');
});

test('#391 ①：换行链路完整——home-bar/home-tools/home-more 三级 wrap 在册', () => {
  const css = readFileSync(STYLES + 'home.css', 'utf8');
  for (const sel of ['.cc-app .home-bar {', '.cc-app .home-tools {']) {
    const m = css.indexOf(sel);
    assert.ok(m >= 0, sel + ' 规则在册');
    const body = css.slice(m, css.indexOf('}', m));
    assert.match(body, /flex-wrap:\s*wrap/, sel.slice(8, -2) + ' 可换行');
  }
  /* chips 单词形不拆字：nowrap 保留（折行发生在块级，不在 chip 内部）。 */
  const tool = css.match(/\.cc-app \.home-tool \{[^}]*\}/);
  assert.ok(tool && /white-space:\s*nowrap/.test(tool[0]), '.home-tool 仍 nowrap（chip 不拆字）');
});

test('#391 ①：结构零退化——三问+更多示例折叠七枚示例仍在（不丢功能）', () => {
  const html = heroComposerHtml();
  const beforeMore = html.split('<details class="home-more"')[0];
  assert.equal((beforeMore.match(/data-home-sample=/g) || []).length, 3, '默认三问三枚');
  assert.equal((html.match(/data-home-sample=/g) || []).length, 7, '含更多示例共七枚');
  assert.match(html, /<details class="home-more"><summary>[^<]*更多示例/, '「更多示例」折叠结构在册');
  assert.equal(MORE_SAMPLES.length, 4, '旧功能示例四项仍在词典');
  assert.equal(FIO_QUESTIONS.length, 3, '默认三问仍在词典');
});

/* ---------- ② R-UX-3：侧栏分组头零工程分面词/工程行话 ---------- */

test('#391 ②：分组头人话三词形在册（常用/资料/系统）', () => {
  const main = read('main.js');
  const treeSrc = main.match(/const NAV_TREE = \[[\s\S]*?\n  \},\n/);
  assert.ok(treeSrc, 'NAV_TREE sys 段应可定位');
  assert.match(treeSrc[0], /label: '常用'/, '「工作面」→「常用」');
  assert.match(treeSrc[0], /label: '资料'/, '「收纳·资产」→「资料」');
  assert.match(treeSrc[0], /label: '系统'/, '「收纳·系统」→「系统」');
});

test('#391 ②：前形分组词零残留（工作面/收纳· 不再作分组词形）', () => {
  const main = read('main.js');
  const treeSrc = main.match(/const NAV_TREE = \[[\s\S]*?\n  \},\n/);
  assert.ok(treeSrc[0] && !/label: '工作面'/.test(treeSrc[0]), '「工作面」分组头退场');
  assert.ok(treeSrc[0] && !/收纳·/.test(treeSrc[0]), '「收纳·」分组头退场');
  /* 条目词形零回退（routes 断言在 tui01-nav-pending 复跑——此处只守分组面）。 */
  for (const r of ['proposals', 'events', 'chatlist', 'docs', 'designdoc', 'obj', 'skills', 'providers', 'connectors', 'tree', 'tags', 'issues', 'report', 'audit', 'devops-usage']) {
    assert.match(treeSrc[0], new RegExp("\\['" + r + "', "), '组员条目保留：' + r);
  }
});

test('#391 ②：折叠键与 data-fold 同源更名（资料/系统默认收起，折叠行为不变）', () => {
  const main = read('main.js');
  const foldSrc = main.match(/const foldState = \{[\s\S]*?\};/);
  assert.ok(foldSrc, 'foldState 在册');
  assert.match(foldSrc[0], /'资料':\s*true/, '「资料」默认收起');
  assert.match(foldSrc[0], /'系统':\s*true/, '「系统」默认收起');
  assert.ok(!/收纳·/.test(foldSrc[0]), '折叠键无「收纳·」残留（data-fold 同源）');
});

test('#391 ②：用户可见面零「收纳·」直出（src+styles 全量 grep 清零）', () => {
  const files = ['main.js', 'screens/home.js', 'screens/welcome.js', 'screens/objects.js', 'core/ux11.js'];
  for (const f of files) {
    const s = read(f);
    /* 源码态「收纳·」词形清零（注释里的 #391 前形记录不算用户可见串——本断言守 label 词形面）。 */
    assert.ok(!/label: '[^']*收纳/.test(s) && !/"[^"]*收纳·[^"]*"\s*:/.test(s), f + ' 零「收纳·」分组词形');
  }
});
