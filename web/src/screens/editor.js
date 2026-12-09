/* editor.js —— 文档编辑器（纯文本 scheme 首屏 · 编辑 modal 分节细节 · 草稿 diff · 历史 tab · Apply）。
 * 语义移植旧 console-app 编辑器屏（代码全部重写为 ESM+库）：
 *   - 默认视图=scheme 纯文本 textarea 全文（信息密度优先——零字段卡拆行；#112/#134 同口径）；
 *     YAML 对象点「编辑」进 modal 按分节紧凑细节改（label/input 同行）；markdown 散文渲染即文本形态；
 *   - 编辑即累积草稿（POST /v1/drafts debounced——不动正式文档、不发事件）；
 *   - Apply 唯一入口=右栏吸底按钮（人点为准；LLM 只在提案，机制上无 Apply 权）；
 *   - 乐观锁基准=face rv（Apply 带 baseResourceVersion——409 走稿保留语义，不静默重基）；
 *   - 历史 tab=快照 events 过滤该对象（DocApplied/DocReview——诚实可得数据面）。
 * 工作副本=内存态（ED[key]）；store 变更触发的整屏重绘在编辑态被 main 抑制（textarea 焦点保真）。 */

import { esc, trunc, relAge } from '../core/format.js';
import { chip, chipGo, kv, emptyBox, screenHead, kindBadge, docRoute } from '../render/chips.js';
import { renderMarkdown, yamlToCards, rawDisclosure, splitFrontmatter } from '../render/md.js';
import { paintMetaHeader, isGitAddressedRef } from '../render/meta-header.js';
import { diffLines, renderDiff, diffStats, hunksOf } from '../render/diff.js';

/* AI 修文档通道契约（2026-11-26 用户裁决：文档不再手编——对话框经 LLM 修文档然后 Apply）：
 * window.__CC.chatFaces.docFix(prompt, ref) => Promise<string>|string——返回建议全文；
 * 未注入=面板显式缺席（人仍可在「原文」视图手编——零旁路）。 */


function aiFaces() {
  /* #289：宿主面缺席时回落 core 内置会话面（chatFaces——coreFaces 已补 docFix 兜底），
   * 文档页「AI 修文档」在 core 侧部署同样可用；两处都缺席=面板显式缺席词形（零旁路）。 */
  return chatFaces();
}
import { isMarkdownDoc } from './objects.js';
import { chatFaces } from '../core/core-faces.js'; // #289：docFix core 兜底面（宿主缺席时）
import { confirmModal, htmlModal } from './modal.js';
import { schemeEditHtml, schemeApplyEdits, schemeLineCount } from './editor-detail.js';
import { isRawSessionLogObject, renderSessionLogScreen } from './session-log-view.js';
/* #358：report-archive 归档产物走只读人读视图（禁 Apply/改判/编辑族 UI），与 SessionLog 同分流位。 */
import { isReportArchiveObject, renderReportArchiveScreen } from './report-archive-view.js';
import { renderObjectReportView } from '../render/object-report-view.js';
import { t as tr } from '../core/i18n.js';

/* 工作副本（key='kind|scope|name' → {working, base, loaded, faceRV, baseRV, faceAbsent, faceFail, view, tab}）。 */
const ED = new Map();
const saveTimers = new Map(); // 草稿写穿 debounce
let notice = '';              // 本次会话操作回执（Apply/草稿保存结果——内存态）
let screenCtx = null;         // 当前屏 ctx（重试按钮重跑注水用——render 期注入）

function keyOf(kind, scope, name) { return kind + '|' + (scope || 'global') + '|' + (name || ''); }
function hasDiff(ed) { return !!ed && ed.loaded && ed.working !== ed.base; }

/** 默认视图（2026-11-29 用户裁决覆盖 11-29「恒 render」裁决，issue #112）：
 * YAML/结构化对象（含 DocumentDiff/WorkflowPlan/Group 等任意 kind）默认展示**完整原文** raw
 * （含 frontmatter+正文，无需点「原文」）；markdown 散文渲染即文本形态，保持渲染默认（既有 md 渲染不回退）。
 * 切「正文」按 YAML spec 字段卡查看（yamlToCards 复用不改语义）；编辑累积草稿（POST /v1/drafts），
 * Apply 唯一入口=右栏吸底按钮（人点为准）。 */
export function defaultEditorView(kind, name) {
  if (kind === 'SessionLog') return 'session';
  return isMarkdownDoc(kind, name) ? 'render' : 'raw';
}

/** 对象键解析：#/doc/:kind/:scope/:name 直链；#/doc/:name 名字解析（跨 kind/scope 唯一才解析——歧义=空态）。 */
function resolveRef(ctx) {
  const p = ctx.params || {};
  const objs = ctx.store.objects();
  if (p.kind && p.name) {
    const hit = objs.find((o) => o.kind === p.kind && o.name === p.name && (!p.scope || p.scope === 'global' || o.scope === p.scope));
    if (hit) return { kind: hit.kind, scope: hit.scope, name: hit.name, rv: hit.rv };
    return { kind: p.kind, scope: p.scope || 'global', name: p.name, rv: 0 };
  }
  if (p.name) {
    const cands = objs.filter((o) => o.name === p.name);
    if (cands.length === 1) return { kind: cands[0].kind, scope: cands[0].scope, name: cands[0].name, rv: cands[0].rv };
    return null; // 歧义/缺席=空态（不发明解析）
  }
  return null;
}

/** 注水：面正文（版本基准）+ 草稿缓存（工作副本来源；无稿零请求）。
 * face 读失败=终态词形+重试按钮（§19.3——不再恒「加载中…」无终态）。 */
async function hydrate(ctx, key) {
  const { kind, scope, name, rv } = key.ref;
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const faceP = ctx.api.object(kind, scope, name);
  const row = ctx.store.drafts().find((d) => d && d.kind === kind && (d.scope || 'global') === scope && d.name === name);
  const draftP = row ? ctx.api.draft(kind, name, scope) : Promise.resolve({ ok: false, status: 404, error: tr('无草稿') });
  const [faceR, draftR] = await Promise.all([faceP, draftP]);
  if ((typeof location !== 'undefined' ? location.hash : '') !== stamp) return; // 路由已变=丢弃
  const prev = ED.get(key.key);
  let base = '';
  let faceRV = 0;
  let faceAbsent = false;
  let faceFail = '';
  if (faceR.ok) {
    const data = faceR.data && typeof faceR.data === 'object' ? faceR.data : {};
    base = data.content != null ? String(data.content) : (typeof faceR.data === 'string' ? faceR.data : JSON.stringify(faceR.data, null, 2));
    faceRV = Number(data.resourceVersion) || rv || 0;
  } else if (faceR.status === 404 && row) {
    faceAbsent = true; // 在册稿×面缺席=草稿基座窗（Apply=创建通路语义）
  } else {
    faceFail = String(faceR.error || faceR.status); // 读失败=终态（版本基准未知——编辑/Apply 停用，重试重跑注水）
  }
  const working = draftR && draftR.ok && draftR.data && draftR.data.content != null ? String(draftR.data.content) : base;
  ED.set(key.key, {
    ref: key.ref,
    working, base,
    faceAbsent, faceRV, faceFail,
    baseRV: draftR && draftR.ok && draftR.data ? Number(draftR.data.baseResourceVersion) || faceRV : faceRV,
    draftFM: draftR && draftR.ok && draftR.data ? String(draftR.data.fieldManager || '') : '',
    // LLM 中文小结（#51：改了什么/为什么/影响——稿可见，人可继续编辑工作副本再 apply）
    draftSummary: draftR && draftR.ok && draftR.data ? String(draftR.data.summary || '') : '',
    view: (prev && prev.view) || defaultEditorView(kind, name),
    tab: (prev && prev.tab) || 'draft',
    loaded: true,
  });
  paintBody(key.key);
  paintBadges(key.key);
  paintRail(key.key, ctx);
  paintMeta(key.key);
}

/** 重试绑定（faceFail 终态词形的动作位——重跑注水函数；data-ed-retry-bound 防重复绑定）。 */
function bindRetry(keyStr) {
  document.querySelectorAll('[data-ed-retry]').forEach((b) => {
    if (b.getAttribute('data-ed-retry-bound')) return;
    b.setAttribute('data-ed-retry-bound', '1');
    b.addEventListener('click', () => {
      const cur = ED.get(keyStr);
      if (!cur || !screenCtx) return;
      ED.delete(keyStr);
      const body = document.querySelector('[data-ed-body]');
      if (body) body.innerHTML = '<div class="small faint">' + esc(tr('加载中…')) + '</div>';
      paintMeta(keyStr);
      hydrate(screenCtx, { ref: cur.ref, key: keyStr });
    });
  });
}

/** 基准位（meta 行 rv 词形原位更新——faceFail=终态词形+重试按钮）+元数据 header 上屏。 */
function paintMeta(keyStr) {
  const slot = document.querySelector('[data-ed-rv]');
  const ed = ED.get(keyStr);
  if (!slot) return;
  if (!ed) slot.innerHTML = esc(tr('加载中…'));
  else if (ed.faceFail) {
    slot.innerHTML = '<span class="chip esc tiny">' + esc(tr('正文拉取失败（') + ed.faceFail + tr('）')) + '</span> ' +
      '<button class="btn btn-secondary sm" data-ed-retry>' + esc(tr('重试')) + '</button>';
    bindRetry(keyStr);
  } else if (ed.faceAbsent) slot.innerHTML = esc(tr('文档不存在（将随草稿一并创建）'));
  else slot.innerHTML = 'r' + ed.faceRV + esc(tr('（版本基准）'));
  // 元数据 header（2026-11-28 用户裁决：metadatainfo 侧车上屏——公用组件，rv/账随 face 词形）。
  paintMetaHeader(document.querySelector('[data-ed-meta-header]'), screenCtx,
    ed ? ed.ref : null, ed ? ed.working : '');
}

/** 渲染正文绘制（markdown 文档类=markdown 渲染；对象正文(YAML spec)=结构化字段卡；
 * face 读失败=终态词形+重试（不渲染空正文冒充）。 */
function paintBody(key) {
  const el = document.querySelector('[data-ed-body]');
  const ed = ED.get(key);
  if (!el || !ed) return;
  if (ed.faceFail) {
    el.innerHTML = '<div class="empty"><div class="e-title">' + esc(tr('正文拉取失败（') + ed.faceFail + tr('）')) + '</div>' +
      '<div class="small faint">' + esc(tr('face 现读未成功——版本基准未知，编辑/Apply 已停用（零装假）；点重试重跑注水。')) + '</div>' +
      '<div class="e-act"><button class="btn btn-secondary sm" data-ed-retry>' + esc(tr('重试')) + '</button></div></div>';
    bindRetry(key);
    return;
  }
  el.innerHTML = ed.view === 'render'
    ? (isMarkdownDoc(ed.ref.kind, ed.ref.name)
      ? (function () {
          // R-UX-10 正文先行（2026-11-28 评审补洞）：markdown 渲染视图不再铺 frontmatter chips
          // （元数据 header 组件已在头部承担）。
          const { body } = splitFrontmatter(ed.working);
          return '<div data-md-render="1">' + renderMarkdown(body) + '</div>' + rawDisclosure(tr('原文'), ed.working);
        })()
      : '<div data-md-cards="1">' + (yamlToCards(ed.working, { dropKeys: ['apiVersion', 'kind'] }) || tr('<div class="ob-empty">（空声明）</div>')) + '</div>' + rawDisclosure('YAML', ed.working))
    : '';
  const ta = document.querySelector('[data-ed-textarea]');
  if (ta) {
    ta.hidden = ed.view !== 'raw';
    if (!ta.hidden && ta.value !== ed.working && document.activeElement !== ta) ta.value = ed.working;
  }
  // #134：首屏可见「共 N 行」——scheme 多长一眼知道（raw 视图内投影，随工作副本同步）。
  const lc = document.querySelector('[data-ed-linecount]');
  if (lc) {
    lc.hidden = ed.view !== 'raw';
    lc.textContent = tr('共 ') + schemeLineCount(ed.working) + tr(' 行');
  }
  const renderWrap = document.querySelector('[data-ed-view="render"]');
  if (renderWrap) renderWrap.hidden = ed.view !== 'render';
}

/** 徽章/dock 原位更新（编辑中不整屏重绘——textarea 焦点保真）。 */
function paintBadges(key) {
  const ed = ED.get(key);
  if (!ed) return;
  const has = hasDiff(ed);
  // #134：注水完成后放开「编辑」按钮（首屏渲染时 ed 未 loaded → 先禁用）。
  const detailBtn = document.querySelector('[data-ed-detail]');
  if (detailBtn && ed.loaded) detailBtn.disabled = false;
  const hunks = has ? hunksOf(diffLines(ed.base, ed.working)) : 0;
  const chipEl = document.querySelector('[data-ed-draft-chip]');
  if (chipEl) {
    chipEl.className = has ? 'chip warn tiny' : 'chip ok tiny';
    chipEl.textContent = has ? tr('● 未 Apply（草稿 ') + hunks + tr(' 处变更）') : tr('无草稿');
  }
  const dock = document.querySelector('[data-ed-apply]');
  if (dock) {
    dock.disabled = !has;
    dock.textContent = has ? 'Apply（' + hunks + tr(' 处变更）') : tr('Apply（无变更）');
  }
}

/** V-17：逐次正文历史账行渲染（纯函数——node 单测直测；数据=GET /v1/doc-history）。 */
export function docHistoryRowsHtml(rows) {
  if (!Array.isArray(rows) || !rows.length) {
    return '<div class="small faint">' + esc(tr('暂无历史记录（新建对象首次保存前没有旧版本）。')) + '</div>';
  }
  return rows.slice(0, 40).map((h) => {
    const rev = h && h.rev != null ? String(h.rev) : '?';
    const at = String((h && (h.at || h.appliedAt)) || '');
    const fm = String((h && h.fieldManager) || '—');
    const bytes = h && h.bytes != null ? String(h.bytes) + ' B' : '—';
    return '<div class="mini-row" data-hist-rev="' + esc(rev) + '">' +
      '<div class="mr-main"><div><b class="mono">r' + esc(rev) + '</b> ' + chip(fm, 'mute') + ' ' + chip(bytes, 'mute') + '</div>' +
      '<div class="mr-sub small mono">' + esc(at ? at.replace('T', ' ').slice(0, 19) : '—') +
      (at && relAge(at) ? ' · ' + esc(relAge(at)) : '') + '</div></div>' +
      '<button class="btn sm" data-rev-peek="' + esc(rev) + '">' + esc(tr('查看快照')) + '</button>' +
      '</div>';
  }).join('');
}

/** V-17 + V-02：历史 tab——真账（GET /v1/doc-history + GET /v1/rev-content）为主，
 * 归档事件子串过滤退役为辅助注脚（每条事件均可点进 event/:id）。 */
function paintHistoryTab(box, ed, ctx) {
  const evRows = ctx.store.events()
    .filter((e) => e && String(e.involved || '').includes(ed.ref.name))
    .slice(0, 20);
  const auxHtml = '<details class="ex-block" style="margin-top:12px">' +
    '<summary class="ex-sum"><span class="ex-chev">▸</span>' + esc(tr('相关事件（辅助参考，非版本史 · ')) + evRows.length + '）</summary>' +
    '<div class="ex-body">' + (evRows.length
      ? evRows.map((e) => {
        const eid = e && (e.id != null ? e.id : (e.eventId != null ? e.eventId : ''));
        const goAttr = eid !== '' ? ' data-go="event/' + encodeURIComponent(String(eid)) + '" role="link" style="cursor:pointer"' : '';
        return '<div class="mini-row"' + goAttr + '><div class="mr-main"><div>' + esc(String(e.type || '')) + '</div>' +
          '<div class="mr-sub small mono">' + esc(trunc(String(e.involved || '—'), 50)) + '</div></div>' +
          '<span class="w-ev-time mono">' + esc(String((e.ts || e.at || e.time || '').slice(0, 16))) + '</span></div>';
      }).join('')
      : '<div class="small faint">' + esc(tr('归档窗口内暂无相关事件。')) + '</div>') +
    '</div></details>';

  box.innerHTML = tr('<div class="card-h"><span class="h-title">历史</span><span class="h-right">') +
    chip('doc_history', 'acc') + '</span></div><div class="card-b">' +
    '<div data-ed-hist-list><div class="small faint">' + esc(tr('正在读取逐次正文史…')) + '</div></div>' +
    '<div data-ed-rev-preview style="margin-top:10px"></div>' +
    auxHtml + '</div>';

  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const fetchHist = (ctx.api && typeof ctx.api.docHistory === 'function' && !isGitAddressedRef(ed.ref))
    ? ctx.api.docHistory(ed.ref.kind, ed.ref.scope || 'global', ed.ref.name)
    : Promise.resolve({ ok: false, status: 0, error: '设计文档的历史在 git（不走对象版本账）' });

  fetchHist.then((r) => {
    if (!box.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    const listEl = box.querySelector('[data-ed-hist-list]');
    if (!listEl) return;
    if (!r.ok) {
      const msg = r.status === 503
        ? tr('逐次正文史暂不可用（当前存储不支持）')
        : tr('历史清单暂不可读（') + String(r.error || r.status) + tr('）');
      listEl.innerHTML = '<div class="small faint">' + esc(msg) + '</div>';
      return;
    }
    const rows = (r.data && Array.isArray(r.data.history)) ? r.data.history : [];
    listEl.innerHTML = docHistoryRowsHtml(rows);
    listEl.querySelectorAll('[data-rev-peek]').forEach((btn) => {
      btn.addEventListener('click', async () => {
        const rv = btn.getAttribute('data-rev-peek');
        const pv = box.querySelector('[data-ed-rev-preview]');
        if (!pv || !rv) return;
        pv.innerHTML = '<div class="small faint">' + esc(tr('正取 r')) + esc(rv) + esc(tr(' 正文快照…')) + '</div>';
        const rr = ctx.api && typeof ctx.api.revContent === 'function'
          ? await ctx.api.revContent(ed.ref.kind, ed.ref.scope || 'global', ed.ref.name, rv)
          : { ok: false, status: 503, error: 'revContent 接口缺席' };
        if (!pv.isConnected) return;
        if (!rr.ok) {
          pv.innerHTML = '<div class="small faint">' + esc(tr('快照不可读（')) + esc(String(rr.error || rr.status)) + '）</div>';
          return;
        }
        const d = rr.data && typeof rr.data === 'object' ? rr.data : {};
        const snap = String(d.content || '');
        const src = String(d.source || 'doc-history');
        const diff = diffLines(snap, ed.base || '');
        const st = diffStats(diff);
        pv.innerHTML = '<div class="card"><div class="card-h"><span class="h-title mono">r' + esc(rv) + ' ' + esc(tr('快照')) + '</span>' +
          '<span class="h-right">' + chip(src, 'mute') + ' ' + chip('+' + st.add, 'ok') + ' ' + chip('-' + st.del, 'esc') + '</span></div>' +
          '<div class="card-b">' +
          '<div class="small faint" style="margin-bottom:6px">' + esc(tr('对比当前现值 r')) + esc(String(ed.faceRV || '?')) + '（' + snap.length + ' B）：</div>' +
          renderDiff(diff, 36) +
          '<details class="ex-block" style="margin-top:8px"><summary class="ex-sum"><span class="ex-chev">▸</span>' + esc(tr('查看 r')) + esc(rv) + esc(tr(' 原文快照')) + '</summary>' +
          '<div class="ex-body"><pre class="mono small" style="max-height:240px;overflow:auto;white-space:pre-wrap">' + esc(trunc(snap, 8000)) + '</pre></div></details>' +
          '</div></div>';
      });
    });
  }).catch(() => {
    const listEl = box.querySelector('[data-ed-hist-list]');
    if (listEl) listEl.innerHTML = '<div class="small faint">' + esc(tr('历史清单读取异常。')) + '</div>';
  });
}

/** LLM 中文小结上屏（#51）：draft 不是裸 diff——改了什么/为什么/影响说人话；缺席=不冒充。 */
function draftSummaryHtml(ed) {
  const s = String((ed && ed.draftSummary) || '');
  if (!s) return '';
  return '<div class="draft-summary small" style="margin:6px 0;padding:8px 10px;border-left:3px solid var(--acc,#4a9);' +
    'background:rgba(0,0,0,.04);white-space:pre-wrap">' + esc(tr('小结：')) + esc(s) + '</div>';
}

/** 右栏（草稿 diff / 历史 tab）。 */
function paintRail(key, ctx) {
  const box = document.querySelector('[data-ed-rail]');
  const ed = ED.get(key);
  if (!box || !ed) return;
  if (ed.tab === 'ai') {
    const f = aiFaces();
    const canAi = !!(f && typeof f.docFix === 'function');
    box.innerHTML = tr('<div class="card-h"><span class="h-title">AI 修文档</span></div><div class="card-b">') +
      '<div class="small faint">' + esc(tr('写修改意图，AI 出全文建议——确认后在右下保存生效。')) + '</div>' +
      '<textarea class="inp" data-ai-prompt rows="3" style="width:100%;margin-top:8px" placeholder="' +
      esc(tr('修改意图，如：补充 X 节；修正 Y 处口径…')) + '"></textarea>' +
      '<button class="btn btn-chip ai-act" data-ai-ask' + (canAi ? '' : ' disabled') + '>' + esc(tr('请求 AI 建议')) + '</button>' +
      '<div data-ai-out style="margin-top:10px">' +
      (canAi
        ? '<div class="small faint">' + esc(tr('建议将现读于此——写入草稿后走既有 Apply 通路。')) + '</div>'
        : '<div class="small faint">' + esc(tr('AI 通道未注入（宿主 __CC.chatFaces.docFix 与 core 内置会话面均缺席）——可在「原文」视图手编，或经会话屏对话后人工贴回。'))) + '</div>' +
      '</div>';
    const askBtn = box.querySelector('[data-ai-ask]');
    if (askBtn) askBtn.addEventListener('click', async () => {
      const promptTa = box.querySelector('[data-ai-prompt]');
      const out = box.querySelector('[data-ai-out]');
      if (!promptTa || !out) return;
      const intent = promptTa.value.trim();
      if (!intent) return;
      askBtn.disabled = true;
      out.innerHTML = '<div class="small faint">' + esc(tr('AI 现读中…')) + '</div>';
      try {
        const sug = await f.docFix(intent, { kind: ed.ref.kind, scope: ed.ref.scope, name: ed.ref.name, base: ed.working });
        const text = String(sug == null ? '' : sug);
        if (!text.trim()) throw new Error(tr('空建议'));
        out.innerHTML = '<div class="small faint">' + esc(tr('AI 建议已到（')) + text.length + ' B）</div>' +
          '<pre class="mono small ai-preview">' + esc(trunc(text, 4000)) + '</pre>' +
          '<button class="btn btn-secondary sm ai-act" data-ai-apply>' + esc(tr('写入草稿')) + '</button>';
        out.querySelector('[data-ai-apply]').addEventListener('click', () => {
          ed.working = text;
          paintBody(ed.ref.kind + '/' + (ed.ref.scope || 'global') + '/' + ed.ref.name);
          paintBadges(ed.ref.kind + '/' + (ed.ref.scope || 'global') + '/' + ed.ref.name);
          out.innerHTML = '<div class="small faint">' + esc(tr('已写入草稿——右下 Apply 保存并生效（版本校验照走）。')) + '</div>';
        });
      } catch (e) {
        out.innerHTML = '<div class="small faint">' + esc(tr('AI 建议失败（')) + esc(String((e && e.message) || e)) + '）</div>';
      } finally {
        askBtn.disabled = false;
      }
    });
    return;
  }
  if (ed.tab === 'history') {
    paintHistoryTab(box, ed, ctx);
    return;
  }
  if (!hasDiff(ed)) {
    // #134：去掉功能描述占空间——极简状态徽标（顶栏 data-ed-draft-chip 已同口径）。
    box.innerHTML = tr('<div class="card-h"><span class="h-title">草稿</span></div><div class="card-b">') +
      '<div class="ed-status">' + chip(tr('无改动'), 'mute') + '</div>' +
      draftSummaryHtml(ed) +
      (ed.draftFM ? tr('<div class="small faint" style="margin-top:6px">草稿来源 fieldManager：') + esc(ed.draftFM) + '</div>' : '') + '</div>';
    return;
  }
  const lines = diffLines(ed.base, ed.working);
  const stats = diffStats(lines);
  box.innerHTML = tr('<div class="card-h"><span class="h-title">草稿</span><span class="h-right">') +
    chip('+' + stats.add, 'ok') + ' ' + chip('-' + stats.del, 'esc') + '</span></div><div class="card-b">' +
    (ed.draftFM ? tr('<div class="small faint" style="margin-bottom:6px">草稿来源 fieldManager：') + esc(ed.draftFM) + '</div>' : '') +
    draftSummaryHtml(ed) +
    renderDiff(lines, 40) +
    tr('<div class="small faint" style="margin-top:6px">基准=r') + ed.baseRV + tr('（保存时期望的版本——版本变化时请刷新重试）· 草稿 ') + ed.working.length + tr('B vs 已保存值 ') + ed.base.length + 'B</div>' +
    '</div>';
}

/** 草稿写穿（debounced 800ms——编辑的家；失败=显式注记不静默）。 */
function scheduleSave(ctx, key) {
  const prev = saveTimers.get(key.key);
  if (prev) clearTimeout(prev);
  saveTimers.set(key.key, setTimeout(async () => {
    const ed = ED.get(key.key);
    if (!ed || !hasDiff(ed)) return;
    const r = await ctx.api.saveDraft({
      kind: ed.ref.kind, scope: ed.ref.scope, name: ed.ref.name,
      content: ed.working, baseResourceVersion: ed.baseRV, fieldManager: 'console:web',
    });
    if (!r.ok) {
      notice = tr('草稿保存失败（') + esc(String(r.error || r.status)) + tr('）——工作副本仍在内存，退出前不丢');
      paintNotice();
    }
  }, 800));
}

function paintNotice() {
  const slot = document.querySelector('[data-ed-notice]');
  if (slot) slot.innerHTML = notice ? '<div class="small faint">' + notice + '</div>' : '';
}

/** #134：点「编辑」→ modal 分节细节（schemeEditHtml 紧凑行）；保存=写回工作副本→草稿→Apply。
 * 用 htmlModal node+holder 形态：表单 DOM 整体移入弹窗（事件绑定随节点保真），关闭归位隐藏位。 */
function openSchemeEdit(ed, keyStr, ctx) {
  const holder = document.querySelector('[data-ed-detail-holder]');
  if (!holder) return;
  const node = document.createElement('div');
  node.className = 'scheme-edit-root';
  node.innerHTML = schemeEditHtml(ed.working) +
    '<div class="scheme-edit-acts">' +
    '<button type="button" class="btn btn-secondary sm" data-scheme-cancel>' + esc(tr('取消')) + '</button>' +
    '<button type="button" class="btn btn-primary sm" data-scheme-save>' + esc(tr('保存到草稿')) + '</button>' +
    '</div>';
  const close = () => {
    const m = node.closest('.chat-modal');
    const x = m && m.querySelector('[data-cc-modal-x]');
    if (x) x.click();
  };
  const cancel = node.querySelector('[data-scheme-cancel]');
  if (cancel) cancel.addEventListener('click', close);
  const save = node.querySelector('[data-scheme-save]');
  if (save) save.addEventListener('click', () => {
    const edits = {};
    node.querySelectorAll('[data-scheme-path]').forEach((inp) => {
      edits[inp.getAttribute('data-scheme-path')] = {
        value: inp.value,
        multiline: inp.getAttribute('data-scheme-multiline') === '1',
      };
    });
    const next = schemeApplyEdits(ed.working, edits);
    if (next !== ed.working) {
      ed.working = next;
      paintBody(keyStr);
      paintBadges(keyStr);
      paintRail(keyStr, ctx);
      scheduleSave(ctx, { key: keyStr, ref: ed.ref });
      notice = tr('细节已写入草稿——右下 Apply 保存并生效。');
      paintNotice();
    }
    close();
  });
  htmlModal({ title: tr('编辑对象细节'), node, holder, wide: true });
}

/** 编辑器屏本体。 */
function editorScreen(el, ctx, key) {
  const ed = ED.get(key.key);
  const view = ed ? ed.view : defaultEditorView(key.ref.kind, key.ref.name);
  const isMd = isMarkdownDoc(key.ref.kind, key.ref.name);
  // #134：去掉功能描述占空间——一行操作提示（scheme 全文即当前态，点「编辑」改细节）。
  const bottomHint = isMd
    ? tr('<div class="small faint">点「原文」查看源文件；改动先存草稿，确认后生效。</div>')
    : tr('<div class="small faint">上面是 scheme 全文；点「编辑」按字段改；改动先存草稿，确认后生效。</div>');
  el.innerHTML = '<div class="view-inner"><div class="doc-layout"><div class="doc-main">' +
    '<div class="doc-headbar"><span class="doc-path mono">' + esc(key.ref.scope + '/' + key.ref.name) + '</span>' + kindBadge(key.ref.kind) +
    tr('<span class="chip ok tiny" data-ed-draft-chip>无草稿</span>') +
    (isMd ? '' : '<button class="btn btn-secondary sm" data-ed-detail' + (ed && ed.loaded ? '' : ' disabled') +
      ' style="margin-left:auto">' + esc(tr('编辑')) + '</button>') +
    '<div class="md-switch" style="margin-left:' + (isMd ? 'auto' : '8px') + '">' +
    '<span class="chip click small' + (view === 'render' ? ' acc' : ' mute') + tr('" data-ed-view-btn="render">正文</span>') +
    '<span class="chip click small' + (view === 'raw' ? ' acc' : ' mute') + tr('" data-ed-view-btn="raw">原文</span>') +
    '</div></div>' +
    '<div class="doc-meta-row">' + chip('scope', 'mute') + chipGo(key.ref.scope, 's/' + encodeURIComponent(key.ref.scope), 'mute') +
    '<span class="mono small" data-ed-rv>' + (ed ? (ed.faceAbsent ? tr('文档不存在（将随草稿一并创建）') : 'r' + ed.faceRV + tr('（版本基准）')) : tr('加载中…')) + '</span></div>' +
    '<div data-ed-meta-header></div>' +
    '<div data-ed-notice></div>' +
    '<div class="doc-render-wrap" data-ed-view="render" data-ed-body' + (view === 'render' ? '' : ' hidden') + '></div>' +
    '<div class="doc-linecount small faint" data-ed-linecount' + (view === 'raw' ? '' : ' hidden') + '></div>' +
    tr('<textarea class="doc-editor" data-ed-textarea spellcheck="false" placeholder="scheme 全文（变更即累积草稿）"') + (view === 'raw' ? '' : ' hidden') + '></textarea>' +
    bottomHint +
    '<div data-ed-detail-holder hidden></div>' +
    '</div>' +
    '<div class="doc-collab">' +
    '<div class="collab-tabs">' +
    '<div class="collab-tab' + ((ed && ed.tab) === 'draft' ? ' active' : '') + tr('" data-ed-tab="draft">草稿</div>') +
    '<div class="collab-tab' + ((ed && ed.tab) === 'history' ? ' active' : '') + tr('" data-ed-tab="history">历史</div>') +
    '<div class="collab-tab' + ((ed && ed.tab) === 'ai' ? ' active' : '') + tr('" data-ed-tab="ai">AI 修文档</div>') +
    '</div>' +
    '<div class="collab-body" data-ed-rail></div>' +
    tr('<div class="apply-dock"><button class="btn btn-primary block" data-ed-apply disabled>Apply（无变更）</button></div>') +
    '</div></div></div>';
  paintNotice();
  paintMeta(key.key);
  if (ed && ed.loaded) { paintBody(key.key); paintBadges(key.key); paintRail(key.key, ctx); }
  else hydrate(ctx, key);

  // 视图切换（显隐容器——工作副本零重建）
  el.querySelectorAll('[data-ed-view-btn]').forEach((b) => {
    b.addEventListener('click', () => {
      const cur = ED.get(key.key);
      if (!cur) return;
      cur.view = b.dataset.edViewBtn;
      el.querySelectorAll('[data-ed-view-btn]').forEach((x) => {
        x.className = 'chip click small' + (x.dataset.edViewBtn === cur.view ? ' acc' : ' mute');
      });
      paintBody(key.key);
    });
  });
  // tab 切换
  el.querySelectorAll('[data-ed-tab]').forEach((t) => {
    t.addEventListener('click', () => {
      const cur = ED.get(key.key);
      if (!cur) return;
      cur.tab = t.dataset.edTab;
      el.querySelectorAll('[data-ed-tab]').forEach((x) => x.classList.toggle('active', x === t));
      paintRail(key.key, ctx);
    });
  });
  // textarea 编辑 → 工作副本 + 徽章 + 草稿写穿（#134：行数徽标同步）
  const ta = el.querySelector('[data-ed-textarea]');
  if (ta) {
    if (ed && ed.loaded && document.activeElement !== ta) ta.value = ed.working;
    ta.addEventListener('input', () => {
      const cur = ED.get(key.key);
      if (!cur) return;
      cur.working = ta.value;
      const lc = el.querySelector('[data-ed-linecount]');
      if (lc) lc.textContent = tr('共 ') + schemeLineCount(cur.working) + tr(' 行');
      paintBadges(key.key);
      paintRail(key.key, ctx);
      scheduleSave(ctx, key);
    });
  }
  // #134：点「编辑」→ modal 分节细节（YAML 对象；markdown 散文无结构化字段，不给按钮）
  const detailBtn = el.querySelector('[data-ed-detail]');
  if (detailBtn) detailBtn.addEventListener('click', () => {
    const cur = ED.get(key.key);
    if (cur && cur.loaded) openSchemeEdit(cur, key.key, ctx);
  });
  // Apply（人点为准——confirm 两步，409=稿保留语义不静默重基）
  const dock = el.querySelector('[data-ed-apply]');
  if (dock) {
    dock.addEventListener('click', async () => {
      const cur = ED.get(key.key);
      if (!cur || !hasDiff(cur)) return;
      const stats = diffStats(diffLines(cur.base, cur.working));
      const okApply = await confirmModal({
        title: tr('Apply 保存并生效'),
        body: esc(tr('Apply 保存并生效 ') + cur.ref.kind + '/' + cur.ref.name + '（+' + stats.add + '/-' + stats.del + tr('）？保存时的版本基准 r') + cur.baseRV + '。'),
        confirmText: tr('Apply'),
      });
      if (!okApply) return;
      dock.disabled = true;
      const r = await ctx.api.apply({
        kind: cur.ref.kind, scope: cur.ref.scope, name: cur.ref.name,
        content: cur.working, baseResourceVersion: cur.baseRV, fieldManager: 'console:web',
        reasonRef: 'console:web-editor',
      });
      dock.disabled = false;
      if (!r.ok) {
        notice = tr('Apply 失败（') + esc(String(r.error || r.status)) + '）' + (r.status === 409 ? tr('——版本冲突：草稿已保留，请对齐最新版本后重试') : '');
        paintNotice();
        return;
      }
      notice = tr('Apply 成功——文档已保存（rv=') + esc(String((r.data && r.data.rv) || '?')) + '）。';
      cur.base = cur.working;
      paintBadges(key.key);
      paintRail(key.key, ctx);
      paintNotice();
      ctx.api.snapshot().then((s) => { if (s.ok) ctx.store.init(s.data); });
    });
  }
}

export function render(el, ctx) {
  screenCtx = ctx; // 重试按钮依赖（bindRetry→hydrate 重跑注水）
  const ref = resolveRef(ctx);
  if (!ref) {
    el.innerHTML = '<div class="view-inner">' + screenHead(tr('文档编辑器'), '') +
      emptyBox(tr('对象解析歧义或缺席'), tr('同名对象跨 kind/scope 不唯一——请从系统树进入。'), chipGo(tr('打开系统树'), 'tree', 'primary', false)) + '</div>';
    return;
  }
  // #333：raw SessionLog 走专用格式化会话页（去 scheme 首屏/禁 AI 修改/无 Apply 面板/带结构化 ref 关联区）。
  if (isRawSessionLogObject(ref)) {
    void renderSessionLogScreen(el, ctx, ref);
    return;
  }
  // #358：report-archive 归档产物走只读人读视图（YAML 折叠「原文」+ 四类跳转 + 会话发散入口；
  // Apply/改判/单稿编辑 tab 一律不出现——归档产物=只读真相源，改判仅引擎侧权限）。
  if (isReportArchiveObject(ref)) {
    void renderReportArchiveScreen(el, ctx, ref);
    return;
  }
  /* issue #394：VerifyReport/DocumentDiff 点开走 ObjectReportView（按 /v1/render/adapters
   * 能力矩阵分发；无适配器=回退 editor 旧视图——诚实降级零冒充）。 */
  if (ref.kind === 'VerifyReport' || ref.kind === 'DocumentDiff') {
    void renderObjectReportView(el, ctx, ref, () => {
      el.innerHTML = '';
      editorScreen(el, ctx, { ref, key: keyOf(ref.kind, ref.scope, ref.name) });
    });
    return;
  }
  const key = { ref, key: keyOf(ref.kind, ref.scope, ref.name) };
  editorScreen(el, ctx, key);
}
