/* chat-exit450.js —— chat 会话「三件套」出口（#450 G3）：会话详情页提供
 *   ① session URL 一键复制深链（复用 core/trace.js copyLinkBtn，挂在详情元数据位）；
 *   ② VLM 页面自检入口（复杂改动后 agent 侧调 verify-vlm 截图自审，结果落 VerifyReport
 *      对象——本卡只读投影既有报告 + 提供人工触发 daily-page-audit 的入口）；
 *   ③ 会话结束时的需求满足自分析（逐条对照用户回合与后续回应出满足/缺口清单，
 *      缺口一键转 issue——走既有 connectops-gh/issue-create，不新造旁路）。
 *
 * 纪律：纯函数零 DOM（node 单测直测），只投影已发生事实；读不到不说成「满足/无异常」，
 * 机械对照不冒充 LLM 结论；转 issue 的 repo 必须从会话/上下文锚取，缺席就不给按钮
 * （诚实空态，不硬编码仓名）。不 import 本屏门面（无环）。 */
import { esc, trunc } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

/* ---------- ② VLM 页面自检 ---------- */

/** GET /v1/objects/VerifyReport 载荷 → 自检产物视图模型。
 * 关联判定保守：仅当报告的 labels/target 显式带 sessionId 才标 linked；
 * 没有关联锚也照列（本会话发起的报告可能未回填锚），但不谎称「本会话产物」。 */
export function normalizeVlmSelfCheck(reports, sessionId) {
  const list = Array.isArray(reports) ? reports : [];
  const sid = String(sessionId || '');
  const rows = list.map((o) => {
    const d = o && typeof o === 'object' ? o : {};
    const md = d.metadata || {};
    const spec = d.spec || {};
    const name = String(md.name || d.name || '').trim();
    if (!name) return null;
    const scope = String(md.scope || d.scope || 'global');
    const run = spec.run != null ? String(spec.run) : '';
    const summary = String(spec.summary || '').trim();
    const target = String(spec.target || '').trim();
    const labels = md.labels || d.labels || {};
    const anchor = sid ? (String(JSON.stringify(labels)).includes(sid) || target.includes(sid)) : false;
    return {
      key: (scope && name ? scope + '/' + name : name), name, scope, run, summary, target, linked: anchor,
      href: '#/doc/VerifyReport/' + encodeURIComponent(scope) + '/' + encodeURIComponent(name),
    };
  }).filter(Boolean);
  rows.sort((a, b) => (Number(b.linked) - Number(a.linked)) || (Number(b.run || 0) - Number(a.run || 0)));
  return { present: Array.isArray(reports), reports: rows.slice(0, 3) };
}

/** VLM 自检卡 HTML：产物只读深链 + 人工触发入口（触发走 POST /v1/workflows/daily-page-audit/runs，
 * 受理回执带 run 号才提示；不冒充「已自检」）。 */
export function vlmSelfCheckHtml(m, sessionId) {
  const x = m && typeof m === 'object' ? m : { present: false, reports: [] };
  const sid = String(sessionId || '');
  const rows = (Array.isArray(x.reports) ? x.reports : []).map((r) =>
    '<div class="mini-row" data-chat-vlm-report="' + esc(r.key) + '"><div class="mr-main"><div>' +
    chip(r.linked ? tr('本会话') : tr('页面自检'), r.linked ? 'ok' : 'mute') +
    ' <a class="lk" data-go="' + esc(r.href) + '">' + esc(trunc(r.name, 42)) + '</a>' +
    (r.run ? ' <span class="faint small">#' + esc(r.run) + '</span>' : '') + '</div>' +
    (r.summary ? '<div class="mr-sub small">' + esc(trunc(r.summary, 100)) + '</div>' : '') +
    '</div></div>').join('');
  return '<div class="card chat-vlm-selfcheck" data-chat-vlm-selfcheck="' + esc(sid) + '">' +
    '<div class="card-h"><span class="h-title">' + esc(tr('页面自检')) + '</span>' + chip(tr('VLM'), 'mute') + '</div>' +
    '<div class="card-b">' +
    (rows || '<div class="small faint">' + esc(tr('尚无自检报告——复杂改动后可发起一次截图自审。')) + '</div>') +
    '<div class="mr-sub small" style="margin-top:6px">' +
    '<button type="button" class="btn btn-ghost sm" data-chat-vlm-run="' + esc(sid) + '">' + esc(tr('发起页面自检')) + '</button>' +
    '<span class="faint"> ' + esc(tr('结果落 VerifyReport 对象，作为会话产物可查。')) + '</span></div>' +
    '</div></div>';
}

/* ---------- ③ 需求满足自分析 ---------- */

/** 会话转录 → 需求满足清单（纯函数，机械对照）：
 * 每条用户回合=一条需求；其后存在 assistant/agent 文本回合=「满足」，否则=「缺口」。
 * notice/tool 节点不算答复（避免把系统提示误判成「已满足」）。这是回合级机械对照，
 * 不是 LLM 语义判定——卡面显式注明供人工复核。 */
export function normalizeSatisfaction(turns, sessionId, repo) {
  const ts = Array.isArray(turns) ? turns : [];
  const items = [];
  ts.forEach((n, i) => {
    const d = n && typeof n === 'object' ? n : {};
    const kind = String(d.kind || d.role || d.author || '');
    if (kind && kind !== 'user') return;
    const text = String(d.text || d.content || '').trim();
    if (!text) return;
    const answered = ts.slice(i + 1).some((m) => {
      const md = m && typeof m === 'object' ? m : {};
      const k = String(md.kind || md.role || md.author || '');
      return (k === 'assistant' || k === 'agent') && String(md.text || md.content || '').trim() !== '';
    });
    items.push({ text: trunc(text, 120), state: answered ? 'satisfied' : 'gap' });
  });
  const gapCount = items.filter((it) => it.state === 'gap').length;
  return {
    present: Array.isArray(turns), items, gapCount,
    sessionId: String(sessionId || ''), repo: String(repo || '').trim(),
  };
}

/** 满足度卡 HTML：终态会话才渲染（调用方判 isArchived）；缺口行带一键转 issue
 * （repo 缺席=只给清单不给按钮——不硬编码仓名、不造无效深链）。 */
export function satisfactionHtml(m) {
  const x = m && typeof m === 'object' ? m : { present: false, items: [], gapCount: 0 };
  if (!x.present) return '';
  const rows = (Array.isArray(x.items) ? x.items : []).map((it) => {
    const gap = it && it.state === 'gap';
    const issue = gap && x.repo
      ? '<button type="button" class="btn btn-ghost sm" data-chat-gap-issue="' + esc(x.repo) +
        '" data-gap-title="' + esc(trunc(String(it.text || ''), 60)) +
        '" data-gap-body="' + esc(String(it.text || '')) + '">' + esc(tr('转 issue')) + '</button>'
      : (gap ? '<span class="faint small">' + esc(tr('未标注仓库，转 issue 不可用')) + '</span>' : '');
    return '<div class="mini-row" data-chat-satisfaction="' + esc(gap ? 'gap' : 'satisfied') + '">' +
      '<div class="mr-main"><div>' + chip(gap ? tr('缺口') : tr('满足'), gap ? 'warn' : 'ok') +
      ' <span>' + esc(trunc(String(it.text || ''), 90)) + '</span></div>' +
      (issue ? '<div class="mr-sub small" style="margin-top:4px">' + issue + '</div>' : '') + '</div></div>';
  }).join('');
  return '<div class="card chat-satisfaction" data-chat-satisfaction-card>' +
    '<div class="card-h"><span class="h-title">' + esc(tr('需求满足自分析')) + '</span>' +
    chip(x.gapCount ? tr(x.gapCount + ' 项缺口') : tr('无缺口'), x.gapCount ? 'warn' : 'ok') + '</div>' +
    '<div class="card-b"><div class="small faint">' +
    esc(tr('逐条对照用户需求与后续回应（按会话回合比对，供人工复核）。')) + '</div>' +
    (rows || '<div class="small faint" style="margin-top:6px">' + esc(tr('本会话无用户回合——无需求可对照。')) + '</div>') +
    '</div></div>';
}

/* ---------- 挂载与动作（会话详情页右栏，与 doc-edits/m3-chain/login 同槽族） ---------- */

/** 挂载两张出口卡：VLM 自检（读 VerifyReport 清单，读失败=诚实空态）+ 满足度（仅终态会话）。
 * hash stamp 变化即放弃过期回执（与 mountDocEdits 同口径）；动作只在挂载成功后绑一次。 */
export async function mountExit450(box, api, opts) {
  const o = opts && typeof opts === 'object' ? opts : {};
  const sessionId = String(o.sessionId || '');
  const stamp = String(o.stamp || '');
  const unchanged = () => !stamp || (typeof location === 'undefined' ? '' : location.hash) === stamp;
  const vlmSlot = box && box.querySelector ? box.querySelector('[data-chat-vlm-slot]') : null;
  if (vlmSlot && api && typeof api.request === 'function') {
    try {
      const r = await api.request('v1/objects/VerifyReport?scope=global');
      if (!unchanged()) return;
      const rows = r && r.ok && r.data ? (r.data.items || r.data.objects || r.data.reports || []) : [];
      vlmSlot.innerHTML = vlmSelfCheckHtml(normalizeVlmSelfCheck(rows, sessionId), sessionId);
    } catch { if (unchanged()) vlmSlot.innerHTML = vlmSelfCheckHtml({ present: false, reports: [] }, sessionId); }
  }
  const satSlot = box && box.querySelector ? box.querySelector('[data-chat-satisfaction-slot]') : null;
  if (satSlot && o.terminal) {
    satSlot.innerHTML = satisfactionHtml(normalizeSatisfaction(o.turns || [], sessionId, o.repo));
  } else if (satSlot) {
    satSlot.innerHTML = '';
  }
  bindExit450Actions(box, api, sessionId);
}

/** 动作绑定（事件委托，innerHTML 重绘不丢）：发起页面自检走既有人工触发路由；
 * 缺口转 issue 走既有 connectops-gh/issue-create（repo 来自按钮锚，缺席不渲染按钮）。
 * 受理回执带 run/issue 号才报告成功，失败显式 toast 因由，不静默不伪造。 */
export function bindExit450Actions(box, api, sessionId) {
  if (!box || typeof box.addEventListener !== 'function') return;
  if (box.dataset && box.dataset.exit450Bound === '1') return; // 轮询重绘不重复挂监听器
  if (box.dataset) box.dataset.exit450Bound = '1';
  box.addEventListener('click', async (ev) => {
    const t = ev.target && ev.target.closest ? ev.target.closest('[data-chat-vlm-run],[data-chat-gap-issue]') : null;
    if (!t || !api || typeof api.request !== 'function') return;
    const { toast } = await import('./modal.js');
    if (t.hasAttribute('data-chat-vlm-run')) {
      try {
        const r = await api.request('v1/workflows/daily-page-audit/runs', {
          method: 'POST', body: { reason: tr('chat 会话页面自检'), note: sessionId },
        });
        if (r && r.ok) {
          const run = (r.data && (r.data.run != null ? r.data.run : r.data.runNo)) || '';
          toast(run !== '' ? tr('页面自检已触发 #' + String(run)) : tr('页面自检已触发'), 'accent');
        } else {
          toast(tr('页面自检未受理：') + String((r && r.data && r.data.error) || tr('写面不可用')), 'error');
        }
      } catch (e) { toast(tr('页面自检失败：') + String(e && e.message || e), 'error'); }
      return;
    }
    const repo = String(t.getAttribute('data-chat-gap-issue') || '').trim();
    const title = String(t.getAttribute('data-gap-title') || '').trim();
    const body = String(t.getAttribute('data-gap-body') || '').trim();
    if (!repo || !title) return;
    try {
      const r = await api.request('v1/connectops/connectops-gh/issue-create', {
        method: 'POST', body: {
          repo, title: tr('[chat 缺口] ') + title,
          body: tr('来源会话：') + sessionId + '\n\n' + body + '\n\n' + tr('（chat 需求满足自分析标记的缺口，人工复核后关闭。）'),
        },
      });
      if (r && r.ok) {
        const no = (r.data && (r.data.number || r.data.Number)) || '';
        toast(no !== '' ? tr('已转 issue #' + String(no)) : tr('已提交 issue'), 'accent');
        t.setAttribute('disabled', '');
      } else {
        toast(tr('转 issue 未受理：') + String((r && r.data && r.data.error) || tr('写面不可用')), 'error');
      }
    } catch (e) { toast(tr('转 issue 失败：') + String(e && e.message || e), 'error'); }
  });
}
