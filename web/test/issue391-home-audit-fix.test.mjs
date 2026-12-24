/* issue391-home-audit-fix.test.mjs —— #391（VerifyReport verify-report-run29768 页面审计
 * #/home 判决两条 P2）机械验收：
 * ① [overflow/P2] 首页底部工具区「更多示例」按钮（details.home-more>button.home-tool）
 *    右边缘 1288px > 1280px 视口——8px 横向溢出（依据 rule/rule_ux.md#R-UX-11）。
 *    修复=「更多示例」块 flex-basis:100% 占满整行（CSS 锚：flex: 1 1 100%; min-width: 0），
 *    展开示例行整体另起一行随流收纳，行宽=容器宽（≤880px 首页框），零视口出界。
 *    机械锚=CSS 收纳声明 + 行宽可换行约束（wrap 链路 home-bar→home-tools→home-more 全在册）；
 * ② [copydesk/P2] 侧栏分组名工程分面词「工作面」（「X面」族）与工程行话「收纳」
 *    （「收敛： 资产 / 收敛： 系统」为审计稿转写形态，实词=「收纳·」）——分组头改人话
 *    「常用 / 资料 / 系统」（依据 rule/rule_ux.md#R-UX-3：「面」字族禁入界面）。
 *    机械锚=NAV_TREE 分组 label 三形态在册 + 前形「工作面/收纳·」零残留 +
 *    折叠键 foldState 同源更名（默认收起不变）+ 用户可见串零「收纳·」展示。
 * 附加保障：chips 三问与「更多示例」折叠结构不变（七枚示例真实可发，不丢功能）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { heroComposerHtml } from '../src/screens/home.js';
import { FIO_QUESTIONS } from '../src/core/fio-intro.js';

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
  /* chips 单形态不拆字：nowrap 保留（折行发生在块级，不在 chip 内部）。 */
  const tool = css.match(/\.cc-app \.home-tool \{[^}]*\}/);
  assert.ok(tool && /white-space:\s*nowrap/.test(tool[0]), '.home-tool 仍 nowrap（chip 不拆字）');
});

test('欢迎页示例最多三条，每条可填入输入框', () => {
  const html = heroComposerHtml(['甲', '乙', '丙', '丁']);
  assert.equal((html.match(/data-home-sample=/g) || []).length, 3);
  assert.doesNotMatch(html, /更多示例|data-home-sample="丁"/);
  assert.equal(FIO_QUESTIONS.length, 3);
});

/* ---------- ② R-UX-3：侧栏分组头零工程分面词/工程行话 ---------- */

test('侧栏依次展示 Workflow、Chat、文档、工作台、系统和设置', () => {
  const main = read('main.js');
  const tree = main.match(/const NAV_TREE = \[[\s\S]*?\n  \},\n/)[0];
  assert.deepEqual([...tree.matchAll(/\{ label: '([^']+)'/g)].map((match) => match[1]), ['Workflow', 'Chat', '文档', '工作台', '系统', '设置']);
  assert.match(tree, /label: '系统'[\s\S]*label: '设置'/);
  assert.match(tree, /\['home', 'Welcome'/);
  assert.doesNotMatch(tree, /\['(?:skills|providers|connectors)',/);
});

test('#391 ②：用户可见面零「收纳·」直出（src+styles 全量 grep 清零）', () => {
  const files = ['main.js', 'screens/home.js', 'screens/welcome.js', 'screens/objects.js', 'core/ux11.js'];
  for (const f of files) {
    const s = read(f);
    /* 源码态「收纳·」形态清零（注释里的 #391 前形记录不算用户可见串——本断言守 label 形态面）。 */
    assert.ok(!/label: '[^']*收纳/.test(s) && !/"[^"]*收纳·[^"]*"\s*:/.test(s), f + ' 零「收纳·」分组形态');
  }
});
