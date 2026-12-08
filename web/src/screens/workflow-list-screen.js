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
  const state = { rows: [], attention: [], filter: qp.get('wf') || '', q: '', err: '', page: Math.max(1, Number(qp.get('page')) || 1), size: Number(qp.get('size')) === 50 ? 50 : 25 };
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
    '<div data-wf-reg><div class="card"><div class="card-h"><span class="h-title">' + esc(tr('工作流清单')) + '</span></div><div class="card-b"><div class="small faint">' + esc(tr('正在读取注册表…')) + '</div></div></div></div>' +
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
  });
  paintRuns();
  /* #389 Workflow 一级入口的页签深链：?create=1 直达新建弹窗（复用全局 data-wf-create 委托）；
   * ?view=runs 滚到运行记录——零新路由、零第二实现。 */
  if (qp.get('create') === '1') {
    const createBtn = el.querySelector('[data-wf-create]');
    if (createBtn && typeof createBtn.click === 'function') createBtn.click();
  }
  if (qp.get('view') === 'runs') {
    const runsBox = el.querySelector('[data-wf-runs]');
    if (runsBox && typeof runsBox.scrollIntoView === 'function') runsBox.scrollIntoView({ block: 'start' });
  }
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
    const histNames = allRows.filter(histOnly).map((w) => String((w && w.name) || '')).filter(Boolean);
    if (!rows.length) {
      slot.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('工作流清单')) + '</span></div><div class="card-b"><div class="small faint">' + esc(tr('暂无在册工作流。')) + '</div></div></div>';
      return;
    }
    slot.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('工作流清单')) + '</span></div><div class="card-b" style="overflow-x:auto">' +
      chip(rows.length + tr(' 条在册'), 'acc') + ' ' +
      (histNames.length
        ? chip(tr('另有 ') + histNames.length + tr(' 个历史名（仅存在于运行记录）：'), 'warn') + ' ' +
          histNames.map((n) => '<button class="btn btn-ghost btn-danger sm" data-wf-hist-del="' + esc(n) +
            '" title="' + esc(tr('真删该名下的运行时历史（不可恢复）')) + '">' + esc(n) + ' ✕</button>').join(' ')
        : '') + ' ' +
      (data.scanCapped ? chip(tr('扫描截断（窗口内 ') + String(data.scanned != null ? data.scanned : '?') + tr(' 条）'), 'warn') : '') +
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
  };
  /* 运行记录现读（#338：store 瘦窗口 100 条下推——失败=快照聚合行仍并显，不装假） */
  const loadRuns = async () => {
    const stamp = typeof location !== 'undefined' ? location.hash : '';
    const r = await (ctx.api.workflowRunsPage
      ? ctx.api.workflowRunsPage({ limit: 100 })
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
