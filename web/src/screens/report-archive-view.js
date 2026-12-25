import { btnGo } from '../ui/kit.js';
/* report-archive-view.js —— #358 归档报告只读人读视图 + 会话发散入口。
 *
 * 用户裁决（2026-12-08 VLM 检查 / issue #358）：
 *   1. report-archive 归档产物 = 只读真相源：机器 YAML 收进「原文」折叠，默认出人读报告卡
 *      （执行结论 / 做了什么 / 结果 / 下一步建议）；Apply / 改判 / 草稿 / 历史 / AI 修文档
 *      编辑族 UI 一律不出现（改判仅引擎侧权限，不在页面暴露）；
 *   2. 报告是发散入口而非文档修改入口：内嵌 run 卡 / SessionLog 跳转 / 关联 DocumentDiff
 *      清单（去重）/ 发散会话清单；「以此报告为上下文发起新会话」把报告正文 + 关联产物 +
 *      run 锚注入新会话首条消息，并把新会话 target 绑定回原报告（relation 回链）；
 *   3. 报告 run 归属读 spec.run（不猜名字前缀），旧代同名形态也能正确归属。
 *
 * 纯函数零 DOM（node --test 直测）；所有动态文本经 esc / renderMarkdown 消毒。
 * 依赖单向：本模块 ← editor.js（editor 只做分流）；不反向依赖 editor。 */

import { esc, trunc, relAge, issueExternalURL } from '../core/format.js';
import { chip, chipGo, emptyBox, docRoute, objectBrowseRoute } from '../render/chips.js';
import { renderMarkdown, loadYaml } from '../render/md.js';
import { chatFaces } from '../core/core-faces.js';
import { t as tr } from '../core/i18n.js';

/** 归档报告形态：inneragent-report-archive[-run<N> | -<anchorSlug>]（新旧两代均认）。 */
const REPORT_NAME_RE = /^inneragent-report-archive(?:-|$)/i;

/** 是否归档报告产物（editor 分流单点；只认 DocumentDiff + 名前缀，不误伤同类稿）。 */
export function isReportArchiveObject(o) {
  if (!o || typeof o !== 'object') return false;
  if (String(o.kind || '') !== 'DocumentDiff') return false;
  return REPORT_NAME_RE.test(String(o.name || ''));
}

/** 切分 LLM 执行结论为「做了什么 / 结果 / 下一步建议」人读段（无标记=整段归入执行结论）。 */
export function splitReportSections(verdict) {
  const text = String(verdict == null ? '' : verdict).trim();
  if (!text) return [];
  const labels = ['做了什么', '结果', '下一步建议', '执行结论'];
  const re = new RegExp('(?:^|\\n)\\s*(?:[-*•]\\s*)?(' + labels.join('|') + ')\\s*[:：]?\\s*', 'g');
  const hits = [];
  let m;
  while ((m = re.exec(text)) !== null) hits.push({ label: m[1], at: m.index, end: re.lastIndex });
  if (!hits.length) return [{ label: tr('执行结论'), body: text }];
  const out = [];
  hits.forEach((h, i) => {
    const body = text.slice(h.end, i + 1 < hits.length ? hits[i + 1].at : text.length).trim();
    if (body) out.push({ label: h.label, body });
  });
  return out.length ? out : [{ label: tr('执行结论'), body: text }];
}

/** 解析归档报告 YAML → 人读视图模型（纯函数；run 归属只读 spec.run，绝不猜文件名）。 */
export function parseReportArchive(yamlText, ref) {
  const doc = loadYaml(String(yamlText == null ? '' : yamlText)) || {};
  const spec = (doc && typeof doc.spec === 'object' && doc.spec) || {};
  const md = (doc && typeof doc.metadata === 'object' && doc.metadata) || {};
  const target = String(spec.target || '').trim();
  const wfMatch = /^Workflow\/[^/]+\/([^/\s]+)/.exec(target);
  const verdict = String(spec.verdict == null ? '' : spec.verdict).trim();
  const r = ref || {};
  return {
    kind: 'DocumentDiff',
    scope: String(r.scope || md.scope || 'global').trim() || 'global',
    name: String(r.name || md.name || '').trim(),
    rv: Number(r.rv) || 0,
    run: Number(spec.run) || 0,
    workflow: wfMatch ? wfMatch[1] : '',
    node: String(spec.node || '').trim(),
    op: String(spec.op || '').trim(),
    agent: String(spec.agent || '').trim(),
    target,
    verdict,
    sections: splitReportSections(verdict),
  };
}

/** 去重产物清单（按 kind|scope|name，保留首次出现顺序；排除报告自身）。 */
export function dedupArtifacts(items, selfName) {
  const out = [];
  const seen = new Set();
  (Array.isArray(items) ? items : []).forEach((x) => {
    if (!x || typeof x !== 'object') return;
    const kind = String(x.kind || '').trim();
    const name = String(x.name || '').trim();
    if (!kind || !name || (selfName && name === selfName)) return;
    const scope = String(x.scope || 'global').trim() || 'global';
    const key = kind + '|' + scope + '|' + name;
    if (seen.has(key)) return;
    seen.add(key);
    out.push({ kind, scope, name, role: String(x.role || '').trim(), node: String(x.node || '').trim() });
  });
  return out;
}

/** 发散会话识别：target 回链原报告的会话（relation 回链的读侧投影）。 */
export function divergedSessionsOf(sessions, reportName) {
  const out = [];
  (Array.isArray(sessions) ? sessions : []).forEach((s) => {
    if (!s || typeof s !== 'object') return;
    const tg = s.target && typeof s.target === 'object' ? s.target : null;
    if (!tg || String(tg.kind || '') !== 'DocumentDiff' || String(tg.name || '') !== String(reportName || '')) return;
    const id = String(s.sessionId || s.id || '').trim();
    if (!id) return;
    out.push({ id, title: String(s.title || '').trim(), updatedAt: s.updatedAt || s.createdAt || 0 });
  });
  return out.sort((a, b) => Number(b.updatedAt) - Number(a.updatedAt));
}

/** 发散注入正文：报告正文 + 关联产物清单 + run 锚 + 回链原报告（首条用户消息即上下文包）。 */
export function divergenceContextTextOf(model, opts) {
  const m = model || {};
  const o = opts || {};
  const lines = ['【上下文发散 · 由归档报告触发】'];
  lines.push('core/trigger-doc: ' + String(m.name || ''));
  lines.push('core/trigger-run: ' + String(Number(m.run) || 0));
  if (m.workflow) lines.push(tr('run 锚: wf/') + m.workflow + '/r/' + String(Number(m.run) || 0));
  lines.push(tr('回链原报告: #/') + docRoute('DocumentDiff', m.scope || 'global', m.name || ''));
  lines.push('');
  lines.push(tr('归档报告正文：'));
  lines.push(String(m.verdict || tr('（报告正文缺席）')));
  const docs = Array.isArray(o.relatedDocs) ? o.relatedDocs : [];
  if (docs.length) {
    lines.push('');
    lines.push(tr('关联产物清单（去重）：'));
    docs.forEach((d) => lines.push('- ' + d.kind + '/' + (d.scope || 'global') + '/' + d.name));
  }
  return lines.join('\n');
}

/** 报告卡 HTML（纯函数；trace 缺席=四类跳转里只出可推导的 run 锚，其余诚实空态）。 */
export function reportArchiveViewHtml(model, rawYaml, opts) {
  const m = model || {};
  const o = opts || {};
  const trace = (o.trace && typeof o.trace === 'object') ? o.trace : {};
  const runHead = (trace.run && typeof trace.run === 'object') ? trace.run : {};
  const runNo = Number(m.run) || 0;
  const wf = String(m.workflow || runHead.workflow || '').trim();
  const phase = String(runHead.phase || '').trim();
  const status = String(runHead.status || runHead.state || '').trim();
  const runRoute = wf && runNo > 0 ? 'wf/' + encodeURIComponent(wf) + '/r/' + runNo : '';

  const badges = [];
  if (runNo > 0) badges.push(runRoute
    ? chipGo('run #' + runNo, runRoute, 'acc', true, tr('打开对应运行详情'))
    : chip('run #' + runNo, 'mute'));
  if (wf) badges.push(chipGo(wf, 'wf/' + encodeURIComponent(wf), 'mute', true, tr('打开工作流')));
  if (phase) badges.push(chip(phase, 'mute'));
  if (status) badges.push(chip(status, 'ok'));
  if (m.node) badges.push(chip(m.node, 'mute'));
  if (o.capturedAt) {
    badges.push('<span class="small faint mono" title="' + esc(o.capturedAt) + '">' +
      esc(relAge(o.capturedAt) || String(o.capturedAt).slice(0, 19).replace('T', ' ')) + '</span>');
  }

  const sectionsHtml = m.sections && m.sections.length
    ? m.sections.map((s) => '<div class="ra-sec"><div class="ra-sec-h">' + esc(s.label) + '</div>' +
      '<div class="ra-sec-b">' + renderMarkdown(String(s.body || '')) + '</div></div>').join('')
    : '<div class="small faint">' + esc(tr('归档报告正文缺席——不编造，见「原文」。')) + '</div>';

  // ① run 卡（run 号 + 相位 + 链路图入口）。
  const runCard = '<div class="ra-jump"><div class="ra-jump-h">' + esc(tr('① 归属运行')) + '</div>' +
    (runRoute
      ? chipGo('run #' + runNo + (phase ? ' · ' + phase : ''), runRoute, 'acc', false, tr('运行详情 / 链路图'))
      : '<span class="small faint">' + esc(tr('无 run 归属（旧代产物缺 spec.run）')) + '</span>') + '</div>';

  // ② SessionLog 跳转（developer / verify 各一，带节点形态；docName 来自 trace.rawSessions）。
  const rawSessions = Array.isArray(trace.rawSessions) ? trace.rawSessions : [];
  const sessSeen = new Set();
  const sessItems = rawSessions.filter((s) => s && typeof s === 'object' && String(s.docName || '').trim())
    .filter((s) => {
      const key = String(s.docName);
      if (sessSeen.has(key)) return false;
      sessSeen.add(key);
      return true;
    })
    .map((s) => chipGo(String(s.node || tr('会话')) + ' · ' + trunc(String(s.docName), 28),
      docRoute('SessionLog', s.docScope || 'global', String(s.docName)), 'acc', true,
      String(s.sessionId || '') + ' · ' + String(s.capturedAt || '')));
  const sessCard = '<div class="ra-jump"><div class="ra-jump-h">' + esc(tr('② 会话记录（SessionLog）')) + '</div>' +
    '<div class="ra-jump-items">' + (sessItems.length
      ? sessItems.join(' ')
      : '<span class="small faint">' + esc(tr('本 run 未留会话记录（读面缺席=不编造）。')) + '</span>') + '</div></div>';

  // ③ 关联 DocumentDiff 清单（去重，排除报告自身）。
  const artifacts = Array.isArray(trace.artifacts)
    ? trace.artifacts
    : (runHead && Array.isArray(runHead.nodeArtifacts) ? runHead.nodeArtifacts : []);
  const docs = dedupArtifacts(artifacts.filter((a) => a && String(a.kind || '') === 'DocumentDiff'), m.name);
  const docItems = docs.slice(0, 24).map((d) => chipGo(d.node ? d.node + ' · ' + trunc(d.name, 30) : trunc(d.name, 36),
    docRoute(d.kind, d.scope, d.name), 'mute', true, d.kind + '/' + d.scope + '/' + d.name));
  const docCard = '<div class="ra-jump"><div class="ra-jump-h">' + esc(tr('③ 关联产物（DocumentDiff · 去重）')) + '</div>' +
    '<div class="ra-jump-items">' + (docItems.length
      ? docItems.join(' ') + (docs.length > 24 ? '<span class="small faint">' + esc(tr(' 等 ') + docs.length + tr(' 项')) + '</span>' : '')
      : '<span class="small faint">' + esc(tr('本 run 无其它归档产物。')) + '</span>') + '</div></div>';

  // ④ issue 关联（relations.issues —— 有则上，无则诚实空）。
  const issues = (trace.relations && Array.isArray(trace.relations.issues)) ? trace.relations.issues : [];
  const issueSeen = new Set();
  const issueItems = issues.filter((x) => x && typeof x === 'object').filter((x) => {
    const key = String(x.repo || '') + '#' + String(x.number || x.key || '');
    if (issueSeen.has(key)) return false;
    issueSeen.add(key);
    return true;
  }).map((x) => {
    const repo = String(x.repo || '').trim();
    const num = String(x.number || x.key || '').trim();
    const label = repo + '#' + num;
    const url = issueExternalURL(repo, num, x.url);
    return url ? '<a class="chip mute tiny" href="' + esc(url) + '" target="_blank" rel="noopener noreferrer" title="' +
      esc(x.title || '') + '">' + esc(label) + '</a>' : chip(label, 'mute');
  });
  const issueCard = '<div class="ra-jump"><div class="ra-jump-h">' + esc(tr('④ 关联议题')) + '</div>' +
    '<div class="ra-jump-items">' + (issueItems.length
      ? issueItems.join(' ')
      : '<span class="small faint">' + esc(tr('本报告未挂议题。')) + '</span>') + '</div></div>';

  // 发散会话清单（target 回链原报告的会话——relation 读侧）。
  const diverged = Array.isArray(o.divergedSessions) ? o.divergedSessions : [];
  const divergeListHtml = diverged.length
    ? '<div class="ra-jump"><div class="ra-jump-h">' + esc(tr('由本报告发散的会话')) + '</div><div class="ra-jump-items">' +
      diverged.map((s) => chipGo(s.title || trunc(s.id, 28), 'session/' + encodeURIComponent(s.id), 'llm', true, s.id)).join(' ') +
      '</div></div>'
    : '';

  const noticeHtml = o.notice ? '<div class="ra-notice small">' + esc(o.notice) + '</div>' : '';
  const title = (m.node ? tr('归档报告 · ') + m.node : tr('归档报告')) +
    (runNo > 0 ? ' · run #' + runNo : '');

  return '<div class="view-inner workspace-page report-archive-screen" data-ra-screen>' +
    '<header class="ra-head"><div class="ra-head-top"><div class="ra-title-row">' +
    '<h1 class="ra-title">' + esc(title) + '</h1>' + chip(tr('归档产物 · 只读'), 'ok') +
    '</div><div class="ra-actions">' + btnGo('← ' + tr('报告对象'), objectBrowseRoute({ format: 'report' }), { variant: 'ghost', title: tr('返回报告对象') }) + '</div></div>' +
    '<div class="ra-badges" data-ra-badges>' + badges.join(' ') + '</div></header>' +
    noticeHtml +
    '<div class="ra-grid"><main class="ra-main">' +
    '<section class="card ra-report-card"><div class="card-h"><span class="h-title">' + esc(tr('执行结论（人读）')) + '</span></div>' +
    '<div class="card-b"><div class="ra-sections">' + sectionsHtml + '</div></div></section>' +
    '<section class="card ra-jump-card"><div class="card-h"><span class="h-title">' + esc(tr('跳转与发散')) + '</span></div>' +
    '<div class="card-b"><div class="ra-jumps">' + runCard + sessCard + docCard + issueCard + divergeListHtml + '</div>' +
    '<div class="ra-diverge"><button type="button" class="btn btn-primary" data-ra-diverge>' +
    esc(tr('以此报告为上下文发起新会话')) + '</button>' +
    '<span class="small faint">' + esc(tr('报告正文 + 关联产物 + run 锚注入新会话，并回链本报告。')) + '</span></div>' +
    '</div></section>' +
    '</main></div>' +
    '<details class="ra-raw"><summary class="small faint">' + esc(tr('原文（归档 YAML · 只读）')) + '</summary>' +
    '<pre class="ra-yaml-pre mono small">' + esc(String(rawYaml == null ? '' : rawYaml)) + '</pre></details>' +
    '</div>';
}

/* ---------- DOM 挂载 ---------- */

/** 发散：create → send（正文即上下文包）→ bind target 回链原报告 → 报告卡补发散会话清单。 */
async function diverge(ctx, model, relatedDocs, onDone) {
  const f = (typeof window !== 'undefined' && window.__CC && window.__CC.chatFaces) || chatFaces();
  if (!f || typeof f.create !== 'function' || typeof f.send !== 'function') {
    return tr('会话通路未注入，无法发起新会话。');
  }
  let cr;
  try { cr = await f.create(); } catch { return tr('新会话创建失败（网络异常）。'); }
  const sid = cr && cr.status === 200 && cr.data && cr.data.sessionId ? String(cr.data.sessionId) : '';
  if (!sid) return tr('新会话创建失败（') + String((cr && (cr.status || cr.error)) || '—') + tr('）。');
  const text = divergenceContextTextOf(model, { relatedDocs });
  try { await f.send(sid, text); } catch { /* 首条失败也保留会话与回链，形态照实提示 */ }
  if (ctx && ctx.api && typeof ctx.api.bindSessionTarget === 'function') {
    try {
      await ctx.api.bindSessionTarget(sid, {
        kind: 'DocumentDiff', scope: model.scope || 'global', name: model.name || '',
        label: tr('由归档报告发散') + ' run#' + String(Number(model.run) || 0),
      });
    } catch { /* 回链写失败=首条消息仍含回链锚，不静默伪造成功 */ }
  }
  if (onDone) onDone(sid);
  return tr('已发起新会话（') + sid + tr('），上下文含本报告与回链锚。');
}

/** 归档报告详情屏（editor 分流入口；纯渲染 + ctx 读面，缺席显式空态）。 */
export async function renderReportArchiveScreen(el, ctx, ref) {
  if (!el || !ref) return;
  const scope = String(ref.scope || 'global');
  const name = String(ref.name || '');
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  let model = null;
  let rawYaml = '';
  let trace = null;
  let diverged = [];
  let notice = '';

  const paint = () => {
    if (!el.isConnected || (typeof location !== 'undefined' && location.hash !== stamp)) return;
    const docs = dedupArtifacts(
      ((trace && Array.isArray(trace.artifacts)) ? trace.artifacts
        : (trace && trace.run && Array.isArray(trace.run.nodeArtifacts)) ? trace.run.nodeArtifacts : [])
        .filter((a) => a && String(a.kind || '') === 'DocumentDiff'), name);
    el.innerHTML = reportArchiveViewHtml(model, rawYaml, {
      trace, relatedDocs: docs, divergedSessions: diverged, notice,
      capturedAt: (trace && trace.run && trace.run.capturedAt) || '',
    });
    el.querySelector('[data-ra-diverge]')?.addEventListener('click', async (ev) => {
      const btn = ev.currentTarget;
      btn.disabled = true;
      notice = await diverge(ctx, model, docs, (sid) => {
        diverged = [{ id: sid, title: tr('由本报告发散'), updatedAt: Date.now() }, ...diverged];
      });
      paint();
    });
  };

  const cached = ctx && ctx.store && typeof ctx.store.cachedDoc === 'function'
    ? ctx.store.cachedDoc('DocumentDiff', scope, name, ref.rv) : null;
  if (cached && cached.content) {
    rawYaml = String(cached.content);
    model = parseReportArchive(rawYaml, { kind: 'DocumentDiff', scope, name, rv: ref.rv });
  } else {
    el.innerHTML = '<div class="view-inner workspace-page"><div class="small faint">' + esc(tr('归档报告现读中…')) + '</div></div>';
    if (!ctx || !ctx.api || typeof ctx.api.object !== 'function') {
      el.innerHTML = '<div class="view-inner workspace-page">' + emptyBox(tr('归档报告读取失败'), tr('读面不可用。')) + '</div>';
      return;
    }
    const r = await ctx.api.object('DocumentDiff', scope, name);
    if (!el.isConnected || (typeof location !== 'undefined' && location.hash !== stamp)) return;
    if (!r || !r.ok) {
      el.innerHTML = '<div class="view-inner workspace-page">' + emptyBox(
        tr('归档报告读取失败（') + String((r && (r.error || r.status)) || tr('网络')) + '）',
        tr('请稍后重试。')) + '</div>';
      return;
    }
    const data = r.data && typeof r.data === 'object' ? r.data : {};
    rawYaml = data.content != null ? String(data.content) : (typeof r.data === 'string' ? r.data : '');
    model = parseReportArchive(rawYaml, { kind: 'DocumentDiff', scope, name, rv: Number(data.rv || ref.rv) || 0 });
    if (ctx.store && typeof ctx.store.cacheDoc === 'function') ctx.store.cacheDoc('DocumentDiff', scope, name, model.rv, rawYaml);
  }
  paint();

  // run 全留痕现读（run 卡 / SessionLog / 关联产物 / 议题）——缺席=只出可推导 run 锚，诚实降级。
  if (model.run > 0 && ctx && ctx.api && typeof ctx.api.workflowRunTrace === 'function') {
    ctx.api.workflowRunTrace(model.run).then((r) => {
      if (!r || !r.ok || !r.data) return;
      trace = r.data || {};
      paint();
    }).catch(() => { /* trace 读失败=保持首屏可推导锚，不编造跳转 */ });
  }
  // 发散会话清单（target 回链现读）。
  if (ctx && ctx.api && typeof ctx.api.sessions === 'function') {
    ctx.api.sessions().then((r) => {
      if (!r || !r.ok) return;
      const items = (r.data && Array.isArray(r.data.items)) ? r.data.items : (Array.isArray(r.data) ? r.data : []);
      diverged = divergedSessionsOf(items, name);
      paint();
    }).catch(() => {});
  }
}
