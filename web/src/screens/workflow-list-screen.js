/* workflow-list-screen.js —— 工作流列表屏（在册清单 + 运行记录 + 模板）与运行记录单条删除流。
 * 2026-12-02 R-ENG-7 拆分：workflows.js 已 959 行（>800 红线）——列表屏原样搬出，
 * 语义零变化（同函数名同行为，导出 listScreen / deleteRunFlow 供 workflows.js 入口调用）。
 * 依赖单向：本模块只读 parts/runs-ui/manage 等叶子件，不被它们反引用。 */
import { esc, trunc } from '../core/format.js';
import { humanWord } from '../core/human-words.js';
import { chip, chipGo, screenHead } from '../render/chips.js';
import { confirmModal, toast } from './modal.js';
import { t as tr } from '../core/i18n.js';
import { sortRunsDesc, filterRunsOf } from './issue125-ui.js';
import { templatesSectionHtml, REG_CLS, wfDesignRoute } from './workflow-parts.js';
import { wfTabNames, wfTabsHtml, wfPagerHtml, wfPageSlice, wfRunsQuery, wfRunRowHtml, wfRunningCount } from './workflow-runs-ui.js';
import { wfHasEventTriggers, openManualRunPanel, runManualTrigger, wfManualRunBtnHtml } from './workflow-actions.js';

const hashOf = () => (typeof location !== 'undefined' ? location.hash : '');

/** 列表三区（§19.3）：在册注册表（GET /v1/workflows 现读）∪ 运行记录（GET /v1/workflows/runs
 * 现读+快照 runs 聚合并显去重）∪ 模板三卡。快照不带 workflows 键=旧假空态根因——此处全部走活体面。 */
export function listScreen(el, ctx) {
  const qp = new URLSearchParams((hashOf().split('?')[1]) || '');
  const state = { rows: [], attention: [], filter: qp.get('wf') || '', q: '', err: '', page: Math.max(1, Number(qp.get('page')) || 1), size: Number(qp.get('size')) === 50 ? 50 : 25,
    // #376 清理 job tab：tab 位 + 历史名/截断元数据 + 清理台账（本页会话留痕）。
    tab: qp.get('tab') === 'cleanup' ? 'cleanup' : 'list', cleanup: { hist: [], scanCapped: false, scanned: null }, ledger: [] };
  const snapRuns = ctx.store.runs().slice(0, 8); // 快照聚合 recent（并显去重——缺键=空数组不装假）
  const paintRuns = () => {
    const slot = el.querySelector('[data-wf-runs]');
    if (!slot) return;
    const seen = new Set();
    const merged = [];
    for (const r of state.rows.concat(snapRuns)) {
      const k = String((r && (r.workflow || r.name)) || '') + '#' + String(r && (r.run != null ? r.run : (r.no != null ? r.no : '')));
      if (seen.has(k)) continue;
      seen.add(k);
      merged.push(r);
    }
    const wfNames = wfTabNames(merged);
    const runningOf = (name) => wfRunningCount(merged, name);
    const all = sortRunsDesc(filterRunsOf(merged, state.filter, state.q));
    const sliced = wfPageSlice(all, state.page, state.size);
    state.page = sliced.page;
    const pages = sliced.pages;
    const shown = sliced.rows;
    const syncUrl = () => {
      if (typeof history === 'undefined' || !history.replaceState) return;
      history.replaceState(null, '', hashOf().split('?')[0] + wfRunsQuery(state.filter, state.page, state.size));
    };
    const pager = wfPagerHtml(state.page, pages, all.length, state.size, state.filter);
    // 2026-12-01 用户令「运行记录中左右：左是 workflow，右是 run」——左 rail + 右表（R-UX-11 主轴双栏）。
    const countOf = (n) => (n ? all.filter((r) => String((r && (r.workflow || r.name)) || '') === String(n)).length : all.length);
    slot.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('运行记录')) + '</span><span class="h-right">' +
      '<button type="button" class="btn btn-chip sm" data-wf-refresh title="' + esc(tr('重新读取清单与运行记录（HTTP，非实时）')) + '">↻ ' + esc(tr('刷新')) + '</button></span></div><div class="card-b">' +
      '<div class="wf-runs-split" style="display:flex;gap:12px;align-items:flex-start">' +
      '<div class="wf-runs-side" style="flex:0 0 210px;min-width:170px">' + wfTabsHtml(wfNames, state.filter, runningOf, countOf) + '</div>' +
      '<div class="wf-runs-main" style="flex:1 1 auto;min-width:0;overflow-x:auto">' +
      '<div style="margin:0 0 6px;display:flex;gap:8px;align-items:center;flex-wrap:wrap">' +
      // opt-46③：读失败时不能显示「0 条」——那会让用户以为数据没了。读失败就说读失败。
      (state.err
        ? chip(tr('运行记录读取失败'), 'warn')
        : chip(all.length + tr(' 条运行记录') + (state.filter ? tr('（已过滤）') : ''), 'mute')) +
      '<input class="inp" data-wf-q value="' + esc(state.q) + '" placeholder="' + esc(tr('搜索运行：工作流 / 对象 / 状态')) +
      '" aria-label="' + esc(tr('搜索运行')) + '" style="max-width:260px;height:28px" />' +
      (state.filter ? chipGo(tr('清除过滤：') + state.filter, 'workflows', 'warn', true, tr('清除过滤并回全表')) : '') +
      '</div>' +
      (state.err ? '<div class="small faint" style="margin-bottom:6px">' + esc(tr('运行记录暂不可读（')) + esc(state.err) + esc(tr('）——下表仅概览行。')) + '</div>' : '') +
      (shown.length
        ? '<table class="tbl"><thead><tr><th>#</th><th>' + esc(tr('工作流')) + '</th><th>' + esc(tr('相位')) + '</th><th>' + esc(tr('状态')) + '</th><th>' + esc(tr('开始')) + '</th><th>' + esc(tr('耗时')) + '</th><th>' + esc(tr('涉及')) + '</th></tr></thead><tbody>' +
          shown.map(wfRunRowHtml).join('') + '</tbody></table>'
        : '<div class="small faint">' + esc(state.err
            ? tr('运行记录读取失败（') + state.err + tr('）——不是没有数据，是这一屏没读到；点右上「刷新」重试。')
            : (state.filter ? tr('该 workflow 窗口内暂无运行行。') : tr('暂无运行记录。')))) +
      pager +
      '</div></div></div></div>';
    syncUrl();
    slot.querySelectorAll('[data-wf-tab]').forEach((b) => b.addEventListener('click', () => {
      state.filter = String(b.dataset.wfTab || '');
      state.page = 1;
      paintRuns();
    }));
    slot.querySelectorAll('[data-wf-page]').forEach((b) => b.addEventListener('click', () => {
      state.page = Math.min(pages, Math.max(1, b.dataset.wfPage === 'next' ? state.page + 1 : state.page - 1));
      paintRuns();
    }));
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
    const sizeSel = slot.querySelector('[data-wf-size]');
    if (sizeSel) sizeSel.addEventListener('change', () => {
      state.size = Number(sizeSel.value) || 25;
      state.page = 1;
      paintRuns();
    });
  };
  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('工作流'), tr('系统怎么干活：可复用的工作流程、每次执行记录、常用模板'),
      chipGo(tr('设计文档'), wfDesignRoute(), 'mute', true, tr('查看工作流设计说明'))) +
    '<h2 class="sec-title">' + esc(tr('在册工作流')) + ' ' +
      '<button class="btn btn-primary sm" data-wf-create style="margin-left:8px">' + esc(tr('新建工作流')) + '</button>' +
      '</h2>' +
    // #376 用户裁决：清理动作全部收进独立「清理 job」tab（与在册/新建工作流并列）——
    // 清单头部不再挂行内 ✕ 删除按钮（丑且误触风险高）。
    '<div class="wf-cleanup-tabs" role="tablist" style="display:flex;gap:8px;margin-bottom:10px">' +
      '<button type="button" class="btn btn-chip sm" role="tab" data-wf-ctab="list" aria-selected="true">' + esc(tr('工作流清单')) + '</button>' +
      '<button type="button" class="btn btn-chip sm" role="tab" data-wf-ctab="cleanup" aria-selected="false">' +
        esc(tr('清理 job')) + ' <span data-wf-cleanup-badge></span></button>' +
    '</div>' +
    '<div data-wf-reg><div class="card"><div class="card-h"><span class="h-title">' + esc(tr('工作流清单')) + '</span></div><div class="card-b"><div class="small faint">' + esc(tr('正在读取注册表…')) + '</div></div></div></div>' +
    '<div data-wf-cleanup hidden><div class="card"><div class="card-h"><span class="h-title">' + esc(tr('清理 job')) + '</span></div><div class="card-b"><div class="small faint">' + esc(tr('正在读取注册表…')) + '</div></div></div></div>' +
    // #288 P2：h2 与卡头不再相邻重复「运行记录」——区块标题只留卡头一处。
    '<div data-wf-runs><div class="card"><div class="card-h"><span class="h-title">' + esc(tr('运行记录')) + '</span></div><div class="card-b"><div class="small faint">' + esc(tr('正在读取运行记录…')) + '</div></div></div></div>' +
    '<h2 class="sec-title" style="margin-top:18px">' + esc(tr('模板')) + '</h2>' +
    templatesSectionHtml(ctx) +
    '</div>';
  // 运行搜索（委托：重绘后输入控件仍在——保持焦点与光标位置，不打断连续输入）。
  el.addEventListener('input', (ev) => {
    const n = ev && ev.target;
    if (!n || typeof n.getAttribute !== 'function' || n.getAttribute('data-wf-q') === null) return;
    state.q = String(n.value || '');
    paintRuns();
    const again = el.querySelector('[data-wf-q]');
    if (again && typeof again.focus === 'function') {
      again.focus();
      if (typeof again.setSelectionRange === 'function') again.setSelectionRange(state.q.length, state.q.length);
    }
    // #393 搜索词下推：输入防抖 250ms 后服务端重读（q 随行——窗口外 run 也可搜到；
    // 空词=回全表窗口）。
    if (qTimer) clearTimeout(qTimer);
    qTimer = setTimeout(() => { qTimer = null; void loadRuns(); }, 250);
  });
  paintRuns();
  /* #376 清理 job tab 切换（tab 位与在册/新建工作流并列；hash ?tab=cleanup 直达）。 */
  const paintTabs = () => {
    el.querySelectorAll('[data-wf-ctab]').forEach((b) => {
      const on = String(b.getAttribute('data-wf-ctab')) === state.tab;
      b.setAttribute('aria-selected', on ? 'true' : 'false');
      b.style.fontWeight = on ? '700' : '400';
    });
    const reg = el.querySelector('[data-wf-reg]');
    const cl = el.querySelector('[data-wf-cleanup]');
    if (reg) reg.hidden = state.tab !== 'list';
    if (cl) cl.hidden = state.tab !== 'cleanup';
  };
  el.querySelectorAll('[data-wf-ctab]').forEach((b) => b.addEventListener('click', () => {
    state.tab = String(b.getAttribute('data-wf-ctab')) || 'list';
    paintTabs();
  }));
  /* #376 清理 job tab 体：历史名清单（名称/关联 run 数/最近出现）逐项+批量清理（复用
   * data-wf-hist-del 委托——confirmModal 二次确认在 workflows.js 单点）、扫描截断统计、
   * 清理台账（本页会话留痕：何时/清了什么/多少条）。 */
  const paintCleanup = () => {
    const slot = el.querySelector('[data-wf-cleanup]');
    if (!slot) return;
    const badge = el.querySelector('[data-wf-cleanup-badge]');
    const c = state.cleanup;
    const risk = c.hist.length + (c.scanCapped ? 1 : 0);
    if (badge) badge.innerHTML = risk ? chip(String(risk), 'warn') : '';
    const runCountOf = (name) => state.rows.concat(snapRuns)
      .filter((r) => String((r && (r.workflow || r.name)) || '') === String(name)).length;
    const latestOf = (h) => {
      const t = h.row && h.row.latest;
      const at = t && (t.startedAt || t.at || t.ts) || '';
      return at ? String(at).replace('T', ' ').slice(0, 16) : '—';
    };
    const histRows = c.hist.length
      ? c.hist.map((h) => '<tr data-wf-hist-row="' + esc(h.name) + '">' +
        '<td class="mono small">' + esc(h.name) + '</td>' +
        '<td class="small">' + esc(tr('窗口内 ') + runCountOf(h.name) + tr(' 条') +
          (state.err ? tr('（运行记录读取失败，计数不完整）') : '')) + '</td>' +
        '<td class="small mono">' + esc(latestOf(h)) + '</td>' +
        '<td><button type="button" class="btn btn-ghost btn-danger sm" data-wf-hist-del="' + esc(h.name) +
          '" title="' + esc(tr('清理该名下运行时历史（二次确认，不可恢复）')) + '">' + esc(tr('清理')) + '</button></td></tr>').join('')
      : '<tr><td colspan="4" class="small faint">' + esc(tr('无历史名——所有清单名都有在册定义。')) + '</td></tr>';
    const capHtml = c.scanCapped
      ? '<div data-wf-scan-cap style="margin:10px 0;padding:8px;border:1px dashed rgba(217,119,6,.5);border-radius:8px">' +
        '<b class="small">' + esc(tr('扫描截断')) + '</b> <span class="small faint">' +
        esc(tr('运行记录扫描在服务端窗口内截断（窗口内 ') + String(c.scanned != null ? c.scanned : '?') +
          tr(' 条）——更早的历史名可能未入列。窗口由服务端配置承载；可「按批清理」已入列历史名后重读，截断提示随之刷新。')) + '</span> ' +
        '<button type="button" class="btn btn-chip sm" data-wf-cleanup-batch>' + esc(tr('按批清理（') + c.hist.length + tr(' 个历史名）')) + '</button>' +
        '</div>'
      : '';
    const ledgerHtml = state.ledger.length
      ? '<div data-wf-cleanup-ledger style="margin-top:10px"><div class="panel-h">' + esc(tr('清理台账（本页留痕）')) + '</div>' +
        state.ledger.slice().reverse().map((l) => '<div class="small mono faint">' + esc(l.at + ' · ' + l.name +
          ' · run ' + l.purged + ' / service ' + l.spawns + ' / 派单 ' + l.dispatches) + '</div>').join('') + '</div>'
      : '<div class="small faint" style="margin-top:10px">' + esc(tr('清理动作留痕：本页执行的清理会记录在台账（何时/清了什么/多少条）。')) + '</div>';
    slot.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('清理 job')) + '</span>' +
      '<span class="h-right">' + (c.hist.length ? chip(c.hist.length + tr(' 个历史名'), 'warn') : chip(tr('无待清理'), 'ok')) + '</span></div>' +
      '<div class="card-b">' +
      '<div class="small faint" style="margin-bottom:8px">' + esc(tr('历史名=仅存在于运行记录、无在册定义的名字。清理=真删该名下运行时历史投影（run/service 拉起/派单记录），二次确认，不可恢复。')) + '</div>' +
      '<table class="tbl"><thead><tr><th>' + esc(tr('名称')) + '</th><th>' + esc(tr('关联 run 数')) + '</th><th>' + esc(tr('最近出现')) + '</th><th></th></tr></thead><tbody>' +
      histRows + '</tbody></table>' +
      (c.hist.length ? '<div style="margin-top:8px"><button type="button" class="btn btn-ghost btn-danger sm" data-wf-cleanup-batch>' + esc(tr('批量清理全部历史名（') + c.hist.length + tr(' 个）')) + '</button></div>' : '') +
      capHtml + ledgerHtml +
      '</div></div>';
    const batchBtn = slot.querySelector('[data-wf-cleanup-batch]');
    if (batchBtn) batchBtn.addEventListener('click', async () => {
      const names = state.cleanup.hist.map((h) => h.name);
      if (!names.length) return;
      const ok = await confirmModal({
        title: tr('批量清理历史名（不可恢复）'),
        body: esc(tr('将逐个清理 ')) + '<b>' + String(names.length) + '</b>' + esc(tr(' 个历史名名下的运行时历史投影（每个名字真删，不可恢复）。')) +
          '<div class="mono small faint" style="margin-top:6px">' + esc(names.join('、')) + '</div>',
        confirmText: tr('确认批量清理'),
        danger: true,
      });
      if (!ok) return;
      for (const name of names) {
        const r = await ctx.api.purgeWorkflowHistory(name);
        if (r && r.ok) {
          const d = r.data || {};
          state.ledger.push({ at: new Date().toISOString().slice(0, 16).replace('T', ' '), name,
            purged: Number(d.purged) || 0, spawns: Number(d.spawns) || 0, dispatches: Number(d.dispatches) || 0 });
        }
      }
      toast(esc(tr('批量清理完成——台账已记录，清单重读中…')), 'accent');
      void loadReg();
    });
    paintTabs();
  };
  /* 注册表现读（活体面——不再读快照 workflows 键；2026-12-02 起 HTTP 按需——不随 WS 帧重绘） */
  const loadReg = async () => {
    const stamp = typeof location !== 'undefined' ? location.hash : '';
    const slot = el.querySelector('[data-wf-reg]');
    const r = await ctx.api.workflows();
    if (!slot || !slot.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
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
    const rows = allRows.filter((w) => !histOnly(w));
    const histRowsAll = allRows.filter(histOnly);
    // #376：历史名/截断元数据入 state，清单头部只留干净计数；清理动作全部在「清理 job」tab。
    state.cleanup = {
      hist: histRowsAll.map((w) => ({ name: String((w && w.name) || ''), row: w })).filter((h) => h.name),
      scanCapped: !!data.scanCapped,
      scanned: data.scanned != null ? data.scanned : null,
    };
    paintCleanup();
    if (!rows.length) {
      slot.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('工作流清单')) + '</span></div><div class="card-b"><div class="small faint">' + esc(tr('暂无在册工作流。')) + '</div></div></div>';
      return;
    }
    slot.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('工作流清单')) + '</span></div><div class="card-b" style="overflow-x:auto">' +
      chip(rows.length + tr(' 条在册'), 'acc') + ' ' +
      (state.cleanup.hist.length
        ? chip(state.cleanup.hist.length + tr(' 个历史名'), 'mute') + ' ' +
          '<button type="button" class="btn btn-chip sm" data-wf-goto-cleanup>' + esc(tr('去清理 →')) + '</button>'
        : '') + ' ' +
      '<table class="tbl" style="margin-top:8px"><thead><tr><th>' + esc(tr('名称')) + '</th><th>' + esc(tr('状态')) + '</th><th>' + esc(tr('连接')) + '</th><th>' + esc(tr('最近')) + '</th></tr></thead><tbody>' +
      rows.map((w, i) => {
        const name = String((w && w.name) || '');
        const ex = (w && w.execution) || {};
        const exState = String(ex.state || '');
        const connTxt = String(ex.connector || '') + (ex.connectorScope ? '/' + String(ex.connectorScope) : '');
        const connCell = connTxt
          ? chipGo(connTxt, 'connectors', 'mute', true, tr('连接层——查看绑定 connector'))
          : '<span class="faint">—</span>';
        const latest = w && w.latest;
        // #288 P1：摘要/说明文字照常上屏；只有 status/state 这类机读词时不再把英文裸词
        // 混进「最近」列（此前 latest.status 兜底=suspended 直出，与中文「从未运行」混排）。
        // 改为出人话状态 chip（humanWord 未登记词形=回退原词，零编造）。
        const latestObj = (latest && typeof latest === 'object') ? latest : null;
        const latestTxt = typeof latest === 'string' ? latest : String((latestObj && (latestObj.summary || latestObj.note)) || '');
        const latestState = latestObj ? String(latestObj.status || latestObj.state || '') : '';
        const latestCell = latestTxt
          ? esc(trunc(humanWord(latestTxt), 60))
          : (latestState
            ? chip(humanWord(latestState), REG_CLS[latestState.toLowerCase()] || 'mute')
            : '<span class="faint">' + esc(tr('从未运行')) + '</span>');
        // 2026-12-01 用户令「点应该是跳转详情页，不是过滤。过滤在下面进行过滤」：
        // 清单行整行=进 workflow 详情（data-go 统一委托）；过滤只由下方运行记录的 tab 承担。
        // opt-46①：停用状态必须可见——否则用户看到「正常在跑」的假象（实测：为了止住
        // 13 run/秒 手动停了两条 workflow，页面毫无标识）。enabled 来自 spec 或 rawYaml。
        let en;
        if (w && w.enabled != null) en = !!w.enabled;
        else if (w && w.spec && w.spec.enabled != null) en = !!w.spec.enabled;
        else if (w && typeof w.rawYaml === 'string') {
          const m = /^\s*enabled:\s*(true|false)\s*$/m.exec(w.rawYaml);
          if (m) en = m[1] === 'true';
        }
        const disabled = en === false;
        const enabledCell = disabled ? ' ' + chip(tr('已停用'), 'warn') : '';
        const detailRoute = name ? 'wf/' + encodeURIComponent(name) : '';
        return '<tr' + (detailRoute ? ' data-go="' + esc(detailRoute) + '" style="cursor:pointer' + (disabled ? ';opacity:.55' : '') + '"' : '') +
          ' title="' + esc(tr('点整行进 workflow 详情（运行记录里按 tab 过滤）')) + '">' +
          '<td class="mono small">' + (name ? '<span class="lk">' + esc(name) + '</span>' : '—') + enabledCell +
          /* 手动触发（行内就地——timer 型直触、事件型开面板；data-nogo+停冒泡防行跳转吞掉） */
          (name ? '<span data-wf-manual-idx="' + i + '" data-nogo="1" style="margin-left:8px">' + wfManualRunBtnHtml(w) + '</span>' : '') + '</td>' +
          '<td>' + chip(exState || '—', REG_CLS[exState.toLowerCase()] || 'mute') + '</td>' +
          '<td class="mono small">' + connCell + '</td>' +
          // opt-46②：— 分不清「从未运行」和「读取失败」——没有记录就说没有记录。
          '<td class="small">' + latestCell + '</td>' +
          '</tr>';
      }).join('') + '</tbody></table></div></div>';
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
    if (gotoBtn) gotoBtn.addEventListener('click', () => { state.tab = 'cleanup'; paintTabs(); });
    paintTabs();
  };
  /* 运行记录现读（#338：store 瘦窗口 100 条下推——失败=快照聚合行仍并显，不装假）
   * #393：搜索词非空时随 q 下推服务端（workflow 名/run 号/title/involved 全库匹配——
   * 搜索不再受 100 条窗口限制，run 29768/daily-page-audit 窗口外仍命中）。 */
  let qTimer = null;
  const loadRuns = async () => {
    const stamp = typeof location !== 'undefined' ? location.hash : '';
    const q = String(state.q || '').trim();
    const r = await (ctx.api.workflowRunsPage
      ? ctx.api.workflowRunsPage({ limit: 100, q: q || undefined })
      : ctx.api.workflowRuns());
    if (!el.isConnected || (typeof location !== 'undefined' ? location.hash : '') !== stamp) return;
    if (!r.ok) {
      state.err = String(r.error || r.status);
    } else {
      const data = r.data && typeof r.data === 'object' ? r.data : {};
      state.rows = Array.isArray(data.runs) ? data.runs : [];
      state.attention = Array.isArray(data.attention) ? data.attention : [];
    }
    paintRuns();
  };
  void loadReg();
  void loadRuns();
}

/** 删单条运行记录（2026-12-02 用户令「运行时也可以删除」）：二次确认 + 后端在途闸
 * （409 人话原样上屏）+ 行数回执 toast。真删=环+rt_run_records+该 run 的 service 拉起行。 */
export function deleteRunFlow(runNo, ctx) {
  if (!runNo) return;
  (async () => {
    /* #303 P1-1 二次收口：除确认弹层外，须逐字输入 run 号才放行（红色破坏性动作不再一键直达）。 */
    let typed = '';
    const confirmP = confirmModal({
      title: tr('删除运行记录（不可恢复）'),
      body: esc(tr('将真删运行记录 ')) + '<b class="mono">#' + esc(runNo) + '</b>' +
        esc(tr('（运行时投影 + 该 run 的 service 拉起行）。事件账本不动；在途 run 不能删。')) +
        '<div style="line-height:1.7;margin-top:8px">' + esc(tr('请输入 run 号 ') + '<b class="mono">' + esc(runNo) + '</b>' + esc(tr(' 确认：'))) + '</div>' +
        '<input class="inp mono" data-run-del-input style="width:100%;margin-top:8px" placeholder="' + esc(runNo) + '" />',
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
