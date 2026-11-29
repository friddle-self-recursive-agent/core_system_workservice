/* ref-detail.js —— #115 资源栏 ref 摘要 chip 的「点开看全文」承载面（浏览器侧）。
 * 窄栏只放一行 chip；完整细节走 htmlModal：结构化声明走 yamlToCards 字段卡，
 * 散文走 markdown；裸原文恒折叠可查。读取失败=诚实空态（不冒充命中）。
 * 纯展示层——Apply / 草稿 / 事件 / 权限链零改动。 */

import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { htmlModal } from './modal.js';
import { frontMetaOf, metaHeaderHtml } from '../render/meta-header.js';
import { renderMarkdown, splitFrontmatter, rawDisclosure, yamlToCards } from '../render/md.js';

/** ref → 弹窗标题 / 身份行（类型·scope·名称，缺项不冒充）。 */
export function refSummaryOf(ref) {
  const r = ref && typeof ref === 'object' ? ref : {};
  if (r.type === 'file' || r.path) return String(r.label || r.path || tr('文件'));
  return String(r.label || [r.kind || 'Doc', r.scope || 'global', r.name || ''].join('/'));
}

/** 完整细节正文（纯函数，node 可直测）：字段卡优先，散文 markdown，原文折叠。 */
export function refDetailHtml(content, ref) {
  const s = String(content == null ? '' : content);
  if (!s.trim()) return '<div class="chat-dock-empty">' + esc(tr('本文档暂无正文。')) + '</div>';
  const r = ref && typeof ref === 'object' ? ref : {};
  const ident = refSummaryOf(r);
  const body = splitFrontmatter(s).body;
  const cards = yamlToCards(body || s); // 结构化 YAML → 字段卡；散文解析失败=空串
  const main = cards
    ? '<div class="ref-detail-cards" data-md-cards="1">' + cards + '</div>'
    : '<div class="chat-md" data-cc-dock-md>' + renderMarkdown(body) + '</div>';
  return '<div class="chat-dock-doc ref-detail">' +
    (ident ? '<div class="ref-detail-id mono small faint">' + esc(trunc(ident, 160)) + '</div>' : '') +
    metaHeaderHtml(frontMetaOf(s, r.kind, r.scope, r.name), {}) +
    main + rawDisclosure(tr('原文'), s) + '</div>';
}

/** 现读：对象走 api.object，文件走 design-docs 白名单仓树按 path 匹配（未命中=诚实降级）。 */
async function fetchRefContent(api, ref) {
  if (!api) return { ok: false, note: tr('正文现读面未注入——不冒充命中。') };
  try {
    if (ref.type === 'file' || ref.path) {
      const tree = typeof api.designDocs === 'function' ? await api.designDocs() : null;
      const docs = tree && Array.isArray(tree.data && tree.data.docs) ? tree.data.docs
        : (tree && Array.isArray(tree.docs) ? tree.docs : []);
      const p = String(ref.path || '');
      const hit = docs.find((d) => d && d.path === p) ||
        docs.find((d) => d && d.path && (d.path.endsWith('/' + p) || p.endsWith('/' + d.path)));
      if (!hit) return { ok: false, note: tr('未在文档库命中——来源见对话原文（不冒充命中）。') };
      const r = await api.designDoc(hit.repo, hit.path);
      const ok = r && (r.ok || r.status === 200);
      const content = ok && r.data && r.data.content != null ? String(r.data.content) : '';
      return ok ? { ok: true, content } : { ok: false, note: tr('文档直读失败（') + String((r && (r.error || r.status)) || tr('网络')) + tr('）') };
    }
    const r = await api.object(ref.kind || 'Doc', ref.scope || 'global', ref.name);
    const ok = r && (r.ok || r.status === 200);
    const content = ok && r.data && r.data.content != null ? String(r.data.content) : '';
    return ok ? { ok: true, content } : { ok: false, note: tr('对象直读失败（') + String((r && (r.error || r.status)) || tr('网络')) + tr('）') };
  } catch (e) {
    return { ok: false, note: tr('正文现读失败（') + String((e && e.message) || e) + tr('）') };
  }
}

/** 打开细节弹窗：presetContent 在场=直接渲染（草稿正文已算好，免二次现读）；否则 api 现读。 */
export async function openRefDetail(ctx, ref, presetContent) {
  const r = ref && typeof ref === 'object' ? ref : {};
  const title = refSummaryOf(r) || tr('详情');
  const node = document.createElement('div');
  node.className = 'ref-detail-host';
  const holder = document.createElement('div'); // 关闭后归位位（零裸 DOM 残留）
  const preset = presetContent == null ? '' : String(presetContent);
  node.innerHTML = preset
    ? refDetailHtml(preset, r)
    : '<div class="small faint">' + esc(tr('现读中…')) + '</div>';
  let closed = false;
  htmlModal({ title, wide: true, node, holder }).then(() => { closed = true; });
  if (preset) return;
  const got = await fetchRefContent((ctx && ctx.api) || null, r);
  if (closed) return; // 已关=丢弃过期注水（关闭后节点归位 holder，不冒充仍挂着）
  node.innerHTML = got.ok
    ? refDetailHtml(got.content, r)
    : '<div class="chat-modal-miss"><div class="mono small">' + esc(title) + '</div>' +
      '<div class="small faint">' + esc(got.note || '') + '</div></div>';
}
