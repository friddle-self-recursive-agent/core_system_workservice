/* chat-apply.js —— #68 ③④ 编辑会话文档 / 确认视图 / 会话文档修改清单（R-ENG-7 #84 零语义拆分）。
 * 依赖单向：只依赖 chat-state.js 叶子 + 既有公用模块；不 import chat.js / chat-dock.js / chat-stream.js。
 * 所有函数体逐字保留 HEAD，仅补 export 关键字。 */

import { esc, trunc, relAge } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { diffLines, renderDiff, diffStats } from '../render/diff.js';
import { renderMarkdown, splitFrontmatter, rawDisclosure } from '../render/md.js';
import { metaHeaderHtml, frontMetaOf } from '../render/meta-header.js';
import { htmlModal } from './modal.js';
import { CHAT } from './chat-state.js';

/** ③ 文档编辑会话目标归一：宿主只给真 ref 才认；缺席=普通会话（零编造）。 */
export function editTargetOf(signal) {
  const s = signal && typeof signal === 'object' ? signal : null;
  if (!s) return null;
  const name = String(s.name || '');
  const path = String(s.path || '');
  if (!name && !path) return null;
  const kind = String(s.kind || '');
  const scope = String(s.scope || 'global');
  const key = name || path.split('/').pop() || '';
  return {
    kind: kind || 'DesignDoc',
    scope,
    name: key,
    repo: String(s.repo || ''),
    path: path || name,
    label: String(s.label || (kind ? kind + '/' + scope + '/' + key : (path || name))),
    content: s.content != null ? String(s.content) : undefined,
  };
}

/** 宿主注入位（多别名兼容）；只接受对象形态，空值一律降级普通会话。 */
export function editTargetFromWindow(w) {
  const host = w && typeof w === 'object' ? w : null;
  if (!host) return null;
  return editTargetOf(host.__CC_CHAT_EDIT_TARGET__ || host.__CC_EDIT_TARGET__ || host.__CC_CHAT_EDIT__);
}

/** ③ 文档本体（中间栏）：frontmatter 不入正文，元数据走公用 header，原文字折叠。 */
export function editDocBodyHtml(content, target) {
  const s = String(content == null ? '' : content);
  if (!s.trim()) {
    return '<div class="chat-edit-empty">' + esc(tr('文档正文暂不可读——恢复后重进本会话即现读。')) + '</div>';
  }
  const t = target || {};
  const meta = frontMetaOf(s, t.kind, t.scope, t.name);
  return '<div class="chat-edit-doc">' +
    metaHeaderHtml(meta, {}) +
    '<div class="chat-md" data-cc-edit-md>' + renderMarkdown(splitFrontmatter(s).body) + '</div>' +
    rawDisclosure(tr('原文'), s) + '</div>';
}

/** ④ scheme 文件判别（路径词形保守判据；非 scheme 不画 scheme 差异块）。 */
export function schemePathOf(path) {
  const p = String(path || '').toLowerCase();
  return /(^|\/)schemes?(\/|$)|scheme\.ya?ml$/.test(p);
}

/** ④ 会话文档修改清单 → 确认视图模型。 */
export function applyModelOf(data, sessionId) {
  const base = normalizeDocEdits(data, sessionId);
  return {
    present: base.present,
    sessionId: base.sessionId,
    count: base.count,
    files: base.items.map((x) => ({ ...x, key: x.repo + '::' + x.path, scheme: schemePathOf(x.path) })),
  };
}

/** ④ YAML 标量字段抽取（只认 `缩进 key: 值` 且值非容器/注释；人工可改的就是这些真字段）。 */
export function schemeFieldsOf(content, cap = 40) {
  const out = [];
  String(content == null ? '' : content).split('\n').forEach((line) => {
    if (out.length >= (Number(cap) || 40)) return;
    if (/^\s*(#|-|>|\|)/.test(line)) return;
    const m = /^(\s*)([A-Za-z_][\w.-]*)\s*:\s*([^#\n]*?)(\s*)$/.exec(line);
    if (!m) return;
    const value = m[3].trim();
    if (!value || /^[\[{]/.test(value)) return;
    out.push({ key: m[2], value, indent: m[1].length });
  });
  return out;
}

/** ④ 人工改值 → 新正文（逐行替换同名字段标量；键不存在=原样，零编造字段）。 */
export function applySchemeValues(content, edits) {
  const e = edits && typeof edits === 'object' ? edits : {};
  return String(content == null ? '' : content).split('\n').map((line) => {
    const m = /^(\s*)([A-Za-z_][\w.-]*)\s*:\s*([^#\n]*?)(\s*)$/.exec(line);
    if (!m || !Object.prototype.hasOwnProperty.call(e, m[2])) return line;
    const v = String(e[m[2]] == null ? '' : e[m[2]]).replace(/[\r\n]+/g, ' ').trim();
    return m[1] + m[2] + ': ' + v;
  }).join('\n');
}

/** ④ scheme 差异块（复用 diff.renderDiff 红绿词形；可展开手调）。 */
export function schemeDiffHtml(diff) {
  const d = diff || {};
  const lines = Array.isArray(d.schemeLines) ? d.schemeLines : [];
  const st = diffStats(lines);
  return '<details class="chat-scheme" open><summary class="chat-scheme-sum">' +
    '<span class="ex-chev">▶</span>' + esc(tr('scheme 变更')) + ' ' +
    chip('+' + st.add + ' / -' + st.del, 'llm') +
    '<button type="button" class="btn btn-ghost sm" data-cc-scheme-expand>' + esc(tr('展开手调')) + '</button></summary>' +
    '<div class="chat-scheme-body">' + renderDiff(lines) + '</div></details>';
}

/** ④ 确认视图：文件列表 + 当前文件 diff + scheme 差异 + 确认/返回；右侧 expand 由 dock 接管。 */
export function applyViewHtml(model, diffs, activeKey) {
  const m = model || { present: false, files: [] };
  const files = (Array.isArray(m.files) ? m.files : []).filter(Boolean);
  const key = activeKey || (files[0] && files[0].key) || '';
  const chosen = files.find((f) => f.key === key) || files[0] || null;
  const d = chosen ? ((diffs || {})[chosen.key] || null) : null;
  const rows = files.length ? files.map((f) => {
    const st = f.status === 'applied' ? chip(tr('已生效'), 'ok')
      : f.status === 'review' ? chip(tr('草稿待审'), 'warn') : chip(tr('仅留痕'), 'mute');
    return '<button type="button" class="chat-apply-file' + (chosen && f.key === chosen.key ? ' on' : '') +
      '" data-cc-apply-file="' + esc(f.key) + '"><span class="chat-apply-file-n">' + esc(trunc(f.path, 42)) + '</span>' +
      '<span class="chat-apply-file-s">' + st + (f.scheme ? chip('scheme', 'llm') : '') + '</span></button>';
  }).join('') : '<div class="small faint">' + esc(tr('本次会话没有文档修改记录——确认视图无文件可显示。')) + '</div>';
  const body = d
    ? (d.error ? '<div class="small faint">' + esc(d.error) + '</div>' : renderDiff(d.lines))
    : '<div class="small faint">' + esc(tr('这份文件没有可对比的草稿正文（草稿不可用或读取失败）。')) + '</div>';
  const scheme = chosen && chosen.scheme && d && !d.error ? schemeDiffHtml(d) : '';
  return '<div class="chat-apply" data-cc-apply-view>' +
    '<div class="chat-apply-head"><span class="h-title">' + esc(tr('确认修改')) + '</span>' +
    '<span class="chat-apply-acts">' +
    '<button type="button" class="btn btn-primary sm" data-cc-apply-ok>' + esc(tr('确认')) + '</button>' +
    '<button type="button" class="btn btn-secondary sm" data-cc-apply-back>' + esc(tr('返回')) + '</button>' +
    '</span></div>' +
    '<div class="chat-apply-cols"><div class="chat-apply-files" data-cc-apply-files>' + rows + '</div>' +
    '<div class="chat-apply-main" data-cc-apply-main>' +
    (chosen ? '<div class="chat-apply-path mono">' + esc(chosen.path) +
      '<button type="button" class="btn btn-ghost sm" data-cc-apply-expand>' + esc(tr('在右侧展开完整文档')) + '</button></div>' : '') +
    body + scheme + '</div></div></div>';
}
/* ---------- 会话文档修改清单（issue #35；纯函数零 DOM 直测） ---------- */

/** GET /v1/sessions/{sessionId}/doc-edits 载荷 → 视图模型。 */
export function normalizeDocEdits(data, sessionId) {
  const d = data && typeof data === 'object' ? data : {};
  const rows = Array.isArray(d.items) ? d.items : [];
  return {
    present: Array.isArray(d.items),
    sessionId: String(d.sessionId || sessionId || ''),
    count: Number(d.count) || 0,
    items: rows.slice(0, 20).map((r) => {
      const x = r && typeof r === 'object' ? r : {};
      const draft = x.draft && typeof x.draft === 'object' ? x.draft : null;
      return {
        ts: String(x.ts || ''), eventId: String(x.eventId || ''),
        repo: String(x.repo || ''), path: String(x.path || ''),
        action: String(x.action || ''),
        delta: String(Number(x.oldLines) || 0) + '→' + String(Number(x.newLines) || 0),
        status: String(x.status || 'untracked'),
        summary: String(x.summary || ''),
        draftPresent: !!(draft && draft.present),
        appliedAt: String(x.appliedAt || ''),
      };
    }),
  };
}

/** 清单卡渲染（用户视角：改了哪些文件 + 行数变化 + 何时 + 审批/生效状态）。 */
export function docEditsHtml(m) {
  const model = m && typeof m === 'object' ? m : { present: false, items: [] };
  const head = '<div class="card-h"><span class="h-title">' + esc(tr('文档修改')) + '</span>' +
    '<span class="h-right">' + (model.present ? chip(String(model.count || 0), 'mute') : chip(tr('面缺席'), 'warn')) + '</span></div>';
  const review = model.present ? model.items.filter((x) => x.status === 'review').length : 0;
  const banner = review
    ? '<div class="small esc" style="margin-bottom:6px">' + esc(tr('工作树有改动未回填：') + review + tr(' 份草稿待审——批准并 Apply 后才生效。')) + '</div>'
    : '';
  const body = !model.present
    ? '<div class="small faint">' + esc(tr('文档修改暂不可读（恢复后重进即现读）。')) + '</div>'
    : !model.items.length
      ? '<div class="small faint">' + esc(tr('无文档修改记录。')) + '</div>'
      : model.items.map((it) => {
        const go = it.repo ? '#/designdoc/' + encodeURIComponent(it.repo) + '/' + it.path.split('/').map(encodeURIComponent).join('/') : '';
        const name = go
          ? '<span class="lk mono" data-go="' + esc(go) + '">' + esc(trunc(it.path, 56)) + '</span>'
          : '<b class="mono">' + esc(trunc(it.path, 56)) + '</b>';
        const st = it.status === 'applied' ? chip(tr('已生效'), 'ok')
          : it.status === 'review' ? chip(tr('草稿待审'), 'warn')
            : chip(tr('仅留痕'), 'mute');
        const when = it.ts ? esc(relAge(it.ts) || it.ts.slice(0, 19).replace('T', ' ')) : '';
        const note = esc(tr('行数 ') + it.delta + (it.summary ? ' · ' + trunc(it.summary, 72) : ''));
        return '<div class="mini-row"' + (go ? ' data-go="' + esc(go) + '"' : '') + '><div class="mr-main"><div>' +
          name + ' ' + st + '</div><div class="mr-sub small">' + when + (when ? ' · ' : '') + note + '</div></div></div>';
      }).join('');
  return '<div class="card">' + head + '<div class="card-b">' + banner + body + '</div></div>';
}

/** 会话详情页右栏「文档修改」卡（数据面=GET /v1/sessions/{id}/doc-edits；读失败显式降级）。 */
export async function mountDocEdits(el, ctx, sessionId) {
  const box = el && el.querySelector ? el.querySelector('[data-doc-edits-panel]') : null;
  if (!box || !sessionId) return;
  box.hidden = false;
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  const api = typeof window !== 'undefined' && window.__CC_CONSOLE_CTX__ ? window.__CC_CONSOLE_CTX__.api : (ctx && ctx.api);
  if (!api || typeof api.request !== 'function') {
    box.innerHTML = '<div class="card">' + docEditsHtml({ present: false, count: 0, items: [] }) + '</div>';
    return;
  }
  let r;
  try { r = await api.request('v1/sessions/' + encodeURIComponent(sessionId) + '/doc-edits'); }
  catch { r = { ok: false, status: 0 }; }
  if ((typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
  if (!r || !r.ok) {
    box.innerHTML = '<div class="card">' + docEditsHtml({ present: false, count: 0, items: [] }) + '</div>';
    return;
  }
  box.innerHTML = '<div class="card">' + docEditsHtml(normalizeDocEdits(r.data, sessionId)) + '</div>' +
    '<div data-chat-m3-chain></div>' +
    '<div data-chat-rules-slot></div>' + // #450 G4：chat 查当前生效规则卡槽（普通会话=显式未注入）
    '<div data-chat-login-slot></div>' + // #450 G1：openai CLI 登录引导卡槽（无引导态=空）
    '<div data-chat-vlm-slot></div>' + // #450 G3②：VLM 页面自检入口
    '<div data-chat-satisfaction-slot></div>'; // #450 G3③：终态会话需求满足自分析
  void mountChainAnchor(box, api, sessionId, stamp);
  // #450 G4：规则记忆面——本会话现值投影（普通会话=显式未注入，不冒充「无规则」）。
  import('./chat-rules450.js').then((m) => m.mountRulesCard(box, api, stamp, sessionId)).catch(() => {});
  // #450 G1：登录引导卡（loginRequired→两条完成路；无挂起拉起投影=卡槽空）。
  import('./chat-login450.js').then((m) => m.mountLoginGuide(box, api, stamp)).catch(() => {});
  // #450 G3②③：自检入口 + 终态满足度（repo 从宿主上下文取，缺席=转 issue 按钮不渲染）。
  const cc = typeof window !== 'undefined' ? window.__CC_CONSOLE_CTX__ : null;
  const repo = String((cc && (cc.repo || cc.defaultRepo)) || (CHAT.target && CHAT.target.repo) || '').trim();
  import('./chat-exit450.js').then((m) => m.mountExit450(box, api, {
    sessionId, stamp, repo,
    terminal: CHAT.readOnly === true,
    turns: Array.isArray(CHAT.lastNodes) ? CHAT.lastNodes : [],
  })).catch(() => {});
}

/** #451 chat M3 下游链进展锚（CodeDiffReport→builtin-devops-core）——现读 /v1/events 与
 * /v1/runs，只投影已发生事实；读失败=卡槽空（不冒充结论）。与 doc-edits 同挂载点，不新增
 * 右栏槽位。hash 变化即放弃过期回执（与 mountDocEdits 同 stamp 口径）。 */
export async function mountChainAnchor(box, api, sessionId, stamp) {
  const slot = box && box.querySelector ? box.querySelector('[data-chat-m3-chain]') : null;
  if (!slot || !api || typeof api.request !== 'function') return;
  const [evRes, runRes] = await Promise.all([
    api.request('v1/events?limit=100').catch(() => ({ ok: false })),
    api.request('v1/workflows/runs?limit=100').catch(() => ({ ok: false })),
  ]);
  if ((typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
  const events = evRes && evRes.ok && evRes.data ? (evRes.data.events || evRes.data.items || []) : [];
  const runs = runRes && runRes.ok && runRes.data ? (runRes.data.runs || runRes.data.items || []) : [];
  if (!events.length && !runs.length) { slot.innerHTML = ''; return; }
  const { normalizeChainAnchor, chainAnchorHtml } = await import('./chat-m3-chain.js');
  slot.innerHTML = chainAnchorHtml(normalizeChainAnchor(events, runs, ''));
}
/** ④ 用户明确说「确认修改」→ 切确认视图（按 seq 销账，轮询不重复触发）。 */
export function detectApplyIntent(nodes) {
  for (const n of (Array.isArray(nodes) ? nodes : [])) {
    if (!n || n.kind !== 'user' || typeof n.text !== 'string') continue;
    const words = ['确认修改', tr('确认修改')];
    if (!words.some((w) => n.text.includes(w))) continue;
    const seq = Number(n.seq) || 0;
    if (seq > CHAT.applySeq) { CHAT.applySeq = seq; return true; }
  }
  return false;
}
/** ③ 编辑会话文档正文现读（宿主直接给正文优先；否则对象面/设计仓现读）。 */
export async function loadEditDoc(el, ctx, target) {
  const box = el && el.querySelector ? el.querySelector('[data-cc-docbody-box]') : null;
  if (!box || !target) return;
  const name = el.querySelector('[data-cc-docbody-name]');
  if (name) name.textContent = target.label;
  if (target.content) { box.innerHTML = editDocBodyHtml(target.content, target); return; }
  const api = (ctx && ctx.api) || null;
  if (!api) { box.innerHTML = editDocBodyHtml('', target); return; }
  const stamp = typeof location !== 'undefined' ? location.hash : '';
  try {
    const r = target.repo ? await api.designDoc(target.repo, target.path)
      : await api.object(target.kind, target.scope, target.name);
    if ((typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    const ok = r && (r.ok || r.status === 200);
    box.innerHTML = editDocBodyHtml(ok && r.data && r.data.content != null ? String(r.data.content) : '', target);
  } catch {
    box.innerHTML = editDocBodyHtml('', target);
  }
}
/* ---------- ④ 确认视图数据面 ---------- */

export function setChatView(el, view) {
  CHAT.view = view === 'apply' ? 'apply' : 'chat';
  const main = el && el.querySelector ? el.querySelector('[data-cc-main]') : null;
  const slot = el && el.querySelector ? el.querySelector('[data-cc-apply-slot]') : null;
  if (main) main.classList.toggle('w4chat-view-apply', CHAT.view === 'apply');
  if (slot) slot.hidden = CHAT.view !== 'apply';
}

export async function fileDiffOf(api, f) {
  const out = { old: '', next: '', lines: [], schemeLines: [], head: null, error: '' };
  if (!api || typeof api.designDoc !== 'function' || typeof api.draft !== 'function') {
    out.error = tr('文档暂不可读，无法显示差异。');
    return out;
  }
  try {
    const [head, draft] = await Promise.all([
      api.designDoc(f.repo, f.path),
      api.draft('DesignDoc', f.path, f.repo),
    ]);
    if (!head || (!head.ok && head.status !== 200)) {
      out.error = tr('HEAD 正文暂不可读（') + String((head && (head.error || head.status)) || tr('网络')) + tr('）。');
      return out;
    }
    if (!draft || (!draft.ok && draft.status !== 200)) {
      out.error = tr('草稿面暂不可读（') + String((draft && (draft.error || draft.status)) || tr('网络')) + tr('）。');
      return out;
    }
    out.head = head.data || null;
    out.old = head.data && head.data.content != null ? String(head.data.content) : '';
    out.next = draft.data && draft.data.content != null ? String(draft.data.content) : '';
    out.lines = diffLines(out.old, out.next);
    out.schemeLines = f.scheme ? diffLines(out.old, out.next) : [];
    return out;
  } catch (e) {
    out.error = tr('差异现读失败（') + String((e && e.message) || e) + tr('）');
    return out;
  }
}

export function paintApply(el) {
  const slot = el && el.querySelector ? el.querySelector('[data-cc-apply-slot]') : null;
  const a = CHAT.apply;
  if (!slot || !a) return;
  const diffs = {};
  Object.keys(a.diffs || {}).forEach((k) => {
    const d = a.diffs[k];
    const next = { ...d };
    if (d.schemeLines) {
      next.schemeLines = diffLines(d.old, applySchemeValues(d.next, (a.edits || {})[k] || {}));
    }
    diffs[k] = next;
  });
  slot.innerHTML = applyViewHtml(a.model, diffs, a.activeKey);
}

export async function openApplyView(el, ctx, payload) {
  setChatView(el, 'apply');
  const slot = el && el.querySelector ? el.querySelector('[data-cc-apply-slot]') : null;
  if (!slot) return;
  slot.innerHTML = '<div class="small faint">' + esc(tr('修改清单现读中…')) + '</div>';
  const api = (ctx && ctx.api) || null;
  let data = payload || null;
  if (!data && api && CHAT.sessionId) {
    try {
      const r = await api.request('v1/sessions/' + encodeURIComponent(CHAT.sessionId) + '/doc-edits');
      if (r && r.ok) data = r.data;
    } catch { /* 读失败=面缺席词形 */ }
  }
  const model = applyModelOf(data, CHAT.sessionId);
  CHAT.apply = { model, diffs: {}, activeKey: model.files[0] ? model.files[0].key : '', edits: {} };
  paintApply(el);
  const wanted = model.files.filter((f) => f.draftPresent && f.repo && f.path);
  await Promise.all(wanted.map(async (f) => {
    const d = await fileDiffOf(api, f);
    if (!CHAT.apply || el !== CHAT.el) return;
    CHAT.apply.diffs[f.key] = d;
    paintApply(el);
  }));
}

export function openSchemeModal(el) {
  const a = CHAT.apply;
  if (!a) return;
  const f = a.model.files.find((x) => x.key === a.activeKey) || a.model.files[0];
  const d = f && a.diffs[f.key];
  if (!f || !d || d.error) return;
  const edits = a.edits[f.key] || (a.edits[f.key] = {});
  const fields = schemeFieldsOf(d.next).map((x) => ({ ...x, value: edits[x.key] != null ? edits[x.key] : x.value }));
  const node = document.createElement('div');
  node.className = 'chat-scheme-form';
  node.innerHTML = (fields.length ? fields.map((x) =>
    '<label class="chat-scheme-field"><span>' + esc(x.key) + '</span>' +
    '<input class="inp" data-cc-scheme-field="' + esc(x.key) + '" value="' + esc(x.value) + '"></label>').join('')
    : '<div class="small faint">' + esc(tr('正文没有可手调的标量字段。')) + '</div>') +
    '<div class="chat-scheme-acts"><button type="button" class="btn btn-primary sm" data-cc-scheme-save>' +
    esc(tr('保存并重算差异')) + '</button></div>';
  const holder = document.createElement('div');
  htmlModal({ title: tr('手调 scheme 值'), wide: true, node, holder });
  const save = node.querySelector('[data-cc-scheme-save]');
  if (save) save.addEventListener('click', () => {
    node.querySelectorAll('[data-cc-scheme-field]').forEach((inp) => {
      edits[inp.getAttribute('data-cc-scheme-field') || ''] = inp.value;
    });
    paintApply(el);
    const modal = node.closest('.chat-modal');
    const x = modal && modal.querySelector('[data-cc-modal-x]');
    if (x) x.click();
  });
}
