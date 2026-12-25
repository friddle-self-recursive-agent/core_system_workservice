/* design-inspection.js —— #280 设计文档功能巡检写入屏（#/designdoc-inspection/:repo/:path）。
 * console 侧定期把异常/优化/失效分 scope 核对结果写入：
 * 数据源=GET /v1/design-docs/inspection/{repo}/{path}（handler 体见 apiserver/design_inspection.go——
 * 三分类×四 scope 全确定性核对，形态对齐 page-audit 审计面）。
 * 写入=把服务端产出的「功能巡检」节并进文档正文 → POST /v1/design-docs/draft（既有草稿闸）
 * → 人审 apply（写面纪律与 designdoc-edit 同门，本屏不直写 HEAD）。
 */
import { esc } from '../core/format.js';
import { emptyBox, screenHead } from '../render/chips.js';
import { toast } from './modal.js';
import { t as tr } from '../core/i18n.js';
import { withDesignOrigin } from './design-navigation.js';

const enc = encodeURIComponent;

/** 巡检分类×scope 展示序（与后端 inspOrder/形态同源）。 */
export const INSPECTION_CATEGORIES = ['异常', '优化', '失效'];
export const INSPECTION_SCOPES = ['engine', 'ui', 'docs', 'connector'];

/** 把「功能巡检」节并进文档正文（纯函数——写入形态）：已有节=就地替换，缺席=文末追加。 */
export function mergeInspectionSection(content, sectionMarkdown) {
  const s = String(content || '');
  const sec = String(sectionMarkdown || '').trim();
  if (!sec) return s;
  const re = /(^|\n)##[ \t]*功能巡检[ \t]*\n[\s\S]*?(?=\n##[ \t]|\n*$)/;
  if (re.test(s)) return s.replace(re, (m, pre) => pre + sec + '\n');
  const tail = s.endsWith('\n') || s === '' ? '' : '\n';
  return s + tail + '\n' + sec + '\n';
}

/** 写入摘要（POST /v1/design-docs/draft 的 summary 形态——人可据此改稿再 apply）。 */
export function inspectionDraftSummary(payload) {
  const sum = (payload && payload.summary && payload.summary.counts) || {};
  return '#280 功能巡检写入：异常 ' + (sum['异常'] || 0) + ' · 优化 ' + (sum['优化'] || 0) +
    ' · 失效 ' + (sum['失效'] || 0) + '（分 scope 核对，来源可复核——请审阅后 Apply）';
}

/** 单分类块（纯函数）：findings 按 category 分组投影。 */
export function inspectionCategoryHtml(category, findings) {
  const rows = (findings || []).filter((f) => f && f.category === category);
  if (!rows.length) {
    return '<div class="mb-25"><b>' + esc(category) + '</b> ' +
      '<span class="small faint">' + esc(tr('本轮核对无')) + '</span></div>';
  }
  const lis = rows.map((f) =>
    '<li>[' + esc(String(f.scope || '')) + '] ' + esc(String(f.suggestion || '')) +
    (f.evidence ? ' <span class="small faint">(' + esc(tr('证据：')) + esc(String(f.evidence)) + ')</span>' : '') +
    '</li>').join('');
  return '<div class="mb-25"><b>' + esc(category) + '</b><ul>' + lis + '</ul></div>';
}

/** 巡检卡正文（纯函数——测试直投）：汇总行 + 三分类块 + 写入按钮。 */
export function inspectionBodyHtml(payload) {
  const p = payload || {};
  const sum = (p.summary && p.summary.counts) || {};
  const findings = Array.isArray(p.findings) ? p.findings : [];
  const chips = INSPECTION_CATEGORIES.map((c) =>
    '<span class="chip ' + (c === '异常' ? 'warn' : c === '失效' ? 'danger' : 'mute') + '">' +
    esc(c) + ' ' + (sum[c] || 0) + '</span>').join(' ');
  const scopes = (p.summary && p.summary.scopes) || {};
  const body = INSPECTION_CATEGORIES.map((c) => inspectionCategoryHtml(c, findings)).join('');
  return '<div class="mb-25">' + chips +
    ' <span class="small faint">' + esc(tr('scope 命中：')) +
    INSPECTION_SCOPES.map((s) => s + ' ' + (scopes[s] || 0)).join(' · ') + '</span></div>' +
    body +
    '<button type="button" class="btn btn-primary sm" data-insp-land title="' +
    esc(tr('把「功能巡检」节并进正文并存草稿——人审后 Apply')) + '">' + esc(tr('写入为草稿')) + '</button> ' +
    '<a class="btn btn-secondary sm" href="#/' + esc(withDesignOrigin('designdoc/' + enc(String(p.repo || '')) + '/' + enc(String(p.path || '')) + '/edit')) + '">' +
    esc(tr('去编辑器审阅')) + '</a>';
}

/** 屏骨架（纯函数）：head + 卡槽，载荷由 render 异步回填。 */
export function inspectionScreenHeadHtml(repo, path) {
  return screenHead(tr('功能巡检'), tr('检查文档、界面、执行引擎和连接器，核对后可保存建议草稿。'),
    '<a class="btn btn-secondary sm" href="#/' + esc(withDesignOrigin('designdoc/' + enc(repo) + '/' + enc(path))) + '">' + esc(tr('返回文档')) + '</a>') +
    '<section class="card" data-inspection-card="1"><div class="card-h"><span class="h-title">' +
    esc(String(repo || '') + '/' + String(path || '')) + '</span></div>' +
    '<div class="card-b"><div data-insp-body><div class="small faint">' + esc(tr('正在读取巡检结果…')) + '</div></div></div></section>';
}

/** 屏渲染 + bind（main.js 路由表挂 designInspection 屏）。 */
export async function render(el, ctx) {
  const { repo, path } = ctx.params || {};
  if (!repo || !path) {
    el.innerHTML = emptyBox(tr('缺少文档路径'), '', '<a href="#/designdoc">' + esc(tr('选择文档')) + '</a>');
    return;
  }
  el.innerHTML = '<div class="screen workspace-page">' + inspectionScreenHeadHtml(repo, path) + '</div>';
  const body = el.querySelector('[data-insp-body]');
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  let r = null;
  try {
    r = await ctx.api.request('v1/design-docs/inspection/' + enc(repo) + '/' + enc(path), { signal: ctx.signal });
  } catch { r = null; }
  if (ctx.signal?.aborted || !el.isConnected || !body || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
  if (!r || !r.ok) {
    body.innerHTML = emptyBox(tr('暂时无法读取巡检结果'), r?.status === 404 ? tr('请检查文档是否仍然存在。') : tr('请稍后重试。'),
      '<button type="button" class="btn btn-secondary" data-insp-retry>' + esc(tr('重试')) + '</button>');
    body.querySelector('[data-insp-retry]')?.addEventListener('click', () => render(el, ctx), { once: true });
    return;
  }
  body.innerHTML = inspectionBodyHtml(r.data);
  const land = body.querySelector('[data-insp-land]');
  if (land) land.addEventListener('click', async () => {
    land.disabled = true;
    let head = null;
    try { head = await ctx.api.designDoc(repo, path); } catch { head = null; }
    if (ctx.signal?.aborted || !land.isConnected) return;
    if (!head?.ok || typeof head.data?.content !== 'string' || head.data.readOnly ||
        !r.data.sectionMarkdown?.trim() || (r.data.sha && head.data.sha !== r.data.sha)) {
      land.disabled = false;
      toast(tr('原文已变更或无法编辑，请重新打开文档并巡检。'), 'error');
      return;
    }
    const content = mergeInspectionSection(head.data.content, r.data.sectionMarkdown);
    let res = null;
    try {
      res = await ctx.api.request('v1/design-docs/draft', { method: 'POST', body: {
        repo, path, content, fieldManager: 'console-inspection',
        reasonRef: 'issue-280 功能巡检写入（异常/优化/失效分 scope 核对）',
        summary: inspectionDraftSummary(r.data),
      } });
    } catch { res = null; }
    if (ctx.signal?.aborted || !land.isConnected) return;
    if (res && res.ok) {
      toast(tr('已写入为草稿——请到编辑器审阅后 Apply'));
      ctx.go(withDesignOrigin('designdoc/' + enc(repo) + '/' + enc(path) + '/edit'));
    } else {
      land.disabled = false;
      toast(tr('写入失败：') + (res && res.error ? res.error : tr('写面未开启（--allow-apply）')));
    }
  });
}
