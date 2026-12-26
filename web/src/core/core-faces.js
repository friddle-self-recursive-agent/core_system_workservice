/* core-faces.js —— 会话通路的「宿主优先、core 兜底」适配器（issue #236）。
 *
 * 背景：会话屏与首页对话框都读 window.__CC.chatFaces（dsh agent runtime 注入）。
 * 独立部署（cored 自己出 /console）时该面缺席——首页发不出去、#/chat 永远空列表。
 * core 侧新增 /v1/chat/*（internal/sessionchat），本文件把同一套方法名映射过去，
 * 展示代码零改动：faces.sessions/create/send/transcript/state 形态与返回 {status,data} 一致。
 *
 * 诚实口径：core 面缺席（老部署 404）时照旧返回 status=404，由既有降级形态显示
 * 「会话暂不可读（404）」，不假装可用。 */

import { watchTranscript } from './session-changes.js';
import { listQuery } from './paged-list.js';

/** 同源请求（console 与 cored 同源；宿主场景由 __CC.chatFaces 先命中，不会走这里）。 */
export async function request(path, method = 'GET', body, signal) {
  try {
    const form = typeof FormData !== 'undefined' && body instanceof FormData;
    const res = await fetch(path, {
      method,
      headers: body !== undefined && !form ? { 'Content-Type': 'application/json' } : undefined,
      body: form ? body : (body !== undefined ? JSON.stringify(body) : undefined),
      credentials: 'same-origin',
      signal,
    });
    let data = null;
    try { data = await res.json(); } catch { data = null; }
    return { status: res.status, data: data || {} };
  } catch (e) {
    return { status: 0, data: { error: String((e && e.message) || e) } };
  }
}

const enc = encodeURIComponent;

function suggestDocument(sid, text) {
  return request('/v1/chat/sessions/' + enc(String(sid || '')) + '/document-suggestions', 'POST', { text: String(text || '') });
}

/* ── #289 文档页「AI 修文档」通道（docFix）core 兜底 ──
 * 病根（2026-12-06 实测 token 会话 #/doc/VerifyReport/...）：docFix 契约只有宿主注入形态
 * （window.__CC.chatFaces.docFix），core 侧 /v1/chat/* 面缺席该方法——「请求 AI 建议」
 * 恒灰置，「AI 通道未注入」。修法：coreFaces 补 docFix（create→send→轮询 transcript 取
 * 助手回复全文），与宿主形态同签名（intent, ref) => Promise<string>）；写面被拒（403/405
 * 只读会话）=显式错误形态抛出，不装可用。 */

/** docFix 提示词（纯函数，node 直测）：修改意图+对象锚+正文基线——要求只回全文建议。 */
export function docFixPromptOf(intent, ref) {
  const r = ref && typeof ref === 'object' ? ref : {};
  const anchor = [r.kind, r.scope || 'global', r.name].filter(Boolean).join('/');
  return '你是文档修订助手。对象=' + anchor + '。修改意图=' + String(intent || '') +
    '\n这是纯聊天中的文档建议，仅提供文本建议。请只输出修订后的全文（不要解释、不要 diff、不要代码围栏包裹）。\n当前正文基线：\n' +
    String(r.base || '');
}

/** 转录 → 最后一条助手文本（纯函数，node 直测）：events[] 里取末条 assistant/text 形态；
 * 结构不认识=空串。 */
export function docFixTextOf(data) {
  const evs = (data && Array.isArray(data.events)) ? data.events : [];
  for (let i = evs.length - 1; i >= 0; i--) {
    const e = evs[i] || {};
    const src = e.source?.kind || e.role;
    // Core emits named events with a payload. Accept older flattened assistant replies as well.
    if (e.type !== 'assistant/message' && !/^(assistant|agent)$/i.test(String(src || ''))) continue;
    const content = e.data?.content || e.data?.message?.content || e.content;
    if (!Array.isArray(content)) continue;
    const text = content.filter((c) => c && (!c.type || c.type === 'text'))
      .map((c) => typeof c.text === 'string' ? c.text : '').join('').trim();
    if (text) return text;
  }
  return '';
}

/** docFix 写面拒绝 → 错误形态（403/405 只读会话同 #283 口径——不裸 405）。 */
export function docFixDeniedError(status) {
  const s = Number(status) || 0;
  if (s === 403) return new Error('AI 修文档被拒（403）——只读会话无写权，请登录后使用');
  if (s === 405) return new Error('AI 修文档通路未开启（405）——会话写面关断（只读），请登录或使用读写凭据');
  return new Error('AI 修文档通路异常（' + (s || '网络') + '）');
}

/** core 侧内置会话面（/v1/chat/*）。方法名与 dsh chatFaces 同名同形。 */
export function coreFaces() {
  return {
    sessions: () => request('/v1/chat/sessions'),
    sessionsPage: (filters, signal) => request(listQuery('/v1/chat/sessions', filters), 'GET', undefined, signal),
    /* 可选体 {agent, scope}：devops 工作台首页用它做「scheme 调用」（服务端按 Agent 声明注入知识内核）。 */
    create: (extra) => request('/v1/chat/sessions', 'POST', extra && typeof extra === 'object' ? extra : {}),
    send: (sid, text) => request('/v1/chat/sessions/' + enc(String(sid || '')) + '/messages', 'POST', { text: String(text || '') }),
    sendInteractive: (sid, text, options) => request('/v1/chat/sessions/' + enc(String(sid || '')) + '/messages?async=1', 'POST', { ...options, text: String(text || '') }),
    stop: (sid) => request('/v1/chat/sessions/' + enc(String(sid || '')) + '/stop', 'POST', {}),
    switchMode: (sid, mode, reason, doc) => request('/v1/chat/sessions/' + enc(String(sid || '')) + '/mode', 'POST', { mode: String(mode || ''), reason: String(reason || ''), ...(doc?.ref ? { ref: String(doc.ref) } : {}) }),
    suggestDocument,
    documentSession: ({ repo, path }) => request('/v1/chat/document-session?repo=' + enc(repo) + '&path=' + enc(path)),
    reviseDocument: (sid, body) => request('/v1/chat/sessions/' + enc(String(sid || '')) + '/document-revisions?async=1', 'POST', body),
    sendFiles: (sid, text, files, requestId, options) => {
      const form = new FormData();
      form.set('text', String(text || ''));
      form.set('requestId', requestId);
      if (options?.selection) form.set('selection', JSON.stringify(options.selection));
      if (options?.toAgent) form.set('toAgent', options.toAgent);
      if (options?.schemeOverride) form.set('schemeOverride', options.schemeOverride);
      for (const file of files) form.append('files', file);
      return request('/v1/chat/sessions/' + enc(String(sid || '')) + '/messages', 'POST', form);
    },
    transcript: (sid) => request('/v1/chat/sessions/' + enc(String(sid || ''))),
    watchTranscript,
    transcriptSince: (sid, since) => request('/v1/chat/sessions/' + enc(String(sid || '')) + '?since=' + enc(since)),
    state: (sid) => request('/v1/chat/sessions/' + enc(String(sid || '')) + '/state'),
    /* 人机协同·智能体提问作答（core 兜底）：POST /v1/chat/sessions/{id}/answers
     * 与宿主 chatFaces.answerQuestion 同签名；宿主缺席时由 agent-questions 走本面。 */
    answerQuestion: (sid, callId, answers) => request('/v1/chat/sessions/' + enc(String(sid || '')) + '/answers',
      'POST', { callId: String(callId || ''), answers: Array.isArray(answers) ? answers : [] }),
    /* #232：会话目标对象绑定（宿主面缺席时 chat-target 回退 localStorage）。 */
    sessionTarget: (sid) => request('/v1/chat/sessions/' + enc(String(sid || '')) + '/target'),
    bindSessionTarget: (sid, target) => request('/v1/chat/sessions/' + enc(String(sid || '')) + '/target',
      'POST', target || {}),
    /* #289：文档页「AI 修文档」core 兜底（宿主 docFix 缺席时编辑器 AI tab 可用）。
     * 通路=create 会话→send 提示词→轮询 transcript 等助手回复（上限 ~30s）；写面被拒
     * （403/405）=显式错误形态（docFixDeniedError）。 */
    docFix: async (intent, ref) => {
      const cr = await request('/v1/chat/sessions', 'POST', {});
      if (cr.status !== 200 || !cr.data || !cr.data.sessionId) throw docFixDeniedError(cr.status);
      const sid = String(cr.data.sessionId);
      const sr = await suggestDocument(sid, docFixPromptOf(intent, ref));
      if (sr.status !== 200) throw docFixDeniedError(sr.status);
      for (let i = 0; i < 20; i++) {
        const tr = await request('/v1/chat/sessions/' + enc(sid));
        if (tr.status === 200) {
          const text = docFixTextOf(tr.data);
          if (text) return text;
        }
        if (i < 19) await new Promise((res) => setTimeout(res, 1500));
      }
      throw new Error('AI 建议超时（助手回复未到——会话稍后可在 #/session/' + sid + ' 查看）');
    },
  };
}

/** 会话通路：调用者声明需要的方法，宿主能力不足时回落浏览器同源通路。 */
export function chatFaces(...methods) {
  const host = typeof window !== 'undefined' ? window.__CC?.chatFaces : null;
  const required = methods.length ? methods : ['sessions'];
  if (host && required.every((name) => typeof host[name] === 'function')) return host;
  const browser = typeof window !== 'undefined' || typeof document !== 'undefined';
  return browser && typeof fetch === 'function' ? coreFaces() : null;
}

/** 是否宿主注入面（用于「来源」标注：core 兜底时页面可提示这是内置会话）。 */
export function hasHostFaces() {
  const host = (typeof window !== 'undefined' && window.__CC && window.__CC.chatFaces) || null;
  return !!(host && typeof host.sessions === 'function');
}
