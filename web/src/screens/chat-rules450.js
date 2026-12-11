/* chat-rules450.js —— chat 规则记忆面（#450 G4）：chat 内「查当前生效规则」。
 *
 * 数据面：GET /v1/chat/sessions/{id}/state 的 rules 投影（sessionchat effectiveRulesView——
 * 现值直读 Session.Knowledge）：{present, agent, scope, rules[], text, error?, reason?}。
 * rules=本会话知识内核在案的锚（Agent.spec.globalRuleRefs——装配时校验过，空=显式未注入）；
 * text=注入前言原文（查「模型实际拿到了什么」）；present=false=普通会话（无 agent 知识内核）。
 *
 * 定位（#450 G4 与 #443 scope 绑定同构）：规则对象按 scope 装卸由声明面管——本卡只投影
 * 本会话现值，不装卸不编辑（写面走对象工作台）；读失败/普通会话=显式词形（不冒充「无规则」
 * 也不编造规则名）。纯函数零 DOM（node 单测直测），挂载进会话详情右栏槽（与 login/vlm 同族）。
 */
import { esc, trunc } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

/** state 载荷 → 规则视图模型。纯函数：缺席/坏载荷={present:false}。 */
export function normalizeRulesView(data) {
  const d = data && typeof data === 'object' ? data : {};
  const rules = Array.isArray(d.rules) ? d.rules.map((r) => String(r || '').trim()).filter(Boolean) : [];
  return {
    present: d.present === true,
    agent: String(d.agent || '').trim(),
    scope: String(d.scope || '').trim(),
    rules,
    text: String(d.text || '').trim(),
    error: String(d.error || '').trim(),
    reason: String(d.reason || '').trim(),
  };
}

/** 规则卡 HTML（纯函数）：锚清单逐条可深链（#/obj/Rule/<scope>/<name>——对象面现读现值）；
 * 普通会话=「未注入」显式行；装配失败=error 因由行。不编造「无规则生效」。 */
export function rulesCardHtml(m) {
  const x = m && typeof m === 'object' ? m : { present: false };
  if (!x.present) {
    return '<div class="card chat-rules" data-chat-rules-card data-rules-present="false">' +
      '<div class="card-h"><span class="h-title">' + esc(tr('当前生效规则')) + '</span>' +
      chip(tr('未注入'), 'mute') + '</div>' +
      '<div class="card-b"><div class="small faint">' +
      esc(tr(x.reason || '普通会话（无 agent 知识内核——未注入任何规则）。')) +
      '</div></div></div>';
  }
  const rows = (x.rules || []).map((r) => {
    const seg = r.split('/');
    const name = seg[seg.length - 1] || r;
    const href = '#/obj/Rule/' + encodeURIComponent(x.scope || 'global') + '/' + encodeURIComponent(name);
    return '<div class="mini-row" data-chat-rule="' + esc(r) + '"><div class="mr-main"><div>' +
      '<a class="lk" data-go="' + esc(href) + '">' + esc(trunc(r, 60)) + '</a>' +
      '</div></div></div>';
  }).join('');
  const errRow = x.error
    ? '<div class="small faint" data-rules-error>' + esc(tr('装配失败：') + x.error) + '</div>'
    : '';
  return '<div class="card chat-rules" data-chat-rules-card data-rules-present="true"' +
    (x.agent ? ' data-rules-agent="' + esc(x.agent) + '"' : '') + '>' +
    '<div class="card-h"><span class="h-title">' + esc(tr('当前生效规则')) + '</span>' +
    chip(x.scope || tr('会话'), 'acc') + '</div>' +
    '<div class="card-b">' +
    (x.agent ? '<div class="small faint" data-rules-agent-line>' + esc(tr('知识内核 · ') + x.agent) + '</div>' : '') +
    (rows || '<div class="small faint" data-rules-empty>' + esc(tr('本会话未注入规则锚。')) + '</div>') +
    errRow +
    '</div></div>';
}

/** 挂载：state 面现读 rules 投影进右栏槽（读失败=槽空——不冒充）；hash 过期回执放弃。
 * 非浏览器环境（node 直测/SSR，无 location）=跳过过期判别（stamp 判别只在浏览器有意义）。 */
export async function mountRulesCard(box, api, stamp, sessionId) {
  const slot = box && box.querySelector ? box.querySelector('[data-chat-rules-slot]') : null;
  if (!slot || !api || typeof api.request !== 'function') return;
  const sid = String(sessionId || '');
  if (!sid) { slot.innerHTML = ''; return; }
  const hasLocation = typeof location !== 'undefined';
  let res;
  try {
    res = await api.request('v1/chat/sessions/' + encodeURIComponent(sid) + '/state');
  } catch { if (!stale()) slot.innerHTML = ''; return; }
  if (stale()) return;
  const ok = res && res.ok && res.data && typeof res.data === 'object';
  slot.innerHTML = rulesCardHtml(normalizeRulesView(ok ? res.data.rules : null));

  function stale() {
    return hasLocation && stamp && location.hash !== stamp;
  }
}
