import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { BRAND, BRAND_FULL, brandRole } from '../src/core/brand.js';
import { t, setLocale , ensureLocale } from '../src/core/i18n.js';

/* #260：EN 词典改为按需装载——测试先显式预载，再跑原有断言。 */
await ensureLocale('en');

const root = new URL('../../', import.meta.url); // worktree 根
const read = (p) => readFileSync(new URL(p, root), 'utf8');
// 旧品牌词由两段拼接——测试自身也不留旧词字面量，保证全仓 grep 真清零。
const OLD_BRAND = 'Core' + ' Console';

test('#60 品牌词唯一源：Fio / 全称 / Fio-<role> 命名族', () => {
  assert.equal(BRAND, 'Fio');
  assert.equal(BRAND_FULL, 'Fio（friddle-self-recursive-agent）');
  assert.equal(brandRole(''), 'Fio');
  assert.equal(brandRole('dev'), 'Fio-dev');
  assert.equal(brandRole('loop'), 'Fio-loop');
});

test('#60 grep 清零：代码/词典/package/README 无旧品牌词', () => {
  for (const p of [
    'web/src/main.js', 'web/src/core/i18n-en.js', 'web/src/screens/welcome.js',
    'web/package.json', 'README.md',
  ]) {
    assert.ok(!read(p).includes(OLD_BRAND), p + ' 仍有旧品牌词');
  }
});

test('#60 UI 品牌面：侧栏/侧脚/logo/title/welcome 均取品牌词', () => {
  const main = read('web/src/main.js');
  assert.match(main, /label: BRAND/);
  assert.match(main, /class="logo-name">' \+ BRAND/);
  assert.match(main, /document\.title = BRAND/);
  const welcome = read('web/src/screens/welcome.js');
  assert.match(welcome, /BRAND \+ ' · ' \+ tr\('总览'\)/);
  // #424：页头不放「功能描述/自我说明」文案——旧 BRAND_FULL 描述句已退役。
  assert.ok(!welcome.includes(BRAND_FULL), 'welcome 仍有 BRAND_FULL 描述句');
});

test('#60 品牌名不翻译：EN 词典 Fio → Fio', () => {
  setLocale('en');
  assert.equal(t('Fio'), 'Fio');
  setLocale('zh');
});
