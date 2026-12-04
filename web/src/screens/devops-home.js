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
import { buildHealthModel } from './devops-sre-health.js';
import { DEVOPS_HOME_ROUTE } from './devops-sre-status.js';
import { verdictBarHtml, RUNS_SUMMARY_URL, RUNS_WINDOW_URL, ERROR_EVENTS_URL } from './devops-sre.js';

/** 本页身份（路由词 + agent + scope 三处同名同源）。路由常量真源在 devops-sre-status.js
 * （main.js 只静态依赖那份纯常量，不静态拉页面模块）。 */
export { DEVOPS_HOME_ROUTE } from './devops-sre-status.js';
export const DEVOPS_AGENT = 'devops-core-agent';
export const DEVOPS_SCOPE = 'devops';

/** 能干啥（个人视角四条；全部指向已注册路由，零臆造页面）。 */
export const DEVOPS_ENTRIES = Object.freeze([
  Object.freeze({ route: 'devops-sre', title: '这台机器', sub: 'CPU/内存/磁盘/网络 + 运行面 + 需处置', icon: '◉' }),
  Object.freeze({ route: 'workflows', title: '工作流运行', sub: '在跑、挂起、失败的 run 与下钻', icon: '⤳' }),
  Object.freeze({ route: 'magpie-metric', title: 'LLM 指标', sub: '模型调用量/延迟/花费（magpie）', icon: '◎' }),
  Object.freeze({ route: 'devops-usage', title: 'usage 追踪', sub: 'developer 产物与 session 用量', icon: '⧉' }),
]);

/** 默认三问（agent 声明缺省时的诚实兜底；声明里有 defaultTasks 时页面会覆盖）。 */
export const DEVOPS_QUESTIONS = Object.freeze([
  '这台机器现在有没有事？磁盘和内存还够吗？',
  '最近失败的 run 为什么这么多，先修哪个？',
  '磁盘快满了，按 devops 的流程该怎么处置？',
]);

/** 入口卡（data-go 走全局路由委托）。 */
export function entriesHtml() {
  return '<div class="dv-entries">' + DEVOPS_ENTRIES.map((e) =>
    '<div class="dv-entry" data-go="' + esc(e.route) + '" role="link" tabindex="0">' +
    '<span class="dv-ico" aria-hidden="true">' + esc(e.icon) + '</span>' +
    '<span class="dv-main"><b>' + esc(tr(e.title)) + '</b>' +
    '<span class="small faint">' + esc(tr(e.sub)) + '</span></span>' +
    '<span class="small faint" aria-hidden="true">→</span></div>').join('') + '</div>';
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

/** 屏壳（首帧骨架；读数未回不冒充结论）。 */
export function shellHtml() {
  return '<div class="view-inner">' +
    screenHead(tr('devops 工作台'), tr('问一句，或者直接点一个面'), chip(DEVOPS_SCOPE, 'mute')) +
    devopsTabsHtml(DEVOPS_HOME_ROUTE) +
    /* 结论先说：体检条在输入框之上（个人打开这一页第一件事是「有没有事」，不是打字）。 */
    '<div data-dv-facts>' + skeletonRows(1) + '</div>' +
    composerHtml(DEVOPS_QUESTIONS) +
    '<div data-dv-kb-slot>' + skeletonRows(1) + '</div>' +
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

/** 首页渲染：先出壳（可立即打字），体检与知识内核各自注水。 */
export function render(el, ctx) {
  if (!el) return;
  el.innerHTML = shellHtml();
  bindComposer(el, ctx);
  const req = requester(ctx);
  Promise.all([
    req('v1/host-metrics'), req(RUNS_SUMMARY_URL), req(RUNS_WINDOW_URL), req(ERROR_EVENTS_URL),
    req('v1/version'), req('v1/objects/Agent/' + DEVOPS_AGENT + '?scope=global'),
  ]).then((res) => {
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
  }).catch(() => { /* 首帧骨架保留：失败时页面仍可打字，只是没有体检条 */ });
}
