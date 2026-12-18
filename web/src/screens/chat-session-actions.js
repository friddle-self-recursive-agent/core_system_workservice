import { attachChatBenchmark } from './chat-benchmark.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { reviewIssueURL } from './chat-links.js';
import { CHAT, faces } from './chat-state.js';
import { refreshState } from './chat-stream.js';
import { confirmModal, htmlModal, toast } from './modal.js';

export async function startChatVisualCheck(el, ctx) {
  const sid = CHAT.sessionId;
  if (!sid || typeof ctx.api?.triggerWorkflow !== 'function') return;
  const accepted = await confirmModal({
    title: tr('开始页面自检'),
    body: esc(tr('检查配置中的页面并生成视觉报告。结果会关联到当前会话。')),
    confirmText: tr('开始'),
  });
  if (!accepted || CHAT.sessionId !== sid) return;
  let res;
  try {
    res = await ctx.api.triggerWorkflow('chat-page-self-check', { involved: 'Session/cored/' + sid });
  } catch { /* Report a failed request below. */ }
  const run = Number(res?.data?.run);
  if (!res?.ok || run <= 0 || !Number.isFinite(run)) {
    toast(esc(res?.status === 404 ? tr('页面自检工作流未安装。') :
      tr('页面自检未启动。') + ' ' + String(res?.data?.error || '')), 'error');
    return;
  }
  const slot = el.querySelector('[data-cc-note]');
  if (slot && CHAT.sessionId === sid) {
    slot.innerHTML = '<a href="#/wf/chat-page-self-check/r/' + encodeURIComponent(run) +
      '">' + esc(tr('查看本次页面自检')) + ' #' + esc(run) + '</a>';
  }
}

export async function openChatReview(ctx) {
  const sid = CHAT.sessionId;
  if (!sid || typeof ctx.api?.request !== 'function') return;
  const panel = document.createElement('div');
  panel.textContent = tr('正在分析会话记录…');
  void htmlModal({ title: tr('需求复盘'), node: panel });
  if (!panel.isConnected) return;
  let response;
  try {
    response = await ctx.api.request('v1/chat/sessions/' + encodeURIComponent(sid) + '/review', {
      method: 'POST', timeout: 125000,
    });
  } catch { /* Show the retry message below. */ }
  if (!panel.isConnected || CHAT.sessionId !== sid) return;
  if (!response?.ok || !Array.isArray(response.data?.items)) {
    panel.textContent = response?.data?.error || tr('复盘未完成，请稍后重试。');
    return;
  }
  const statusNames = { met: '已满足', gap: '有缺口', unverified: '待核实' };
  const rows = response.data.items;
  panel.innerHTML = rows.length ? '<ol>' + rows.map((row) =>
    '<li><b>' + esc(tr(statusNames[row.status] || '待核实')) + ' · ' + esc(row.requirement) +
    '</b><p>' + esc(row.evidence) + '</p></li>').join('') + '</ol>' : '<p>' + esc(tr('会话中没有明确的交付需求。')) + '</p>';
  attachChatBenchmark(panel, ctx, sid, response.data);
  const open = rows.filter((row) => row.status !== 'met');
  if (open.length && navigator.clipboard?.writeText) {
    const button = document.createElement('button');
    button.type = 'button';
    button.className = 'btn btn-secondary sm';
    button.textContent = tr('复制提单草稿');
    button.addEventListener('click', () => {
      const text = open.map((row) => '- ' + row.requirement + '\n  ' + row.evidence).join('\n');
      navigator.clipboard.writeText(text).then(() => toast(esc(tr('已复制')), 'accent'))
        .catch(() => toast(esc(tr('复制失败，请手动选取文字。')), 'error'));
    });
    panel.appendChild(button);
  }
  if (open.length) {
    const issue = document.createElement('div');
    issue.className = 'small';
    issue.innerHTML = '<label>' + esc(tr('目标仓库')) +
      ' <input class="inp" data-review-repo placeholder="owner/repo" autocomplete="off"></label> ' +
      '<a class="lk" target="_blank" rel="noopener noreferrer" aria-disabled="true">' +
      esc(tr('在 GitHub 打开提单草稿')) + '</a>';
    const repo = issue.querySelector('[data-review-repo]');
    const link = issue.querySelector('a');
    repo.addEventListener('input', () => {
      const href = reviewIssueURL(repo.value, open);
      if (href) link.setAttribute('href', href);
      else link.removeAttribute('href');
      link.setAttribute('aria-disabled', String(!href));
    });
    panel.appendChild(issue);
  }
}

export function openChatSecretInput(el, ctx) {
  const choices = CHAT.state?.inputSecrets;
  const sid = CHAT.sessionId;
  if (!sid || !Array.isArray(choices) || !choices.length || typeof ctx.api?.request !== 'function') return;
  const form = document.createElement('form');
  const options = choices.map((choice, i) => '<option value="' + i + '">' +
    esc(choice.name + ' · #' + choice.run) + '</option>').join('');
  form.innerHTML = '<label>' + esc(tr('凭据')) + ' <select class="inp" name="choice">' + options + '</select></label>' +
    '<label>' + esc(tr('凭据值')) + ' <input class="inp" name="value" type="password" required autocomplete="off"></label>' +
    '<p class="small" role="status"></p><button class="btn btn-primary sm" type="submit">' + esc(tr('保存')) + '</button>';
  const secret = form.elements.namedItem('value');
  const submit = form.querySelector('button[type="submit"]');
  const status = form.querySelector('[role="status"]');
  form.addEventListener('submit', async (event) => {
    event.preventDefault();
    if (submit.disabled || CHAT.sessionId !== sid) return;
    const choice = choices[Number(form.elements.namedItem('choice').value)];
    const value = secret.value;
    if (!choice || !value.trim()) return;
    secret.value = '';
    submit.disabled = true;
    try {
      const response = await ctx.api.request('v1/sessions/' + encodeURIComponent(sid) + '/input-secret', {
        method: 'POST', body: { run: choice.run, secretRef: choice.secretRef, value },
      });
      if (response?.ok) {
        form.closest('.chat-modal')?.querySelector('[data-cc-modal-x]')?.click();
        toast(esc(tr('凭据已保存，等待运行自动恢复。')), 'accent');
        const f = faces();
        if (f && CHAT.sessionId === sid) void refreshState(el, f);
        return;
      }
      status.textContent = tr('凭据未保存，请确认运行状态和权限后重试。');
    } catch {
      status.textContent = tr('凭据未保存，请检查连接后重试。');
    } finally {
      submit.disabled = false;
    }
  });
  void htmlModal({ title: tr('录入运行凭据'), node: form });
  if (form.isConnected) secret.focus();
}

export function openActiveChatRules() {
  const rules = CHAT.state?.chatRules;
  const active = Array.isArray(rules?.active) ? rules.active : [];
  const list = active.map((rule) => '<li>' + esc(rule.scope === 'builtin' ? rule.name :
    'Rule/' + rule.scope + '/' + rule.name) + '</li>').join('');
  const note = [rules?.truncated && tr('部分规则超出装配上限'), rules?.unloaded && tr('部分规则读取失败')]
    .filter(Boolean).map((message) => '<p>' + esc(message) + '</p>').join('');
  void htmlModal({ title: tr('当前生效规则'), html: '<ul>' + list + '</ul>' + note });
}
