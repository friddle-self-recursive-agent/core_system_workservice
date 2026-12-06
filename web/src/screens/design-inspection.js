/* design-inspection.js —— #280 设计文档功能巡检落稿屏（#/designdoc-inspection/:repo/:path）。
 * console 侧定期把异常/优化/失效分 scope 核对结果落稿：
 * 数据源=GET /v1/design-docs/inspection/{repo}/{path}（handler 体见 apiserver/design_inspection.go——
 * 三分类×四 scope 全确定性核对，词形对齐 page-audit 审计面）。
 * 落稿=把服务端产出的「功能巡检」节并进文档正文 → POST /v1/design-docs/draft（既有草稿闸）
 * → 人审 apply（写面纪律与 designdoc-edit 同门，本屏不直写 HEAD）。
 */
import { esc } from '../core/format.js';
import { emptyBox, screenHead } from '../render/chips.js';
import { toast } from './modal.js';
import { t as tr } from '../core/i18n.js';

const enc = encodeURIComponent;

/** 巡检分类×scope 展示序（与后端 inspOrder/词形同源）。 */
export const INSPECTION_CATEGORIES = ['异常', '优化', '失效'];
export const INSPECTION_SCOPES = ['engine', 'ui', 'docs', 'connector'];

/** 把「功能巡检」节并进文档正文（纯函数——落稿词形）：已有节=就地替换，缺席=文末追加。 */
export function mergeInspectionSection(content, sectionMarkdown) {
  const s = String(content || '');
  const sec = String(sectionMarkdown || '').trim();
  if (!sec) return s;
  const re = /(^|\n)##[ \t]*功能巡检[ \t]*\n[\s\S]*?(?=\n##[ \t]|\n*$)/;
  if (re.test(s)) return s.replace(re, (m, pre) => pre + sec + '\n');
  const tail = s.endsWith('\n') || s === '' ? '' : '\n';
  return s + tail + '\n' + sec + '\n';
}

/** 落稿摘要（POST /v1/design-docs/draft 的 summary 词形——人可据此改稿再 apply）。 */
export function inspectionDraftSummary(payload) {
  const sum = (payload && payload.summary && payload.summary.counts) || {};
  return '#280 功能巡检落稿：异常 ' + (sum['异常'] || 0) + ' · 优化 ' + (sum['优化'] || 0) +
    ' · 失效 ' + (sum['失效'] || 0) + '（分 scope 核对，来源可复核——请审阅后 Apply）';
}

/** 单分类块（纯函数）：findings 按 category 分组投影。 */
export function inspectionCategoryHtml(category, findings) {
  const rows = (findings || []).filter((f) => f && f.category === category);
  if (!rows.length) {
    return '<div style="margin-bottom:10px"><b>' + esc(category) + '</b> ' +
      '<span class="small faint">' + esc(tr('本轮核对无')) + '</span></div>';
  }
  const lis = rows.map((f) =>
    '<li>[' + esc(String(f.scope || '')) + '] ' + esc(String(f.suggestion || '')) +
    (f.evidence ? ' <span class="small faint">(' + esc(tr('证据：')) + esc(String(f.evidence)) + ')</span>' : '') +
    '</li>').join('');
  return '<div style="margin-bottom:10px"><b>' + esc(category) + '</b><ul>' + lis + '</ul></div>';
}

/** 巡检卡正文（纯函数——测试直投）：汇总行 + 三分类块 + 落稿按钮。 */
export function inspectionBodyHtml(payload) {
  const p = payload || {};
  const sum = (p.summary && p.summary.counts) || {};
  const findings = Array.isArray(p.findings) ? p.findings : [];
  const chips = INSPECTION_CATEGORIES.map((c) =>
    '<span class="chip ' + (c === '异常' ? 'warn' : c === '失效' ? 'danger' : 'mute') + '">' +
    esc(c) + ' ' + (sum[c] || 0) + '</span>').join(' ');
  const scopes = (p.summary && p.summary.scopes) || {};
  const body = INSPECTION_CATEGORIES.map((c) => inspectionCategoryHtml(c, findings)).join('');
  return '<div style="margin-bottom:10px">' + chips +
    ' <span class="small faint">' + esc(tr('scope 命中：')) +
    INSPECTION_SCOPES.map((s) => s + ' ' + (scopes[s] || 0)).join(' · ') + '</span></div>' +
    body +
    '<button type="button" class="btn btn-primary sm" data-insp-land title="' +
    esc(tr('把「功能巡检」节并进正文并存草稿——人审后 Apply')) + '">' + esc(tr('落稿为草稿')) + '</button> ' +
    '<a class="btn btn-chip sm" href="#/designdoc/' + enc(String(p.repo || '')) + '/' + enc(String(p.path || '')) + '/edit">' +
    esc(tr('去编辑器审阅')) + '</a>';
}

/** 屏骨架（纯函数）：head + 卡槽，载荷由 render 异步回填。 */
export function inspectionScreenHeadHtml(repo, path) {
  return screenHead(tr('功能巡检'), tr('设计文档功能核对：异常/优化/失效 分 scope 核对（engine/ui/docs/connector）——结论以建议落稿')) +
    '<section class="card" data-inspection-card="1"><div class="card-h"><span class="h-title">' +
    esc(String(repo || '') + '/' + String(path || '')) + '</span></div>' +
    '<div class="card-b"><div data-insp-body><div class="small faint">' + esc(tr('巡检核对现读中…')) + '</div></div></div></section>';
}

/** 屏渲染 + bind（main.js 路由表挂 designInspection 屏）。 */
export async function render(el, ctx) {
  const parts = (ctx.route || '').split('/');
  const repo = decodeURIComponent(parts[1] || '');
  const path = decodeURIComponent(parts.slice(2).join('/'));
  el.innerHTML = '<div class="screen">' + inspectionScreenHeadHtml(repo, path) + '</div>';
  const body = el.querySelector('[data-insp-body]');
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  let r = null;
  try {
    r = await ctx.api.request('v1/design-docs/inspection/' + enc(repo) + '/' + enc(path));
  } catch { r = null; }
  if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
  if (!r || !r.ok) {
    body.innerHTML = emptyBox(tr('巡检核对读面缺席或文档未在册（设计文档面未装配=503）——不冒充核对结论。'));
    return;
  }
  body.innerHTML = inspectionBodyHtml(r.data);
  const land = body.querySelector('[data-insp-land]');
  if (land) land.addEventListener('click', async () => {
    land.disabled = true;
    let head = null;
    try { head = await ctx.api.designDoc(repo, path); } catch { head = null; }
    const content = mergeInspectionSection(head && head.ok ? (head.data.content || '') : '', r.data.sectionMarkdown);
    let res = null;
    try {
      res = await ctx.api.request('v1/design-docs/draft', { method: 'POST', body: {
        repo, path, content, fieldManager: 'console-inspection',
        reasonRef: 'issue-280 功能巡检落稿（异常/优化/失效分 scope 核对）',
        summary: inspectionDraftSummary(r.data),
      } });
    } catch { res = null; }
    if (res && res.ok) {
      toast(tr('已落稿为草稿——请到编辑器审阅后 Apply'));
      ctx.go('designdoc/' + enc(repo) + '/' + enc(path) + '/edit');
    } else {
      land.disabled = false;
      toast(tr('落稿失败：') + (res && res.error ? res.error : tr('写面未开启（--allow-apply）')));
    }
  });
}
