import { esc } from '../core/format.js';

const states = [
  ['completed', '已完成'], ['pending_kol_sign', '待 KOL 签署'],
  ['pending_finance_approval', '待财务审批'], ['draft', '草稿'],
  ['rejected', '已拒绝'], ['voided', '已作废'], ['other', '其他'],
];
const number = n => n.toLocaleString('zh-CN');
const share = (value, total) => total ? Number((100 * value / total).toFixed(1)) + '%' : '—';

export function contractSummary(data, period) {
  const count = key => data.status[key]?.[period] ?? 0;
  const total = states.reduce((sum, [key]) => sum + count(key), 0);
  const completed = count('completed');
  const pending = count('pending_kol_sign') + count('pending_finance_approval');
  const metrics = [['合同总数', number(total)], ['待签署或审批', number(pending)],
    ['已完成', number(completed)], ['完成率', share(completed, total)]];
  const rows = states.filter(([key]) => key !== 'other' || count(key)).map(([key, label]) => {
    const n = count(key);
    return `<div class="kol-row"><span>${label}</span>
      <progress aria-label="${label}" class="kol-${key}" value="${n}" max="${total || 1}"></progress>
      <strong>${number(n)}</strong><span>${share(n, total)}</span></div>`;
  }).join('');
  const time = new Date(data.at).toLocaleString('zh-CN', { timeZone: 'Asia/Shanghai', hour12: false });
  return `<dl class="workspace-surface kol-metrics">${metrics.map(([k, v]) =>
    `<div><dt>${k}</dt><dd>${v}</dd></div>`).join('')}</dl>
    <section class="workspace-surface kol-breakdown">
      <h2>合同状态分布</h2>${total ? rows : '<p>所选时段没有新建合同。</p>'}
    </section>
    <footer>${esc(time)} 更新（北京时间） · 已排除删除记录</footer>`;
}

export function renderKOL(el, ctx, page) {
  el.innerHTML = `<div class="view-inner workspace-page kol-view">
    <div class="kol-head"><h1>${esc(page.name)}</h1>
      <a href="${esc(page.url)}" target="_blank" rel="noopener noreferrer">打开合同系统 ↗</a>
    </div>
    <div class="kol-tools">
      <div role="group" aria-label="合同创建时间">
        <button type="button" data-period="all" aria-pressed="true">全部</button>
        <button type="button" data-period="days30" aria-pressed="false">近 30 天</button>
        <button type="button" data-period="days7" aria-pressed="false">近 7 天</button>
      </div>
      <button type="button" class="btn btn-secondary sm" data-refresh>刷新</button>
    </div>
    <p>按创建时间筛选，显示合同当前状态。完成率为已完成合同占所选合同的比例。</p>
    <div data-summary aria-live="polite"></div>
  </div>`;
  const outlet = el.querySelector('[data-summary]');
  const refresh = el.querySelector('[data-refresh]');
  const periods = el.querySelectorAll('[data-period]');
  let data, period = 'all';
  const draw = () => { outlet.innerHTML = contractSummary(data, period); };
  for (const button of periods) button.onclick = () => {
    period = button.dataset.period;
    for (const option of periods) option.setAttribute('aria-pressed', String(option === button));
    if (data) draw();
  };
  async function load() {
    refresh.disabled = true;
    data = null;
    outlet.textContent = '正在读取合同汇总…';
    const result = await ctx.api.request('v1/system-pages/sybran-kol-contract/observation', { signal: ctx.signal });
    if (ctx.signal?.aborted) return;
    refresh.disabled = false;
    if (!result.ok || !result.data?.status) {
      outlet.textContent = result.status === 403 ? '当前账号没有 KOL 合同观测权限。' : '暂时无法读取合同汇总，请稍后刷新。';
      return;
    }
    data = result.data;
    draw();
  }
  refresh.onclick = load;
  return load();
}
