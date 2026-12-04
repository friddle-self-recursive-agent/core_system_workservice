/* core-faces.js —— 会话通路的「宿主优先、core 兜底」适配器（issue #236）。
 *
 * 背景：会话屏与首页对话框都读 window.__CC.chatFaces（dsh agent runtime 注入）。
 * 独立部署（cored 自己出 /console）时该面缺席——首页发不出去、#/chat 永远空列表。
 * core 侧新增 /v1/chat/*（internal/sessionchat），本文件把同一套方法名映射过去，
 * 上屏代码零改动：faces.sessions/create/send/transcript/state 词形与返回 {status,data} 一致。
 *
 * 诚实口径：core 面缺席（老部署 404）时照旧返回 status=404，由既有降级词形显示
 * 「会话暂不可读（404）」，不假装可用。 */

/** 同源请求（console 与 cored 同源；宿主场景由 __CC.chatFaces 先命中，不会走这里）。 */
async function request(path, method = 'GET', body) {
  try {
    const res = await fetch(path, {
      method,
      headers: body !== undefined ? { 'Content-Type': 'application/json' } : undefined,
      body: body !== undefined ? JSON.stringify(body) : undefined,
      credentials: 'same-origin',
    });
    let data = null;
    try { data = await res.json(); } catch { data = null; }
    return { status: res.status, data: data || {} };
  } catch (e) {
    return { status: 0, data: { error: String((e && e.message) || e) } };
  }
}

const enc = encodeURIComponent;

/** core 侧内置会话面（/v1/chat/*）。方法名与 dsh chatFaces 同名同形。 */
export function coreFaces() {
  return {
    sessions: () => request('/v1/chat/sessions'),
    /* 可选体 {agent, scope}：devops 工作台首页用它做「scheme 调用」（服务端按 Agent 声明注入知识内核）。 */
    create: (extra) => request('/v1/chat/sessions', 'POST', extra && typeof extra === 'object' ? extra : {}),
    send: (sid, text) => request('/v1/chat/sessions/' + enc(String(sid || '')) + '/messages', 'POST', { text: String(text || '') }),
    transcript: (sid) => request('/v1/chat/sessions/' + enc(String(sid || ''))),
    state: (sid) => request('/v1/chat/sessions/' + enc(String(sid || '')) + '/state'),
    /* #232：会话目标对象绑定（宿主面缺席时 chat-target 回退 localStorage）。 */
    sessionTarget: (sid) => request('/v1/chat/sessions/' + enc(String(sid || '')) + '/target'),
    bindSessionTarget: (sid, target) => request('/v1/chat/sessions/' + enc(String(sid || '')) + '/target',
      'POST', target || {}),
  };
}

/** 会话通路：宿主注入优先，缺席回落 core 内置面（非 null——兜底恒可用，失败由 status 表达）。 */
export function chatFaces() {
  const host = (typeof window !== 'undefined' && window.__CC && window.__CC.chatFaces) || null;
  if (host && typeof host.sessions === 'function') return host;
  return coreFaces();
}

/** 是否宿主注入面（用于「来源」标注：core 兜底时页面可提示这是内置会话）。 */
export function hasHostFaces() {
  const host = (typeof window !== 'undefined' && window.__CC && window.__CC.chatFaces) || null;
  return !!(host && typeof host.sessions === 'function');
}
