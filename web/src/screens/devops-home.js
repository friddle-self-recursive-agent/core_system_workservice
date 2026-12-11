/* devops-home.js —— devops 工作台首页（2026-12-04 用户令：与主首页一致 = Chat + 能干啥）。
 *
 * 与 sys 首页同一套版型（问候/大 composer/入口卡），差别只有两点：
 *   ① 会话走 **devops-core-agent 的 scheme 调用**（建会话时带 {agent, scope:devops}，
 *      服务端按 Agent 声明注入知识内核：该域默认相关的流程/规则/文档/事件范围）；
 *   ② 入口卡是 devops 域的面（这台机器 / 工作流运行 / LLM 指标 / usage 追踪）。
 *
 * 纪律：
 *   - 不发空消息；创建失败/发送失败都给显式词形（不静默）。
 *   - 知识内核只显示「声明里有几个锚」；声明缺席=显式提示去声明，不假装已注入。
 *   - 体检结论与 SRE 页同源（同一个 buildHealthModel + THRESHOLDS），两页不各写一套判定。 */

import { esc } from '../core/format.js';
import { chip, screenHead, skeletonRows } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { devopsTabsHtml } from './devops-tabs.js';
import { chatFaces } from '../core/core-faces.js';
import { sessionRoute } from './home.js';
import { buildHealthModel, workflowRunRoute } from './devops-sre-health.js';
import { bindDevopsRecovery, recoveryGroups, recoveryGroupsHtml, workflowPauseHtml } from './devops-recovery.js';
import { DEVOPS_HOME_ROUTE } from './devops-sre-status.js';
import { wfEnabledOf } from './workflow-manage.js';
import { verdictBarHtml, RUNS_SUMMARY_URL, RUNS_WINDOW_URL, ERROR_EVENTS_URL } from './devops-sre.js';

/** 本页身份（路由词 + agent + scope 三处同名同源）。路由常量真源在 devops-sre-status.js
 * （main.js 只静态依赖那份纯常量，不静态拉页面模块）。 */
export { DEVOPS_HOME_ROUTE } from './devops-sre-status.js';
export const DEVOPS_AGENT = 'devops-core-agent';
export const DEVOPS_SCOPE = 'devops';

/** 能干啥（个人视角四条；全部指向已注册路由，零臆造页面）。 */
export const DEVOPS_ENTRIES = Object.freeze([
  Object.freeze({ route: 'devops-sre', title: '这台机器', sub: 'CPU/内存/磁盘/网络 + 运行面 + 需处置', icon: '◉' }),
  Object.freeze({ route: 'workflows', title: '工作流运行', sub: 'devops 域工作流与运行记录（就地查看）', icon: '⤳', inline: true }),
  Object.freeze({ route: 'magpie-metric', title: 'LLM 指标', sub: '模型调用量/延迟/花费（magpie）', icon: '◎' }),
  Object.freeze({ route: 'devops-usage', title: 'usage 追踪', sub: 'developer 产物与 session 用量', icon: '◔' }),
]);

/** 默认三问（agent 声明缺省时的诚实兜底；声明里有 defaultTasks 时页面会覆盖）。 */
export const DEVOPS_QUESTIONS = Object.freeze([
  '这台机器现在有没有事？磁盘和内存还够吗？',
  '最近失败的 run 为什么这么多，先修哪个？',
  '磁盘快满了，按 devops 的流程该怎么处置？',
]);

/** 入口卡（data-go 走全局路由委托）。inline 卡不跨 scope 跳转（2026-12-04 用户裁决：
 * 默认 scope 页面非必要不互跳）——点它就地滚动到本页内嵌的「工作流运行」区块。 */
export function entriesHtml() {
  return '<div class="dv-entries">' + DEVOPS_ENTRIES.map((e) =>
    (e.inline
      ? '<div class="dv-entry" data-dv-wf-entry role="button" tabindex="0">'
      : '<div class="dv-entry" data-go="' + esc(e.route) + '" role="link" tabindex="0">') +
    '<span class="dv-ico" aria-hidden="true">' + esc(e.icon) + '</span>' +
    '<span class="dv-main"><b>' + esc(tr(e.title)) + '</b>' +
    '<span class="small faint">' + esc(tr(e.sub)) + '</span></span>' +
    '<span class="small faint" aria-hidden="true">→</span></div>').join('') + '</div>';
}

/* ---------- 工作流运行：域内内嵌展示（不跳 #/workflows） ---------- */

/** devops 域内置流程兜底名单（只在 workflow 对象缺席/未声明域时兜底，不作为唯一判据）。 */
export const DEVOPS_WORKFLOW_FALLBACK = Object.freeze([
  'devops-patrol', 'devops-respond', 'inspection-hang', 'builtin-devops-core',
]);

const wfObjName = (w) => String((w && (w.name || (w.metadata && w.metadata.name))) || '');

/** workflow 名是否 devops 域（纯函数）：优先按 workflow 对象声明判——
 * metadata.scope=devops 或 labels.domain=devops 算 devops；显式声明了别的域=不算；
 * 对象缺席/未声明域才落到内置名单。不硬编码死名单做唯一判据。 */
export function isDevopsWorkflowName(name, wfObjects) {
  const n = String(name || '').trim();
  if (!n) return false;
  const objs = Array.isArray(wfObjects) ? wfObjects : [];
  const obj = objs.find((w) => wfObjName(w) === n);
  if (obj) {
    const meta = obj.metadata || {};
    const labels = obj.labels || meta.labels || (obj.spec && obj.spec.labels) || {};
    const scope = String(obj.scope || meta.scope || (obj.spec && obj.spec.scope) || '');
    const domain = String(labels.domain || '');
    if (scope === 'devops' || domain === 'devops') return true;
    if (scope && scope !== 'devops') return false;
    if (domain && domain !== 'devops') return false;
  }
  return DEVOPS_WORKFLOW_FALLBACK.includes(n);
}

/** run 列表 → devops 域 run（纯函数）。 */
export function devopsRunsOf(runs, wfObjects) {
  return (Array.isArray(runs) ? runs : []).filter((r) =>
    isDevopsWorkflowName(r && (r.workflow || r.name), wfObjects));
}

/** devops run 按 workflow 归组：workflow 名 + 全部 run + 失败计数（纯函数）。 */
export function devopsRunsGroups(runs, wfObjects) {
  const map = new Map();
  for (const r of devopsRunsOf(runs, wfObjects)) {
    const wf = String((r && (r.workflow || r.name)) || '') || '(未命名)';
    if (!map.has(wf)) map.set(wf, { workflow: wf, runs: [], failed: 0 });
    const g = map.get(wf);
    g.runs.push(r);
    const st = String((r && (r.status || r.state)) || '');
    if (st === 'failed' || st === 'error') g.failed += 1;
  }
  return [...map.values()];
}

const runState = (r) => String((r && (r.status || r.state)) || 'unknown');
const runNo = (r) => (r && (r.run != null ? r.run : (r.no != null ? r.no : '')));

/** 内嵌「工作流运行」区块（纯函数）：按 workflow 归组一行，行点击展开 run 明细。
 * 行不带 data-go——展开在本区块内完成，绝不触发跨 scope 路由。 */
export function devopsRunsHtml(runs, wfObjects) {
  const groups = devopsRunsGroups(runs, wfObjects);
  if (!groups.length) {
    return '<section class="card sre-zone" data-dv-runs-block>' +
      '<div class="card-h"><span class="h-title">' + esc(tr('工作流运行')) + '</span>' +
      '<span class="small faint">' + esc(tr('devops 域')) + '</span></div>' +
      '<div class="card-b"><div class="small faint" data-dv-runs-empty>' +
      esc(tr('devops 域暂无 workflow 运行记录')) + '</div></div></section>';
  }
  const workflowFor = (g) => (wfObjects || []).find((item) => wfObjName(item) === g.workflow);
  const details = (g) => '<div class="dv-run-detail" data-dv-wf-detail="' + esc(g.workflow) + '" hidden>' +
    g.runs.map((r) => '<div class="mini-row"><div class="mr-main"><div>' +
      '<b class="mono">run #' + esc(String(runNo(r) != null && runNo(r) !== '' ? runNo(r) : '—')) + '</b> ' +
      chip(runState(r), runState(r) === 'failed' || runState(r) === 'error' ? 'warn' : 'mute') + ' ' +
      (r && r.phase ? '<span class="small faint">' + esc(tr('相位 ') + String(r.phase)) + '</span> ' : '') +
      (r && r.involved ? '<span class="small faint">' + esc(tr('涉及 ') + String(r.involved)) + '</span> ' : '') +
      '<a class="lk" href="#/' + esc(workflowRunRoute(g.workflow, runNo(r))) + '">' + esc(tr('查看详情')) + '</a>' +
      '</div></div></div>').join('') +
    (workflowFor(g) && !wfEnabledOf(workflowFor(g))
      ? '<details><summary>' + esc(tr('停用与恢复')) + '</summary>' + workflowPauseHtml(workflowFor(g)) + '</details>' : '') +
    recoveryGroupsHtml(g.workflow, recoveryGroups(g.runs, 'failed'), 'failed') +
    recoveryGroupsHtml(g.workflow, recoveryGroups(g.runs, 'suspended'), 'suspended') + '</div>';
  const rows = groups.map((g) => {
    const latest = g.runs.reduce((a, b) => Number(runNo(a)) > Number(runNo(b)) ? a : b);
    const workflow = workflowFor(g);
    const paused = workflow && !wfEnabledOf(workflow);
    const pause = paused ? chip(tr('已挂起'), 'warn') + ' ' : '';
    return '<div class="dv-run-row" data-dv-wf-row="' + esc(g.workflow) + '" role="button" tabindex="0">' +
      '<div class="mr-main"><div><b>' + esc(g.workflow) + '</b> ' +
      chip(runState(latest), runState(latest) === 'failed' || runState(latest) === 'error' ? 'warn' : 'mute') + ' ' +
      (latest && latest.phase ? '<span class="small faint">' + esc(tr('相位 ') + String(latest.phase)) + '</span> ' : '') +
      '<span class="small faint mono">run #' + esc(String(runNo(latest) != null && runNo(latest) !== '' ? runNo(latest) : '—')) + '</span> ' +
      pause + (g.failed ? chip(tr('失败') + ' ×' + g.failed, 'warn') : '') +
      '</div></div></div>' + details(g);
  }).join('');
  return '<section class="card sre-zone" data-dv-runs-block>' +
    '<div class="card-h"><span class="h-title">' + esc(tr('工作流运行')) + '</span>' +
    '<span class="small faint">' + esc(tr('devops 域')) + '</span>' +
    '<span class="small" style="margin-left:auto"><a href="#/workflows" class="faint" data-dv-runs-all>' +
    esc(tr('在系统工作台查看全部')) + '</a></span></div>' +
    '<div class="card-b">' + rows + '</div></section>';
}

/** 内嵌区块交互（显式绑定，不走全局 data-go 委托）：行点击=就地展开/收起 run 明细；
 * 入口卡点击=滚到本区块；「查看全部」是显式二次跳转（href，非默认行为）。 */
export function bindDevopsRuns(el) {
  if (!el || !el.addEventListener) return;
  el.addEventListener('click', (ev) => {
    const row = ev.target.closest && ev.target.closest('[data-dv-wf-row]');
    if (row && el.contains(row)) {
      const det = el.querySelector('[data-dv-wf-detail="' + String(row.getAttribute('data-dv-wf-row') || '').replace(/"/g, '\\"') + '"]');
      if (det) det.hidden = !det.hidden;
      return;
    }
    const entry = ev.target.closest && ev.target.closest('[data-dv-wf-entry]');
    if (entry && el.contains(entry)) {
      const block = el.querySelector('[data-dv-runs-block]');
      if (block && block.scrollIntoView) block.scrollIntoView({ behavior: 'smooth', block: 'start' });
    }
  });
}

/** 知识内核条：Agent 声明里注入了什么（规则/流程/文档/事件各几个），缺席=显式提示。 */
export function knowledgeChipHtml(agentRes) {
  const ok = agentRes && agentRes.ok;
  if (!ok) {
    return '<div class="dv-kb" data-dv-kb="absent">' +
      chip(tr('知识内核未接入'), 'warn') +
      ' <span class="small faint">' + esc(tr('Agent/global/' + DEVOPS_AGENT + ' 声明不可读——会话会按普通模式回答')) + '</span></div>';
  }
  const spec = parseAgentSpec(agentRes.data);
  const rules = spec.rules.length;
  const flows = spec.workflows.length;
  const docs = spec.docs.length;
  const scopes = spec.events.length;
  if (!rules && !flows && !docs && !scopes) {
    return '<div class="dv-kb" data-dv-kb="empty">' +
      chip(tr('知识内核为空'), 'warn') +
      ' <span class="small faint">' + esc(tr('声明里没有 globalRuleRefs/refs/docsPolicy/eventScopes 锚')) + '</span></div>';
  }
  return '<div class="dv-kb" data-dv-kb="ok">' + chip(tr('知识内核 · ' + DEVOPS_AGENT), 'acc') +
    ' <span class="small faint">' +
    esc(tr('流程 ' + flows + ' · 规则 ' + rules + ' · 文档 ' + docs + ' · 事件域 ' + scopes)) +
    '</span>' +
    (spec.workflows.length ? ' <span class="small faint">' + esc(spec.workflows.join('、')) + '</span>' : '') +
    '</div>';
}

/** Agent content 的最小投影（与后端 composeKnowledge 同口径；解析失败=全空）。 */
export function parseAgentSpec(data) {
  const out = { rules: [], workflows: [], docs: [], events: [], tasks: [] };
  const content = String((data && (data.content || (data.raw && data.raw.content))) || '');
  if (!content) return out;
  const block = (key) => {
    const re = new RegExp('^\\s*' + key + ':\\s*\\[([^\\]]*)\\]', 'm');
    const m = re.exec(content);
    if (!m) {
      // 块式列表：key:\n  - a\n  - b
      const blockRe = new RegExp('^\\s*' + key + ':\\s*\\n((?:\\s*-\\s*.+\\n)+)', 'm');
      const bm = blockRe.exec(content);
      if (!bm) return [];
      return bm[1].split('\n').map((l) => l.replace(/^\s*-\s*/, '').replace(/^["']|["']$/g, '').trim()).filter(Boolean);
    }
    return m[1].split(',').map((x) => x.trim().replace(/^["']|["']$/g, '')).filter(Boolean);
  };
  const refs = block('refs');
  out.workflows = refs.filter((r) => r.startsWith('Workflow/'));
  out.docs = refs.filter((r) => !r.startsWith('Workflow/'));
  /* docsPolicy.read 也是可读文档模式（与后端 composeKnowledge 同口径，两处计数一致）。 */
  out.docs = out.docs.concat(block('read'));
  out.rules = block('globalRuleRefs');
  out.events = block('eventScopes');
  out.tasks = block('defaultTasks');
  return out;
}

/** 大 composer（与主首页同一套 class；placeholder 说明这是 devops 会话语境）。 */
export function composerHtml(tasks) {
  const list = (Array.isArray(tasks) && tasks.length ? tasks : DEVOPS_QUESTIONS).slice(0, 6);
  const q = (s) => '<button type="button" class="home-tool" data-dv-sample="' + esc(s) + '">' + esc(tr(s)) + '</button>';
  return '<div class="home-box dv-box" data-dv-box>' +
    '<textarea class="home-text" data-dv-text rows="2" placeholder="' +
    esc(tr('问这台机器、这个域的事——会带 devops 的流程与规则回答')) + '" aria-label="' + esc(tr('对话输入')) + '"></textarea>' +
    '<div class="home-bar"><div class="home-tools"><span class="home-samples" data-dv-samples>' +
    list.map(q).join('') + '</span></div>' +
    '<button type="button" class="home-send" data-dv-send aria-label="' + esc(tr('发送')) + '" title="' + esc(tr('发送')) + '">' +
    '<span aria-hidden="true">↑</span></button></div></div>' +
    '<div class="home-note" data-dv-note aria-live="polite"></div>';
}

function note(el, msg) {
  const n = el.querySelector && el.querySelector('[data-dv-note]');
  if (n) n.textContent = String(msg || '');
}

/** 发送：建会话（带 agent+scope）→ 发送 → 进会话屏。与主首页同一条通路，零第二套实现。 */
export async function submitDevopsHome(el, ctx) {
  const ta = el.querySelector('[data-dv-text]');
  const btn = el.querySelector('[data-dv-send]');
  const text = String((ta && ta.value) || '').trim();
  if (!text) return false;
  const f = chatFaces();
  if (!f || typeof f.create !== 'function' || typeof f.send !== 'function') {
    note(el, tr('对话通路未注入，消息未发送'));
    return false;
  }
  if (btn) btn.disabled = true;
  note(el, tr('正在创建 devops 会话…'));
  let sid = '';
  let crStatus = 0;
  try {
    const cr = await f.create({ agent: DEVOPS_AGENT, scope: DEVOPS_SCOPE });
    crStatus = Number((cr && cr.status) || 0);
    if (crStatus === 200 && cr.data && cr.data.sessionId) sid = String(cr.data.sessionId);
  } catch { /* 下方显式失败词形 */ }
  if (!sid) {
    if (btn) btn.disabled = false;
    note(el, tr('新会话创建失败') + '（' + (crStatus || '—') + '）');
    return false;
  }
  note(el, tr('正在发送…'));
  let r;
  try {
    r = await f.send(sid, text);
  } catch (e) {
    r = { status: 0, data: { error: String((e && e.message) || e) } };
  }
  if (r && r.status === 200) {
    if (ta) ta.value = '';
    note(el, tr('已送达，正在打开会话…'));
    ctx.go(sessionRoute(sid));
    return true;
  }
  if (btn) btn.disabled = false;
  note(el, tr('发送失败') + '（' + String((r && r.status) || 0) +
    ((r && r.data && r.data.error) ? ' · ' + String(r.data.error) : '') + '）');
  return false;
}

/** 绑定 composer（Enter 发送 / 点发送 / 示例 chip 回填）。 */
export function bindComposer(el, ctx) {
  const ta = el.querySelector && el.querySelector('[data-dv-text]');
  const btn = el.querySelector && el.querySelector('[data-dv-send]');
  if (!ta || !btn) return;
  ta.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' && !ev.shiftKey) { ev.preventDefault(); submitDevopsHome(el, ctx); }
  });
  btn.addEventListener('click', () => submitDevopsHome(el, ctx));
  el.addEventListener('click', (ev) => {
    const b = ev.target.closest && ev.target.closest('[data-dv-sample]');
    if (!b || !el.contains(b)) return;
    ta.value = String(b.getAttribute('data-dv-sample') || '');
    ta.focus();
  });
}

/** 屏壳。 */
export function shellHtml() {
  return '<div class="view-inner">' +
    screenHead(tr('devops 工作台'), tr('问一句，或者直接点一个面'), chip(DEVOPS_SCOPE, 'mute')) +
    devopsTabsHtml(DEVOPS_HOME_ROUTE) +
    /* 结论先说：体检条在输入框之上（个人打开这一页第一件事是「有没有事」，不是打字）。 */
    '<div data-dv-facts>' + skeletonRows(1) + '</div>' +
    composerHtml(DEVOPS_QUESTIONS) +
    '<div data-dv-kb-slot>' + skeletonRows(1) + '</div>' +
    '<div data-dv-runs>' + skeletonRows(1) + '</div>' +
    entriesHtml() + '</div>';
}

function requester(ctx) {
  const api = ctx && ctx.api;
  return (path) => {
    if (!api || typeof api.request !== 'function') {
      return Promise.resolve({ ok: false, status: 0, error: tr('读面不可用') });
    }
    try {
      const p = api.request(path);
      const settled = p && typeof p.then === 'function' ? p : Promise.resolve(p);
      return settled.catch((e) => ({ ok: false, status: 0, error: String((e && e.message) || e) }));
    } catch (e) {
      return Promise.resolve({ ok: false, status: 0, error: String((e && e.message) || e) });
    }
  };
}

/** 首页渲染：先出壳（可立即打字），体检/知识内核/内嵌运行块各自注水。
 * 内嵌运行块：devops 域 run 就地渲染（行内展开），不跳 #/workflows。 */
export function render(el, ctx) {
  if (!el) return;
  el.innerHTML = shellHtml();
  bindComposer(el, ctx);
  bindDevopsRuns(el);
  const req = requester(ctx);
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  Promise.all([
    req('v1/host-metrics'), req(RUNS_SUMMARY_URL), req(RUNS_WINDOW_URL), req(ERROR_EVENTS_URL),
    req('v1/version'), req('v1/objects/Agent/' + DEVOPS_AGENT + '?scope=global'),
    req('v1/workflows'),
  ]).then((res) => {
    if (typeof location !== 'undefined' && location.hash !== stamp) return;
    const model = buildHealthModel({
      host: res[0], summary: res[1], runs: res[2], events: res[3], version: res[4],
    });
    const facts = el.querySelector && el.querySelector('[data-dv-facts]');
    if (facts) facts.innerHTML = verdictBarHtml(model);
    const kb = el.querySelector && el.querySelector('[data-dv-kb-slot]');
    if (kb) {
      kb.innerHTML = knowledgeChipHtml(res[5]);
      // agent 声明里有 defaultTasks 就用它替换示例（没有=保持内置三问）。
      const spec = parseAgentSpec(res[5] && res[5].ok ? res[5].data : null);
      if (spec.tasks.length) {
        const samples = el.querySelector && el.querySelector('[data-dv-samples]');
        if (samples) {
          samples.innerHTML = spec.tasks.map((s) =>
            '<button type="button" class="home-tool" data-dv-sample="' + esc(s) + '">' + esc(tr(s)) + '</button>').join('');
        }
      }
    }
    /* 工作流运行内嵌块：runs 窗口前端按域过滤（workflow 对象 scope/labels 优先，内置名单兜底）。 */
    const slot = el.querySelector && el.querySelector('[data-dv-runs]');
    if (slot) {
      const wfs = (res[6] && res[6].ok && res[6].data && (res[6].data.workflows || res[6].data.items)) || [];
      const runs = (res[2] && res[2].ok && res[2].data && (res[2].data.runs || res[2].data.items)) || [];
      slot.innerHTML = devopsRunsHtml(runs, wfs);
      bindDevopsRecovery(slot, ctx);
    }
  }).catch(() => { /* 首帧骨架保留：失败时页面仍可打字，只是没有体检条 */ });
}
