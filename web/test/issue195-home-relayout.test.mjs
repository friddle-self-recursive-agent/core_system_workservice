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

/* ---------- ③ 统计分层 ---------- */

test('#195 ③：主指标非零进大数字深链卡；总量收一行小字；零值降灰退小字行', () => {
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
    // 主指标（非零）：待审/进行中任务进 dash-stats 大数字卡，零值不进
    const statsHtml = html.slice(html.indexOf('dash-stats compact'));
    assert.match(statsHtml, /class="stat warn"[^>]*data-go="approvals"/, '待审主指标卡在场');
    assert.match(statsHtml, /data-go="tasks"/, '进行中任务主指标卡在场');
    assert.ok(!/class="stat[^"]*zero"[^>]*data-go="(approvals|tasks)"/.test(statsHtml), '非零主指标不带降灰态');
    // 总量行：在册对象/事件归档收一行小字，非零可点；零值主指标降灰退到总量行
    assert.match(html, /dash-totals/, '总量指标行在场');
    assert.match(html, /class="tot-item" data-go="obj" role="link">在册对象 <b>2<\/b>/, '在册对象收进总量行（非零可点）');
    assert.match(html, /事件归档 <b>1<\/b>/, '事件归档计数在总量行');
    assert.ok(!html.includes('全部 kind 合计'), '旧五张同宽卡注记词清零');
    // 零值任务不占主行（done 任务不计入进行中）
    assert.ok(!/class="stat[^"]*zero"[^>]*data-go="tasks"/.test(html), '零值任务卡不占主行');
  } finally { restore(); }
});

test('#195 ③b：主指标全零=统计行退一条诚实注记（不摆空卡阵）', () => {
  const restore = fakeDom();
  try {
    const el = fakeEl();
    welcomeRender(el, ctxOf({ inbox: null }));
    assert.match(el.innerHTML, /dash-empty">暂无待处理事项/, '全零=单行注记');
    assert.ok(!el.innerHTML.includes('class="stat'), '零值大数字卡一张不渲染');
  } finally { restore(); }
});

/* ---------- ④ 口径解释进 tooltip ---------- */

test('#195 ④：教条复读句零命中，口径解释进 ⓘ，正文只留一句必要注记', () => {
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
    assert.match(html, /挂起的工作流等你处理后才继续/, '正文只留一句人话');
    assert.ok((html.match(/stat-info/g) || []).length >= 1, '指标卡 ⓘ 在场');
    assert.match(html, /stat-info[^>]*title="[^"]*挂起[^"]*不计入进行中[^"]*"/, '完整口径进 ⓘ 悬停提示');
  } finally { restore(); }
});

/* ---------- ⑤ 入口行改等宽卡 ---------- */

test('#195 ⑤：「先处理这些」=标题下独立一行三张等宽入口卡（计数角标、基线对齐）', () => {
  const restore = fakeDom();
  try {
    const el = fakeEl();
    const ctx = ctxOf({
      runs: [{ workflow: 'wf-a', run: 1, status: 'suspended', involved: 'Workflow/global/wf-a' }],
      drafts: [{ kind: 'Workflow', scope: 'global', name: 'd1', fieldManager: 'agent:probe' }],
    });
    welcomeRender(el, ctx);
    const html = el.innerHTML;
    assert.match(html, /dash-entry-row/, '独立入口行容器在场');
    assert.ok(!html.includes('chipGo'), 'chips 不再挤标题行');
    assert.equal((html.match(/class="dash-entry /g) || []).length, 3, '审批中心/收件箱/任务中心三张入口卡');
    assert.ok(html.indexOf('zone-t">先处理这些') < html.indexOf('dash-entry-row'), '标题在入口行之上（基线对齐）');
    assert.match(html, /data-go="approvals"[^>]*role="link"/, '审批中心入口可点深链');
    assert.match(html, /class="ent-badge">[^<]*<\/span>/, '计数角标在场');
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
    const badge = Number((/dash-entry warn[^>]*data-go="approvals"[\s\S]*?class="ent-badge">(\d+)</.exec(html) || [])[1]);
    const stat = Number((/class="stat warn"[^>]*data-go="approvals"[\s\S]*?class="st-num">(\d+)</.exec(html) || [])[1]);
    /* 2026-12-04 口径收敛：待审=审批中心同一份 pendingItems（草稿 ∪ 挂起 run ∪ 待批提案 ∪
     * ApprovalNeeded 活行）。本夹具=1 稿 + 1 挂起 run → 2；旧口径（全部草稿 + 全部归档行）
     * 会把终态 run 的死账算进来，线上就是「总览 10 / 徽标 5」两个数。 */
    assert.equal(badge, 2, '入口角标=审批中心单源账（稿 + 挂起 run）');
    assert.equal(stat, badge, '主指标与入口角标同源同数');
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
