/* agent-questions.js —— 「Agent 辅助」页的询问等待投影（#210）。
 *
 * 数据源=宿主 dsh 会话面（window.__CC.chatFaces）：
 *   sessions() 会话清单 → state(sessionId).pendingInput 含 question 才现读 transcript；
 *   transcript() 的 tool/call(ask_user_question)、tool/result、user/message(source=user-question-reply)
 *   → 按 callId 折叠出仍未回答的问题（与 dsh-user-questions 投影同判据：pending/continued 留、
 *   答案批/失败/迟答回执销账）。
 *
 * 作答走 chatFaces.answerQuestion(sessionId, callId, answers)；宿主旧版未接线时降级到
 * POST /core-console/chat-answer（同一载荷，服务端负责转 host userQuestions.answer）。
 * 两条通路都缺席=显式错误词形，绝不把「普通消息发送」冒充成「已回答」。
 *
 * 纯函数（questionsOfToolCall / questionResultOf / pendingQuestionsFromTranscript /
 * answerPayloadOf）零 DOM——node 单测机械直测；render/bind 只做投影与动作装配。 */

import { esc, trunc, relAge } from '../core/format.js';
import { chip, chipGo, emptyBox } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

const ASK_TOOL = 'ask_user_question';
const MAX_SESSIONS = 40;   // 最近更新的 40 个会话（有界；更老的询问不回填假装在册）
const MAX_TRANSCRIPT = 200;
const CACHE_MS = 30 * 1000;

/** 会话面单例缓存（跨 tab 重绘复用；30s 内不重复扫会话）。 */
const Q = { at: 0, status: 'idle', rows: [], reason: '', scanned: 0 };
let inflight = null;

/** 当前询问投影快照（纯读；不触发网络）。 */
export function questionState() {
  return { at: Q.at, status: Q.status, rows: Q.rows, reason: Q.reason, scanned: Q.scanned };
}

/** 问题总数（一行可能有多个 question——徽标按待答问题数计）。 */
export function questionCount(rows) {
  return (Array.isArray(rows) ? rows : []).reduce((n, r) => n + ((r && Array.isArray(r.questions)) ? r.questions.length : 0), 0);
}

function asRecord(v) { return (v && typeof v === 'object' && !Array.isArray(v)) ? v : {}; }
function tryJson(text) {
  try { return JSON.parse(String(text || '')); } catch { return null; }
}
function blocksText(content) {
  if (typeof content === 'string') return content;
  if (!Array.isArray(content)) return '';
  return content.filter((b) => b && b.type === 'text' && typeof b.text === 'string').map((b) => b.text).join('\n');
}

function normalizeQuestion(q) {
  const r = asRecord(q);
  const id = String(r.id == null ? '' : r.id);
  const question = String(r.question == null ? '' : r.question);
  if (!id || !question) return null;
  const options = Array.isArray(r.options)
    ? r.options.map((o) => {
      const x = asRecord(o);
      const label = String(x.label == null ? '' : x.label);
      return label ? { label, description: x.description == null ? '' : String(x.description) } : null;
    }).filter(Boolean)
    : [];
  return {
    id, question,
    header: String(r.header == null ? '' : r.header),
    detail: String(r.detail == null ? '' : r.detail),
    options,
    multiSelect: r.multiSelect === true || r.multi_select === true,
  };
}

/** 一个 tool/call 事件 → {callId, questions}；非 ask_user_question/参数不可读=null。 */
export function questionsOfToolCall(e) {
  const d = asRecord(e && e.data !== undefined ? e.data : e);
  if (String(d.name || '') !== ASK_TOOL) return null;
  let args = d.arguments !== undefined ? d.arguments : (d.args !== undefined ? d.args : null);
  if (typeof args === 'string') args = tryJson(args);
  const a = asRecord(args);
  const list = Array.isArray(a.questions) ? a.questions : [];
  const questions = list.map(normalizeQuestion).filter(Boolean);
  if (!questions.length) return null;
  const callId = String(d.callId || d.id || d.toolCallId || '');
  if (!callId) return null;
  return { callId, questions };
}

/** 一个 tool/result 事件 → {callId,state:'continues'|'settled'|'closed'}；非问题结果=null。
 * continues=pending:true（超时后仍可迟答）；settled=答案批；closed=失败/其他结果（销账）。 */
export function questionResultOf(e) {
  const d = asRecord(e && e.data !== undefined ? e.data : e);
  const msg = asRecord(d.message);
  const callId = String(d.callId || d.id || msg.toolCallId || d.toolCallId || '');
  if (!callId) return null;
  const text = blocksText(d.content !== undefined ? d.content : msg.content);
  if (!text && !d.error) return null;
  const parsed = tryJson(text);
  if (parsed && parsed.pending === true) return { callId, state: 'continues' };
  if (parsed && Array.isArray(parsed.answers)) return { callId, state: 'settled' };
  return { callId, state: 'closed' };
}

/** 一条 user/message 的 source → user-question-reply 的 callId（否则空串）。 */
export function questionReplyCallId(e) {
  const d = asRecord(e && e.data !== undefined ? e.data : e);
  const src = asRecord(d.source);
  if (String(src.kind || '') !== 'user-question-reply') return '';
  return String(src.callId || '');
}

/** 转录事件 → 仍未回答的问题行（按 callId 折叠，保持首个 call 的出现顺序）。
 * 返回 [{callId, questions, state:'open'|'continued', at}]；空=无等待询问。 */
export function pendingQuestionsFromTranscript(events) {
  const active = new Map();
  for (const ev of (Array.isArray(events) ? events : [])) {
    const type = String((ev && ev.type) || '');
    if (type === 'tool/call') {
      const hit = questionsOfToolCall(ev);
      if (!hit) continue;
      const at = Number(ev && ev.time) || 0;
      active.set(hit.callId, { callId: hit.callId, questions: hit.questions, state: 'open', at });
      continue;
    }
    if (type === 'tool/result') {
      const hit = questionResultOf(ev);
      if (!hit) continue;
      if (hit.state === 'continues') {
        const cur = active.get(hit.callId);
        if (cur) active.set(hit.callId, { ...cur, state: 'continued' });
      } else {
        active.delete(hit.callId); // 答案批/失败结果=该 call 已闭环
      }
      continue;
    }
    if (type === 'user/message') {
      const callId = questionReplyCallId(ev);
      if (callId) active.delete(callId); // 迟答已入 agent 收件箱=销账
    }
  }
  return [...active.values()];
}

/** 会话标题：首条 user/message 文本（缺=空串不编造）。 */
export function sessionTitleOf(events) {
  for (const ev of (Array.isArray(events) ? events : [])) {
    if (!ev || String(ev.type || '') !== 'user/message') continue;
    const d = asRecord(ev.data);
    const text = blocksText(d.content).trim().replace(/\s+/g, ' ');
    if (text) return trunc(text, 40);
  }
  return '';
}

/** 会话状态是否声明了待答问题（dsh SessionState.pendingInput；缺席=未知，不据此排除）。 */
export function pendingInputHasQuestion(state) {
  const d = asRecord(state);
  if (!Array.isArray(d.pendingInput)) return null;
  return d.pendingInput.map((x) => String(x || '')).includes('question');
}

function responseValue(res) {
  if (res && typeof res === 'object' && res.data !== undefined) return res.data;
  return res;
}
function responseOk(res) {
  if (!res || typeof res !== 'object') return true;
  if (res.status != null && Number(res.status) >= 400) return false;
  return res.ok !== false;
}

async function pool(list, limit, fn) {
  const out = new Array(list.length);
  let next = 0;
  const worker = async () => {
    while (next < list.length) {
      const i = next++;
      try { out[i] = await fn(list[i], i); } catch (e) { out[i] = { error: String((e && e.message) || e) }; }
    }
  };
  await Promise.all(Array.from({ length: Math.min(limit, list.length) }, worker));
  return out;
}

/** 拉取宿主会话询问投影（有界、并发 4、30s 缓存）。
 * 返回 {ok, rows, reason, scanned}；宿主面缺席=ok:false+具体原因（页面显式降级）。 */
export async function loadPendingQuestions(faces, opts = {}) {
  const src = faces || (typeof window !== 'undefined' && window.__CC && window.__CC.chatFaces) || null;
  if (!src || typeof src.sessions !== 'function' || typeof src.transcript !== 'function') {
    Q.status = 'unavailable';
    Q.reason = tr('宿主未提供会话询问投影（chatFaces 未接线）');
    Q.rows = [];
    Q.at = Date.now();
    return { ok: false, rows: [], reason: Q.reason, scanned: 0 };
  }
  if (!opts.force && Q.status === 'ready' && Date.now() - Q.at < CACHE_MS) {
    return { ok: true, rows: Q.rows, reason: '', scanned: Q.scanned };
  }
  if (inflight) return inflight;
  inflight = (async () => {
    Q.status = 'loading';
    Q.reason = '';
    let sessions = [];
    try {
      const sr = await src.sessions();
      if (!responseOk(sr)) throw new Error(String((sr && (sr.error || (sr.data && sr.data.error))) || '会话读取失败'));
      const v = responseValue(sr);
      sessions = Array.isArray(v) ? v : (Array.isArray(v && v.items) ? v.items : []);
    } catch (e) {
      Q.status = 'error';
      Q.reason = tr('会话读取失败：') + String((e && e.message) || e);
      Q.rows = [];
      Q.at = Date.now();
      inflight = null;
      return { ok: false, rows: [], reason: Q.reason, scanned: 0 };
    }
    const candidates = sessions
      .filter((s) => s && s.sessionId && s.blank !== true)
      .sort((a, b) => (Number(b.updatedAt) || 0) - (Number(a.updatedAt) || 0))
      .slice(0, MAX_SESSIONS);
    let failures = 0;
    const rows = [];
    await pool(candidates, 4, async (s) => {
      const sid = String(s.sessionId || '');
      if (!sid) return;
      // pendingInput 是精确闸：明确无 question 的会话不再读转录（省 N 次读）。
      if (typeof src.state === 'function') {
        try {
          const st = responseValue(await src.state(sid));
          const has = pendingInputHasQuestion(st);
          if (has === false) return;
        } catch { /* state 缺席=未知——继续读转录，不误判无问题 */ }
      }
      let events = [];
      try {
        const trRes = await src.transcript(sid, MAX_TRANSCRIPT);
        if (!responseOk(trRes)) throw new Error(String((trRes && (trRes.error || (trRes.data && trRes.data.error))) || '转录读取失败'));
        const v = responseValue(trRes);
        events = Array.isArray(v) ? v : (Array.isArray(v && v.events) ? v.events : []);
      } catch {
        failures += 1;
        return;
      }
      const qs = pendingQuestionsFromTranscript(events);
      if (!qs.length) return;
      for (const q of qs) {
        rows.push({
          key: 'q|' + sid + '|' + q.callId,
          sessionId: sid,
          callId: q.callId,
          questions: q.questions,
          state: q.state,
          at: q.at,
          updatedAt: Number(s.updatedAt) || 0,
          running: s.running === true,
          title: sessionTitleOf(events),
        });
      }
    });
    rows.sort((a, b) => (Number(b.running) - Number(a.running)) || ((b.updatedAt || 0) - (a.updatedAt || 0)));
    Q.rows = rows;
    Q.scanned = candidates.length;
    Q.status = failures && !rows.length ? 'error' : 'ready';
    Q.reason = failures && !rows.length ? tr('会话转录读取失败（宿主通道不可用）') : '';
    Q.at = Date.now();
    inflight = null;
    return { ok: Q.status === 'ready', rows, reason: Q.reason, scanned: Q.scanned };
  })();
  return inflight;
}

/** 会话选择记忆清空（刷新/切 tab 后重新抓）。 */
export function invalidateQuestions() { Q.at = 0; Q.status = 'idle'; Q.rows = []; }

/** 从 DOM 表单读答案 → AskUserQuestionAnswerItem[]（一题一项；空选择+空自定义=未答）。
 * 返回 {ok, answers, error}。 */
export function answerPayloadOf(row, picks) {
  const questions = (row && Array.isArray(row.questions)) ? row.questions : [];
  const p = asRecord(picks);
  const answers = [];
  for (const q of questions) {
    const cur = asRecord(p[q.id]);
    const selected = Array.isArray(cur.selected) ? cur.selected.map((x) => String(x)).filter(Boolean) : [];
    const custom = String(cur.custom == null ? '' : cur.custom).trim();
    if (!selected.length && !custom) {
      return { ok: false, answers: [], error: tr('请先回答：') + trunc(q.question, 60) };
    }
    answers.push({ id: q.id, selected, ...(custom ? { custom } : {}) });
  }
  return { ok: true, answers, error: '' };
}

/** 提交答案（chatFaces.answerQuestion 优先；旧宿主降级 POST /core-console/chat-answer）。
 * 返回 {ok,error}；两条通路都缺席=显式错误，不冒充已回答。 */
export async function submitQuestionAnswer(faces, row, answers) {
  const src = faces || (typeof window !== 'undefined' && window.__CC && window.__CC.chatFaces) || null;
  if (!row || !row.sessionId || !row.callId) return { ok: false, error: tr('问题锚缺席——不能提交') };
  if (!Array.isArray(answers) || !answers.length) return { ok: false, error: tr('答案为空——未提交') };
  if (src && typeof src.answerQuestion === 'function') {
    try {
      const res = await src.answerQuestion(row.sessionId, row.callId, answers);
      if (!responseOk(res)) return { ok: false, error: String((res && (res.error || (res.data && res.data.error))) || tr('作答失败')) };
      return { ok: true, error: '' };
    } catch (e) {
      return { ok: false, error: String((e && e.message) || e) };
    }
  }
  if (typeof fetch !== 'function') return { ok: false, error: tr('宿主未接线问答复填通路') };
  try {
    const res = await fetch('/core-console/chat-answer', {
      method: 'POST',
      headers: { 'Content-Type': 'application/json' },
      credentials: 'same-origin',
      body: JSON.stringify({ sessionId: row.sessionId, callId: row.callId, answers }),
    });
    const text = await res.text();
    let data = null;
    try { data = text ? JSON.parse(text) : null; } catch { data = null; }
    if (!res.ok) return { ok: false, error: String((data && (data.error || data.message)) || ('HTTP ' + res.status)) };
    return { ok: true, error: '' };
  } catch (e) {
    return { ok: false, error: String((e && e.message) || e) };
  }
}

/* ---------- 渲染 ---------- */

function optionRowsHtml(q) {
  const name = 'aq-' + String(q.id).replace(/[^A-Za-z0-9_-]/g, '_');
  return (q.options || []).map((o, i) => {
    const typ = q.multiSelect ? 'checkbox' : 'radio';
    return '<label class="aq-opt"><input type="' + typ + '" name="' + esc(name) + '" value="' + esc(o.label) + '"' +
      (q.multiSelect ? ' data-aq-multi="1"' : '') + ' data-aq-q="' + esc(q.id) + '">' +
      '<span><b>' + esc(o.label) + '</b>' +
      (o.description ? '<span class="small faint"> ' + esc(o.description) + '</span>' : '') +
      '</span></label>';
  }).join('');
}

/** 问句人话化（2026-12-03 用户令「问的一定要是给人看的」）：
 * agent 偶尔把工具参数/JSON 直接当问题抛出来——那不是给人看的。判据=含 JSON 括号、
 * 下划线键名、超长无标点；命中则换成一句人话壳，把原文指回会话（不丢信息，但别糊在脸上）。
 * opts.session=false：这条询问没有可点的会话 id——壳里不能再叫用户「点上面的会话 id」。 */
export function humanQuestionOf(raw, opts = {}) {
  const s = String(raw == null ? '' : raw).trim();
  if (!s) return '（这条询问没有文字，去会话里看它到底在等什么）';
  const looksJson = /^[\[{]/.test(s) || /"[a-z_]+"\s*:/.test(s);
  const looksTech = /\b[a-z]+_[a-z_]+\b/.test(s) || /call_?id|tool_?call|pending_?input/i.test(s);
  const noPunct = s.length > 80 && !/[，。？！,.?!]/.test(s);
  if (looksJson || looksTech || noPunct) {
    if (opts.session === false) {
      return '它在问一件需要看原会话才能判断的事（原始内容是机器格式）——这条询问暂未带上会话，去会话列表找它。';
    }
    return '它在问一件需要你看会话才能判断的事（原始内容是机器格式）——点上面的会话 id 打开看。';
  }
  return s;
}

/** 会话深链词形 `session/<id>`（与 router 的 #/session/:id 同源）。
 * 空 id=空串——调用侧据此不渲染死链（2026-12-03 需求：无会话时降级，不造假跳转）。 */
export function sessionLinkOf(sessionId) {
  const id = String(sessionId == null ? '' : sessionId).trim();
  return id ? 'session/' + encodeURIComponent(id) : '';
}

export function questionRowHtml(row, selected = false) {
  if (!row) return '';
  const n = (row.questions || []).length;
  const title = row.title || row.sessionId || tr('会话');
  const sessionRoute = sessionLinkOf(row.sessionId);
  return '<button type="button" class="ap-row aq-row' + (selected ? ' active' : '') + '" data-aq-sel="' + esc(row.key) + '"' +
    (selected ? ' aria-current="true"' : '') + '>' +
    '<span class="ap-row-title">' + esc(trunc(title, 42)) + '</span>' +
    '<span class="ap-row-meta">' + chip(tr('询问 ') + n, row.state === 'continued' ? 'warn' : 'acc') +
    (row.running ? chip(tr('运行中'), 'ok') : '') +
    (row.updatedAt ? '<span class="small faint">' + esc(relAge(row.updatedAt)) + '</span>' : '') +
    /* 2026-12-03 用户令「agent 问的要能点到 session 详情」：列表行就能跳，不用先进详情再跳。
     * 会话 id 缺席=不渲染链接（宁缺不造假死链）。 */
    (sessionRoute ? ' <span class="lk small" data-go="' + esc(sessionRoute) + '">' + esc(tr('会话')) + '</span>' : '') +
    '</span></button>';
}

export function questionDetailHtml(row) {
  if (!row) return emptyBox(tr('暂无等待回答的询问'), tr('Agent 发起的询问会在这里出现；没有就不造。'));
  const qs = Array.isArray(row.questions) ? row.questions : [];
  const sessionRoute = sessionLinkOf(row.sessionId);
  const sid = String(row.sessionId == null ? '' : row.sessionId).trim();
  /* 会话 id 在场=可点深链；缺席=显式「会话未知」纯文本（不渲染 session/ 死链）。 */
  const sessionHtml = sessionRoute
    ? '<span class="lk mono" data-go="' + esc(sessionRoute) + '" title="' + esc(tr('打开原会话查看上下文')) + '">' + esc(sid) + '</span>'
    : '<span class="mono" title="' + esc(tr('这条询问没有关联会话，暂时不能跳转')) + '">' + esc(tr('会话未知')) + '</span>';
  return '<div class="card aq-card" data-aq-detail="' + esc(row.key) + '">' +
    '<div class="card-h"><span class="h-title">' + esc(trunc(row.title || row.sessionId, 72)) + '</span>' +
    '<span class="h-right">' + chip(row.state === 'continued' ? tr('已超时·仍可答') : tr('等待回答'), row.state === 'continued' ? 'warn' : 'acc') +
    (row.running ? ' ' + chip(tr('会话运行中'), 'ok') : '') + '</span></div>' +
    '<div class="card-b">' +
    '<div class="small faint" style="margin-bottom:8px">' +
    sessionHtml +
    '<span class="mono"> · ' + esc(row.callId) + '</span></div>' +
    qs.map((q, i) => '<div class="aq-q" data-aq-qblock="' + esc(q.id) + '">' +
      '<div class="aq-q-h"><span class="aq-q-no">' + (i + 1) + '/' + qs.length + '</span> ' +
      (q.header ? '<b>' + esc(q.header) + '</b> ' : '') + '<span>' + esc(humanQuestionOf(q.question, { session: !!sessionRoute })) + '</span></div>' +
      (q.detail ? '<div class="small faint" style="margin:6px 0">' + esc(q.detail) + '</div>' : '') +
      (q.options && q.options.length ? '<div class="aq-opts">' + optionRowsHtml(q) + '</div>' : '') +
      '<input class="inp aq-custom" data-aq-custom="' + esc(q.id) + '" placeholder="' + esc(tr('也可补充自定义答案')) + '">' +
      '</div>').join('') +
    '<div class="dh-actions" style="margin-top:12px">' +
    '<button type="button" class="btn btn-primary sm" data-aq-send="' + esc(row.key) + '">' + esc(tr('提交回答')) + '</button> ' +
    (sessionRoute ? chipGo(tr('去会话'), sessionRoute, 'mute', true, tr('打开原会话查看上下文')) : chip(tr('会话未知'), 'mute')) +
    '</div><div class="small faint" data-aq-result style="margin-top:8px"></div></div></div>';
}

export function agentQuestionsPanelHtml(state, selectedKey) {
  const rows = (state && Array.isArray(state.rows)) ? state.rows : [];
  if (state && state.status === 'loading') {
    return '<div class="ap-grid"><div class="ap-list">' + emptyBox(tr('正在读取 agent 会话询问…'), tr('只读宿主会话投影；读完才出数。')) + '</div><div class="ap-read">' + emptyBox(tr('询问等待值'), '') + '</div></div>';
  }
  if (state && (state.status === 'unavailable' || state.status === 'error')) {
    return emptyBox(tr('询问等待暂不可读'), String((state && state.reason) || '') || tr('宿主未提供会话询问投影。'),
      '<button type="button" class="btn btn-secondary sm" data-aq-retry="1">' + esc(tr('重试')) + '</button> ' +
      chipGo(tr('打开会话'), 'chat/core-headless', 'acc', true));
  }
  if (!rows.length) {
    return emptyBox(tr('暂无等待回答的询问'), tr('Agent 发起的询问会在这里出现；0 件不作默认选中。'));
  }
  const sel = rows.find((r) => r.key === selectedKey) || rows[0];
  return '<div class="ap-grid">' +
    '<div class="ap-list" data-aq-list>' + rows.map((r) => questionRowHtml(r, r === sel)).join('') + '</div>' +
    '<div class="ap-read" data-aq-read>' + questionDetailHtml(sel) + '</div></div>';
}

/** 读当前问题的表单选择（DOM → answerPayloadOf 的 picks）。 */
export function readAnswerPicks(root, row) {
  const picks = {};
  const qs = (row && Array.isArray(row.questions)) ? row.questions : [];
  const checked = root.querySelectorAll('input[data-aq-q]:checked') || [];
  const inputs = root.querySelectorAll('input[data-aq-custom]') || [];
  for (const q of qs) {
    const id = String(q.id);
    const selected = [];
    checked.forEach((x) => {
      if (String(x.getAttribute ? (x.getAttribute('data-aq-q') || '') : (x.dataset && x.dataset.aqQ) || '') === id) {
        selected.push(String(x.value || ''));
      }
    });
    let inp = null;
    inputs.forEach((x) => {
      const key = String(x.getAttribute ? (x.getAttribute('data-aq-custom') || '') : (x.dataset && x.dataset.aqCustom) || '');
      if (key === id) inp = x;
    });
    picks[id] = { selected, custom: inp ? String(inp.value || '') : '' };
  }
  return picks;
}

/** 绑定询问 tab 的动作（行选择 + 提交；onChanged 用于局部重绘）。 */
export function bindQuestionActions(ctx, root, state, rerender, onAnswered, onRetry) {
  if (!root || !root.querySelectorAll) return;
  const rows = (state && Array.isArray(state.rows)) ? state.rows : [];
  const byKey = new Map(rows.map((r) => [r.key, r]));
  root.querySelectorAll('[data-aq-retry]').forEach((btn) => {
    btn.addEventListener('click', () => { if (typeof onRetry === 'function') onRetry(); });
  });
  root.querySelectorAll('[data-aq-sel]').forEach((btn) => {
    btn.addEventListener('click', () => {
      const key = btn.getAttribute('data-aq-sel') || '';
      if (!byKey.has(key)) return;
      rerender(key);
    });
  });
  root.querySelectorAll('[data-aq-send]').forEach((btn) => {
    btn.addEventListener('click', async () => {
      const key = btn.getAttribute('data-aq-send') || '';
      const row = byKey.get(key);
      if (!row) return;
      let detail = root;
      root.querySelectorAll('[data-aq-detail]').forEach((x) => {
        if (String(x.getAttribute ? (x.getAttribute('data-aq-detail') || '') : '') === key) detail = x;
      });
      const payload = answerPayloadOf(row, readAnswerPicks(detail, row));
      const note = detail.querySelector ? detail.querySelector('[data-aq-result]') : null;
      if (!payload.ok) {
        if (note) note.textContent = payload.error;
        return;
      }
      btn.disabled = true;
      if (note) note.textContent = tr('提交中…');
      const res = await submitQuestionAnswer(null, row, payload.answers);
      btn.disabled = false;
      if (!res.ok) {
        if (note) note.textContent = res.error || tr('作答失败');
        return;
      }
      if (note) note.textContent = tr('已回答，已回填会话。');
      invalidateQuestions();
      if (typeof onAnswered === 'function') onAnswered(row);
    });
  });
}
