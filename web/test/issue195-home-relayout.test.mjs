/* issue195-home-relayout.test.mjs —— #195 Fio·总览首页重排机械验收（截图六点逐项收口）：
 * ① 空态收敛：待审/循环/Agent 空态出单行灰字注记（.dash-empty），零通栏巨卡；
 * ② 循环空态给「点火下一轮」主按钮（点按发 LoopRequested 走既有事件通路），
 *    终端命令 corectl 不再裸上正文（只进按钮 title 提示）；
 * ③ 统计分两层：主指标（待审/收件箱/进行中任务）非零才进大数字深链卡并带 ⓘ 口径，
 *    总量（在册对象/事件归档）收一行小字；零值降灰不占主行；
 * ④ 口径解释进 ⓘ：教条复读句零命中，正文只留一句必要注记；
 * ⑤ 「先处理这些」= 标题下独立一行三张等宽入口卡（计数角标），chips 不再挤标题基线；
 * ⑥ 栅格化：宽屏 dash-top-grid 主指标+循环卡分栏、待办三栏 dash-grid，窄屏单列退化；
 *    i18n en 词典补译本屏新增键。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import { render as welcomeRender, hydrateLoop, inboxCountOf } from '../src/screens/welcome.js';
import { fileURLToPath } from 'node:url';

const SRC = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');

function fakeDom() {
  const prev = { document: globalThis.document, CSS: globalThis.CSS, location: globalThis.location };
  globalThis.document = { querySelector: () => null, querySelectorAll: () => [] };
  globalThis.CSS = { escape: (s) => String(s) };
  globalThis.location = { hash: '#/welcome' };
  return () => {
    for (const k of Object.keys(prev)) {
      if (prev[k] === undefined) delete globalThis[k]; else globalThis[k] = prev[k];
    }
  };
}

function ctxOf(opts = {}) {
  const store = {
    objects: () => opts.objects || [],
    events: () => opts.events || [],
    drafts: () => opts.drafts || [],
    proposals: () => opts.proposals || [],
    tasks: () => opts.tasks || [],
    runs: () => opts.runs || [],
    sessions: () => opts.sessions || [],
    attention: () => [],
    inbox: () => ('inbox' in opts ? opts.inbox : { total: 0, items: [] }),
  };
  const api = { loopCurrent: async () => ({ ok: true, data: {} }), sessions: async () => ({ ok: true, data: { items: [] } }), ...(opts.api || {}) };
  return { store, api, params: {}, go: () => {} };
}

function fakeEl(boxOverrides = {}) {
  const boxes = {
    '[data-loop-box]': { getAttribute: () => null, isConnected: true, innerHTML: '' },
    ...boxOverrides,
  };
  return {
    innerHTML: '', isConnected: true,
    querySelector: (sel) => boxes[sel] || null,
    querySelectorAll: () => [], addEventListener: () => {},
  };
}

/* ---------- ① 空态收敛 ---------- */

test('#195 ①：待审/循环/Agent 空态=单行灰字注记，零通栏巨卡', async () => {
  const restore = fakeDom();
  try {
    const el = fakeEl();
    const api = {
      loopCurrent: async () => ({ ok: true, data: {} }),
      sessions: async () => ({ ok: true, data: { items: [] } }),
    };
    welcomeRender(el, ctxOf({ api }));
    await hydrateLoop(el, ctxOf({ api }));
    assert.match(el.innerHTML, /<div class="dash-empty">待审区为空<\/div>/, '待审空态单行注记');
    assert.match(el.innerHTML, /<div class="dash-empty">当前无进行中循环<\/div>/, '循环空态单行注记');
    assert.match(el.innerHTML, /<div class="dash-empty">暂无对象<\/div>/, 'Agent 空态单行注记');
    assert.ok(!el.innerHTML.includes('ob-empty'), '通栏巨卡空态容器（ob-empty）清零');
    assert.ok(!el.innerHTML.includes('card report-loop'), '循环空态不再渲染独立 report-loop 巨卡');
  } finally { restore(); }
});

/* ---------- ② CLI 命令换按钮 ---------- */

test('#195 ②：循环空态给「点火下一轮」主按钮发 LoopRequested；corectl 命令只进提示不裸上正文', async () => {
  const restore = fakeDom();
  try {
    const pubs = [];
    const api = {
      loopCurrent: async () => ({ ok: true, data: {} }),
      eventPub: async (ev) => { pubs.push(ev); return { ok: true }; },
      sessions: async () => ({ ok: true, data: { items: [] } }),
    };
    const ctx = ctxOf({ api });
    const el = fakeEl();
    welcomeRender(el, ctx);
    const handlers = [];
    const btn = { disabled: false, textContent: '', addEventListener: (_t, fn) => handlers.push(fn) };
    const box = { getAttribute: () => null, isConnected: true, innerHTML: '' };
    const el2 = fakeEl({ '[data-loop-box]': box, '[data-ignite]': btn });
    await hydrateLoop(el2, ctx);
    const html = box.innerHTML;
    assert.ok(html.includes('点火下一轮'), '空态主按钮词形在册');
    assert.match(html, /data-ignite="1"[^>]*title="/, '点火命令只进按钮提示（title 在册）');
    assert.match(html, /dash-loop-acts/, '卡内动作区在场');
    assert.ok(!/<code[^>]*>corectl/.test(html), '终端命令零裸排');
    assert.equal(handlers.length, 1, '点火按钮事件绑定在场');
    await handlers[0]();
    assert.equal(pubs.length, 1, '点按发布 LoopRequested（走既有事件通路）');
    assert.equal(pubs[0].type, 'LoopRequested', '事件类型=LoopRequested');
    const src = SRC('../src/screens/welcome.js');
    assert.ok(!/<code[^>]*>corectl loop<\/code>/.test(src), '终端命令不再裸排在页面正文');
    assert.match(src, /title="' \+ esc\(tr\('事件通路点火（命令：corectl loop）/, '命令词形只进按钮提示');
  } finally { restore(); }
});

/* ---------- ③ #383 版式：审批置顶 → 在跑 Workflows → metric 看板 ---------- */

test('#383 ③：旧大数字统计卡退役，计数只出顶部窄条胶囊（不重复出卡）', () => {
  const restore = fakeDom();
  try {
    const el = fakeEl();
    const ctx = ctxOf({
      objects: [{ scope: '' }, { scope: '' }],
      events: [{ involved: 'Goal/global/n' }],
      tasks: [{ status: { phase: 'running' } }, { status: { phase: 'verifying' } }, { status: { phase: 'done' } }],
      drafts: [{ kind: 'Workflow', scope: 'global', name: 'd1', fieldManager: 'agent:probe' }],
    });
    welcomeRender(el, ctx);
    const html = el.innerHTML;
    assert.ok(!html.includes('dash-stats compact'), '重复大数字统计卡退役（#383 用户裁决）');
    assert.ok(!html.includes('dash-totals'), '总量小字行随卡退役');
    assert.match(html, /dash-action-strip/, '窄条计数胶囊在场');
    assert.match(html, /class="dash-pill[^"]*" data-go="approvals"/, 'Agent 辅助胶囊→审批');
    assert.match(html, /class="dash-pill[^"]*" data-go="tasks"/, '任务中心胶囊可点');
  } finally { restore(); }
});

test('#383 ③b：审批区置顶放大、在跑 Workflows 与 metric 看板同栅格', () => {
  const restore = fakeDom();
  try {
    const el = fakeEl();
    welcomeRender(el, ctxOf({ inbox: null }));
    const html = el.innerHTML;
    const atStrip = html.indexOf('dash-action-strip');
    const atPrio = html.indexOf('prio-first');
    const atGrid = html.indexOf('dash-grid dash-grid-prio');
    assert.ok(atStrip >= 0 && atStrip < atPrio, '窄条入口在审批区之前');
    assert.ok(atPrio >= 0 && atPrio < atGrid, '审批区置顶放大（第一屏主体）');
    assert.match(html, /最近需要的审批/, '审批区标题在场');
    assert.match(html, /正在跑的 Workflows/, '在跑 Workflows 栏在场');
    assert.match(html, /data-wf-metrics-card/, 'workflow metric 看板在场');
  } finally { restore(); }
});

/* ---------- ④ 口径解释不裸在正文 ---------- */

test('#383 ④：教条复读句零命中（口径解释不再裸在正文）', () => {
  const restore = fakeDom();
  try {
    const el = fakeEl();
    const ctx = ctxOf({
      tasks: [{ status: { phase: 'running' } }],
      runs: [{ workflow: 'wf-a', run: 1, status: 'suspended', involved: 'Workflow/global/wf-a' }],
    });
    welcomeRender(el, ctx);
    const html = el.innerHTML;
    assert.ok(!html.includes('（挂起不计入进行中）'), '复读括注清零');
    assert.ok(!html.includes('挂起=已暂停，等待批准或续行，不计入进行中；进行中与挂起的工作流逐条标明真实状态'), '教条长句不再裸在正文');
  } finally { restore(); }
});

/* ---------- ⑤ 入口行=窄条计数胶囊 ---------- */

test('#383 ⑤：旧三卡降级为顶部窄条三粒计数胶囊（点击即入对应页）', () => {
  const restore = fakeDom();
  try {
    const el = fakeEl();
    const ctx = ctxOf({
      runs: [{ workflow: 'wf-a', run: 1, status: 'suspended', involved: 'Workflow/global/wf-a' }],
      drafts: [{ kind: 'Workflow', scope: 'global', name: 'd1', fieldManager: 'agent:probe' }],
    });
    welcomeRender(el, ctx);
    const html = el.innerHTML;
    assert.match(html, /dash-action-strip/, '窄条容器在场');
    assert.ok(!html.includes('dash-entry-row'), '旧等宽大卡行退役');
    assert.equal((html.match(/class="dash-pill/g) || []).length, 3, 'Agent 辅助/收件箱/任务中心三粒胶囊');
    assert.ok(html.indexOf('dash-action-strip') < html.indexOf('prio-first'), '窄条在审批区之上');
    assert.match(html, /data-go="approvals"[^>]*role="link"/, '审批入口可点深链');
  } finally { restore(); }
});

/* ---------- ⑥ 栅格化 ---------- */

test('#195 ⑥：宽屏 top 栅格（主指标+循环卡分栏）+ 待办三栏栅格；窄屏单列退化（CSS 断言）', () => {
  const restore = fakeDom();
  try {
    const el = fakeEl();
    welcomeRender(el, ctxOf({}));
    assert.match(el.innerHTML, /dash-top-grid/, '宽屏 top 分栏容器在场');
    assert.match(el.innerHTML, /dash-loop-col/, '循环卡独占一栏');
    assert.match(el.innerHTML, /dash-grid dash-grid-prio/, '待办三栏栅格在场');
    const css = SRC('../styles/components.css');
    assert.match(css, /\.dash-top-grid \{[^}]*grid-template-columns: minmax\(0, 2fr\) minmax\(0, 1fr\)/, '宽屏 2 栏');
    /* 断言段=含目标选择器的那个同断点块（同名断点在文件里可有多处——grid.cols-2 等在前）。 */
    const mediaSeg = (w, needle) => {
      const hits = [];
      let at = css.indexOf('@media (max-width: ' + w + 'px)');
      for (; at >= 0; at = css.indexOf('@media (max-width: ' + w + 'px)', at + 1)) {
        const seg = css.slice(at, css.indexOf('\n}', at));
        if (seg.includes(needle)) hits.push(seg);
      }
      assert.ok(hits.length === 1, w + 'px 断点含目标规则的块恰一块');
      return hits[0];
    };
    const s1280 = mediaSeg(1280, '.dash-top-grid');
    assert.ok(s1280.includes('.dash-top-grid { grid-template-columns: 1fr; }'), '中屏 top 单列');
    assert.ok(s1280.includes('.dash-grid { grid-template-columns: repeat(2, minmax(0, 1fr)); }'), '中屏待办两栏');
    const s1100 = mediaSeg(1100, '.dash-grid');
    assert.ok(s1100.includes('.dash-grid { grid-template-columns: 1fr; }'), '窄屏待办单列');
    const s700 = mediaSeg(700, '.dash-entry-row');
    assert.ok(s700.includes('.dash-entry-row { grid-template-columns: 1fr; }'), '窄屏入口行单列');
    assert.ok(s700.includes('.dash-stats.compact { grid-template-columns: 1fr; }'), '窄屏统计单列');
  } finally { restore(); }
});

/* ---------- i18n ---------- */

test('#195 i18n：本屏新增键 EN 词典齐（含提示词/入口词/空态词）', () => {
  const dict = JSON.parse(SRC('../src/core/locales/en.json'));
  for (const k of [
    '先处理这些', '点火下一轮', '暂无待处理事项', '事件归档',
    '挂起的工作流等你处理后才继续。',
    '待你处理的审批项（含挂起的工作流、草稿、提案与审批事件）。',
    '与审批中心清单同源——点开可逐条处理。',
    '只统计正在执行与核验阶段的任务；挂起=已暂停，等待批准或续行，不计入进行中。',
    '事件通路点火（命令：corectl loop）——点按拉起下一轮',
  ]) {
    assert.ok(dict[k], 'EN 词典缺新键：' + k);
  }
  assert.ok(!('本周期暂无循环记录。点火下一轮：<code class="mono">corectl loop</code>' in dict), 'CLI 命令残键清零');
});

/* ---------- 计数同源 ---------- */

test('#195 计数同源：入口角标与主指标同一函数（pendingCountOf/inboxCountOf 不另设账）', () => {
  const restore = fakeDom();
  try {
    const ctx = ctxOf({
      runs: [{ workflow: 'wf-a', run: 1, status: 'suspended', involved: 'Workflow/global/wf-a' }],
      drafts: [{ kind: 'Workflow', scope: 'global', name: 'd1', fieldManager: 'agent:probe' }],
    });
    const el = fakeEl();
    welcomeRender(el, ctx);
    const html = el.innerHTML;
    /* #383：大数字统计卡退役——计数只出顶部窄条胶囊；同源纪律不变（同一 pendingCountOf）。 */
    const badge = Number((/dash-pill[^>]*data-go="approvals"[^>]*>[\s\S]*?<b class="mono">(\d+)<\/b>/.exec(html) || [])[1]);
    assert.equal(badge, 2, '审批胶囊计数=审批中心单源账（稿 + 挂起 run）');
    assert.ok(!html.includes('class="stat'), '不再另出大数字卡（同源不另设账——#383）');
    assert.equal(inboxCountOf(ctx), 2, '收件箱计数走审批中心清单（#20 单一口径——含挂起 run 行）');
  } finally { restore(); }
});

/* ---------- 本机资源不在总览（2026-12-04 用户令） ---------- */

/* 依据：本机资源指标属 builtin-deploy-metric（内置实现），挂在 devops 工作台
 * #/devops-sre「资源占用」区；总览只留行动面（待审/在跑/Agent），不占首屏。 */
test('总览不展示本机资源卡（迁至 devops-sre 资源占用区）', () => {
  const restore = fakeDom();
  try {
    const el = fakeEl();
    welcomeRender(el, ctxOf({}));
    assert.ok(!el.innerHTML.includes('本机资源'), '总览零本机资源卡');
    assert.ok(!el.innerHTML.includes('data-host-metrics'), '总览零本机资源容器');
    assert.ok(!el.innerHTML.includes('host-metrics'), '总览零 host-metrics 读面引用');
  } finally { restore(); }
});

test('总览异步刷新重新渲染现有计数条', async () => {
  const restore = fakeDom();
  try {
    const el = fakeEl();
    const zone = { outerHTML: '', getAttribute: () => '' };
    el.querySelector = (selector) => selector === '[data-dash-action-zone]' ? zone : null;
    const ctx = ctxOf({ objects: [{ name: 'fixture' }] });
    ctx.api.inbox = async () => ({ ok: true, data: { count: 9, approvals: { pending: 7 } } });
    welcomeRender(el, ctx);
    await new Promise((resolve) => setImmediate(resolve));
    assert.match(zone.outerHTML, /data-dash-action-zone/);
    assert.match(zone.outerHTML, /data-go="approvals"[^>]*title="Agent 辅助：7"/);
  } finally { restore(); }
});
