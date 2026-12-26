/* doc-chat.js —— 原地对话修改面板（2026-11-28 用户裁决：对象工作台「对话修改」不要跳转，
 * 直接嵌入相应流程进行修改——R-UX-10 修改主通路的承载面；#163 扩展复用至设计文档工作台
 * 「修改文档」——锚=repo/path，写面走 /v1/design-docs/apply）。
 * 通路=chatFaces 真会话（create/send/transcript/state——同会话续跑：SESSIONS[refKey] 持锚）；
 * 闭环=首条消息自带当前全文+修改意图 → 助手回完整代码块 → 提取 → diff 预览 → 人审 Apply
 * （对象=rv 乐观锁 409=提示刷新；设计文档=baseSha 乐观锁）。docFix 契约插件侧缺席（诚实不依赖）。纯函数 node 直测。
 * #279：通路改走 core-faces「宿主优先、core 兜底」——独立部署宿主面缺席不再恒「通路未注入」
 * （病根：旧直读 window.__CC.chatFaces 恒 null，设计文档编辑页 send 永不达会话面）；失败回执
 * （notice/error / turn/error）显式展示，不再静默无限转圈。 */
import { documentProposalHtml } from './document-set.js';
import { documentSessions } from './document-sessions.js';
import { approveDesign,isApplyCommand } from './design-apply-policy.js';
import { reviewDocument } from './doc-review.js';
import { followDocChat } from './doc-chat-live.js';
import { esc, trunc } from '../core/format.js';
import { diffLines, renderDiff, hunksOf } from '../render/diff.js';
import { turnTailOf } from './chat-nodes.js';
import { htmlModal, toast } from './modal.js';
import { t as tr } from '../core/i18n.js';
import { chatFaces as resolveChatFaces } from '../core/core-faces.js';
import { applyWithDraftSupersede } from '../core/draft-apply.js';

const SESSIONS = new Map();

function legacyIntent(text, doc) {
  const anchor = doc.repo + '/' + doc.path;
  for (const prefix of [
    '请修改设计文档 ' + anchor + '（当前全文为权威源，全文如下）。修改意图：',
    'Please revise the design document ' + anchor + '(the current full text below is the authoritative source). Change intent:',
  ]) {
    const end = text.indexOf('\n\n```\n', prefix.length);
    if (text.startsWith(prefix) && end > prefix.length) return text.slice(prefix.length, end);
  }
  return text;
}

function faces() {
  /* #279：不再直读 window.__CC.chatFaces 恒 null——宿主面在场（有 send+create 即可，本面板
   * 不用 sessions 清单）先命中；缺席回落 core-faces 的 core 内置 /v1/chat/* 面。病根：独立
   * 部署（cored 自己出 /console，如 115 生产）宿主注入面缺席，旧直读恒 null → 设计文档编辑
   * 页「对话通路未注入」；而 #/chat 走 core-faces.chatFaces() 兜底能正常一问一答。同一语言。 */
  const host = (typeof window !== 'undefined' && window.__CC && window.__CC.chatFaces) || null;
  if (host && typeof host.send === 'function' && typeof host.create === 'function') return host;
  return resolveChatFaces();
}

/** 助手回复 → 最后一个 ```yaml/``` 代码块（提取失败=空串由调用方诚实形态）。 */
export function extractYamlBlock(text) {
  const s = String(text || '');
  const blocks = [...s.matchAll(/```(?:yaml|yml|json)?\s*\n([\s\S]*?)```/g)].map((m) => m[1]);
  for (let i = blocks.length - 1; i >= 0; i--) {
    const b = blocks[i].trim();
    if (/^(apiVersion|kind|metadata):/m.test(b)) return b;
    if (b.startsWith('{')) {
      try {
        const doc = JSON.parse(b);
        if (doc?.apiVersion && doc.kind && doc.metadata?.name) return b;
      } catch { /* Incomplete responses are not drafts. */ }
    }
  }
  return '';
}

/** 默认首条修改指令（当前 YAML 全文+意图——要求整块回 yaml）。纯函数。 */
export function buildEditPrompt(ref, current, intent) {
  return tr('请修改对象 ') + (ref ? ref.kind + '/' + (ref.scope || 'global') + '/' + ref.name : '') +
    tr('（当前 YAML 声明为权威源，全文如下）。修改意图：') + String(intent || '') + '\n\n' +
    '```yaml\n' + String(current || '') + '\n```\n' +
    tr('输出要求：给出修改后的完整 YAML 声明，放在一个 ```yaml 代码块里；不改无关字段；解释放代码块外。');
}

/** #163 设计文档首条修改指令（当前全文+意图——要求整块回文档）。纯函数。 */
export function buildDocEditPrompt(ref, current, intent) {
  const anchor = ref ? String(ref.scope || '') + '/' + String(ref.name || '') : '';
  return tr('请修改设计文档 ') + anchor +
    tr('（当前全文为权威源，全文如下）。修改意图：') + String(intent || '') + '\n\n' +
    '```\n' + String(current || '') + '\n```\n' +
    tr('输出要求：给出修改后的完整文档全文，放在一个代码块里；不改无关段落；解释放代码块外。');
}

/** #163 文档回复 → 最后一个非空代码块（设计文档全文，md/yaml/text 同形）。提取失败=空串诚实。纯函数。 */
export function extractDocBlock(text) {
  // Markdown can contain its own code blocks. Only a matching outer
  // fence closes the revision, including when an inner block is incomplete.
  if (/^(`{3,}|~{3,})doc-edits\b/m.test(String(text || ''))) return '';
  const blocks = String(text || '').matchAll(/^(`{3,}|~{3,})[^\n]*\n([\s\S]*?)^\1[ \t]*\r?$/gm);
  let result = '';
  for (const m of blocks) if (m[2].trim()) result = m[2].trim();
  return result;
}

/** #12 落草稿请求体（纯函数）：DesignDoc 锚 + 助手全文 → POST /v1/sessions/{id}/doc-edits
 * / POST /v1/design-docs/draft 共用载荷。draftDoc 缺席（对象 YAML 面）=null 不落。 */
export function docEditDraftBody(draftDoc, modified) {
  const d = draftDoc && typeof draftDoc === 'object' ? draftDoc : null;
  const content = String(modified == null ? '' : modified);
  if (!d || !content.trim() || !String(d.repo || '') || !String(d.path || '')) return null;
  return {
    repo: String(d.repo), path: String(d.path),
    tool: 'console:doc-chat', action: 'edit', content,
    summary: tr('对话修改草稿：') + String(d.repo) + '/' + String(d.path),
  };
}

/** 转录事件 → 面板行（纯函数）：user 气泡/assistant 文本（reasoning 折叠）/turn 尾。 */
export function transcriptRows(events) {
  const rows = [];
  (events || []).forEach((e) => {
    if (!e || !e.type) return;
    const d = e.data || {};
    if (e.type === 'user/message') {
      const msg = d.message || d;
      const source = msg.source || d.source;
      if (source?.kind && source.kind !== 'user') return;
      const text = Array.isArray(msg.content)
        ? msg.content.filter((b) => b?.type === 'text').map((b) => b.text).join('\n')
        : String(msg.text || msg.content || '');
      if (text) rows.push({ kind: 'user', seq: e.seq, text });
    } else if (e.type === 'assistant/message') {
      const msg = d.message || d;
      const blocks = Array.isArray(msg.content) ? msg.content : [];
      const reasoning = blocks.filter((b) => b.type === 'reasoning').map((b) => b.text).join('\n');
      const text = blocks.filter((b) => b.type === 'text').map((b) => b.text).join('\n');
      rows.push({ kind: 'assistant', seq: e.seq, text, reasoning, ...(d.documentSet ? {documentSet:true} : {}) });
    } else if (e.type === 'turn/end') {
      rows.push({ kind: 'tail', seq: e.seq, tail: turnTailOf(d.reason, 0) });
    } else if (e.type === 'notice/error' || e.type === 'turn/error') {
      // #279 会话级可观测：结构性失败回执（core sessionchat LLM 失败=notice/error）显式展示，
      // 不再静默无限转圈。
      rows.push({ kind: 'error', seq: e.seq, text: String(d.message || d.error || tr('agent 回复失败（原因见会话记录）')) });
    }
  });
  return rows;
}

/** 面板行 HTML（纯函数——panelHtml 与轮询重绘共用同一渲染）。 */
export function rowsHtmlOf(rows) {
  const list = rows || [];
  if (!list.length) return '';
  return list.map((r) => {
    if (r.kind === 'user') {
      return '<div class="dc-row dc-user"><div class="dc-bubble">' + esc(r.text) + '</div></div>';
    }
    if (r.kind === 'assistant') {
      const rfold = r.reasoning
        ? '<details class="chat-fold dc-fold"><summary><span class="ex-chev">▸</span>' + esc(tr('思考')) + '</summary><div class="ex-body">' + esc(r.reasoning) + '</div></details>'
        : '';
      // #187 对象工作台右栏=标准 session：超长背景文本（ContextPack 原文倾倒）折叠——
      // 气泡里只留一句摘要形态 + 可展开全文，不再整屏大段无结构文字。
      let body = r.documentSet ? documentProposalHtml(r.text) : '';
      if (r.text && !body) {
        body = r.text.length > 600
          ? '<div class="dc-text">' + esc(trunc(r.text, 180)) +
            '<details class="chat-fold dc-fold"><summary><span class="ex-chev">▸</span>' + esc(tr('背景长文（点开看全文）')) + '</summary><div class="ex-body">' + esc(r.text) + '</div></details></div>'
          : '<div class="dc-text">' + esc(r.text) + '</div>';
      }
      return '<div class="dc-row dc-assistant">' + rfold + body + '</div>';
    }
    if (r.kind === 'tail' && r.tail) {
      return '<div class="dc-row dc-tail"><span class="dc-tail-' + esc(r.tail.cls || 'ok') + '">' +
        esc(r.tail.word || '') + '</span></div>';
    }
    if (r.kind === 'error') {
      return '<div class="dc-row dc-error"><span class="dc-err-word" data-dc-error>' +
        esc(tr('回复失败：')) + esc(r.text) + '</span></div>';
    }
    return '';
  }).join('');
}

/** 空态示例意图（点击填入输入框；不是占位文案，所以写成可点 chip）。纯函数。 */
export function samplesHtml(samples) {
  const list = (Array.isArray(samples) ? samples : []).map((x) => String(x == null ? '' : x).trim()).filter(Boolean);
  if (!list.length) return '';
  return '<div class="dc-empty">' +
    '<div class="dc-empty-h">' + esc(tr('试试这样改')) + '</div>' +
    '<div class="dc-samples">' + list.map((s) =>
      '<button type="button" class="btn btn-chip sm dc-sample" data-dc-sample="' + esc(s) + '">' + esc(s) + '</button>'
    ).join('') + '</div></div>';
}

/** 转录区 HTML：有行=消息；无行=示例空态（不把白板留给用户）。纯函数。 */
export function transcriptHtml(state) {
  const s = state || {};
  return rowsHtmlOf(s.rows) || samplesHtml(s.samples);
}

/** 面板 HTML（纯函数）。 */
export function panelHtml(state) {
  const s = state || {};
  return '<div class="dc-meta">' + (s.refLine || '') + '</div>' +
    (s.sessionPicker ? '<div class="dc-sessions"><span class="small faint">' + esc(tr('本稿会话')) +
      '</span><select class="inp" data-dc-sessions aria-label="' + esc(tr('切换文档会话')) + '"></select>' +
      '<button type="button" class="btn btn-secondary sm" data-dc-new>' + esc(tr('新建会话')) + '</button></div>' : '') +
    '<div class="dc-transcript" data-dc-transcript><div class="dc-rows" data-dc-rows>' + transcriptHtml(s) + '</div>' +
    '<div class="dc-thinking" data-dc-thinking role="status" hidden>Thinking' +
    '<span aria-hidden="true"><i></i><i></i><i></i></span></div></div>' +
    (s.reviewModal ? '' : '<div data-dc-diff></div>') +
    '<div class="dc-composer">' +
    '<label class="dc-input-frame"><textarea class="inp" data-dc-text rows="2" aria-label="' + esc(tr('对话输入')) + '" placeholder="' + esc(s.placeholder || tr('修改意图（如：把 standard 模型换成 reasoning-tier）——发送后助手回修改后 YAML，对比确认即 Apply')) + '"></textarea></label>' +
    '<div class="dc-acts">' +
    '<button type="button" class="btn btn-secondary sm" data-dc-preview disabled title="' + esc(tr('还没有可对比的修改')) + '">' + esc(tr('对比并 Apply')) + '</button>' +
    '<button type="button" class="btn btn-primary sm" data-dc-send>' + esc(tr('发送')) + '</button>' +
    '<button type="button" class="btn btn-ghost sm" data-dc-stop hidden>' + esc(tr('停止')) + '</button>' +
    '<span class="small faint" data-dc-msg>' + esc(s.note || '') + '</span>' +
    '</div></div>';
}

/** openDocChat 主入口：htmlModal 宽体内嵌对话修改（同对象/同文档续跑同会话）。
 * opts={title, refKey, ref, current, ctx, designAck?, buildPrompt?, extractApply?, extractHint?, applyModified?, onApplied?}
 * ——缺省对象面（buildEditPrompt/extractYamlBlock/api.apply）；#163 设计文档面注入
 * buildDocEditPrompt/extractDocBlock/applyModified（写面 /v1/design-docs/apply，baseSha 乐观锁）。 */
export function openDocChat(opts) {
  const o = opts || {};
  const f = o.draftDoc ? resolveChatFaces('create', 'reviseDocument', 'state', 'transcript') : faces();
  // mount=指定的容器（设计文档修改详情页中栏）——复用同一对话管线，不再套 modal。
  // 轮询随容器离树自停（切屏即收），调用方无需生命周期钩子。
  const mounted = !!(o.mount && typeof o.mount.querySelector === 'function');
  const node = mounted ? o.mount : document.createElement('div');
  if (node.classList && typeof node.classList.add === 'function') node.classList.add('doc-chat');
  else node.className = (node.className ? node.className + ' ' : '') + 'doc-chat';
  let timer = null;
  let composerObserver;
  let live;
  let stopped = false;
  const lifetime = new AbortController();
  const stop = () => {
    stopped = true;
    lifetime.abort();
    if (timer != null) clearInterval(timer);
    live?.close();
    composerObserver?.disconnect();
    o.ctx?.signal?.removeEventListener('abort', stop);
  };
  o.ctx?.signal?.addEventListener('abort', stop, { once: true });
  let reviewing = false;
  let readError = '';
  const reviewModal = mounted && !!o.draftDoc;
  const key = o.refKey || '';
  const presetSession = typeof o.sessionId === 'string' ? o.sessionId.trim() : '';
  const lookup = !presetSession && o.draftDoc && typeof f?.documentSession === 'function';
  let sessionId = presetSession || (lookup ? '' : SESSIONS.get(key) || '');
  let baseSha = o.baseSha || '';
  let previousBase = baseSha;
  const ctrl = { node, stop, sessionId: () => sessionId };
  if (!f || typeof (o.draftDoc ? f.reviseDocument : f.send) !== 'function' || typeof f.create !== 'function') {
    node.innerHTML = '<div class="ob-empty">' + esc(tr('对话通路未注入（chatfaces.js 缺席且 core 内置会话面缺席）——原地对话修改不可用；可在「原文」视图手编，或经会话屏对话。')) + '</div>';
    if (!mounted) {
      const park = document.createElement('div'); // 独立归位位（不挂 body——关闭后节点离树，零裸 DOM 残留；同下行正解）
      htmlModal({ title: o.title || tr('对话修改'), wide: true, node, holder: park }).then(() => { node.hidden = true; });
    }
    return ctrl;
  }
  let sending = false;
  let pending = null;
  let restoring = lookup || !!sessionId;
  let readOnlyHistory = restoring;
  let baselineSeq = 0;
  const commands = [];
  let running = false;
  let sentSet = null;
  let current = String(o.current || '');
  let stagedSeq = 0; // #12 已落草稿的助手回复 seq（同一回复不重复落）
  const state = {
    rows: [], reviewModal, sessionPicker: lookup, refLine: o.refLine || '', note: '', placeholder: o.placeholder || '',
    samples: Array.isArray(o.samples) ? o.samples : [],
  };
  node.innerHTML = panelHtml(state);
  const ta = node.querySelector('[data-dc-text]');
  // 以 rows 为最小高度。scrollHeight 包含内边距，border-box 还需要计入边框。
  const fitInput = () => {
    ta.style.height = 'auto';
    if (ta.value && ta.clientHeight) {
      ta.style.height = (ta.scrollHeight + ta.offsetHeight - ta.clientHeight) + 'px';
    }
  };
  ta.addEventListener('input', fitInput);
  if (typeof ResizeObserver !== 'undefined') {
    let width;
    composerObserver = new ResizeObserver(([entry]) => {
      if (width === entry.contentRect.width) return;
      width = entry.contentRect.width;
      fitInput();
    });
    composerObserver.observe(ta.parentElement);
  }
  if (!mounted) {
    const park = document.createElement('div'); // 关闭后节点归位处（事件绑定随节点保真，重开零重绑）
    htmlModal({ title: o.title || tr('对话修改'), wide: true, node, holder: park }).then(stop);
  }

  // 空态示例 chip → 填入输入框（事件委托：转录区重画后 chip 仍是活的）。
  node.addEventListener('click', (ev) => {
    const t = ev && ev.target;
    const sample = t && typeof t.closest === 'function' ? t.closest('[data-dc-sample]') : null;
    if (!sample) return;
    const ta = node.querySelector('[data-dc-text]');
    if (!ta) return;
    ta.value = String(sample.getAttribute('data-dc-sample') || sample.textContent || '');
    fitInput();
    if (typeof ta.focus === 'function') ta.focus();
  });

  // A clarification has no document body. Keep the latest complete revision
  // in this session, bounded by the last save and any multi-file response.
  const latestReply = () => state.rows.findLast(row => row.kind === 'assistant' && row.text);
  const editReply = () => {
    if (!o.draftDoc) return latestReply();
    for (let i = state.rows.length - 1; i >= 0; --i) {
      const row = state.rows[i];
      if (row.seq <= baselineSeq) break;
      if (row.kind !== 'assistant') continue;
      if (row.documentSet || extractDocBlock(row.text)) return row;
    }
    return undefined;
  };
  const updatePreviewState = () => {
    const preview = node.querySelector('[data-dc-preview]');
    if (!preview) return;
    if (running || sending || reviewing || restoring || pending) { preview.disabled = true; return; }
    if (o.group?.reviewBuffer?.() !== undefined) {
      preview.disabled = false;
      preview.title = tr('查看修改预览并挑选是否 Apply');
      return;
    }
    const lastAssistant = editReply();
    if (o.group?.many() || lastAssistant?.documentSet) {
      preview.disabled = !o.group?.many() || !o.group.changed();
      preview.title = tr('查看本页关联文档的修改');
      return;
    }
    let modified = '';
    try {
      modified = lastAssistant ? String((o.extractApply || extractYamlBlock)(lastAssistant.text) || '') : '';
    } catch { modified = ''; }
    const has = !!modified && modified !== current && (!baselineSeq || lastAssistant.seq > baselineSeq);
    preview.disabled = !has;
    preview.title = has ? tr('查看修改预览并挑选是否 Apply') : tr('还没有可对比的修改');
  };

  // Reuse the DOM for unchanged messages. A poll can append a turn, slide
  // the transcript window or update a reply in place while a reader is scrolling.
  const paintRows = () => {
    const scroll = node.querySelector('[data-dc-transcript]');
    const box = node.querySelector('[data-dc-rows]');
    const rows = state.rows.slice();
    for (const command of commands) {
      const index = rows.findIndex((r) => r.seq > command.after);
      rows.splice(index < 0 ? rows.length : index, 0, command);
    }
    if (pending) rows.push(pending);
    if (!box || !rows.length) return;
    const follow = scroll.scrollHeight - scroll.clientHeight - scroll.scrollTop <= 24;
    const existing = new Map(Array.from(box.children, (el) => [el.dataset.row, el]));
    const keep = new Set();
    rows.forEach((row, i) => {
      const id = row.kind + ':' + (row.seq ?? i);
      let el = existing.get(id);
      const old = el?.dcRow;
      if (!old || old.text !== row.text || old.reasoning !== row.reasoning ||
          old.tail?.word !== row.tail?.word || old.tail?.cls !== row.tail?.cls) {
        const wrapper = document.createElement('div');
        wrapper.innerHTML = rowsHtmlOf([row]);
        const fresh = wrapper.firstElementChild;
        if (!fresh) return;
        fresh.dataset.row = id;
        fresh.dcRow = row;
        if (el) {
          for (const selector of [':scope > details', '.dc-text details']) {
            if (el.querySelector(selector)?.open) fresh.querySelector(selector)?.setAttribute('open', '');
          }
          el.replaceWith(fresh);
        }
        el = fresh;
      }
      keep.add(el);
      if (box.children[i] !== el) box.insertBefore(el, box.children[i] || null);
    });
    for (const el of existing.values()) if (!keep.has(el)) el.remove();
    if (follow && !box.querySelector('details[open]')) scroll.scrollTop = scroll.scrollHeight;
  };

  const updateActions = () => {
    node.querySelector('[data-dc-thinking]').hidden = !(running || sending || pending);
    node.querySelector('[data-dc-send]').disabled = running || sending || restoring || reviewing || !!pending;
    node.querySelector('[data-dc-stop]').hidden = !running || typeof f.stop !== 'function';
    updatePreviewState();
  };
  const receive = (events, append, active) => {
    if (stopped || !node.isConnected) return;
    const msg = node.querySelector('[data-dc-msg]');
    if (readError && msg.textContent === readError) msg.textContent = '';
    readError = '';
    running = active;
    const rows = transcriptRows(events);
    if (append) state.rows.push(...rows);
    else state.rows = rows;
    if (!append && o.draftDoc) {
      const first = state.rows.find((row) => row.kind === 'user');
      if (first) first.text = legacyIntent(first.text, o.draftDoc);
    }
    if (readOnlyHistory) {
      readOnlyHistory = restoring = false;
      // Opening an existing transcript is a read, not a new draft write.
      stagedSeq = Number(state.rows.findLast((row) => row.kind === 'assistant')?.seq) || 0;
      if (presetSession || previousBase !== baseSha) baselineSeq = stagedSeq;
    }
    if (pending && state.rows.some((row) => row.kind === 'user' && row.seq > pending.after)) pending = null;
    const batch = sentSet && rows.find(row => row.documentSet && row.seq > sentSet.after);
    if (batch) {
      try { o.group.receive(sentSet.snapshot, batch.text, sessionId); }
      catch (err) { node.querySelector('[data-dc-msg]').textContent = err.message; }
      sentSet = null;
    }
    updateActions();
    if (!append || rows.length) paintRows();
    if (!active && !reviewing && (!append || events.length)) void stageDraft().catch(() => {});
  };
  const refresh = () => {
    if (!sessionId || stopped) return;
    live ??= followDocChat(f, sessionId, receive, (err) => {
      if (stopped || !node.isConnected) return;
      if (err.status === 403 || err.status === 404) {
        SESSIONS.delete(key);
        const expired = sessionId;
        resetTranscript();
        ta.value = '';
        fitInput();
        picker?.forget(expired);
        restoring = running = false;
        updateActions();
        return;
      }
      readError = tr('转录暂不可读（') + err.message + '）';
      report(readError);
    });
    return live.refresh();
  };

  const ensureSession = async () => {
    if (sessionId) return sessionId;
    readOnlyHistory = false;
    const r = await f.create();
    if (r.status === 200 && r.data && r.data.sessionId) {
      sessionId = String(r.data.sessionId);
      if (!lookup && key) SESSIONS.set(key, sessionId);
      readOnlyHistory = false;
      picker?.track({ sessionId, baseSha, title: pending?.text?.slice(0, 40) });
      return sessionId;
    }
    throw new Error(tr('新会话失败（') + String(r.status) + tr('）'));
  };

  const send = async () => {
    const ta = node.querySelector('[data-dc-text]');
    const intent = String((ta && ta.value) || '').trim();
    const msg = node.querySelector('[data-dc-msg]');
    if (!intent) { if (msg) msg.textContent = tr('请先写修改意图'); return; }
    if (stopped || reviewing || running || sending || restoring || pending || picker?.busy()) return;
    if (o.group?.saving()) { msg.textContent = tr('正在保存，请稍后再发'); return; }
    const after = state.rows.at(-1)?.seq || 0;
    if (o.group?.many() && isApplyCommand(intent)) {
      ta.value = '';
      fitInput();
      commands.push({ kind:'user', text:intent, seq:'apply-' + commands.length, after });
      paintRows();
      await o.group.review();
      return;
    }
    // A bare confirmation after a question answers it, even with direct Apply.
    const answering = /^(确认|confirm)[。!！]?$/i.test(intent) && latestReply() !== editReply();
    if (o.draftDoc && !answering && isApplyCommand(intent) && !node.querySelector('[data-dc-preview]').disabled) {
      commands.push({ kind: 'user', text: intent, seq: 'apply-' + commands.length, after });
      ta.value = '';
      fitInput();
      paintRows();
      await showDiff(undefined, node, true);
      return;
    }
    if (o.draftDoc) node.querySelector('[data-dc-diff]')?.replaceChildren();
    if (o.group?.prepare && !o.group.many()) {
      reviewing = true;
      updateActions();
      try {
        const accepted = await o.group.prepare(intent);
        if (!accepted || stopped || !node.isConnected || ta.value.trim() !== intent) return;
      } catch (err) { msg.textContent = err.message; return; }
      finally { reviewing = false; updateActions(); }
    }
    sentSet = o.group?.many() ? {snapshot:o.group.snapshot(), after} : null;
    sending = true;
    updateActions();
    ta.value = '';
    fitInput();
    pending = { kind: 'user', text: intent, seq: 'sending', after };
    paintRows();
    msg.textContent = '';
    try {
      const sid = await ensureSession();
      if (stopped) return;
      let r;
      if (sentSet) {
        const [primary, ...related] = sentSet.snapshot;
        r = await f.reviseDocument(sid, { ...o.draftDoc, ...primary, text:intent, related });
      } else if (o.draftDoc) {
        const previous = editReply();
        const file = o.group?.primary?.();
        const content = file?.draft && file.next !== file.content ? file.next :
          (previous && !previous.documentSet && extractDocBlock(previous.text)) || current;
        r = await f.reviseDocument(sid, { ...o.draftDoc, text: intent, content, ...(baseSha ? { baseSha } : {}) });
      } else {
        const text = !state.rows.length ? (o.buildPrompt || buildEditPrompt)(o.ref, current, intent) : intent;
        r = await f.send(sid, text, 'queue');
      }
      if (r.status !== 200 && r.status !== 202) throw new Error(tr('发送失败：') + String(r.data?.error || r.status));
      if (stopped) return;
      await refresh();
    } catch (e) {
      msg.textContent = String(e?.message || e);
      if (pending) {
        if (!ta.value) ta.value = intent;
        fitInput();
        pending = null;
        node.querySelector('[data-row="user:sending"]')?.remove();
      }
    } finally {
      sending = false;
      updateActions();
    }
  };

  /** #12 助手出稿必落草稿（失败显式报错，不再静默）：
   * 通路=POST /v1/sessions/{id}/doc-edits（后端代落 Draft）→ 人审 Apply 走 fromDraft。
   * 会话面缺席/旧后端（404/405/503）回退 POST /v1/design-docs/draft；两路都失败=toast+行内报错。 */
  let staging;
  const stageDraft = (manual, panel = node) => {
    if (staging && manual === undefined) return staging.then((result) => result === 'error' ? result : stageDraft());
    const job = saveDraft(manual, panel);
    if (manual !== undefined) return job;
    staging = job.finally(() => { staging = null; });
    return staging;
  };
  const saveDraft = async (manual, panel) => {
    const draftDoc = o.draftDoc && typeof o.draftDoc === 'object' ? o.draftDoc : null;
    if (!draftDoc) return 'absent';
    const lastAssistant = editReply();
    let modified = manual;
    if (manual === undefined) {
      if (o.group?.many() || lastAssistant?.documentSet || !lastAssistant || (Number(lastAssistant.seq) || 0) <= stagedSeq) return 'skip';
      try { modified = String((o.extractApply || extractYamlBlock)(lastAssistant.text) || ''); } catch { modified = ''; }
    }
    if (!modified || modified === current) return 'skip';
    const body = docEditDraftBody(draftDoc, modified);
    if (!body) return 'skip';
    const api = (o.ctx && o.ctx.api) || null;
    if (!api || typeof api.request !== 'function') return 'absent';
    const msg = panel.querySelector('[data-dc-msg]');
    const sid = manual === undefined ? sessionId : '';
    const draft = o.group?.primary?.().draft;
    if (draft && manual !== undefined) {
      await draft.review(modified);
      return 'ok';
    }
    if (draft) {
      if (draft.pending()) {
        if (msg) msg.textContent = tr('当前文档另有修改，请先核对草稿');
        return 'error';
      }
      Object.assign(body, draft.fence());
    }
    if (!sid) body.summary = tr('手动修改') + ' · ' + body.repo + '/' + body.path;
    let r = null;
    if (sid) {
      try { r = await api.request('v1/sessions/' + encodeURIComponent(sid) + '/doc-edits', { method: 'POST', body }); }
      catch { r = { ok: false, status: 0 }; }
    }
    if (!r || !r.ok) {
      const status = r ? Number(r.status) || 0 : 0;
      if (sid && ![404, 405, 503].includes(status)) {
        if (manual === undefined) stagedSeq = Number(lastAssistant.seq) || 0; // 同回复不无限重试
        const word = tr('落草稿失败：') + String((r && r.error) || status || tr('网络')) ;
        if (msg) msg.textContent = word;
        toast(word, 'error');
        return 'error';
      }
      // 会话通路缺席/旧后端 → 直落设计文档草稿闸（同一 Draft 面）。
      try {
        r = await api.request('v1/design-docs/draft', { method: 'POST', body: {
          repo: body.repo, path: body.path, content: body.content,
          fieldManager: sid ? 'console:doc-chat' : 'console:editor', sessionId: sid, reasonRef: 'doc-chat:' + body.repo + '/' + body.path,
          summary: body.summary, ...(draft ? {expectedUpdatedAt: body.expectedUpdatedAt, baseSha:body.baseSha} : {}),
        } });
      } catch { r = { ok: false, status: 0 }; }
    }
    if (!r || !r.ok) {
      if (manual === undefined) stagedSeq = Number(lastAssistant.seq) || 0;
      const word = tr('落草稿失败：') + String((r && r.error) || (r && r.status) || tr('网络'));
      if (msg) msg.textContent = word;
      toast(word, 'error');
      return 'error';
    }
    if (manual === undefined) stagedSeq = Number(lastAssistant.seq) || 0;
    if (draft) o.group.staged(modified, r.data?.updatedAt);
    if (msg) msg.textContent = tr('草稿已保存——「对比并 Apply」走草稿审。');
    return 'ok';
  };

  const showDiff = (manual, panel = node, command = false) => {
    if (sending || running || reviewing || stopped || pending) return;
    if (o.group?.many()) return o.group.review();
    manual ??= o.group?.reviewBuffer?.();
    const lastAssistant = editReply();
    if (manual === undefined && lastAssistant?.documentSet) return;
    let modified = '';
    try { modified = (o.extractApply || extractYamlBlock)(lastAssistant ? lastAssistant.text : '') || ''; } catch { modified = ''; }
    if (typeof manual === 'string') modified = manual;
    const diffBox = reviewModal ? null : panel.querySelector('[data-dc-diff]');
    const msg = panel.querySelector('[data-dc-msg]');
    if (!modified) {
      const defaultHint = o.extractApply
        ? tr('最近回复未含可提取的完整代码块——请让助手给出修改后的完整全文。')
        : tr('最近回复未含 ```yaml 代码块——请让助手给出修改后的完整 YAML 声明。');
      msg.textContent = o.extractHint || defaultHint;
      return;
    }
    // #12 诚实计数：提取/对比异常=0 处且 Apply 禁用，不得把 undefined 漏进界面。
    let lines = [];
    try { lines = diffLines(current, modified); } catch { /* keep Apply disabled */ }
    const hunks = hunksOf(lines) || 0;
    const applyDisabled = hunks === 0;
    const apply = async () => {
      if (reviewing || stopped || running || sending) return;
      reviewing = true;
      updateActions();
      try {
        const sid = typeof manual === 'string' ? '' : sessionId;
        let confirmation = {};
        if (o.draftDoc) {
          const path = o.draftDoc.repo + '/' + o.draftDoc.path;
          const st = sid && f.state ? await f.state(sid).catch(() => null) : null;
          if (stopped || !node.isConnected) return;
          const review = reviewModal && !command
            ? () => reviewDocument({ path, lines, hunks, signal: lifetime.signal }) : undefined;
          confirmation = await approveDesign(o.ctx, [{ path, old: current, next: modified }], st?.data?.policy, review);
          if (!confirmation || stopped || !node.isConnected) return;
        }
        if (applyDisabled) return;
        // #12 设计文档面：apply 前确保草稿已落（doc-edits 通路）——fromDraft apply 以草稿缓存为准。
        if (typeof manual === 'string') {
          if (staging) await staging;
          if (await stageDraft(modified, panel) !== 'ok') return;
        } else {
          const staged = await stageDraft();
          if (staged === 'error') return;
          if (o.group?.primary?.().draft) await o.group.primary().draft.review(modified);
        }
        if (msg) msg.textContent = tr('正在 Apply…');
        // 缺省对象面走 api.apply（rv 乐观锁）；#163 设计文档面注入 applyModified（baseSha 乐观锁，
        // 写面 /v1/design-docs/apply——SystemChannel 由后端 apply 管线必发）。两屏同一 diff→人审→Apply 语言。
        let r;
        if (typeof o.applyModified === 'function') {
          if (stopped || o.ctx?.signal?.aborted || !node.isConnected) return;
          r = await o.applyModified(modified, { ...confirmation, sessionId: sid });
        } else {
          const face = await o.ctx.api.object(o.ref.kind, o.ref.scope, o.ref.name);
          const rv = (face.ok && face.data && face.data.resourceVersion != null) ? Number(face.data.resourceVersion) : (o.ref.rv || 0);
          // 对话改稿=同源多稿动线：落草稿(anchor=对象键)→作废同 anchor 其他未终态草稿→fromDraft
          // apply；旧后端草稿写面缺席时函数内部回退直写（语义不劣化，见 draft-apply.js）。
          r = await applyWithDraftSupersede(o.ctx, o.ref, modified, {
            rv,
            fieldManager: 'console:doc-chat',
            reasonRef: 'doc-chat:' + o.ref.name,
            summary: tr('对话修改草稿：') + o.ref.kind + '/' + (o.ref.scope || 'global') + '/' + o.ref.name,
            designAck: !!o.designAck, // #316：design 先行确认词（调用方按闸 kind 传入；缺省 false 形态不变）
          });
        }
        if (r && r.ok) {
          baselineSeq = state.rows.at(-1)?.seq || 0;
          if (r.data?.sha) baseSha = r.data.sha;
          current = modified;
          if (diffBox) diffBox.innerHTML = '';
          updatePreviewState();
          const ver = (r.data && r.data.rv != null) ? 'rv=' + String(r.data.rv)
            : ((r.data && r.data.sha != null) ? 'sha=' + String(r.data.sha).slice(0, 8) : '?');
          if (msg) msg.textContent = tr('已 Apply（') + ver + tr('）');
          toast(tr('对话修改已 Apply'), 'accent');
          // #163 设计文档续跑：回执 sha 交给 onApplied 换锁基准，同面板再 Apply 不拿旧 baseSha 撞 409。
          if (typeof o.onApplied === 'function') o.onApplied(modified, (r.data && r.data.sha != null) ? String(r.data.sha) : '');
        } else {
          if (msg) msg.textContent = tr('Apply 失败：') + String((r && r.error) || (r && r.status) || tr('网络')) + (String(r && r.status) === '409' ? tr('（版本已变——重试将取新版本）') : '');
          toast(tr('Apply 失败（') + String((r && r.error) || (r && r.status)) + '）', 'error');
        }
      } catch (e) { msg.textContent = String(e.message || e); }
      finally { reviewing = false; updateActions(); }
    };

    // DesignDoc is mounted in the page. Workflow/object chats already live in
    // a modal and must not open a second Bootstrap modal over the first one.
    if (!diffBox) return apply();
    diffBox.innerHTML = '<div class="card mt-25"><div class="card-h"><span class="h-title">' +
      esc(tr('修改预览（') + hunks + tr(' 处变更）')) + '</span><span class="h-right">' +
      '<button type="button" class="btn btn-primary sm" data-dc-apply' + (applyDisabled ? ' disabled title="' + esc(tr('差异为空——无变更可应用')) + '"' : '') + '>' + esc(tr('批准（Apply）')) + '</button> ' +
      '<button type="button" class="btn btn-secondary sm" data-dc-dismiss>' + esc(tr('放弃')) + '</button>' +
      '</span></div><div class="card-b kx-max-height-300px kx-overflow-auto">' + (applyDisabled ? '' : renderDiff(lines)) + '</div></div>';
    diffBox.querySelector('[data-dc-dismiss]').addEventListener('click', () => { diffBox.innerHTML = ''; });
    diffBox.querySelector('[data-dc-apply]').addEventListener('click', async (event) => {
      const button = event.currentTarget;
      button.disabled = true;
      try { await apply(); } finally { button.disabled = false; }
    });
  };

  node.querySelector('[data-dc-send]').addEventListener('click', send);
  node.querySelector('[data-dc-stop]').addEventListener('click', async () => {
    if (sessionId && f && typeof f.stop === 'function') await f.stop(sessionId);
  });
  // 回车发送（Shift+Enter 换行）
  node.querySelector('[data-dc-text]').addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' && !ev.shiftKey && !ev.isComposing && ev.keyCode !== 229) { ev.preventDefault(); send(); }
  });
  ctrl.busy = () => reviewing || running || sending || restoring || !!pending || !!picker?.busy();
  ctrl.updatePreview = updatePreviewState;
  ctrl.updateBase = (text, sha) => {
    baselineSeq = state.rows.at(-1)?.seq || 0;
    current = text;
    baseSha = sha;
    updatePreviewState();
  };
  ctrl.previewManual = (text, panel) => {
    if (running || sending || !text.trim()) {
      panel.querySelector('[data-dc-msg]').textContent = tr(running || sending ? '请等待当前回复结束' : '文档正文不能为空');
      return;
    }
    panel.querySelector('[data-dc-msg]').textContent = '';
    showDiff(text, panel);
  };
  updateActions();
  node.querySelector('[data-dc-preview]').addEventListener('click', () => showDiff());

  timer = setInterval(() => {
    if (!node.isConnected) { stop(); return; } // 已切屏=停轮询（中栏 DOM 由新屏接管）
    if (!sessionId || picker?.busy()) return;
    live?.poll();
  }, 1800);
  const composer = node.querySelector('[data-dc-text]');
  const drafts = new Map();
  const report = text => { node.querySelector('[data-dc-msg]').textContent = text; };
  function resetTranscript() {
    live?.close();
    live = null;
    readError = '';
    sessionId = '';
    baselineSeq = stagedSeq = 0;
    sentSet = pending = null;
    state.rows = [];
    commands.length = 0;
    node.querySelector('[data-dc-diff]')?.replaceChildren();
    node.querySelector('[data-dc-rows]').innerHTML = transcriptHtml(state);
    updatePreviewState();
    report('');
  }
  const picker = lookup ? documentSessions({
    root: node, doc: o.draftDoc, faces: f, current: () => sessionId, base: () => baseSha, report,
    canSwitch: () => {
      if (reviewing || running || sending || restoring || pending || staging || o.group?.saving() || node.querySelector('[data-dc-apply]:disabled')) {
        report(tr('请等待当前操作结束'));
        return false;
      }
      if (o.group?.changed()) {
        report(tr('请先保存原文件或关联文档的修改，再切换会话'));
        return false;
      }
      return true;
    },
    change: async (row) => {
      const prev = sessionId;
      if (prev) drafts.set(prev, composer.value);
      resetTranscript();
      sessionId = row.sessionId;
      if (prev) composer.value = drafts.get(sessionId) || '';
      fitInput();
      previousBase = row.baseSha || '';
      readOnlyHistory = restoring = true;
      updateActions();
      try { await refresh(); }
      finally { restoring = false; updateActions(); }
    },
  }) : null;
  if (picker) {
    picker.restore().finally(() => {
      if (!sessionId) readOnlyHistory = false;
      restoring = false;
      updateActions();
    });
  } else if (sessionId) void refresh();
  return ctrl;
}
