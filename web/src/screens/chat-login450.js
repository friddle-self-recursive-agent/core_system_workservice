/* chat-login450.js —— chat 登录引导卡（#450 G1：codex OAuth 授权的 chat 引导与 API-key 代录）。
 *
 * 数据面：GET /v1/workflows/runs/{run}/agent-cli-login（引导态投影——active/hint/loginUrl/
 * secretRef）。两条完成路：
 *   ① 用户点 loginUrl 自行 OAuth（浏览器回调）——本卡轮询重探（POST 代录通路以探活收口，
 *      探活转绿后端自动清态+run 续行；前端只刷新视图）；
 *   ② 用户在 chat 内粘贴 API key——POST /v1/workflows/runs/{run}/agent-cli-login {apiKey}
 *      （受理即吞值，回执零 key；服务端落 secretstore→固定 argv codex login→探活复核→清态）。
 *
 * 挂载点：会话详情页右栏（与 doc-edits/m3-chain 同挂载点族——chat-apply.js 调 mount）。
 * 纯函数零 DOM 直测（normalizeLoginGuide/loginGuideHtml）与 chat-m3-chain.js 同风格。
 */
import { esc } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

/** GET agent-cli-login 载荷 → 视图模型。纯函数：缺席/非引导态={active:false}。 */
export function normalizeLoginGuide(data) {
  const d = data && typeof data === 'object' ? data : {};
  const active = d.active === true;
  const secretRef = String(d.secretRef || '').trim();
  return {
    active,
    run: d.run != null ? String(d.run) : '',
    kind: String(d.kind || '').trim(),
    hint: String(d.hint || '').trim(),
    loginUrl: String(d.loginUrl || '').trim(),
    // 代录面缺席=secretRef 空（装配层未注入探活锚）——只给路径①，不给 ②（诚实词形）。
    canRecord: active && !!secretRef,
  };
}

/** 登录引导卡 HTML（纯函数）：非内容审批同族具名词形——缺的是「登录态」，不是内容审批；
 * 两条完成路并列；代录面缺席=路 ② 不出现（不占位不冒充）。 */
export function loginGuideHtml(m) {
  const x = m && typeof m === 'object' ? m : { active: false };
  if (!x.active) return '';
  const url = x.loginUrl
    ? '<a class="lk" href="' + esc(x.loginUrl) + '" target="_blank" rel="noopener">' + esc(tr('打开登录页完成授权')) + '</a>' +
      '<span class="faint small">（' + esc(tr('完成后本卡自动续行')) + '）</span>'
    : '<span class="faint small">' + esc(tr('登录页由宿主侧透出——缺席时在终端完成 codex login')) + '</span>';
  const record = x.canRecord
    ? '<div class="mr-sub small" style="margin-top:4px">' +
      '<button type="button" class="btn btn-ghost sm" data-chat-login-record="' + esc(x.run) + '">' + esc(tr('粘贴 API key 代录')) + '</button>' +
      '<span class="faint"> ' + esc(tr('—— key 落服务端秘密存储，零回显')) + '</span></div>'
    : '';
  return '<div class="card chat-login-guide" data-chat-login-guide="' + esc(x.run) + '">' +
    '<div class="card-h"><span class="h-title">' + esc(tr('openai CLI 登录')) + '</span>' +
    chip(tr('待你操作'), 'warn') + '</div>' +
    '<div class="card-b"><div class="mr-main"><div>' +
    esc(x.hint || tr('openai CLI（codex 类）未登录——OAuth 需浏览器回调，chat 内无法直接完成')) +
    '</div><div class="mr-sub small" style="margin-top:4px">① ' + url + '</div>' +
    record +
    '</div></div></div>';
}

/* ---------- 挂载与事件（会话详情页右栏） ---------- */

/** 拉引导态并渲染进挂载点（读失败=卡槽空——不冒充）。轮询由调用方（chat 详情刷新拍）驱动。 */
export async function mountLoginGuide(box, api, stamp) {
  const slot = box && box.querySelector ? box.querySelector('[data-chat-login-slot]') : null;
  if (!slot || !api || typeof api.request !== 'function') return;
  // 候选 run：本轮会话可见的 agent-cli 挂起 run（/v1/workflows/agent-cli-spawns 投影倒序
  // 找 started/completed 前的 loginRequired 行——缺席投影=卡槽空，诚实缺席）。
  let candidateRun = '';
  try {
    const sp = await api.request('v1/workflows/agent-cli-spawns');
    const rows = sp && sp.ok && sp.data ? (sp.data.records || []) : [];
    const hit = rows.filter((r) => r && String(r.status || '') !== 'stale')
      .find((r) => String(r.loginUrl || '') !== '' || String(r.failureEdge || '') === '');
    if (hit && hit.run != null) candidateRun = String(hit.run);
  } catch { /* 投影面缺席=卡槽空 */ }
  if (!candidateRun) { slot.innerHTML = ''; return; }
  let res;
  try {
    res = await api.request('v1/workflows/runs/' + encodeURIComponent(candidateRun) + '/agent-cli-login');
  } catch { slot.innerHTML = ''; return; }
  if ((typeof location !== 'undefined' ? location.hash : '') !== stamp) return; // 过期回执放弃
  const m = normalizeLoginGuide(res && res.ok ? res.data : null);
  if (!m.active) { slot.innerHTML = ''; return; }
  const { loginGuideHtml } = await import('./chat-login450.js');
  slot.innerHTML = loginGuideHtml(m);
  // #450 G1 收尾：代录按钮接线（此前只渲染无 handler=死控件）——每张卡重绘后按锚绑定。
  slot.querySelectorAll('[data-chat-login-record]').forEach((btn) => {
    btn.addEventListener('click', () => {
      void openKeyRecordModal(btn.getAttribute('data-chat-login-record'), api);
    });
  });
}

/** 输入弹窗：粘贴 API key → POST 代录（零回显；失败 toast 因由）。返回是否受理成功。 */
export async function openKeyRecordModal(run, api) {
  const { htmlModal, toast } = await import('./modal.js');
  const node = document.createElement('div');
  node.innerHTML = '<div class="small" style="margin-bottom:8px">' +
    esc(tr('粘贴 openai API key（sk-…）——落服务端秘密存储并执行 codex login 代录；完成后 run 自动续行。')) +
    '</div><input type="password" class="inp" data-login-key-input style="width:100%" autocomplete="off" placeholder="sk-…" />';
  let ok = false;
  const p = htmlModal({ title: tr('API key 代录'), node, holder: node });
  const input = node.querySelector('[data-login-key-input]');
  const submit = async () => {
    const key = String(input && input.value || '').trim();
    if (!key) return;
    try {
      const res = await api.request('v1/workflows/runs/' + encodeURIComponent(String(run)) + '/agent-cli-login',
        { method: 'POST', body: { apiKey: key } });
      if (res && res.ok) {
        ok = true;
        toast(tr('代录完成——run 续行中'), 'accent');
        input.value = '';
        document.querySelector('[data-cc-modal-x]') && document.querySelector('[data-cc-modal-x]').click();
      } else {
        const msg = res && res.data && res.data.error ? res.data.error : tr('代录失败（引导态保持）');
        toast(esc(msg), 'error');
      }
    } catch (e) {
      toast(esc(String(e && e.message || e)), 'error');
    }
  };
  input && input.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); void submit(); } });
  await p;
  return ok;
}
