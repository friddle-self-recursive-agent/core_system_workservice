/* doc-chat.js —— 原地对话修改面板（2026-11-28 用户裁决：对象工作台「对话修改」不要跳转，
 * 直接嵌入相应流程进行修改——R-UX-10 修改主通路的承载面；#163 扩展复用至设计文档工作台
 * 「修改文档」——锚=repo/path，写面走 /v1/design-docs/apply）。
 * 通路=chatFaces 真会话（create/send/transcript/state——同会话续跑：SESSIONS[refKey] 持锚）；
 * 闭环=首条消息自带当前全文+修改意图 → 助手回完整代码块 → 提取 → diff 预览 → 人审 Apply
 * （对象=rv 乐观锁 409=提示刷新；设计文档=baseSha 乐观锁）。docFix 契约插件侧缺席（诚实不依赖）。纯函数 node 直测。
 * #279：通路改走 core-faces「宿主优先、core 兜底」——独立部署宿主面缺席不再恒「通路未注入」
 * （病根：旧直读 window.__CC.chatFaces 恒 null，设计文档编辑页 send 永不达会话面）；失败回执
 * （notice/error / turn/error）显式展示，不再静默无限转圈。 */
import { approveDesign,isApplyCommand } from './design-apply-policy.js';
import { esc, trunc, relAge } from '../core/format.js';
import { chip } from '../render/chips.js';
import { diffLines, renderDiff, hunksOf } from '../render/diff.js';
import { turnTailOf } from './chat-nodes.js';
import { htmlModal, toast } from './modal.js';
import { t as tr } from '../core/i18n.js';
import { chatFaces as resolveChatFaces } from '../core/core-faces.js';
import { applyWithDraftSupersede } from '../core/draft-apply.js';

/* 会话锚（内存态——同对象重开面板=同会话续跑；刷新页面重开=新会话，账在会话屏仍可查）。 */
const SESSIONS = new Map();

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
  const blocks = [...String(text || '').matchAll(/```[^\n]*\n([\s\S]*?)```/g)].map((m) => m[1].trim());
  for (let i = blocks.length - 1; i >= 0; i--) if (blocks[i]) return blocks[i];
  return '';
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
    if (e.type === 'user/message' && d.source && d.source.kind === 'user') {
      const text = (d.content || []).filter((b) => b && b.type === 'text').map((b) => b.text).join('\n');
      rows.push({ kind: 'user', seq: e.seq, text });
    } else if (e.type === 'assistant/message') {
      const msg = d.message || d;
      const blocks = Array.isArray(msg.content) ? msg.content : [];
      const reasoning = blocks.filter((b) => b.type === 'reasoning').map((b) => b.text).join('\n');
      const text = blocks.filter((b) => b.type === 'text').map((b) => b.text).join('\n');
      rows.push({ kind: 'assistant', seq: e.seq, text, reasoning });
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
      let body = '';
      if (r.text) {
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
    '<div class="dc-transcript" data-dc-transcript>' + transcriptHtml(s) + '</div>' +
    (s.manualDoc != null ? '<details class="p-2"><summary>' + esc(tr('手动修订文档')) +
      '</summary><textarea class="inp mono w-100" data-dc-source rows="10" spellcheck="false" aria-label="' +
      esc(tr('设计文档全文')) + '">' + esc(s.manualDoc) + '</textarea>' +
      '<button type="button" class="btn btn-secondary sm" data-dc-compare-source>' +
      esc(tr('预览手动修改')) + '</button></details>' : '') +
    '<div data-dc-diff></div>' +
    '<div class="dc-composer">' +
    '<textarea class="inp" data-dc-text rows="2" placeholder="' + esc(s.placeholder || tr('修改意图（如：把 standard 模型换成 reasoning-tier）——发送后助手回修改后 YAML，对比确认即 Apply')) + '"></textarea>' +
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
  const f = faces();
  // mount=指定的容器（设计文档修改详情页中栏）——复用同一对话管线，不再套 modal。
  // 轮询随容器离树自停（切屏即收），调用方无需生命周期钩子。
  const mounted = !!(o.mount && typeof o.mount.querySelector === 'function');
  const node = mounted ? o.mount : document.createElement('div');
  if (node.classList && typeof node.classList.add === 'function') node.classList.add('doc-chat');
  else node.className = (node.className ? node.className + ' ' : '') + 'doc-chat';
  let timer = null;
  const stop = () => { if (timer != null) clearInterval(timer); };
  const ctrl = { node, stop, sessionId: () => sessionId };
  if (!f || typeof f.send !== 'function' || typeof f.create !== 'function') {
    node.innerHTML = '<div class="ob-empty">' + esc(tr('对话通路未注入（chatfaces.js 缺席且 core 内置会话面缺席）——原地对话修改不可用；可在「原文」视图手编，或经会话屏对话。')) + '</div>';
    if (!mounted) {
      const park = document.createElement('div'); // 独立归位位（不挂 body——关闭后节点离树，零裸 DOM 残留；同下行正解）
      htmlModal({ title: o.title || tr('对话修改'), wide: true, node, holder: park }).then(() => { node.hidden = true; });
    }
    return ctrl;
  }
  let sessionId = SESSIONS.get(o.refKey || '') || '';
  let running = false;
  let current = String(o.current || '');
  let stagedSeq = 0; // #12 已落草稿的助手回复 seq（同一回复不重复落）
  const state = {
    manualDoc: o.draftDoc && o.applyModified ? current : null,
    rows: [], refLine: o.refLine || '', note: '', placeholder: o.placeholder || '',
    samples: Array.isArray(o.samples) ? o.samples : [],
  };
  node.innerHTML = panelHtml(state);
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
    if (typeof ta.focus === 'function') ta.focus();
  });

  /** 对比按钮状态：最近助手回复里提得出「与当前不同」的全文才可点（无 diff=disabled）。 */
  const updatePreviewState = () => {
    const preview = node.querySelector('[data-dc-preview]');
    if (!preview) return;
    const lastAssistant = [...state.rows].reverse().find((r) => r.kind === 'assistant' && r.text);
    let modified = '';
    try {
      modified = lastAssistant ? String((o.extractApply || extractYamlBlock)(lastAssistant.text) || '') : '';
    } catch { modified = ''; }
    const has = !!modified && modified !== current;
    preview.disabled = !has;
    preview.title = has ? tr('查看修改预览并挑选是否 Apply') : tr('还没有可对比的修改');
  };

  const paintRows = () => {
    const box = node.querySelector('[data-dc-transcript]');
    if (box) box.innerHTML = transcriptHtml(state);
    box && (box.scrollTop = box.scrollHeight);
    updatePreviewState();
  };

  const refresh = async () => {
    if (!sessionId) return;
    const r = await f.transcript(sessionId, 40);
    if (r.status !== 200 || !Array.isArray(r.data && r.data.events)) return;
    state.rows = transcriptRows(r.data.events);
    paintRows();
    const st = await f.state(sessionId);
    running = !!(st.status === 200 && st.data && st.data.running === true);
    const send = node.querySelector('[data-dc-send]');
    const stop = node.querySelector('[data-dc-stop]');
    if (send) send.disabled = running;
    if (stop) stop.hidden = !running;
    updatePreviewState();
    void stageDraft().catch(() => {}); // #12 新助手全文 → 自动落草稿（失败显式报错）
  };

  const ensureSession = async () => {
    if (sessionId) return sessionId;
    const r = await f.create();
    if (r.status === 200 && r.data && r.data.sessionId) {
      sessionId = String(r.data.sessionId);
      SESSIONS.set(o.refKey || '', sessionId);
      return sessionId;
    }
    throw new Error(tr('新会话失败（') + String(r.status) + tr('）'));
  };

  const send = async () => {
    const ta = node.querySelector('[data-dc-text]');
    const intent = String((ta && ta.value) || '').trim();
    const msg = node.querySelector('[data-dc-msg]');
    if (!intent) { if (msg) msg.textContent = tr('请先写修改意图'); return; }
    if (running) { if (msg) msg.textContent = tr('上一轮仍在运行——可点停止'); return; }
    try {
      if(o.draftDoc && isApplyCommand(intent) && !node.querySelector('[data-dc-preview]').disabled){
        ta.value='';showDiff();node.querySelector('[data-dc-apply]:not(:disabled)')?.click();return;
      }
      const sid = await ensureSession();
      const first = !state.rows.length;
      const text = first ? (o.buildPrompt || buildEditPrompt)(o.ref, current, intent) : intent;
      const r = await f.send(sid, text, 'queue');
      if (r.status !== 200) { if (msg) msg.textContent = tr('发送失败：') + String((r.data && r.data.error) || r.status); return; }
      if (ta) ta.value = '';
      await refresh();
    } catch (e) { if (msg) msg.textContent = String((e && e.message) || e); }
  };

  /** #12 助手出稿必落草稿（失败显式报错，不再静默）：
   * 通路=POST /v1/sessions/{id}/doc-edits（后端代落 Draft）→ 人审 Apply 走 fromDraft。
   * 会话面缺席/旧后端（404/405/503）回退 POST /v1/design-docs/draft；两路都失败=toast+行内报错。 */
  const stageDraft = async (manual) => {
    const draftDoc = o.draftDoc && typeof o.draftDoc === 'object' ? o.draftDoc : null;
    if (!draftDoc) return 'absent';
    const lastAssistant = [...state.rows].reverse().find((r) => r.kind === 'assistant' && r.text);
    let modified = manual;
    if (manual === undefined) {
      if (!lastAssistant || (Number(lastAssistant.seq) || 0) <= stagedSeq) return 'skip';
      try { modified = String((o.extractApply || extractYamlBlock)(lastAssistant.text) || ''); } catch { modified = ''; }
    }
    if (!modified || modified === current) return 'skip';
    const body = docEditDraftBody(draftDoc, modified);
    if (!body) return 'skip';
    const api = (o.ctx && o.ctx.api) || null;
    if (!api || typeof api.request !== 'function') return 'absent';
    const msg = node.querySelector('[data-dc-msg]');
    let r = null;
    if (sessionId) {
      try { r = await api.request('v1/sessions/' + encodeURIComponent(sessionId) + '/doc-edits', { method: 'POST', body }); }
      catch { r = { ok: false, status: 0 }; }
    }
    if (!r || !r.ok) {
      const status = r ? Number(r.status) || 0 : 0;
      if (sessionId && ![404, 405, 503].includes(status)) {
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
          fieldManager: 'console:doc-chat', sessionId, reasonRef: 'doc-chat:' + body.repo + '/' + body.path,
          summary: body.summary,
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
    if (msg) msg.textContent = tr('草稿已保存——「对比并 Apply」走草稿审。');
    return 'ok';
  };

  const showDiff = (manual) => {
    const lastAssistant = [...state.rows].reverse().find((r) => r.kind === 'assistant' && r.text);
    let modified = '';
    try { modified = (o.extractApply || extractYamlBlock)(lastAssistant ? lastAssistant.text : '') || ''; } catch { modified = ''; }
    if (typeof manual === 'string') modified = manual;
    const diffBox = node.querySelector('[data-dc-diff]');
    if (!modified) {
      const defaultHint = o.extractApply
        ? tr('最近回复未含可提取的完整代码块——请让助手给出修改后的完整全文。')
        : tr('最近回复未含 ```yaml 代码块——请让助手给出修改后的完整 YAML 声明。');
      diffBox.innerHTML = '<div class="small faint mt-2">' + esc(o.extractHint || defaultHint) + '</div>';
      return;
    }
    // #12 诚实计数：提取/对比异常=0 处且 Apply 禁用，不得把 undefined 漏进界面。
    let hunks = 0;
    try { hunks = hunksOf(diffLines(current, modified)) || 0; } catch { hunks = 0; }
    const applyDisabled = hunks === 0;
    diffBox.innerHTML = '<div class="card mt-25"><div class="card-h"><span class="h-title">' +
      esc(tr('修改预览（') + hunks + tr(' 处变更）')) + '</span><span class="h-right">' +
      '<button type="button" class="btn btn-primary sm" data-dc-apply' + (applyDisabled ? ' disabled title="' + esc(tr('差异为空——无变更可应用')) + '"' : '') + '>' + esc(tr('批准（Apply）')) + '</button> ' +
      '<button type="button" class="btn btn-secondary sm" data-dc-dismiss>' + esc(tr('放弃')) + '</button>' +
      '</span></div><div class="card-b kx-max-height-300px kx-overflow-auto">' + (applyDisabled ? '' : renderDiff(diffLines(current, modified))) + '</div></div>';
    diffBox.querySelector('[data-dc-dismiss]').addEventListener('click', () => { diffBox.innerHTML = ''; });
    diffBox.querySelector('[data-dc-apply]').addEventListener('click', async (event) => {
      const button=event.currentTarget;
      button.disabled=true;
      const msg = node.querySelector('[data-dc-msg]');
      if (msg) msg.textContent = tr('正在 Apply…');
      try {
        // #12 设计文档面：apply 前确保草稿已落（doc-edits 通路）——fromDraft apply 以草稿缓存为准。
        if (typeof manual === 'string') {
          if (await stageDraft(modified) !== 'ok') return;
        } else {
          const staged = await stageDraft();
          if (staged === 'error') return;
        }
        // 缺省对象面走 api.apply（rv 乐观锁）；#163 设计文档面注入 applyModified（baseSha 乐观锁，
        // 写面 /v1/design-docs/apply——DocApplied 由后端 apply 管线必发）。两屏同一 diff→人审→Apply 语言。
        let r;
        if (typeof o.applyModified === 'function') {
          const state = o.draftDoc && sessionId && f?.state ? await f.state(sessionId).catch(()=>null) : null;
          const confirmation=o.draftDoc?await approveDesign(o.ctx,[{path:o.draftDoc.repo+'/'+o.draftDoc.path,old:current,next:modified}],state?.data?.policy):{};
          if(!confirmation){if(msg)msg.textContent=tr('草稿已保留');return;}
          r = await o.applyModified(modified,{...confirmation,sessionId});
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
          const source = node.querySelector('[data-dc-source]');
          if (source && (source.value === current || source.value === modified)) source.value = modified;
          current = modified;
          diffBox.innerHTML = '';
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
      } catch (e) { if (msg) msg.textContent = String((e && e.message) || e); } finally {button.disabled=false;}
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
  const source = node.querySelector('[data-dc-source]');
  if (source) {
    source.addEventListener('input', () => { node.querySelector('[data-dc-diff]').innerHTML = ''; });
    node.querySelector('[data-dc-compare-source]').addEventListener('click', () => {
      if (running || !source.value.trim()) {
        node.querySelector('[data-dc-msg]').textContent = tr(running ? '请等待当前回复结束' : '文档正文不能为空');
        return;
      }
      showDiff(source.value);
    });
  }
  node.querySelector('[data-dc-preview]').addEventListener('click', () => showDiff());

  timer = setInterval(() => {
    if (!node.isConnected) { stop(); return; } // 已切屏=停轮询（中栏 DOM 由新屏接管）
    refresh().catch(() => {});
  }, 1800);
  refresh().catch(() => {});
  return ctrl;
}
