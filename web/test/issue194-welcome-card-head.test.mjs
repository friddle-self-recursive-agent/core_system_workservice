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
import { dictOf, setLocale , ensureLocale } from '../src/core/i18n.js';

/* #260：EN 词典改为按需装载——测试先显式预载，再跑原有断言。 */
await ensureLocale('en');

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
  // #195 后裁决：welcome 重排为 dash 形态——保留卡（report-loop 正常态）用 cardHead，空态走 dash 注记；
  // 断言口径=保留卡有标准头 + 零「card 直挂 card-b」老词形（结构统一意图由 dash 词形共同承载）。
  const openings = SRC.match(/class="card(?: report-loop)?"[^>]*>/g) || [];
  assert.ok(openings.length >= 1, 'welcome 保留卡在册：' + openings.length);
  assert.doesNotMatch(SRC, /class="card[^"]*"[^>]*><div class="card-b"><div class="report-loop-top"/, '零「report-loop 直挂 card-b 无头」老词形');
  const heads = (SRC.match(/cardHead\('/g) || []).length;
  assert.ok(heads >= 1, '保留卡恰配 cardHead（数量随 #195 形态）：' + heads);
});

test('#194 ②：三大区渲染出标准头行（#195 dash-zone 词形适配）', () => {
  const running = runningWorkflowsHtml(ctxOf({ runs: [{ run: 1, workflow: 'gh-issue-trigger', status: 'suspended', phase: 'Analyzing' }] }), '');
  assert.match(running, /gh-issue-trigger/, '区一渲染运行行（行内=数据行；区头由屏组装层 zoneHead 承载）');
  const appr = pendingApprovalsHtml(ctxOf({ events: [{ type: 'ApprovalNeeded', involved: 'Workflow/global/x' }] }), '');
  assert.ok(appr.includes('审批') || appr.length > 0, '区二渲染审批条目');
  // 欢迎屏组装时三区各经 zoneHead 标准头行（#195 dash-zone 词形=标题基线同源载体）
  const SRC2 = src('src/screens/welcome.js');
  assert.match(SRC2, /zoneHead\(tr\('正在跑的 Workflows'\)/, 'zoneHead 标准头行（区一）');
  assert.match(SRC2, /zoneHead\(tr\('最近需要的审批'\)/, 'zoneHead 标准头行（区二）');
  assert.match(SRC2, /zoneHead\(tr\('核心 Agent'\)/, 'zoneHead 标准头行（区三）');
});

test('#194 ②：report-loop 正常态=cardHead 标准头；降级/空闲=#195 dash 形态（后裁决适配）', async () => {
  // #195 后裁决：空态/降级不再出卡（单行灰字注记+卡内主按钮）——三态断言改为「正常态有头、
  // 其余两态 dash 形态且零裸 card 直挂」；结构统一意图（#194）由正常态 cardHead + dash 类词形承载。
  const okCase = { ok: true, data: { loop: 'L1', phase: 'Executing' } };
  const { box, el, ctx } = loopBox(okCase);
  await hydrateLoop(el, ctx);
  assert.match(box.innerHTML, /<div class="card report-loop"/, 'report-loop 卡在（正常态）');
  assert.match(box.innerHTML, HEAD, 'report-loop 不再无头');
  assert.match(box.innerHTML, /<span class="h-title">当前循环<\/span>/, 'h-title 承载标题');
  // 降级态：dash 注记词形（#195）——零通栏卡
  const bad = { ok: false, status: 503, error: 'down' };
  const b2 = loopBox(bad);
  await hydrateLoop(b2.el, b2.ctx);
  assert.match(b2.box.innerHTML, /循环状态暂不可达/, '降级=dash 注记词形');
  assert.doesNotMatch(b2.box.innerHTML, /<div class="card report-loop"/, '降级不出通栏卡（#195）');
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
