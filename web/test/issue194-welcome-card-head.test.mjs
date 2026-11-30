/* issue194-welcome-card-head.test.mjs —— #194 欢迎页卡结构单一化机械验收：
 * ① 源码：welcome.js 每个 card 都配 card-h + h-title（report-loop 无头混用退场）；
 * ② 渲染：report-loop 正常/降级/空闲三态与三大区卡都出标准头行（头高/标题基线同源）；
 * ③ padding：report-loop 卡体与族间距收口 --sp-* token，零 magic number 漂移；
 * ④ i18n en/zh：卡头标题 EN 词典在册，zh 恒等源词形。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

import { runningWorkflowsHtml, pendingApprovalsHtml, hydrateLoop } from '../src/screens/welcome.js';
import { dictOf, setLocale } from '../src/core/i18n.js';

setLocale('zh');
const WEB = fileURLToPath(new URL('../', import.meta.url));
const src = (p) => readFileSync(WEB + p, 'utf8');
const SRC = src('src/screens/welcome.js');
const HEAD = /<div class="card-h"><span class="h-title">/;

function ctxOf(extra = {}) {
  const store = {
    runs: () => extra.runs || [], events: () => extra.events || [],
    drafts: () => extra.drafts || [], proposals: () => extra.proposals || [],
    objects: () => [], sessions: () => [], tasks: () => [], inbox: () => null,
  };
  return { store };
}

function loopBox(apiResult) {
  const box = { innerHTML: '', getAttribute: () => null };
  const el = {
    isConnected: true,
    querySelector: (sel) => (sel === '[data-loop-box]' ? box : null),
  };
  return { box, el, ctx: { api: { loopCurrent: async () => apiResult } } };
}

test('#194 ①：welcome.js 所有 card 都走 card-h + h-title 单一头词形（report-loop 无头混用退场）', () => {
  const openings = SRC.match(/class="card(?: report-loop)?"[^>]*>/g) || [];
  assert.ok(openings.length >= 10, '全覆盖 welcome 全部卡：' + openings.length);
  assert.doesNotMatch(SRC, /class="card[^"]*"[^>]*><div class="card-b"/, '零「card 直挂 card-b 无头」老词形');
  const heads = (SRC.match(/cardHead\('/g) || []).length;
  assert.equal(heads, openings.length, '每卡恰好一处标准头');
});

test('#194 ②：三大区卡渲染出标准头行（标题基线同源）', () => {
  const running = runningWorkflowsHtml(ctxOf(), '');
  assert.match(running, HEAD);
  assert.match(running, /<span class="h-title">正在跑的 Workflows<\/span>/);
  const appr = pendingApprovalsHtml(ctxOf(), '');
  assert.match(appr, HEAD);
  assert.match(appr, /<span class="h-title">最近需要的审批<\/span>/);
});

test('#194 ②：report-loop 正常/降级/空闲三态都补标准头行', async () => {
  const cases = [
    { ok: true, data: { loop: 'L1', phase: 'Executing' } },
    { ok: false, status: 503, error: 'down' },
    { ok: true, data: null },
  ];
  for (const r of cases) {
    const { box, el, ctx } = loopBox(r);
    await hydrateLoop(el, ctx);
    assert.match(box.innerHTML, /<div class="card report-loop"/, 'report-loop 卡在');
    assert.match(box.innerHTML, HEAD, 'report-loop 不再无头');
    assert.match(box.innerHTML, /<span class="h-title">当前循环<\/span>/, 'h-title 承载标题');
  }
});

test('#194 ③：report-loop 卡体/族间距收口 --sp-* token（零 magic number）', () => {
  const css = src('styles/screens.css');
  assert.match(css, /\.cc-app \.report-loop > \.card-b \{ padding: var\(--sp-3\) var\(--sp-4\); \}/,
    '卡体首行 padding 与 dash-row 同 token');
  const top = /\.cc-app \.report-loop-top \{[\s\S]*?\}/.exec(css);
  assert.ok(top, 'report-loop-top 样式在场');
  assert.match(top[0], /gap: var\(--sp-2\)/);
  assert.doesNotMatch(top[0], /\b\d+px/, '零 magic number 漂移');
});

test('#194 ④：i18n en/zh——卡头标题 EN 词典在册', () => {
  const en = dictOf('en');
  for (const k of ['当前循环', '最近需要的审批', '正在跑的 Workflows', '核心 Agent', '服务说明']) {
    assert.ok(en.has(k), k + ' EN 词条在册');
    assert.ok(en.get(k), k + ' 非空译');
  }
});
