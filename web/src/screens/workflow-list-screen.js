import { displayButton, editDisplay, displayDescription } from './workflow-display.js';
import { currentIsAdmin } from '../core/admin.js';
import { clearEndedRuns } from './space-cleanup.js';
import { filterBar, filterSearch } from '../render/list-filters.js';
/* workflow-list-screen.js —— 工作流列表屏（在册清单 + 运行记录 + 模板）与运行记录单条删除流。
 * 2026-12-02 R-ENG-7 拆分：workflows.js 已 959 行（>800 红线）——列表屏原样搬出，
 * 语义零变化（同函数名同行为，导出 listScreen / deleteRunFlow 供 workflows.js 入口调用）。
 * 依赖单向：本模块只读 parts/runs-ui/manage 等叶子件，不被它们反引用。 */
import { esc, fmtAbs, trunc } from '../core/format.js';
import { humanWord } from '../core/human-words.js';
import { activityPanel } from './system-activity.js';
import { workFilters } from './work-ui.js';
import { RUN_TERMINAL, runStatusWord } from './run-identity.js';
import { chip, chipGo, screenHead } from '../render/chips.js';
import { confirmModal, toast } from './modal.js';
import { t as tr } from '../core/i18n.js';
import { catalogLabel, catalogRows } from './workflow-catalog.js';
import { oneShotDialog } from './one-shot.js';
import { performRunAction } from './run-actions.js';
import { sortRunsDesc, filterRunsOf } from './issue125-ui.js';
import { templatesSectionHtml, REG_CLS, wfDesignRoute } from './workflow-parts.js';
import { wfTabNames, wfTabsHtml, wfPagerHtml, wfPageSlice, wfRunsQuery, wfRunRowHtml, wfRunningCount } from './workflow-runs-ui.js';
import { wfEnabledOf } from './workflow-manage.js';
import { wfHasEventTriggers, openManualRunPanel, runManualTrigger, wfManualRunBtnHtml } from './workflow-actions.js';

const hashOf = () => (typeof location !== 'undefined' ? location.hash : '');
const defaultWorkflowTitles = {
  'core-system-developer-loop': '研发迭代',
  'simple-task': '普通任务',
  'install-task': '安装任务',
  'gh-issue-trigger': 'GitHub 问题处理',
  'chat-page-self-check': '会话页面自检',
  'builtin-devops-core': '运维处理',
  'runtime-artifact-cleanup': '历史记录清理',
};

const workflowLabel = row => tr(defaultWorkflowTitles[row.workflow || row.name] || '');
const runSearchText = row => workflowLabel(row) + ' ' +
  runStatusWord({ ...row, status: row.status || row.state || row.phase });

/** 列表三区（§19.3）：在册注册表（GET /v1/workflows 现读）∪ 运行记录（GET /v1/workflows/runs
 * 现读+快照 runs 聚合并显去重）∪ 模板三卡。快照不带 workflows 键=旧假空态根因——此处全部走实际面。 */
export function listScreen(el, ctx) {
  const qp = new URLSearchParams((hashOf().split('?')[1]) || '');
  const state = { status:qp.get('status')||'',scope:qp.get('scope')||'',system:qp.get('system')||'',sort:qp.get('sort')==='event'?'event':'time',
    run:qp.get('run')||'',rows: [], attention: [], filter: qp.get('wf') || '', q: qp.get('q') || '', err: '', loading: true, page: Math.max(1, Number(qp.get('page')) || 1), size: Number(qp.get('size')) === 50 ? 50 : 25,
    // #376 清理 job tab：tab 位 + 历史名/截断元数据 + 清理登记表（本页会话留痕）。
    find: '', tab: ['list', 'cleanup'].includes(qp.get('tab')) ? qp.get('tab') : 'runs', cleanup: { hist: [] }, ledger: [], reg: [],
    // proposal judge-run-visibility：仅判定 run 默认可见性（服务端证据+scheme 形态随载荷根
    // judgeOnly 投影；collapse=true 时本页默认收起仅判定运行——本会话内 toggle 展开不持久）。
    judgeCollapse: false, judgeMode: '', showJudgeOnly: !!qp.get('run') };
  const snapRuns = ctx.store.runs().slice(0, 8); // 快照聚合 recent（并显去重——缺键=空数组不装假）
  let recentRows = null;
  const syncUrl = () => {
    if (typeof history === 'undefined' || !history.replaceState) return;
    const query = new URLSearchParams(wfRunsQuery(state.filter, state.page, state.size));
    if (state.q) query.set('q', state.q);
    for (const key of ['scope','system','run','status']) if(state[key]) query.set(key,state[key]);
    if (state.sort==='event') query.set('sort','event');
    if (state.tab !== 'runs') query.set('tab', state.tab);
    history.replaceState(null, '', hashOf().split('?')[0] + (query.size ? '?' + query : ''));
  };
  const paintRuns = () => {
    if (ctx.signal?.aborted) return;
    const slot = el.querySelector('[data-wf-runs]');
    if (!slot) return;
    const active = slot.ownerDocument?.activeElement;
    const railScroll = slot.querySelector('.wf-rail')?.scrollTop || 0;
    const selection = active?.matches?.('[data-wf-q],[data-wf-find]') && slot.contains(active)
      ? [active.selectionStart, active.selectionEnd] : null;
    const remote=state.remote;
    const seen = new Set();
    const merged = [];
    for (const r of remote ? state.rows : state.rows.concat(state.q && recentRows ? recentRows : [], snapRuns)) {
      const k = String((r && (r.workflow || r.name)) || '') + '#' + String(r && (r.run != null ? r.run : (r.no != null ? r.no : '')));
      if (!remote && state.status && r?.status !== state.status) continue;
      if (seen.has(k)) continue;
      seen.add(k);
      merged.push(r);
    }
    const wfNames = remote ? Object.keys(remote.workflowCounts).filter(Boolean).sort() : wfTabNames(merged);
    const runningOf = (name) => remote ? remote.runningCounts?.[name]||0 : wfRunningCount(merged, name);
    const matches = remote ? merged : filterRunsOf(merged, '', state.q, runSearchText);
    const all = remote ? merged : sortRunsDesc(filterRunsOf(matches, state.filter));
    // proposal judge-run-visibility：收起态默认滤掉仅判定运行（collapse=false=管理员声明
    // default-visible 或服务端未投影——完整列表零翻转；展开 toggle 本会话内有效）。
    const judgeHidden = remote ? remote.judgeOnly?.hidden||0 : state.judgeCollapse ? all.filter((r) => r && r.judgeOnly).length : 0;
    const visible = judgeHidden && !state.showJudgeOnly ? all.filter((r) => !(r && r.judgeOnly)) : all;
    const sliced = remote ? {rows:merged,page:remote.page,pages:remote.pages} : wfPageSlice(visible, state.page, state.size);
    const total = remote?.total ?? visible.length;
    if (!state.loading) state.page = sliced.page;
    const pages = sliced.pages;
    const shown = sliced.rows;
    if (state.loading && !all.length && !slot.querySelector('[data-wf-q]')) return;
    const pager = wfPagerHtml(state.page, pages, total, state.size, state.filter);
    // 2026-12-01 用户令「运行记录中左右：左是 workflow，右是 run」——左 rail + 右表（R-UX-11 主轴双栏）。
    const countOf = name => !remote ? filterRunsOf(matches,name).length : name ?
      remote.workflowCounts[name]||0 : Object.values(remote.workflowCounts).reduce((n,c)=>n+c,0);
    const dimensions = `<form class="work-filters" data-wf-dimensions>
      ${workFilters(state,remote?.facets,['scope','system'])}
      <label>${esc(tr('状态'))}<select class="inp" name="status">
        <option value="">${esc(tr('全部状态'))}</option>
        ${['queued','triggered','running','suspended','paused','failed','converged', 'canceled', 'cancelled','error','done','success','ok'].map(value => {
          const word = value === 'suspended' ? tr('等待中') : ['canceled','cancelled'].includes(value) ? tr('已取消') : runStatusWord({status:value});
          if (['canceled','cancelled','error','done','success','ok'].includes(value) && !remote?.facets?.status?.[value] && value !== state.status) return '';
          return `<option value="${value}" ${state.status===value?'selected':''}>${esc(word)}${['canceled','cancelled','error','done','success','ok'].includes(value)?' · '+value:''}</option>`;
        }).join('')}
      </select></label>
      <label>${esc(tr('排序'))}<select class="inp" name="sort">
        <option value="time">${esc(tr('时间倒序'))}</option>
        <option value="event" ${state.sort==='event'?'selected':''}>${esc(tr('按事件排序'))}</option>
      </select></label>
      <button class="btn btn-secondary sm">${esc(tr('筛选'))}</button>
      ${state.run?'<span class="chip tiny mute">#'+esc(state.run)+'</span>':''}
      ${state.scope||state.system||state.status||state.run||state.sort!=='time'?'<a class="lk" href="#/workflows">'+esc(tr('清除筛选'))+'</a>':''}
    </form>`;
    const allRuns = ![state.filter, state.q, state.scope, state.system, state.status, state.run].some(Boolean);
    slot.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('最近运行')) + '</span><span class="h-right">' +
      (allRuns && currentIsAdmin() && !state.err && !state.loading && total ?
        '<button type="button" class="btn btn-ghost btn-danger sm" data-wf-clear-ended' +
          (state.clearingEnded ? ' disabled' : '') + '>' + esc(tr('清理已结束')) + '</button>' : '') +
      '<button type="button" class="btn btn-secondary sm" data-wf-refresh title="' + esc(tr('重新读取清单与运行记录（HTTP，非实时）')) + '">↻ ' + esc(tr('刷新')) + '</button></span></div><div class="card-b">' +
      '<div class="wf-runs-split">' +
      '<div class="wf-runs-side">' + wfTabsHtml(wfNames, state.filter, runningOf, countOf, name => state.titles?.get(name) || workflowLabel({name}) || name) + '</div>' +
      '<div class="wf-runs-main">' + activityPanel(state.systems, state.system) + dimensions +
      filterBar({},
      // opt-46③：读失败时不能显示「0 条」——那会让用户以为数据没了。读失败就说读失败。
      (state.err
        ? chip(tr('运行记录读取失败'), 'warn')
        : chip((state.loading ? tr('正在加载…') : total + tr(' 条运行记录')) +
            (judgeHidden ? tr('（已收起 ') + judgeHidden + tr(' 条仅判定）') : '') +
            (state.filter ? tr('（已过滤）') : ''), 'mute')) +
      (judgeHidden
        ? '<button type="button" class="btn btn-secondary sm" data-wf-show-judge title="' +
          esc(tr('仅判定运行=judge 判「不动手」即收敛的事件父运行')) + '">' +
          esc(state.showJudgeOnly ? tr('收起仅判定运行') : tr('显示仅判定运行（') + judgeHidden + tr(' 条）')) + '</button>'
        : '') +
      filterSearch({ label: tr('搜索运行'), attrs: 'data-wf-q', value: state.q, placeholder: tr('搜索运行：工作流 / 对象 / 状态') }) +
      (state.filter ? chipGo(tr('清除过滤：') + state.filter, 'workflows', 'warn', true, tr('清除过滤并回全表')) : '')) +
      (state.err ? '<div class="small faint mb-15">' + esc(tr('运行记录暂不可读（')) + esc(state.err) + esc(tr('）——下表仅概览行。')) + '</div>' : '') +
      (shown.length
        ? '<div class="table-responsive wf-table-scroll" role="region" tabindex="0" aria-label="' + esc(tr('运行记录')) + '">' +
          '<table class="tbl"><thead><tr><th>#</th><th>' + esc(tr('工作流')) + '</th><th>' +
            esc(tr('状态')) + '</th><th>' + esc(tr('耗时')) + '</th><th>' + esc(tr('阶段')) +
            '</th><th>' + esc(tr('开始')) + '</th><th>' + esc(tr('涉及')) + '</th></tr></thead><tbody>' +
          shown.map((row) => wfRunRowHtml(row, state.titles?.get(row.workflow) || workflowLabel(row))).join('') +
          '</tbody></table></div>'
        : '<div class="small faint">' + esc(state.err
            ? tr('运行记录读取失败（') + state.err + tr('）——不是没有数据，是这一屏没读到；点右上「刷新」重试。')
            : (state.loading ? tr('正在读取运行记录…') : state.q ? tr('没有匹配的运行记录，请更换关键词。') : state.filter ? tr('该工作流暂无运行记录。') : tr('暂无运行记录。'))) + '</div>') +
      (shown.length ? pager : '') +
      '</div></div></div></div>';
    const choose = slot.querySelector('[data-wf-find]');
    choose.value = state.find;
    if (selection) {
      const search = slot.querySelector(active.matches('[data-wf-find]') ? '[data-wf-find]' : '[data-wf-q]');
      search?.focus({ preventScroll: true });
      search?.setSelectionRange(...selection);
    }
    syncUrl();
    const refreshPage=()=>{ if (remote) void loadRuns(); else paintRuns(); };
    const form=slot.querySelector('[data-wf-dimensions]');
    form.onsubmit=event=>{
      event.preventDefault();
      for(const key of ['scope','system','status','sort'])state[key]=form.elements.namedItem(key).value.trim();
      state.page=1;
      state.run='';
      void loadRuns();
    };
    form.querySelectorAll('select').forEach(select => { select.onchange=()=>form.requestSubmit(); });
    slot.querySelectorAll('[data-run-action]').forEach(button => {
      button.addEventListener('click', event => {
        event.preventDefault();
        event.stopPropagation();
        const run = shown.find(row => String(row.run) === button.dataset.runId);
        void performRunAction(button, run, ctx, loadRuns);
      });
    });
    slot.querySelectorAll('[data-run-display]').forEach(button => {
      button.onclick = event => {
        event.stopPropagation();
        const run = shown.find(r => String(r.run) === button.dataset.runDisplay);
        if (run) void editDisplay(ctx, run, 'run', change => {
          Object.assign(run, change);
          paintRuns();
          void loadRuns();
        });
      };
    });
    const rail = slot.querySelector('.wf-rail');
    const filterTabs = () => {
      const term = state.find.trim().toLowerCase();
      let matched = false;
      slot.querySelectorAll('[data-wf-tab]').forEach(button => {
        const {wfTab, wfLabel} = button.dataset;
        button.hidden = !!wfTab && ![wfTab, wfLabel].some(value => value.toLowerCase().includes(term));
        if (wfTab && !button.hidden) matched = true;
      });
      slot.querySelector('[data-wf-no-match]').hidden = !term || matched;
    };
    filterTabs();
    rail.scrollTop = railScroll;
    choose.oninput = () => {
      state.find = choose.value;
      filterTabs();
      rail.scrollTop = 0;
    };
    slot.querySelectorAll('[data-wf-tab]').forEach((b) => b.addEventListener('click', () => {
      state.filter = String(b.dataset.wfTab || '');
      state.page = 1;
      refreshPage();
    }));
    slot.querySelectorAll('[data-wf-page]').forEach((b) => b.addEventListener('click', () => {
      state.page = Math.min(pages, Math.max(1, b.dataset.wfPage === 'next' ? state.page + 1 : state.page - 1));
      refreshPage();
    }));
    /* proposal judge-run-visibility：仅判定运行展开/收起 toggle（本会话内有效——默认行为
     * 归 scheme runGovernance.judgeOnlyVisibility 声明面承载，前端不落本地持久）。 */
    const judgeBtn = slot.querySelector('[data-wf-show-judge]');
    if (judgeBtn) judgeBtn.addEventListener('click', () => {
      state.showJudgeOnly = !state.showJudgeOnly;
      state.page = 1;
      refreshPage();
    });
    /* 行内删除按钮就地绑：行本身带 data-go（点行看详情），冒泡到 root 会先被行跳转吞掉——
     * 停止冒泡后自行跑删除流程（2026-12-02 实测：仅靠 data-nogo 拦不住行跳转）。 */
    slot.querySelectorAll('[data-wf-run-del]').forEach((b) => {
      b.addEventListener('click', (ev) => {
        ev.preventDefault();
        ev.stopPropagation();
        deleteRunFlow(String(b.getAttribute('data-wf-run-del') || ''), ctx);
      });
    });
    const refreshBtn = slot.querySelector('[data-wf-refresh]');
    if (refreshBtn) refreshBtn.addEventListener('click', () => { void loadReg(); void loadRuns(); });
    const clear = slot.querySelector('[data-wf-clear-ended]');
    if (clear) clear.onclick = async () => {
      if (state.clearingEnded || state.cleaning) return;
      clear.disabled = state.clearingEnded = true;
      try {
        if (await clearEndedRuns(ctx)) {
          state.page = 1;
          recentRows = null;
          snapRuns.length = 0;
          void loadReg();
          void loadCleanup();
          await loadRuns();
        }
      } catch (err) {
        if (!ctx.signal?.aborted) {
          toast(esc(err.message), 'error');
          void loadRuns();
        }
      } finally {
        state.clearingEnded = false;
        const button = slot.querySelector('[data-wf-clear-ended]');
        if (button) button.disabled = false;
      }
    };
    const sizeSel = slot.querySelector('[data-wf-size]');
    if (sizeSel) sizeSel.addEventListener('change', () => {
      state.size = Number(sizeSel.value) || 25;
      state.page = 1;
      refreshPage();
    });
  };
  el.innerHTML = '<div class="view-inner workspace-page">' +
    screenHead(tr('流程运行'), tr('查看执行记录、管理工作流定义'),
      chipGo(tr('设计文档'), wfDesignRoute(), 'mute', true, tr('查看工作流设计说明')) + ' ' +
      '<button class="btn btn-primary sm" data-wf-one-shot>' + esc(tr('一次性任务')) + '</button>' +
      '<button class="btn btn-secondary sm" hidden data-wf-create>' + esc(tr('新建工作流')) + '</button>') +
    '<div class="wf-cleanup-tabs" role="tablist" aria-label="' + esc(tr('工作流视图')) + '">' +
      '<button type="button" class="btn btn-chip sm" role="tab" data-wf-ctab="runs">' + esc(tr('运行记录')) + '</button>' +
      '<button type="button" class="btn btn-chip sm" role="tab" data-wf-ctab="list">' + esc(tr('工作流定义')) + '</button>' +
      '<button type="button" class="btn btn-chip sm" role="tab" data-wf-ctab="cleanup">' +
        esc(tr('历史记录清理')) + ' <span data-wf-cleanup-badge></span></button>' +
    '</div>' +
    '<div data-wf-runs role="tabpanel"><div class="card"><div class="card-b"><p class="small faint">' +
      esc(tr('正在读取运行记录…')) + '</p></div></div></div>' +
    '<div data-wf-definition role="tabpanel" hidden><div data-wf-reg><div class="card"><div class="card-b"><p class="small faint">' +
      esc(tr('正在读取注册表…')) + '</p></div></div></div>' +
      '<h2 class="sec-title">' + esc(tr('模板')) + '</h2>' + templatesSectionHtml(ctx) + '</div>' +
    '<div data-wf-cleanup role="tabpanel" hidden><div class="card"><div class="card-b"><p class="small faint">' +
      esc(tr('正在读取注册表…')) + '</p></div></div></div>' +
    '</div>';
  // 运行搜索（委托：重绘后输入控件仍在——保持焦点与光标位置，不打断连续输入）。
  const searchRuns = (ev) => {
    if (ctx.signal?.aborted || ev.isComposing) return;
    const n = ev && ev.target;
    if (!n || typeof n.getAttribute !== 'function' || n.getAttribute('data-wf-q') === null) return;
    state.q = String(n.value || '');
    state.run='';
    state.page = 1;
    paintRuns();
    // #393 搜索词下推：输入防抖 250ms 后服务端重读（q 随行——窗口外 run 也可搜到；
    // 空词=回全表窗口）。
    if (qTimer) clearTimeout(qTimer);
    qTimer = setTimeout(() => { qTimer = null; void loadRuns(); }, 250);
  };
  el.addEventListener('input', searchRuns);
  ctx.signal?.addEventListener('abort', () => {
    clearTimeout(qTimer);
    el.removeEventListener('input', searchRuns);
  }, { once: true });
  paintRuns();
  /* #376 清理 job tab 切换（tab 位与在册/新建工作流并列；hash ?tab=cleanup 直达）。 */
  el.querySelector('[data-wf-one-shot]').onclick = () => {
    void oneShotDialog(ctx, { system: state.system });
  };
  const paintTabs = () => {
    el.querySelector('[data-wf-one-shot]').hidden = state.tab !== 'runs';
    el.querySelector('[data-wf-create]').hidden = state.tab !== 'list';
    el.querySelectorAll('[data-wf-ctab]').forEach((b) => {
      const on = String(b.getAttribute('data-wf-ctab')) === state.tab;
      b.setAttribute('aria-selected', on ? 'true' : 'false');
    });
    el.querySelector('[data-wf-runs]').hidden = state.tab !== 'runs';
    el.querySelector('[data-wf-definition]').hidden = state.tab !== 'list';
    el.querySelector('[data-wf-cleanup]').hidden = state.tab !== 'cleanup';
    syncUrl();
  };
  el.querySelectorAll('[data-wf-ctab]').forEach((b) => b.addEventListener('click', () => {
    state.tab = String(b.getAttribute('data-wf-ctab')) || 'list';
    if (state.tab === 'cleanup') void loadCleanup();
    paintTabs();
  }));
  paintTabs();
  // 单独读取原始工作流名称的全量记录，避免受运行页的分页、分类和过滤影响。
  const loadCleanup = async () => {
    if (state.loadingHistory || state.cleaning) return;
    state.loadingHistory = true;
    state.historyError = '';
    paintCleanup();
    try {
      const response = await ctx.api.workflowHistory();
      const history = response?.data?.history;
      if (!response?.ok || !history || typeof history !== 'object' || Array.isArray(history)) {
        throw new Error(response?.error || tr('无法核对运行记录'));
      }
      const rows = Object.values(history).sort((a, b) => a.name.localeCompare(b.name));
      state.history = new Map(rows.map(item => [item.name, item]));
      state.cleanup.hist = rows.filter(item => !item.registered);
    } catch (err) {
      state.historyError = String(err.message || err);
    } finally {
      state.loadingHistory = false;
      if (!ctx.signal?.aborted) paintCleanup();
    }
  };
  const cleanupBatch = async (targets) => {
    if (state.cleaning || !targets.length) return;
    const total = targets.reduce((sum, item) => sum + item.count, 0);
    const ok = await confirmModal({
      title: tr('确认清理历史运行？'),
      body: '<p><b>' + targets.length + esc(tr(' 个历史名')) + ' · ' + total + esc(tr(' 条运行记录')) +
        '</b></p><p>' + esc(tr('同时删除关联的服务启动和派单记录，操作不可恢复。在册工作流、未结束的运行和审计账本会保留。')) +
        '</p><p>' + esc(tr('清理会释放所选运行的专属工作区，之后无法从原工作区续跑。')) +
        '</p><details><summary>' + esc(tr('查看清理清单')) + '</summary><ul class="wf-cleanup-names">' +
        targets.map(item => '<li>' + esc(item.name) + ' · ' + item.count + '</li>').join('') + '</ul></details>',
      confirmText: tr('确认清理'),
      danger: true,
    });
    if (!ok || state.cleaning || ctx.signal?.aborted) return;
    state.cleaning = true;
    state.result = '';
    paintCleanup();
    try {
      const response = await ctx.api.cleanupWorkflowHistory(targets.map(({name, count, lastRun}) => ({name, count, lastRun})));
      if (!response?.ok || !Array.isArray(response.data?.results)) {
        throw new Error(response?.error || tr('未收到完整的清理结果'));
      }
      const results = new Map(response.data.results.map(row => [row.name, row]));
      const at = new Date().toLocaleTimeString();
      let removed = 0, skipped = 0;
      for (const {name} of targets) {
        const row = results.get(name) || {name, error: tr('未收到完整的清理结果')};
        if (row.error) skipped++;
        else {
          removed += Number(row.purged) || 0;
          if (state.filter === name) { state.filter = ''; state.page = 1; }
        }
        state.ledger.push({...row, at});
      }
      state.result = tr('已清理 ') + removed + tr(' 条运行记录') + (skipped ? ' · ' + tr('未清理 ') + skipped + tr(' 个历史名') : '');
    } catch (err) {
      state.result = tr('清理结果待核对，已重新读取清单。') + ' ' + String(err.message || err);
    } finally {
      state.cleaning = false;
      if (!ctx.signal?.aborted) {
        void loadCleanup();
        void loadRuns();
        void loadReg();
      }
    }
  };
  const paintCleanup = () => {
    const slot = el.querySelector('[data-wf-cleanup]');
    if (!slot) return;
    const c = state.cleanup;
    const badge = el.querySelector('[data-wf-cleanup-badge]');
    if (badge) badge.innerHTML = c.hist.length ? chip(String(c.hist.length), 'warn') : '';
    if (state.tab !== 'cleanup') return;
    const busy = state.loadingHistory || state.cleaning;
    const ready = state.history && !state.historyError;
    const targets = ready ? c.hist.filter(row => !row.unfinished) : [];
    const total = targets.reduce((sum, row) => sum + row.count, 0);
    const ledgerHtml = state.ledger.length
      ? '<details data-wf-cleanup-ledger><summary>' + esc(tr('清理登记表（本页留痕）')) + '</summary>' +
        state.ledger.slice().reverse().map(l => '<div class="small mono">' + esc(l.at + ' · ' + l.name + ' · ' +
          (l.error || ('run ' + l.purged + ' / service ' + l.spawns + ' / ' + tr('派单') + ' ' + l.dispatches))) +
          '</div>').join('') + '</details>' : '';
    const latest = h => h.startedAt ? String(h.startedAt).replace('T',' ').slice(0,16) : '—';
    const row = (h, registered) => '<tr ' + (registered ? 'data-wf-reg-row="' : 'data-wf-hist-row="') + esc(h.name) + '">' +
      '<td class="mono small">' + esc(h.name) + (h.undeletable ? ' ' + chip(tr('内置'), 'mute') : '') + '</td>' +
      "<td>" + h.count + esc(tr(' 条')) + (h.unfinished ? ' ' + chip(h.unfinished + tr(' 条未结束'), 'warn') : '') + '</td>' +
      '<td class="small mono">' + esc(latest(h)) + '</td>' +
      '<td><button type="button" class="btn btn-ghost btn-danger sm" data-wf-hist-del="' + esc(h.name) +
      '"' + (busy || h.unfinished || !h.count ? ' disabled' : '') + '>' + esc(registered ? tr('清运行') : tr('清理')) + '</button></td></tr>';
    const table = (rows, registered) => '<div class="table-responsive"><table class="tbl wf-cleanup-table"><thead><tr><th>' +
      esc(tr('名称')) + '</th><th>' + esc(tr('关联 run 数')) + '</th><th>' + esc(registered ? tr('最近运行') : tr('最近出现')) +
      '</th><th></th></tr></thead><tbody>' + rows.map(h => row(h, registered)).join('') + '</tbody></table></div>';
    const reg = new Map(state.reg.map(w => [w.name, {...w, count: 0}]));
    for (const h of state.history?.values() || []) {
      if (h.registered) reg.set(h.name, {...reg.get(h.name), ...h});
      else reg.delete(h.name);
    }
    const registered = [...reg.values()].sort((a,b) => b.count - a.count || a.name.localeCompare(b.name));
    slot.innerHTML = '<div class="card"><div class="card-h wf-cleanup-head"><span class="h-title">' + esc(tr('历史记录清理')) + '</span>' +
      '<span class="h-right">' + (ready && c.hist.length ? chip(c.hist.length + tr(' 个历史名'), 'warn') : '') +
      '<button type="button" class="btn btn-secondary sm" data-wf-history-refresh' + (busy ? ' disabled' : '') + '>' + esc(tr('刷新')) + '</button>' +
      '<button type="button" class="btn btn-danger sm" data-wf-cleanup-batch' + (busy || !targets.length ? ' disabled' : '') + '>' +
      esc(state.cleaning ? tr('正在清理…') : tr('一键清理历史运行') + (total ? '（' + total + '）' : '')) + '</button></span></div>' +
      '<div class="card-b"><div class="small faint mb-2">' +
      esc(tr('一键清理仅包含已无定义且所有运行都已结束的工作流。清理范围覆盖全部页，保留在册工作流的运行记录。')) + '</div>' +
      (state.result ? '<div role="status" class="mb-2">' + esc(state.result) + '</div>' : '') + ledgerHtml +
      (state.historyError ? '<div role="alert">' + esc(tr('无法核对运行记录')) + ' · ' + esc(state.historyError) + '</div>' :
        !ready ? '<p role="status">' + esc(tr('正在读取运行记录…')) + '</p>' :
        (c.hist.length ? table(c.hist, false) : '<p class="small faint">' + esc(tr('无待清理')) + '</p>') +
        '<div class="workspace-section-heading mt-3"><h3 class="mt-0 mb-0">' + esc(tr('在册 workflow 运行历史')) + '</h3>' +
        '<span class="small faint">' + esc(tr('定义保留，只清运行投影（run/service/派单）。')) + '</span></div>' +
        table(registered, true)) +
      '</div></div>';
    slot.querySelector('[data-wf-history-refresh]').onclick = loadCleanup;
    slot.querySelector('[data-wf-cleanup-batch]').onclick = () => cleanupBatch(targets);
    paintTabs();
  };
  /* 注册表现读（实际面——不再读快照 workflows 键；2026-12-02 起 HTTP 按需——不随 WS 帧重绘） */
  const loadReg = async () => {
    const slot = el.querySelector('[data-wf-reg]');
    const r = await ctx.api.workflows();
    if (!slot?.isConnected || ctx.signal?.aborted) return;
    if (!r.ok) {
      slot.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('工作流清单')) + '</span></div><div class="card-b"><div class="small faint">' + esc(tr('工作流清单暂不可读（')) + esc(String(r.error || r.status)) + esc(tr('），请刷新重试。')) + '</div></div></div>';
      return;
    }
    const data = r.data && typeof r.data === 'object' ? r.data : {};
    const allRows = Array.isArray(data.workflows) ? data.workflows : [];
    /* 2026-12-02 用户令「删掉业务实例前缀的 workflow」实证：清单里混进了只在 run/service
     * 历史里出现过的名字（specSource 空 + 无 objects），它们不是对象、删不掉也会误导。
     * 在册清单只列有定义的行；其余按「历史名」折叠成一行说明（不进表格）。 */
    const histOnly = (w) => {
      const src = String((w && w.specSource) || '');
      const objs = (w && w.objects) || [];
      return src === '' && (!Array.isArray(objs) || objs.length === 0);
    };
    const registry = allRows.filter((w) => !histOnly(w));
    const { definitions: rows, html: catalog } = catalogRows(registry);
    state.titles = new Map(registry.map(w => [w.name, String(w.title || '').trim()]));
    for (const w of registry) {
      if (w.catalog?.family) state.titles.set([w.catalog.system_group, w.catalog.family].filter(Boolean).join('/'), catalogLabel(w.catalog));
    }
    paintRuns();
    const histRowsAll = allRows.filter(histOnly);
    // #376：历史名/截断元数据入 state，清单头部只留干净计数；清理动作全部在「清理 job」tab。
    state.cleanup = {
      hist: state.history ? state.cleanup.hist : histRowsAll.map((w) => ({ name: String((w && w.name) || ''), row: w })).filter((h) => h.name),
    };
    // 在册 workflow 行存 state.reg（清理 tab regRows 数据源：name/undeletable/latest）。
    state.reg = registry.map((w) => ({ name: String((w && w.name) || ''), undeletable: !!w.undeletable, latest: w.latest }));
    paintCleanup();
    if (!rows.length) {
      slot.innerHTML = catalog || '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('工作流清单')) + '</span></div><div class="card-b"><div class="small faint">' + esc(tr('暂无在册工作流。')) + '</div></div></div>';
      return;
    }
    slot.innerHTML = catalog + '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('工作流清单')) + '</span></div><div class="card-b ovx-auto">' +
      chip(rows.length + tr(' 条在册'), 'acc') + ' ' +
      (state.cleanup.hist.length
        ? chip(state.cleanup.hist.length + tr(' 个历史名'), 'mute') + ' ' +
          '<button type="button" class="btn btn-secondary sm" data-wf-goto-cleanup>' + esc(tr('去清理 →')) + '</button>'
        : '') + ' ' +
      '<table class="tbl mt-2"><thead><tr><th>' + esc(tr('工作流')) + '</th><th>' +
        esc(tr('启停')) + '</th><th>' + esc(tr('最近运行')) + '</th><th>' + esc(tr('运行结果')) +
        '</th><th>' + esc(tr('待处理')) + '</th><th>' + esc(tr('连接状态')) + '</th></tr></thead><tbody>' +
      rows.map((w, i) => {
        const name = String((w && w.name) || '');
        const title = String(w.title || '').trim() || tr(defaultWorkflowTitles[name] || name);
        const ex = (w && w.execution) || {};
        const exState = String(ex.state || '');
        const connCell = exState ? chip(humanWord(exState), exState === 'unbound' ? 'warn' : 'mute') : '—';
        const latestObj = w.latest && typeof w.latest === 'object' ? w.latest : null;
        const startedAt = String(latestObj?.startedAt || '');
        const runTime = startedAt && !startedAt.startsWith('0001-') && Number.isFinite(Date.parse(startedAt))
          ? '<time datetime="' + esc(startedAt) + '">' + esc(fmtAbs(startedAt)) + '</time>'
          : '<span class="faint">' + esc(latestObj ? tr('时间未知') : tr('暂无运行记录')) + '</span>';
        const latestTxt = String(latestObj?.summary || latestObj?.note || (typeof w.latest === 'string' ? w.latest : ''));
        const latestState = latestObj ? String(latestObj.status || latestObj.state || '') : '';
        const latestCell = latestState ? chip(humanWord(latestState), REG_CLS[latestState.toLowerCase()] || 'mute') :
          (latestTxt ? esc(trunc(humanWord(latestTxt), 60)) : '—');
        // 2026-12-01 用户令「点应该是跳转详情页，不是过滤。过滤在下面进行过滤」：
        // 清单行整行=进 workflow 详情（data-go 统一委托）；过滤只由下方运行记录的 tab 承担。
        // opt-46①：停用状态必须可见——否则用户看到「正常在跑」的假象（实测：为了止住
        // 13 run/秒 手动停了两条 workflow，页面毫无标识）。#473 同源劈叉收口：chip 与
        // 详情页/引擎判定面同读 wfEnabledOf（effective → objects global 行 → spec → 缺省启用），
        // 不再各自 ad-hoc 解析（旧三段回退读不到聚合行的 objects[].enabled=enabled=false 显示成「启用」）。
        const disabled = wfEnabledOf(w) === false;
        const enabledCell = disabled ? chip(tr('已停用'), 'warn') : chip(tr('已启用'), 'ok');
        const pending = Number(w.pendingApprovals);
        const detailRoute = name ? 'wf/' + encodeURIComponent(name) : '';
        return '<tr' + (detailRoute ? ' data-go="' + esc(detailRoute) + '" class="clickable' + (disabled ? ' is-disabled' : '') + '"' : '') +
          ' title="' + esc(tr('查看工作流详情')) + '">' +
          '<td>' + (name ? '<span class="lk" title="' + esc(name) + '">' + esc(title) + '</span>' : '—') +
          displayButton('wf', i, true) +
          (displayDescription(w) ? '<div class="small faint wf-description">' + esc(displayDescription(w)) + '</div>' : '') +
          /* 手动触发（行内就地——timer 型直触、事件型开面板；data-nogo+停冒泡防行跳转吞掉） */
          (name ? '<span class="ml-2" data-wf-manual-idx="' + i + '" data-nogo="1">' + wfManualRunBtnHtml(w) + '</span>' : '') + '</td>' +
          '<td>' + enabledCell + '</td>' +
          '<td class="small">' + runTime + '</td>' +
          '<td class="small">' + latestCell + '</td>' +
          '<td>' + (pending > 0 ? chip(String(pending) + tr(' 条待审批'), 'warn') : '—') + '</td>' +
          '<td>' + connCell + '</td>' +
          '</tr>';
      }).join('') + '</tbody></table></div></div>';
    slot.querySelectorAll('[data-wf-display]').forEach(button => {
      button.onclick = event => {
        event.stopPropagation();
        void editDisplay(ctx, rows[Number(button.dataset.wfDisplay)], 'wf', loadReg);
      };
    });
    /* 手动触发逐钮绑（rows[i] 语义就地取——event 型开面板，timer 型免确认直触） */
    slot.querySelectorAll('[data-wf-manual-idx]').forEach((host) => {
      host.querySelectorAll('[data-wf-manual-run]').forEach((b) => {
        b.addEventListener('click', (ev) => {
          ev.preventDefault();
          ev.stopPropagation();
          const w = rows[Number(host.getAttribute('data-wf-manual-idx'))] || null;
          const nm = String((w && w.name) || '');
          if (!nm) return;
          if (wfHasEventTriggers(w)) openManualRunPanel(w, ctx, nm);
          else void runManualTrigger(ctx, nm, {}, b, host.querySelector('[data-wf-run-result]'));
        });
      });
    });
    // #376 清单头部「去清理 →」跳清理 job tab；加载后按 state 恢复 tab 位。
    const gotoBtn = slot.querySelector('[data-wf-goto-cleanup]');
    if (gotoBtn) gotoBtn.addEventListener('click', () => { state.tab = 'cleanup'; paintTabs(); void loadCleanup(); });
    paintTabs();
  };
  /* 运行记录现读（#338：store 瘦窗口 100 条下推——失败=快照聚合行仍并显，不装假）
   * #393：搜索词非空时随 q 下推服务端（workflow 名/run 号/title/involved 全库匹配——
   * 搜索不再受 100 条窗口限制，run 29768/daily-page-audit 窗口外仍命中）。 */
  let qTimer = null, generation=0;
  const loadRuns = async () => {
    const mount = el.querySelector('[data-wf-runs]');
    const q = String(state.q || '').trim();
    // 服务端只认识存储字段。保留未过滤窗口供译名和显示状态匹配，深链首次打开也补齐。
    const seq=++generation;
    const matches=value=>q && value?.toLowerCase().includes(q.toLowerCase());
    const matchWorkflows=[...new Set([...Object.keys(defaultWorkflowTitles),...(state.titles?.keys()||[])])]
      .filter(name=>matches(state.titles?.get(name))||matches(workflowLabel({name})));
    const matchStatuses=[...RUN_TERMINAL,'running','suspended','paused','queued','triggered'].filter(status=>matches(runStatusWord({status})));
    const [r, recent, systems] = await Promise.all([
      ctx.api.workflowRunsPage ? ctx.api.workflowRunsPage({ view:'workspace',limit:state.size,page:state.page,workflow:state.filter,
        scope:state.scope,system:state.system,status:state.status||undefined,sort:state.sort,run:state.run,showJudge:state.showJudgeOnly?1:0,matchWorkflows,matchStatuses,q:q||undefined }) : ctx.api.workflowRuns(),
      !state.remote && q && recentRows === null && ctx.api.workflowRunsPage
        ? ctx.api.workflowRunsPage({ limit: 100 }).catch(() => null) : null,
      ctx.api.systemFacets ? Promise.resolve(ctx.api.systemFacets()).catch(() => null) : null,
    ]);
    if (seq!==generation || !mount?.isConnected || ctx.signal?.aborted || q !== String(state.q || '').trim()) return;
    state.loading = false;
    state.systems = systems?.ok ? systems.data?.systems : null;
    if (!r.ok) {
      state.err = String(r.error || r.status);
    } else {
      state.err = '';
      const data = r.data && typeof r.data === 'object' ? r.data : {};
      state.remote=data.workflowCounts ? data : null;
      state.rows = Array.isArray(data.runs) ? data.runs : [];
      if (!q) recentRows = state.rows;
      else if (recent?.ok && Array.isArray(recent.data?.runs)) recentRows = recent.data.runs;
      state.attention = Array.isArray(data.attention) ? data.attention : [];
      // proposal judge-run-visibility：可见性元数据随载荷根 judgeOnly 投影（collapse=true=
      // default-hidden 或未配置——默认收起；default-visible=完整列表）。
      const jo = data.judgeOnly && typeof data.judgeOnly === 'object' ? data.judgeOnly : null;
      state.judgeCollapse = !!(jo && jo.collapse === true);
      state.judgeMode = String((jo && jo.mode) || '');
    }
    paintRuns();

  };
  void loadReg();
  void loadRuns();
  if (state.tab === 'cleanup') void loadCleanup();
}

/** 删单条运行记录（2026-12-02 用户令「运行时也可以删除」）：二次确认 + 后端在途闸
 * （409 人话原样展示）+ 行数回执 toast。确认框说明专属工作区也会释放。 */
export function deleteRunFlow(runNo, ctx) {
  if (!runNo) return;
  (async () => {
    /* #303 P1-1 二次收口：除确认弹层外，须逐字输入 run 号才放行（红色破坏性动作不再一键直达）。 */
    let typed = '';
    const confirmP = confirmModal({
      initialFocus: '[data-run-del-input]',
      title: tr('删除运行记录（不可恢复）'),
      body: esc(tr('将永久删除运行记录 ')) + '<b class="mono">#' + esc(runNo) + '</b>' +
        esc(tr('及其启动记录。事件账本会保留。在途运行不能删除。')) +
        '<p>' + esc(tr('清理会释放所选运行的专属工作区，之后无法从原工作区续跑。')) + '</p>' +
        '<div class="mt-2"><label for="run-delete-confirmation">' + esc(tr('输入运行编号')) +
        ' <b class="mono">' + esc(runNo) + '</b></label></div>' +
        '<input class="inp mono w-100 mt-2" id="run-delete-confirmation" data-run-del-input  />',
      confirmText: tr('确认删除'),
      danger: true,
    });
    const input = document.querySelector('.chat-modal [data-run-del-input]');
    const okBtn = document.querySelector('.chat-modal [data-cc-modal-ok]');
    if (input && okBtn) {
      okBtn.disabled = true;
      input.addEventListener('input', () => { typed = input.value.trim(); okBtn.disabled = typed !== String(runNo); });
      input.focus();
    }
    if (!await confirmP) return;
    if (typed !== String(runNo)) { toast(esc(tr('run 号未逐字匹配——删除未执行。')), 'error'); return; }
    const r = await ctx.api.deleteRun(runNo);
    if (!r || !r.ok) {
      toast(esc(tr('删除失败：') + String((r && (r.error || r.status)) || '?')), 'error');
      return;
    }
    const d = r.data || {};
    toast(esc(tr('已删除 run #') + runNo + tr('：投影 ') + String(d.purged || 0) + tr(' 条 / service ') +
      String(d.spawns || 0) + tr(' 条')), 'accent');
    /* 删完的落点：正在看这条 run 的详情页（#/wf/<name>/r/<n>）→ 退回该 workflow 的运行列表，
     * 别把已删的 run 详情页留在屏上；列表屏=原地重载刷新计数。 */
    if (typeof location !== 'undefined') {
      const m = /^#\/wf\/([^/?]+)\/r\//.exec(String(location.hash || ''));
      if (m && typeof ctx.go === 'function') { ctx.go('wf/' + m[1]); return; }
      location.reload();
    }
  })();
}
