import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listQuery } from '../core/paged-list.js';
import { objRoute } from '../render/chips.js';
import { runLink } from './work-ui.js';
import { runStatusWord } from './run-identity.js';

const t = label => esc(tr(label));
const pad = n => String(n).padStart(2, '0');
const localDate = d => [d.getFullYear(), pad(d.getMonth() + 1), pad(d.getDate())].join('-');

export function reportDay(day) {
  const start = new Date(day + 'T00:00:00');
  const end = new Date(start);
  end.setDate(start.getDate() + 1);
  return { from: start.toISOString(), until: end.toISOString() };
}

export function publishedReports(data, daily) {
  const row = item => {
    const at = new Date(item.createdAt);
    const time = Number.isFinite(+at) ? (daily ? '' : localDate(at) + ' ') +
      pad(at.getHours()) + ':' + pad(at.getMinutes()) : '';
    const route = objRoute('Report', item.scope, item.name);
    if (item.category === 'daily') {
      const preview = String(item.summary || '').split('\n').find(line => line.trim() && !line.startsWith('#'));
      return '<li><div class="report-context"><b>' + t(item.stage === 'final' ? '正式日报' : '进度快照') +
        '</b>' + (item.outcome === 'partial' ? '<span>' + t('数据未齐') + '</span>' : '') +
        (item.run ? runLink(item) : '') + '<time>' + esc(time) + '</time></div>' +
        '<a class="report-summary" href="#/' + esc(route) + '"><b>' + esc(item.title) + '</b><br>' +
        esc((preview || '').slice(0, 220)) + '</a></li>';
    }
    return '<li><div class="report-context">' +
      (item.category === 'bug' ? '<strong>' + t('缺陷报告') + '</strong>' : '') +
      (item.system ? '<span>' + esc(item.system) + '</span>' : '') +
      (daily ? runLink(item) + '<span>' + t('运行状态') + ' · ' + esc(runStatusWord(item)) + '</span>' : '') +
      '<time>' + esc(time) + '</time></div>' +
      '<a class="report-summary" href="#/' + esc(route) + '">' + esc(item.summary) + '</a></li>';
  };
  const list = items => '<ul>' + items.map(row).join('') + '</ul>';
  const reports = data.items.filter(r => r.category === 'daily');
  const bugs = data.items.filter(r => r.category === 'bug');
  const rest = data.items.filter(r => r.category !== 'bug' && r.category !== 'daily');
  return (data.partial ? '<p role="alert">' + t('部分工作报告暂不可读') + '</p>' : '') +
    (data.total ? '<div class="report-context"><b>' + t('缺陷报告') + ' ' + Number(data.bugs) +
      '</b><span>' + t('全部报告') + ' ' + Number(data.total) + '</span></div>' :
      !data.partial ? '<p class="small faint">' + t('暂无可见的工作流报告') + '</p>' : '') +
    (reports.length ? list(reports) : '') +
    (bugs.length ? '<p class="small faint">' + t('按报告计数，建单和修复情况请查看关联工单。') + '</p>' + list(bugs) : '') +
    (bugs.length && rest.length ? '<details><summary>' + t('本页其他报告') + ' · ' + rest.length +
      '</summary>' + list(rest) + '</details>' : rest.length ? list(rest) : '');
}

// Use the same read-only projection on both surfaces. Preserve this element
// across trace repaints so polling never resets the selected report page.
export function mountWorkflowReports(host, ctx, run = 0) {
  if (!host || !ctx.api?.request) return;
  const daily = !run;
  let today = localDate(new Date());
  let date = today, workflow = '', followToday = true, generation = 0;
  const current = () => host.isConnected && !ctx.signal?.aborted;
  host.className = 'workspace-surface workflow-reports';
  host.innerHTML = '<div class="workspace-section-heading"><h2>' + t(daily ? '工作流日报' : '本次运行报告') + '</h2>' +
    (daily ? '<div class="report-controls"><button type="button" data-today class="btn btn-ghost sm">' + t('今天') +
      '</button><button type="button" data-yesterday class="btn btn-ghost sm">' + t('昨天') +
      '</button><input class="inp" type="date" aria-label="' + t('报告生成日期') + '" value="' + date + '" max="' + today + '"></div>' : '') +
    '</div><div class="report-body"><div class="report-controls" data-groups></div>' +
    '<div data-published aria-live="polite"></div><div class="report-controls" data-pages></div></div>';
  const groups = host.querySelector('[data-groups]');
  const page = host.querySelector('[data-published]');
  const nav = host.querySelector('[data-pages]');
  const picker = host.querySelector('input');
  const heading = host.querySelector('.workspace-section-heading');
  function button(parent, label, fn, selected) {
    const btn = document.createElement('button');
    btn.type = 'button';
    btn.className = 'btn btn-ghost sm';
    btn.textContent = label;
    if (selected !== undefined) btn.setAttribute('aria-pressed', String(selected));
    btn.onclick = fn;
    parent.append(btn);
  }
  async function load(cursor = '', previous = []) {
    const token = ++generation;
    const filters = daily ? { ...reportDay(date), workflow } : { run };
    const path = listQuery('v1/work-reports', { view: 'workflow', ...filters, cursor }, daily ? 6 : 40);
    page.textContent = tr('读取中…');
    nav.replaceChildren();
    let response;
    try { response = await ctx.api.request(path, { signal: ctx.signal }); } catch { /* Retry below. */ }
    if (!current() || generation !== token) return;
    const data = response?.data;
    // Older servers can ignore the filter and return unrelated reports.
    if (!response?.ok || data?.view !== 'workflow' || !Array.isArray(data.items) ||
        data.items.some(r => run ? r.run !== run : workflow && r.workflow !== workflow)) {
      groups.replaceChildren();
      page.textContent = tr([401, 403].includes(response?.status) ? '无权查看工作流报告' : '工作流报告暂不可读');
      button(nav, tr('重试'), () => load(cursor, previous));
      return;
    }
    if (daily) {
      groups.replaceChildren();
      const choices = Object.entries(data.groups || {}).filter(([key]) => key).sort(([a], [b]) => a.localeCompare(b));
      if (choices.length > 1 || workflow) {
        for (const [key, count] of [['', null], ...choices]) {
          button(groups, key ? key + ' · ' + count : tr('全部工作流'), () => {
            workflow = key;
            void load();
          }, key === workflow);
        }
      }
    }
    page.innerHTML = publishedReports(data, daily);
    if (previous.length) button(nav, tr('上一页'), () => load(previous.at(-1), previous.slice(0, -1)));
    if (data.hasMore && data.nextCursor) button(nav, tr('下一页'), () => load(data.nextCursor, [...previous, cursor]));
    if (data.partial) button(nav, tr('重试'), () => load(cursor, previous));
  }
  button(heading.querySelector('.report-controls') || heading, tr('刷新'), () => load());
  if (daily) {
    const select = value => {
      followToday = value === today;
      picker.value = date = value;
      workflow = '';
      groups.replaceChildren();
      void load();
    };
    host.querySelector('[data-today]').onclick = () => {
      today = picker.max = localDate(new Date());
      select(today);
    };
    host.querySelector('[data-yesterday]').onclick = () => {
      const d = new Date();
      d.setDate(d.getDate() - 1);
      select(localDate(d));
    };
    picker.onchange = () => {
      if (picker.value && picker.validity.valid) select(picker.value);
      else picker.value = date;
    };
    const timer = setInterval(() => {
      if (!current()) return clearInterval(timer);
      const now = localDate(new Date());
      if (today === now) return;
      picker.max = today = now;
      if (followToday) select(today);
    }, 60000);
    ctx.signal?.addEventListener('abort', () => clearInterval(timer), { once: true });
    timer.unref?.();
  }
  return load();
}
