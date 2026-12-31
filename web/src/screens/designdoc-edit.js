import { btnGo } from '../ui/kit.js';
/* designdoc-edit.js —— 「修改文档」详情页（2026-12-04 用户裁决：不再弹窗，
 * 走标准三栏 chat 界面）：左=原文件（HEAD 只读）· 中=对话 · 右=metadata / ref / 相关性。
 * 原文件和对话均可展开，展开时隐藏元信息，再点还原；只切 CSS 类，
 * 不重绘中栏 DOM（会话续跑与轮询不打断）。
 *
 * 对话管线复用 doc-chat.js 的 openDocChat({mount}) —— 写面仍是 /v1/design-docs/apply
 * （baseSha 乐观锁 → diff → 人审 Apply），Apply 后左右两栏 HEAD 现读刷新。
 * 只读数据失败=诚实空态，不伪造相关性。 */
import { esc, trunc } from '../core/format.js';
import { previewFiles, readPreview } from './chat-document-change.js';
import { LAST } from './chat-state.js';
import { bindDocumentSet, documentSetHtml, showSavedDiff } from './document-set.js';
import { showDesignDocumentHistory } from '../render/document-history.js';
import { emptyBox, screenHead, objRoute } from '../render/chips.js';
import { bindDesignLinks } from '../render/design-links.js';
import { renderMarkdown, rawDisclosure, splitFrontmatter } from '../render/md.js';
import { paintMetaHeader } from '../render/meta-header.js';
import { frontmatterTags } from './tags.js';
import { openDocChat, buildDocEditPrompt, extractDocBlock } from './doc-chat.js';
import { mountDocPageDock } from './doc-page-dock.js';
import { heatLevelOf } from './docs-pane.js';
import { t as tr } from '../core/i18n.js';
import { documentRefs, referenceRowsHtml } from './design-relations.js';
import { bindReferencePreviews } from './reference-preview.js';
export { refsOfDoc } from './design-relations.js';
import { withDesignOrigin } from './design-navigation.js';
import { docStatusChips } from './design-status.js';

const view = { focus: '' }; // left | chat | ''（视图态，非业务状态）
const FOCUS_KEY = 'ddedit-focus';

/** 焦点布局 class（纯函数，供单测直测）。 */
export function focusClass(focus) {
  return focus === 'left' || focus === 'chat' ? 'focus-' + focus : '';
}

/** 上次展开侧（localStorage 记住；隐私模式/无 localStorage=空，不抛）。纯读。 */
export function readFocus() {
  try {
    const v = globalThis.localStorage && globalThis.localStorage.getItem(FOCUS_KEY);
    return v === 'left' || v === 'chat' ? v : '';
  } catch {
    return '';
  }
}

/** 记住展开侧（''=还原三栏）。写失败静默（不影响主路径）。 */
export function writeFocus(focus) {
  try {
    if (!globalThis.localStorage) return;
    if (focus === 'left' || focus === 'chat') globalThis.localStorage.setItem(FOCUS_KEY, focus);
    else globalThis.localStorage.removeItem(FOCUS_KEY);
  } catch { /* 隐私模式：记不住也不影响布局 */ }
}

/** 中间省略（长名两行时保留首尾可辨识形态；max=可见字符总数）。 */
export function midEllipsis(s, n) {
  const str = String(s == null ? '' : s);
  const max = Math.max(6, Number(n) || 40);
  if (str.length <= max) return str;
  const keep = max - 1;
  const head = Math.ceil(keep * 0.55);
  const tail = Math.max(1, keep - head);
  return str.slice(0, head) + '…' + str.slice(str.length - tail);
}

export function docRefsHtml(refs, repo) {
  const model = Array.isArray(refs) ? { refs } : refs;
  return model?.refs?.length ? '<div class="design-relations">' + referenceRowsHtml(model, repo) + '</div>' :
    '<div class="small faint">' + esc(tr('本文未声明可解析的引用锚')) + '</div>';
}

/** 相关性命中（服务端 context 索引的 score/why，不前端自造分数）。
 * 右栏按 tagHeat 同一色阶着色（复用 docs-pane heatLevelOf）：
 * 低于最高分 40% 的条目默认折叠，长名两行 + 中间省略。 */
export function relevanceHtml(hits) {
  const rows = Array.isArray(hits) ? hits : [];
  if (!rows.length) return '<div class="small faint">' + esc(tr('上下文索引里暂无可评分的相近条目（不编造相关度）')) + '</div>';
  const max = Math.max(1, ...rows.map((h) => Number(h.score) || 0));
  const rowHtml = (h) => {
    const kind = String(h.kind || 'Doc');
    const name = String(h.name || '');
    const label = kind + '/' + name;
    const route = objRoute(kind, h.scope || 'global', name);
    const score = Number(h.score) || 0;
    const level = heatLevelOf(max > 0 ? score / max : 0);
    return '<div class="ddedit-rel-row" data-heat="' + level + '">' +
      '<span class="ddedit-rel-kind">' + esc(kind) + '</span>' +
      '<span class="ddedit-rel-name click" data-go="' + esc(route) + '" title="' + esc(label) + '">' +
        esc(midEllipsis(name, 44)) + '</span>' +
      '<span class="ddedit-rel-score" data-heat="' + level + '">' + esc(score.toFixed(1)) + '</span>' +
      (h.why ? '<div class="tiny faint">' + esc(trunc(String(h.why), 46)) + '</div>' : '') + '</div>';
  };
  const cut = max * 0.4;
  const hot = rows.filter((h) => (Number(h.score) || 0) >= cut);
  const low = rows.filter((h) => (Number(h.score) || 0) < cut);
  return hot.map(rowHtml).join('') + (low.length
    ? '<details class="ddedit-rel-more"><summary>' + esc(tr('低分相关 ')) + low.length +
      esc(tr(' 条（点击展开）')) + '</summary>' + low.map(rowHtml).join('') + '</details>'
    : '');
}

/** 左栏：原文件（HEAD 只读）。 */
export function originalHtml(content, sha) {
  if (!content) return '<div class="small faint">' + esc(tr('正文暂不可读——HEAD 现读失败')) + '</div>';
  const { body } = splitFrontmatter(content);
  return '<div class="small faint mb-2">' + esc(tr('HEAD ')) +
    esc(sha ? String(sha).slice(0, 8) : tr('未知')) + tr(' · 只读原文') + '</div>' +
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

function expandTitle(side, on) {
  if (on) return tr('还原三栏');
  return side === 'left' ? tr('展开原文件（隐藏元信息）') : tr('展开对话（隐藏元信息）');
}

/** 整屏骨架（纯函数）。pageOpen=true 时页面坞（第 4 栏）随骨架展开——CSS 类驱动，
 * DOM 常驻（坞体惰性挂载，关闭即销毁 WS）。 */
export function shellHtml(repo, path, focus, draftSession, chatSession, pageOpen = false) {
  const back = withDesignOrigin('designdoc/' + encodeURIComponent(repo) + '/' + encodeURIComponent(path));
  const returnSession = draftSession || chatSession;
  const btn = (side) => {
    const on = focus === side;
    const tip = expandTitle(side, on);
    return '<button type="button" class="btn btn-ghost sm ddedit-expand" data-dde-expand="' + side +
      '" aria-label="' + esc(tip) + '" title="' + esc(tip) + '" aria-pressed="' + (on ? 'true' : 'false') + '">' +
      '<span class="ddedit-expand-icon" aria-hidden="true">' + (on ? '⤡' : '⤢') + '</span>' + esc(tip) + '</button>';
  };
  const gridClass = 'ddedit-grid ' + focusClass(focus) + (pageOpen ? ' with-page' : '');
  return '<div class="view-inner workspace-page ddedit-screen">' +
    screenHead(tr('修改文档'), repo + '/' + path,
      '<button type="button" class="btn btn-ghost sm" data-dde-page-toggle aria-pressed="' + (pageOpen ? 'true' : 'false') +
      '" title="' + esc(tr('内嵌产品页面，对着页面改文档（宿主机 driverless Chrome 承载）')) + '">' + esc(tr('对着页面编辑')) + '</button>' +
      (returnSession ? btnGo(tr('返回会话'), 'session/' + encodeURIComponent(returnSession), { variant: 'ghost' }) : '') +
      btnGo(tr('← 返回设计文档'), back, { variant: 'ghost', attrs: 'data-dde-back' })) +
    '<div class="ddedit-bleed"><div class="' + esc(gridClass) + '" data-dde-grid>' +
      '<section class="ddedit-pane ddedit-left"><header class="ddedit-pane-h"><div class="ddedit-pane-title"><b>' + esc(tr('原文件')) + '</b>' +
        '<span class="ddedit-status" data-dde-status></span></div>' +
        '<div class="ddedit-actions">' +
        '<button type="button" class="btn btn-secondary sm" data-dde-edit disabled title="' + esc(tr('在原文件栏直接编辑全文')) + '">' + esc(tr('手动修改')) + '</button>' +
        '<button type="button" class="btn btn-ghost sm" data-dde-history disabled title="' + esc(tr('查看版本历史与差异')) + '">' + esc(tr('查看历史')) + '</button>' +
        btn('left') + '</div></header>' + documentSetHtml() +
        '<div class="ddedit-body ddedit-left-wrap"><div class="ddedit-left-scroll" data-dde-left>' +
          '<div class="small faint">' + esc(tr('正在读取原文…')) + '</div></div>' +
          '<div class="ddedit-manual" data-dde-manual hidden>' +
          '<textarea class="inp mono" data-dc-source spellcheck="false" aria-label="' + esc(tr('设计文档全文')) + '"></textarea>' +
          '<div data-dc-diff></div><div class="ddedit-actions">' +
          '<button type="button" class="btn btn-secondary sm" data-dc-compare-source>' + esc(tr('预览手动修改')) + '</button>' +
          '<span class="small faint" data-dc-msg role="status"></span></div></div>' +
          '<span class="ddedit-left-fade" aria-hidden="true"></span></div></section>' +
      '<section class="ddedit-pane ddedit-mid"><header class="ddedit-pane-h"><b>' + esc(tr('对话')) + '</b>' +
        btn('chat') + '</header>' +
        '<div class="ddedit-body" data-dde-mid></div></section>' +
      '<section class="ddedit-pane ddedit-page"><header class="ddedit-pane-h"><b>' + esc(tr('产品页面')) + '</b>' +
        '<span class="small faint">' + esc(tr('driverless Chrome 承载')) + '</span></header>' +
        '<div class="ddedit-body ddedit-page-body" data-dde-page></div></section>' +
      '<section class="ddedit-pane ddedit-right"><header class="ddedit-pane-h"><b>' + esc(tr('元信息 · 引用 · 相关性')) + '</b></header>' +
        '<div class="ddedit-body">' + sideHtml() + '</div></section>' +
    '</div></div></div>';
}

/** 左栏横滚渐隐提示：只有真溢出才亮（不把「刚好放下」误报成可滚）。 */
function syncLeftOverflow(scroller) {
  if (!scroller) return;
  const wrap = scroller.parentElement;
  if (!wrap || !wrap.classList) return;
  wrap.classList.toggle('can-scroll', Number(scroller.scrollWidth) > Number(scroller.clientWidth) + 2);
}

/** 重画左右栏（不动中栏，保会话 DOM）。 */
function paintSides(el, ctx, repo, path, data) {
  const content = String((data && data.content) || '');
  const sha = String((data && data.sha) || '');
  const statusSlot = el.querySelector('[data-dde-status]');
  if (statusSlot) statusSlot.innerHTML = docStatusChips(data || {});
  const left = el.querySelector('[data-dde-left]');
  if (left) {
    left.innerHTML = originalHtml(content, sha);
    bindDesignLinks(left.querySelector?.('[data-md-render]'), repo, path);
    syncLeftOverflow(left);
  }
  const metaSlot = el.querySelector('[data-dde-meta]');
  if (metaSlot) {
    paintMetaHeader(metaSlot, ctx, { kind: 'DesignDoc', scope: repo, name: path }, content,
      { head: true, headSha: sha, tagRelevanceDefault:data?.tagRelevanceDefault, sidecar: (data && data.meta && typeof data.meta === 'object') ? data.meta : null,
        provenance: (data && data.provenance && typeof data.provenance === 'object') ? data.provenance : null });
  }
  const refsBox = el.querySelector('[data-dde-refs]');
  if (refsBox) {
    refsBox.innerHTML = docRefsHtml(documentRefs(content, data || {}, { repo }), repo);
    void bindReferencePreviews(refsBox, ctx);
  }
}

/** 相关性现读：服务端 context 索引打分（q=文件名去扩展名），失败=诚实空态。 */
async function hydrateRelevance(el, ctx, path) {
  const box = el.querySelector('[data-dde-rel]');
  if (!box || !ctx.api || typeof ctx.api.contextFind !== 'function') return;
  const q = String(path || '').split('/').pop().replace(/\.md$/i, '');
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  box.dataset.path = path;
  try {
    const r = await ctx.api.contextFind(q, 6);
    if (!box.isConnected || box.dataset.path !== path || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    if (!r || !r.ok) {
      box.innerHTML = '<div class="small faint">' + esc(tr('相关性检索失败：')) +
        esc(String((r && r.error) || tr('读取无响应'))) + '</div>';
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
    el.innerHTML = '<div class="view-inner workspace-page">' + screenHead(tr('修改文档'), tr('缺参数')) +
      emptyBox(tr('未指定文档'), tr('请从设计文档工作台选中文件后点「修改文档」。')) + '</div>';
    return;
  }
  const query = new URLSearchParams(globalThis.location?.hash.split('?')[1]);
  const draftSession = query.get('draftSession');
  const chatSession = String(query.get('session') || '').trim();
  const handoff = draftSession ? async () => {
    const { node } = await readPreview(ctx, draftSession, query.get('draftSeq'));
    return previewFiles(node.documentPreview);
  } : null;
  if (handoff) LAST.paramKey = '';
  view.focus = handoff ? '' : readFocus() || view.focus;
  el.innerHTML = shellHtml(repo, path, view.focus, draftSession, chatSession);

  // 页面坞（对着产品页面编辑文档）：开关只切 with-page 类；坞体惰性挂载，关闭销毁 WS。
  let pageOpen = false;
  let pageDock = null;
  const pageSlot = el.querySelector('[data-dde-page]');
  const applyGridClass = () => {
    const grid = el.querySelector('[data-dde-grid]');
    if (grid) grid.className = 'ddedit-grid ' + focusClass(view.focus) + (pageOpen ? ' with-page' : '');
  };
  const setPageDock = (on) => {
    pageOpen = on;
    applyGridClass();
    const btn = el.querySelector('[data-dde-page-toggle]');
    if (btn) btn.setAttribute('aria-pressed', on ? 'true' : 'false');
    if (on && pageSlot && !pageDock) {
      pageDock = mountDocPageDock({ win: globalThis, doc: document, root: pageSlot, api: ctx.api, docKey: repo + '/' + path });
    }
    if (!on && pageDock) { pageDock.destroy(); pageDock = null; }
  };
  const pageToggle = el.querySelector('[data-dde-page-toggle]');
  if (pageToggle) pageToggle.addEventListener('click', () => setPageDock(!pageOpen));

  // 展开按钮：只切 class，不重绘中栏（chat 会话与轮询保真）；⤢ 图标 + tooltip，展开侧记在 localStorage。
  el.querySelectorAll('[data-dde-expand]').forEach((b) => {
    b.addEventListener('click', () => {
      const side = b.getAttribute('data-dde-expand');
      view.focus = view.focus === side ? '' : side;
      writeFocus(view.focus);
      applyGridClass();
      el.querySelectorAll('[data-dde-expand]').forEach((x) => {
        const target = x.getAttribute('data-dde-expand');
        const on = view.focus === target;
        const tip = expandTitle(target, on);
        x.setAttribute('aria-pressed', on ? 'true' : 'false');
        x.setAttribute('aria-label', tip);
        x.title = tip;
        x.innerHTML = '<span class="ddedit-expand-icon" aria-hidden="true">' + (on ? '⤡' : '⤢') + '</span>' + esc(tip);
      });
    });
  });

  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const screen = el.querySelector('.ddedit-screen');
  ctx.api.designDoc(repo, path, ctx.signal).then((r) => {
    if (!screen.isConnected || ctx.signal?.aborted || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    if (!r || !r.ok) {
      const left = el.querySelector('[data-dde-left]');
      if (left) left.innerHTML = '<div class="small faint">' + esc(tr('原文暂不可读：')) +
        esc(String((r && r.error) || tr('网络异常'))) + '</div>';
      return;
    }
    const data = (r && r.data && typeof r.data === 'object') ? r.data : {};
    if (data.readOnly) {
      ctx.go(withDesignOrigin('designdoc/' + encodeURIComponent(data.repo || repo) + '/' + encodeURIComponent(path)));
      return;
    }
    const content = String(data.content != null ? data.content : '');
    const baseSha = String(data.sha || '');
    paintSides(el, ctx, repo, path, data);
    void hydrateRelevance(el, ctx, path);
    const history = el.querySelector('[data-dde-history]');
    history.disabled = false;
    history.addEventListener('click', () => showDesignDocumentHistory(ctx, repo, group.active().path));
    const edit = el.querySelector('[data-dde-edit]');
    const manual = el.querySelector('[data-dde-manual]');
    const source = manual.querySelector('[data-dc-source]');
    const left = el.querySelector('[data-dde-left]');
    const toggleEditor = (editing) => {
      manual.hidden = !editing;
      left.hidden = editing;
      edit.textContent = editing ? tr('查看原文') : tr('手动修改');
      edit.setAttribute('aria-pressed', String(editing));
      if (editing) source.focus();
      else syncLeftOverflow(left);
    };
    source.value = content;
    source.addEventListener('input', () => {
      manual.querySelector('[data-dc-diff]').replaceChildren();
      manual.querySelector('[data-dc-msg]').textContent = '';
    });
    edit.addEventListener('click', () => toggleEditor(manual.hidden));
    const mid = el.querySelector('[data-dde-mid]');
    if (!mid) return;
    const group = bindDocumentSet(screen, ctx, repo, path, data, file => {
      if (!screen.isConnected || ctx.signal?.aborted) return;
      el.querySelector('.dh-sub').textContent = repo + '/' + file.path;
      const back = el.querySelector('[data-dde-back]');
      back.hidden = !file.sha;
      back.dataset.go = withDesignOrigin('designdoc/' + encodeURIComponent(repo) + '/' + encodeURIComponent(file.path));
      paintSides(el, ctx, repo, file.path, file);
      void hydrateRelevance(el, ctx, file.path);
    }, handoff);
    const chat = openDocChat({
      group,
      mount: mid,
      title: tr('修改文档 · ') + repo + '/' + path,
      refKey: 'designdoc|' + repo + '|' + path + (chatSession ? '|session:' + chatSession : ''),
      sessionId: chatSession || undefined,
      ref: { kind: 'DesignDoc', scope: repo, name: path },
      // #12 草稿锚：助手出稿自动落 Draft（doc-edits 通路，回退 design-docs/draft），
      // Apply 走 fromDraft——草稿人审闭环不再断裂（旧链路 LLM 出稿后草稿从未入库）。
      draftDoc: { repo, path },
      current: content, baseSha,
      ctx,
      buildPrompt: buildDocEditPrompt,
      extractApply: extractDocBlock,
      samples: [tr('把某节改成分步说明'), tr('补失败处理'), tr('统一术语')],
      placeholder: tr('说明要改什么…'),
      // #12 Apply=fromDraft（草稿缓存为准，不携 content；baseSha 乐观锁保留）。
      applyModified: (modified, confirmation) => ctx.api.request('v1/design-docs/apply', {
        method: 'POST',
        body: {
          repo, path, baseSha: group.primary().sha, fromDraft: true, ...confirmation, expectedDraft:modified, expectedDraftAt:group.primary().draft?.revision(), fieldManager: 'console:doc-chat',
          reasonRef: 'doc-chat:' + repo + '/' + path,
        },
      }),
      onApplied: (modified, newSha) => {
        const clean = source.value === group.primary().content || source.value === modified;
        group.saved(modified, newSha);
        if (clean && !group.many()) toggleEditor(false);
      },
    });
    group.attach(chat);
    if (group.ready) void group.ready.then(restored => {
      if (restored && screen.isConnected && !ctx.signal?.aborted && manual.hidden) toggleEditor(true);
    });
    const revisions = query.get('revisions');
    if (revisions) void showSavedDiff(ctx, repo, path, revisions);
    edit.disabled = !chat.previewManual;
    manual.querySelector('[data-dc-compare-source]').addEventListener('click', () => chat.previewManual(source.value, manual));
  }).catch(() => {
    if (ctx.signal?.aborted || !screen.isConnected) return;
    const left = screen.querySelector('[data-dde-left]');
    if (left && left.isConnected) left.innerHTML = '<div class="small faint">' + esc(tr('原文读取异常（稍后重试即可恢复）')) + '</div>';
  });
}
