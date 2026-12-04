/* designdoc-edit.js —— 「修改文档」详情页（2026-12-04 用户裁决：不再弹窗，
 * 走标准三栏 chat 界面）：左=原文件（HEAD 只读）· 中=对话 · 右=metadata / ref / 相关性。
 * 左右各有「展开」按钮：点一次该栏铺开、另一栏收起，再点还原；只切 CSS 类，
 * 不重绘中栏 DOM（会话续跑与轮询不打断）。
 *
 * 对话管线复用 doc-chat.js 的 openDocChat({mount}) —— 写面仍是 /v1/design-docs/apply
 * （baseSha 乐观锁 → diff → 人审 Apply），Apply 后左右两栏 HEAD 现读刷新。
 * 只读数据失败=诚实空态，不伪造相关性。 */
import { esc, trunc } from '../core/format.js';
import { chip, chipGo, emptyBox, screenHead, involvedRoute, objRoute } from '../render/chips.js';
import { renderMarkdown, rawDisclosure, splitFrontmatter } from '../render/md.js';
import { paintMetaHeader } from '../render/meta-header.js';
import { frontmatterTags } from './tags.js';
import { openDocChat, buildDocEditPrompt, extractDocBlock } from './doc-chat.js';
import { t as tr } from '../core/i18n.js';

const view = { focus: '' }; // left | right | ''（视图态，非业务状态）

/** 焦点布局 class（纯函数，供单测直测）。 */
export function focusClass(focus) {
  return focus === 'left' || focus === 'right' ? 'focus-' + focus : '';
}

/** 文档里的引用锚：frontmatter metadata.refs 块 + 正文里显式的对象键（纯函数）。
 * 不猜自然语言里的名字——只收词形明确的 ref，取不到就空（诚实）。 */
export function refsOfDoc(content) {
  const s = String(content || '');
  const { fm } = splitFrontmatter(s);
  const out = [];
  const seen = new Set();
  const add = (raw) => {
    const r = String(raw || '').trim().replace(/^["']|["']$/g, '').replace(/,$/, '');
    if (!r || seen.has(r)) return;
    seen.add(r);
    out.push(r);
  };
  let inRefs = false;
  for (const line of String(fm || '').split('\n')) {
    if (/^refs:\s*(?:\[[^\]]*\])?\s*$/.test(line)) { inRefs = true; continue; }
    if (inRefs && /^\S/.test(line)) inRefs = false;
    if (!inRefs) continue;
    const scalar = /^\s*-\s*(?:id:\s*)?["']?([^"'\s,]+)/.exec(line);
    if (scalar) add(scalar[1]);
    const id = /\bid:\s*["']?([^"'\s,]+)/.exec(line);
    if (id) add(id[1]);
  }
  const inline = /\b(?:Provider|Workflow|Task|Proposal|Rule|RuleDoc|ServiceDesc|ServiceInstance|DesignDoc|ConnectorOps|Repository)\/[A-Za-z0-9_.-]+(?:\/[A-Za-z0-9_.-]+)?(?:#\d+)?/g;
  for (const m of String(s).matchAll(inline)) add(m[0]);
  return out;
}

/** 引用 chips（可解析=可点，未知词形=纯 chip，不冒充链接）。 */
export function docRefsHtml(refs) {
  const list = Array.isArray(refs) ? refs : [];
  if (!list.length) return '<div class="small faint">' + esc(tr('本文未声明可解析的引用锚')) + '</div>';
  return list.map((r) => {
    const route = involvedRoute(r);
    return route ? chipGo(trunc(r, 52), route, 'mute', true, tr('打开引用')) : chip(trunc(r, 52), 'mute');
  }).join(' ');
}

/** 相关性命中（服务端 context 索引的 score/why，不前端自造分数）。 */
export function relevanceHtml(hits) {
  const rows = Array.isArray(hits) ? hits : [];
  if (!rows.length) return '<div class="small faint">' + esc(tr('上下文索引里暂无可评分的相近条目（不编造相关度）')) + '</div>';
  return rows.map((h) => {
    const label = String(h.kind || 'Doc') + '/' + String(h.name || '');
    const route = objRoute(h.kind || 'Doc', h.scope || 'global', h.name || '');
    const score = Number(h.score || 0).toFixed(1);
    return '<div class="ddedit-rel-row">' + chipGo(trunc(label, 44), route, 'mute', true, tr('打开相关条目')) +
      '<span class="chip acc tiny">' + esc(score) + '</span>' +
      (h.why ? '<div class="tiny faint">' + esc(trunc(String(h.why), 46)) + '</div>' : '') + '</div>';
  }).join('');
}

/** 左栏：原文件（HEAD 只读）。 */
export function originalHtml(content, sha) {
  if (!content) return '<div class="small faint">' + esc(tr('正文暂不可读——HEAD 现读失败')) + '</div>';
  const { body } = splitFrontmatter(content);
  return '<div class="small faint" style="margin-bottom:8px">' + esc(tr('HEAD ')) +
    esc(sha ? String(sha).slice(0, 8) : tr('未知')) + tr(' · 只读原文（修改在中栏对话）') + '</div>' +
    '<div data-md-render="1">' + renderMarkdown(body) + '</div>' +
    rawDisclosure(tr('原文（含 frontmatter）'), content);
}

/** 右栏骨架（metadata 由 paintMetaHeader 现画；ref / 相关性分区独立注水）。 */
export function sideHtml() {
  return '<div data-dde-meta></div>' +
    '<div class="ddedit-sec"><div class="ddedit-sec-h">' + esc(tr('引用（ref）')) + '</div><div data-dde-refs>' +
      '<div class="small faint">' + esc(tr('正在读取引用…')) + '</div></div></div>' +
    '<div class="ddedit-sec"><div class="ddedit-sec-h">' + esc(tr('相关性')) + '</div><div data-dde-rel>' +
      '<div class="small faint">' + esc(tr('正在检索上下文…')) + '</div></div></div>';
}

/** 整屏骨架（纯函数）。 */
export function shellHtml(repo, path, focus) {
  const back = 'designdoc/' + encodeURIComponent(repo) + '/' + encodeURIComponent(path);
  const btn = (side, label) => '<button type="button" class="btn btn-ghost sm" data-dde-expand="' + side +
    '" title="' + esc(tr(side === 'left' ? '展开原文件（另一栏收起）' : '展开元信息（另一栏收起）')) + '">' +
    esc(tr(label)) + '</button>';
  return '<div class="view-inner">' +
    screenHead(tr('修改文档'), repo + '/' + path,
      chipGo(tr('← 返回设计文档'), back, 'mute', false)) +
    '<div class="ddedit-grid ' + esc(focusClass(focus)) + '" data-dde-grid>' +
      '<section class="ddedit-pane ddedit-left"><header class="ddedit-pane-h"><b>' + esc(tr('原文件')) + '</b>' +
        btn('left', view.focus === 'left' ? '还原' : '展开') + '</header>' +
        '<div class="ddedit-body" data-dde-left><div class="small faint">' + esc(tr('正在读取原文…')) + '</div></div></section>' +
      '<section class="ddedit-pane ddedit-mid"><header class="ddedit-pane-h"><b>' + esc(tr('对话')) + '</b>' +
        '<span class="small faint">' + esc(tr('说明想改什么 → 对比 → 人审 Apply')) + '</span></header>' +
        '<div class="ddedit-body" data-dde-mid></div></section>' +
      '<section class="ddedit-pane ddedit-right"><header class="ddedit-pane-h"><b>' + esc(tr('元信息 · 引用 · 相关性')) + '</b>' +
        btn('right', view.focus === 'right' ? '还原' : '展开') + '</header>' +
        '<div class="ddedit-body">' + sideHtml() + '</div></section>' +
    '</div></div>';
}

/** 重画左右栏（不动中栏，保会话 DOM）。 */
function paintSides(el, ctx, repo, path, data) {
  const content = String((data && data.content) || '');
  const sha = String((data && data.sha) || '');
  const left = el.querySelector('[data-dde-left]');
  if (left) left.innerHTML = originalHtml(content, sha);
  const metaSlot = el.querySelector('[data-dde-meta]');
  if (metaSlot) {
    paintMetaHeader(metaSlot, ctx, { kind: 'DesignDoc', scope: repo, name: path }, content,
      { head: true, headSha: sha, sidecar: (data && data.meta && typeof data.meta === 'object') ? data.meta : null });
  }
  const refsBox = el.querySelector('[data-dde-refs]');
  if (refsBox) refsBox.innerHTML = docRefsHtml(refsOfDoc(content));
}

/** 相关性现读：服务端 context 索引打分（q=文件名去扩展名），失败=诚实空态。 */
async function hydrateRelevance(el, ctx, path) {
  const box = el.querySelector('[data-dde-rel]');
  if (!box || !ctx.api || typeof ctx.api.contextFind !== 'function') return;
  const q = String(path || '').split('/').pop().replace(/\.md$/i, '');
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  try {
    const r = await ctx.api.contextFind(q, 6);
    if (!box.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    if (!r || !r.ok) {
      box.innerHTML = '<div class="small faint">' + esc(tr('相关性检索失败：')) +
        esc(String((r && r.error) || tr('读面缺席'))) + '</div>';
      return;
    }
    const hits = Array.isArray(r.data && r.data.hits) ? r.data.hits : [];
    box.innerHTML = relevanceHtml(hits);
  } catch (e) {
    if (box.isConnected) box.innerHTML = '<div class="small faint">' + esc(tr('相关性检索异常：')) + esc(String((e && e.message) || e)) + '</div>';
  }
}

/** 屏入口（lazyScreen('designdocEdit').render）。 */
export function render(el, ctx) {
  const p = ctx.params || {};
  const repo = String(p.repo || ''), path = String(p.path || '');
  if (!repo || !path) {
    el.innerHTML = '<div class="view-inner">' + screenHead(tr('修改文档'), tr('缺参数')) +
      emptyBox(tr('未指定文档'), tr('请从设计文档工作台选中文件后点「修改文档」。')) + '</div>';
    return;
  }
  el.innerHTML = shellHtml(repo, path, view.focus);

  // 展开按钮：只切 class，不重绘中栏（chat 会话与轮询保真）。
  el.querySelectorAll('[data-dde-expand]').forEach((b) => {
    b.addEventListener('click', () => {
      const side = b.getAttribute('data-dde-expand');
      view.focus = view.focus === side ? '' : side;
      const grid = el.querySelector('[data-dde-grid]');
      if (grid) grid.className = 'ddedit-grid ' + focusClass(view.focus);
      el.querySelectorAll('[data-dde-expand]').forEach((x) => {
        x.textContent = tr(view.focus === x.getAttribute('data-dde-expand') ? '还原' : '展开');
      });
    });
  });

  const stamp = typeof location !== 'undefined' ? location.hash : '';
  ctx.api.designDoc(repo, path).then((r) => {
    if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    if (!r || !r.ok) {
      const left = el.querySelector('[data-dde-left]');
      if (left) left.innerHTML = '<div class="small faint">' + esc(tr('原文暂不可读：')) +
        esc(String((r && r.error) || tr('网络异常'))) + '</div>';
      return;
    }
    const data = (r && r.data && typeof r.data === 'object') ? r.data : {};
    let content = String(data.content != null ? data.content : '');
    let baseSha = String(data.sha || '');
    paintSides(el, ctx, repo, path, data);
    void hydrateRelevance(el, ctx, path);
    if (!content) return;

    const mid = el.querySelector('[data-dde-mid]');
    if (!mid) return;
    openDocChat({
      mount: mid,
      title: tr('修改文档 · ') + repo + '/' + path,
      refKey: 'designdoc|' + repo + '|' + path,
      ref: { kind: 'DesignDoc', scope: repo, name: path },
      current: content,
      ctx,
      buildPrompt: buildDocEditPrompt,
      extractApply: extractDocBlock,
      placeholder: tr('修改意图（如：把某节改成分步说明）——发送后助手回改后全文，对比确认即 Apply'),
      applyModified: (modified) => ctx.api.request('v1/design-docs/apply', {
        method: 'POST',
        body: {
          repo, path, baseSha, content: modified, fieldManager: 'console:doc-chat',
          reasonRef: 'doc-chat:' + repo + '/' + path,
        },
      }),
      onApplied: (modified, newSha) => {
        content = String(modified || content);
        if (newSha) baseSha = String(newSha);
        paintSides(el, ctx, repo, path, { content, sha: baseSha, meta: data.meta });
        void hydrateRelevance(el, ctx, path);
      },
    });
  }).catch(() => {
    const left = el.querySelector('[data-dde-left]');
    if (left && left.isConnected) left.innerHTML = '<div class="small faint">' + esc(tr('原文读取异常（稍后重试即可恢复）')) + '</div>';
  });
}
