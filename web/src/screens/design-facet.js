/* design-facet.js —— scheme 设计分面屏块（issue #277 验收 1/2/3）。
 * 设计态（kind 设计文档正文 + template=KindReg 字段声明 + 示例实例）与运行时态
 * （当前对象清点）两个分面在对象/workflow 详情页分立展示；全 kind 覆盖盘点
 * （缺哪补哪：missing+suggestedPath→designdoc 编辑器补齐起草）供 scheme-tunable 屏挂载。
 * 数据源=GET /v1/scheme/design-facets[/{kind}?name=N]（handler 体见 apiserver/scheme_design.go）。
 */
import { renderMarkdown, splitFrontmatter, yamlTextView, dumpYaml } from '../render/md.js';
import { chip, chipGo } from '../render/chips.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

const enc = encodeURIComponent;

/** 分面卡片骨架（纯函数——测试直投）：两 tab + 正文槽，载荷由 bind 异步回填。 */
export function designFacetCardHtml(kind, name) {
  const sub = name ? ' · ' + name : '';
  return '<section class="card mb-3"  data-design-facet="1">' +
    '<div class="card-h"><span class="h-title">' + esc(kind + tr(' 设计分面') + sub) + '</span><span class="h-right">' +
    '<button type="button" class="btn btn-secondary sm" data-df-tab="design">' + esc(tr('设计态')) + '</button> ' +
    '<button type="button" class="btn btn-secondary sm" data-df-tab="runtime">' + esc(tr('运行时态')) + '</button>' +
    '</span></div>' +
    '<div class="card-b"><div data-df-body><div class="small faint">' + esc(tr('分面现读中…')) + '</div></div></div>' +
    '</section>';
}

/** yaml/串文本安全内嵌（复用 md.js 降级形态——yamlTextView 已纯转义）。 */
function mdBlock(content, label) {
  const body = String(content || '').trim();
  if (!body) return '';
  return '<div class="mb-25"><div class="small faint">' + esc(label) + '</div>' +
    '<div data-df-md="1">' + renderMarkdown(splitFrontmatter(body).body) + '</div></div>';
}

/** 设计态正文（纯函数）：设计文档正文 + template（KindReg 声明 yaml）+ 示例实例。 */
export function designFaceHtml(payload) {
  const d = (payload && payload.design) || {};
  const parts = [];
  const specific = payload?.object?.designDoc;
  const dd = specific?.content ? specific : d.designDoc;
  if (specific?.content && d.designDoc?.content && specific.path !== d.designDoc.path) {
    parts.push('<details><summary>' + esc(tr('类型设计文档')) + '</summary>' +
      mdBlock(d.designDoc.content, d.designDoc.path) + '</details>');
  }
  if (dd && dd.content) {
    const link = dd.repo && dd.path ? '<a href="#/designdoc/' + enc(dd.repo) + '/' + enc(dd.path) + '">' +
      esc(dd.repo + '/' + dd.path) + '</a>' : '';
    parts.unshift(link +
      mdBlock(dd.content, tr('设计文档正文')));
  } else {
    parts.push('<div class="small faint">' + esc(tr('该 kind 设计文档缺席——按覆盖盘点建议路径补齐（见 scheme 可调屏「设计覆盖」）。')) + '</div>');
  }
  const tpl = d.template || {};
  const decl = { storage: tpl.storage, spec: tpl.spec, fields: tpl.fields };
  try {
    const y = yamlTextView(safeDump(decl), tr('scheme template（KindReg 声明=默认模板：全部参数与取值形态）'));
    parts.push('<details><summary>' + esc(tr('查看类型模板')) + '</summary>' + y + '</details>');
  } catch { /* dump 失败=跳过模板块 */ }
  const ex = d.example;
  if (ex && ex.content) {
    parts.push('<div class="small faint">' + esc(tr('示例实例（只读参照，不参与 Apply）——') + String(ex.repo || '') + '/' + String(ex.path || '')) + '</div>' +
      mdBlock(ex.content, ''));
  } else {
    parts.push('<div class="small faint">' + esc(tr('暂无示例，可在 examples/ 下补充。')) + '</div>');
  }
  return parts.join('');
}

/** 运行时态正文（纯函数）：当前对象清点 + 对象级 designRef 形态。 */
export function runtimeFaceHtml(payload) {
  const rt = (payload && payload.runtime) || {};
  const names = Array.isArray(rt.names) ? rt.names : [];
  const obj = (payload && payload.object) || null;
  let objHtml = '';
  if (obj && obj.designRef) {
    const dd = obj.designDoc;
    objHtml = '<div class="small faint">' + esc(tr('对象 spec.designRef=') + String(obj.designRef)) +
      (dd && dd.content ? '' : esc(tr('（设计文档未解析到——检查形态/路径）'))) + '</div>' +
      (dd && dd.content ? mdBlock(dd.content, tr('本对象设计文档正文')) : '');
  }
  return '<div class="small faint">' + esc(tr('当前对象 ') + String(rt.count != null ? rt.count : 0) + tr(' 个') +
    (names.length ? '：' + names.join('、') : '')) + '</div>' + objHtml;
}

/** 分面正文按 tab 投影（bind 与测试共用）。 */
export function facetBodyHtml(tab, payload) {
  return tab === 'runtime' ? runtimeFaceHtml(payload) : designFaceHtml(payload);
}

/** 全 kind 覆盖盘点表（纯函数——缺哪补哪：missing 行携补齐链接=designdoc 编辑器按建议路径起草）。 */
export function coverageTableHtml(data) {
  const rows = Array.isArray(data && data.kinds) ? data.kinds : [];
  const trs = rows.map((r) => {
    const missing = Array.isArray(r.missing) ? r.missing : [];
    const fix = missing.map((m) => chipGo(tr('补齐 ') + String(m.face),
      'designdoc/' + enc('core_design') + '/' + enc(String(m.suggestedPath || '')) + '/edit',
      'warn', true, tr('按建议路径起草（apply baseSha 空=预期创建）'))).join(' ');
    const faces =
      (r.designDoc ? chipGo(String(r.designDoc.path), 'designdoc/' + enc(String(r.designDoc.repo)) + '/' + enc(String(r.designDoc.path)), 'acc', true, tr('设计文档')) : chip(tr('设计文档缺'), 'warn')) + ' ' +
      (r.template ? chip(tr('template'), 'ok') : chip(tr('template 缺'), 'warn')) + ' ' +
      (r.example ? chipGo(String(r.example.path), 'designdoc/' + enc(String(r.example.repo)) + '/' + enc(String(r.example.path)), 'mute', true, tr('示例实例')) : chip(tr('示例缺'), 'warn'));
    return '<tr><td><b>' + esc(String(r.kind || '')) + '</b></td><td>' + faces + '</td><td>' +
      (fix || '<span class="small faint">' + esc(tr('齐备')) + '</span>') + '</td></tr>';
  }).join('');
  const sum = (data && data.summary) || {};
  return '<div class="small faint">' + esc(tr('kind ') + String(sum.kinds != null ? sum.kinds : rows.length) +
    ' · 设计文档 ' + String(sum.designDocs != null ? sum.designDocs : 0) +
    ' · 示例 ' + String(sum.examples != null ? sum.examples : 0) +
    tr('；缺=补齐按钮直达设计文档编辑器（design 先行——先落文档再落代码/spec）')) + '</div>' +
    '<table class="tbl" data-scheme-coverage-table="1"><thead><tr><th>' + esc(tr('kind')) + '</th><th>' +
    esc(tr('设计态三面')) + '</th><th>' + esc(tr('补齐')) + '</th></tr></thead><tbody>' + trs + '</tbody></table>';
}

/* ---------- bind（页挂载后异步回填） ---------- */

/** 对象/workflow 详情页分面卡：fetch 单 kind 分面 → 默认设计态展示；tab 就地切（零重复请求）。 */
export async function bindDesignFacet(ctx, el, kind, name, scope) {
  const host = el.querySelector('[data-design-facet]');
  if (!host) return null;
  const body = host.querySelector('[data-df-body]');
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  let r = null;
  try { r = await ctx.api.schemeDesignFacet(kind, name, scope); } catch { r = null; }
  if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return null;
  if (!r || !r.ok) {
    if (body) body.innerHTML = '<div class="small faint">' + esc(tr('设计分面现读失败（设计文档面未装配或服务端缺席）——。')) + '</div>';
    return null;
  }
  host.__dfPayload = r.data || {};
  paintFacet(host, 'design');
  host.querySelectorAll('[data-df-tab]').forEach((b) => b.addEventListener('click', () => paintFacet(host, b.getAttribute('data-df-tab'))));
  return host.__dfPayload;
}

function paintFacet(host, tab) {
  host.querySelectorAll('[data-df-tab]').forEach(b => b.setAttribute('aria-pressed', String(b.dataset.dfTab === tab)));
  const body = host.querySelector('[data-df-body]');
  if (body) body.innerHTML = facetBodyHtml(tab, host.__dfPayload || {});
}

/** scheme-tunable 屏覆盖盘点挂载：fetch 全 kind 清单 → coverageTableHtml 回填。 */
export async function bindSchemeCoverage(ctx, el) {
  const slot = el.querySelector('[data-scheme-coverage]');
  if (!slot) return null;
  let r = null;
  try { r = await ctx.api.schemeDesignFacets(); } catch { r = null; }
  if (!el.isConnected) return null;
  if (!r || !r.ok) {
    slot.innerHTML = '<div class="small faint">' + esc(tr('覆盖盘点现读失败（设计文档面未装配=503）——装配 --design-repo 后可见。')) + '</div>';
    return null;
  }
  slot.innerHTML = coverageTableHtml(r.data || {});
  return r.data;
}

/* ---------- 小工具（与 screens 族同款形态；避免跨屏循环依赖就地实现） ---------- */
function safeDump(v) {
  try { return String(dumpYaml(v) || ''); } catch { return ''; }
}
