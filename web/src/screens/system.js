import { actionBar } from '../ui/kit.js';
/* system.js —— 系统页（issue #432：调度并发面板 + 保存并重启 cored 一体按钮）。
 *
 * 用户裁决（12-09）：「改值要重启 cored 才生效——这个 ok。加上自动重启按钮即可。」
 * 此前 taskScheduler 并发调整只能 SSH 改 scheme-runtime.yaml + 手动重启。本页通路：
 *   ① 调度并发面板：GET /v1/scheme/tunable 三值表单（maxConcurrent/perService/perRepo，
 *      注释行=字段说明）——保存=POST /v1/scheme/tunable 既有写面（只带差异叶子）；
 *   ② 「保存并重启」按钮：GET /v1/system/restart 预读（running run 数+supervisor 形态）
 *      → 二次确认弹窗（展示将中断的 running run 数——破坏性动作不静默）
 *      → 保存配置 → POST /v1/system/restart → 轮询 /v1/version commit 变化确认
 *      新进程就绪 → 重读配置展示新值生效；
 *   ③ admin-only：角色判定复用既有主体形态（X-Core-Subject 同源——
 *      explicitSubjectJson/defaultSubjectJson），roles 含 global/admin 才可见面板；
 *      服务端同闸兜底（403 形态原样呈现，前端判定只是入口可见性）。
 * 数据纪律：零前端自建状态；409 no-supervisor=诚实形态（「需手动启动」）。 */

import { icon } from '../library/icons.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { workspaceHeading } from './workspace-heading.js';
import { SETTINGS_SECTIONS, SETTINGS_GROUPS, settingsSectionOf, settingsGroupOf } from '../core/settings-sections.js';
import { mountParameters } from './settings-parameters.js';
import { mountPools } from './settings-pools.js';
import { confirmModal, toast } from './modal.js';
import { currentIsAdmin } from '../core/admin.js';
export { currentIsAdmin, isAdminRoles, isAdminSubjectJson } from '../core/admin.js';
import { bindSpaceCleanup, spaceCleanupHtml } from './space-cleanup.js';
import { mountMemorySettings } from './session-policy.js';
import { mountAliases } from './settings-aliases.js';
import { mountQuickSettings } from './quick-settings.js';
import { CORE_SCHEME_REF, schemeButton, showSettingsScheme } from './settings-scheme-view.js';

export const SYSTEM_ROUTE = 'system';

/* ---------- 调度并发面板（三值表单+注释行） ---------- */

export const CONCURRENCY_LEAVES = ['maxConcurrent', 'perService', 'perRepo'];
const concurrencyFields = {
  maxConcurrent: ['全局上限', '整个系统可同时运行的任务数。'],
  perService: ['每个服务', '同一服务可同时运行的任务数。设为 1 时，该服务内的任务逐个运行。'],
  perRepo: ['每个仓库', '同一代码仓库可同时运行的任务数。设为 1 时，该仓库内的任务逐个运行。'],
};

/** 面板 HTML（纯函数，node 直测）。data=GET /v1/scheme/tunable 载荷；opts.error=读取失败形态；
 *  opts.admin=false=非 admin 形态（面板整体不可见——admin-only 纪律）。 */
export function concurrencyPanelHtml(data, opts = {}) {
  if (opts.admin === false) {
    return '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('调度并发')) + '</span></div>' +
      '<div class="card-b small faint" data-sys-nonadmin>' +
      esc(tr('调度并发需要全局管理员权限。')) +
      '</div></div>';
  }
  const head = '<header class="sys-panel-heading settings-object-heading"><div><h2>' + esc(tr('调度并发')) + '</h2>' +
    '<p>' + esc(tr('保存后在下一轮调度生效，无需重启。')) + '</p></div>' + (data ? schemeButton() : '') + '</header>';
  if (opts.error) {
    return '<div class="card">' + head + '<div class="card-b"><div class="note error" data-sys-error>' +
      esc(tr('scheme 可调字段读取失败：') + opts.error) + '</div></div></div>';
  }
  if (!data) {
    return '<div class="card">' + head + '<div class="card-b small faint" data-sys-loading>' + esc(tr('正在读取配置…')) + '</div></div>';
  }
  const writable = data.writable !== false;
  const values = (data.values && data.values.taskScheduler) || {};
  const rows = CONCURRENCY_LEAVES.map((leaf) => {
    const v = values[leaf];
    return '<div class="sys-limit" data-sys-row="' + esc(leaf) + '">' +
      '<label for="sys-' + esc(leaf) + '">' + esc(tr(concurrencyFields[leaf][0])) + '</label>' +
      '<div class="sys-limit-input"><input class="inp" type="number" min="1" step="1" id="sys-' + esc(leaf) + '"' +
      ' aria-describedby="sys-help-' + esc(leaf) + '"' +
      ' data-sys-leaf="' + esc(leaf) + '" value="' + (v == null ? '' : esc(String(v))) + '"' +
      (writable ? '' : ' disabled') + ' /><span>' + esc(tr('个任务')) + '</span></div>' +
      '<p id="sys-help-' + esc(leaf) + '">' + esc(tr(concurrencyFields[leaf][1])) + '</p></div>';
  }).join('');
  const readOnlyNote = writable ? '' :
    '<div class="note error" data-sys-readonly>' + esc(data.readOnlyReason || tr('只读部署：写面未开启')) + '</div>';
  return '<div class="workspace-surface sys-settings-panel">' + head +
    '<div class="sys-panel-body">' +
    readOnlyNote +
    '<div class="note" data-sys-note hidden></div>' +
    '<div class="sys-limits">' + rows + '</div>' +
    '<label class="sys-designack" data-sys-designack-row><input type="checkbox" data-sys-designack />' +
    '<span>' + esc(tr('我已确认这些值与设计文档一致')) + ' <code>concepts/scheme.md</code></span></label>' +
    '<div class="sys-panel-actions">' + actionBar('scheduler-actions', [
      { label:'刷新配置', attrs:'data-sys-reload' },
      writable && { label:'预览变更', attrs:'data-settings-preview disabled' },
      { label:'保存', variant:'primary', attrs:'data-sys-save' + (writable ? '' : ' disabled') },
      { label:'保存并重启', more:true, attrs:'data-sys-restart' + (writable ? '' : ' disabled') },
    ]) + '</div>' +
    '<div class="small faint" data-sys-restart-state></div>' +
    '<div class="sys-source" data-sys-source><span>' + esc(tr('配置来源')) + '</span><code>' +
    esc(data.source || tr('（内存态，无落盘来源）')) + '</code></div>' + '</div></div>';
}

/** 表单现值收集（DOM → {leaf: Number}；空串=未填不参与 diff）。 */
export function collectConcurrencyForm(root) {
  const now = {};
  (root || document).querySelectorAll('[data-sys-leaf]').forEach((inp) => {
    const v = String(inp.value || '').trim();
    if (v !== '') now[inp.getAttribute('data-sys-leaf')] = Number(v);
  });
  return now;
}

function concurrencyValid(root) {
  return Array.from(root.querySelectorAll('[data-sys-leaf]')).every((input) => input.reportValidity());
}

/** diff（纯函数）：只收与 base 不同的三值叶子（save 只 POST 变更字段——#290 同口径）。 */
export function diffConcurrency(base, now) {
  const out = {};
  for (const leaf of CONCURRENCY_LEAVES) {
    const n = now ? now[leaf] : undefined;
    if (!Number.isFinite(Number(n))) continue;
    const b = base ? base[leaf] : undefined;
    if (Number(b) === Number(n)) continue;
    out[leaf] = Number(n);
  }
  return out;
}

/** 二次确认弹窗正文（纯函数——展示将中断的 running run 数与 supervisor 形态）。 */
export function restartConfirmBody(runningRuns, supervised, changes) {
  const changed = Object.keys(changes || {});
  return esc(tr('这是一次破坏性动作：cored 将优雅退出并由 start-cored.sh 启动，')) + '\n' +
    esc(tr('将中断 ') + String(Number(runningRuns) || 0) + tr(' 个 running run（在途 LLM 调用一并终止）。')) + '\n' +
    esc(tr('重启前已逐 run 落 on=config-restart 留痕（Actor=user）供恢复后对账。')) + '\n' +
    (supervised
      ? esc(tr('外部 supervisor 在场——退出后自动启动，轮询 /v1/version commit 确认就绪。'))
      : esc(tr('警告：无外部 supervisor——退出后需手动启动（SSH 跑 start-cored.sh）。'))) +
    (changed.length ? '\n' + esc(tr('将保存：') + changed.map((k) => k + '=' + String(changes[k])).join(', ')) : '');
}

/* ---------- commit 轮询（重启就绪判据） ---------- */

/** pollVersionCommit：轮询 GET /v1/version 直到 commit 与 prev 不同（新进程就绪）。
 *  prev 为空串（版本未注入）=退化为「面恢复可达」判据（连续两次 200 即算就绪——诚实降级，
 *  。超时={ok:false, reason:'timeout'}；opts 可注入 intervalMs/timeoutMs
 *  （测试用小值）。 */
export async function pollVersionCommit(versionFn, prevCommit, opts = {}) {
  const interval = Number(opts.intervalMs) || 2000;
  const timeout = Number(opts.timeoutMs) || 90000;
  const sleep = (ms) => new Promise((res) => setTimeout(res, ms));
  const start = Date.now();
  let seenOK = 0;
  while (Date.now() - start < timeout) {
    await sleep(interval);
    let r = null;
    try { r = await versionFn(); } catch { r = null; }
    if (r && r.ok && r.data) {
      const commit = String(r.data.commit || r.data.shortCommit || '');
      if (prevCommit) {
        if (commit && commit !== prevCommit) return { ok: true, commit };
      } else {
        seenOK++;
        if (seenOK >= 2) return { ok: true, commit };
      }
    }
  }
  return { ok: false, reason: 'timeout' };
}

/* ---------- render 装配 ---------- */

export function render(el, ctx) {
  const admin = currentIsAdmin();
  const section = ctx.route === 'aliases' ? 'aliases' : settingsSectionOf(ctx.params?.section);
  const group = settingsGroupOf(section);
  const title = group === 'providers' ? 'Provider 树' : SETTINGS_SECTIONS[group].label;
  const nav = Object.entries(SETTINGS_GROUPS[group]).map(([key, label]) =>
    '<a href="#/system/' + key + '"' + (section === key ? ' aria-current="page"' : '') + '>' +
    icon('system/' + key) + esc(tr(label)) + '</a>').join('');
  const guide = admin ? '<button type="button" class="btn btn-secondary sm" data-settings-guide>' + esc(tr('重新开启引导')) + '</button>' : '';
  el.innerHTML = '<div class="view-inner workspace-page sys-settings settings-screen" data-section="' + section + '">' +
    workspaceHeading(tr(title), group === 'providers' ? '' : guide, group === 'providers' ? tr('查看上下游服务、Agent 和 Secret 的引用关系。') : '') +
    (group === 'providers' ? '' : '<nav class="settings-nav" aria-label="' + esc(tr('系统设置')) + '">' + nav + '</nav>') +
    (section === 'concurrency' ? '<div class="workspace-stack"><div data-sys-scheduler>' + concurrencyPanelHtml(null, { admin }) + '</div>' +
      (admin ? spaceCleanupHtml() : '') + '</div>' : '<section class="workspace-surface settings-quick" data-settings-quick></section>') + '</div>';
  const screen = el.querySelector('.settings-screen');
  const dirty = () => !!screen.querySelector('[data-settings-dirty]');
  const view = el.ownerDocument.defaultView;
  const guard = async event => {
    if (!screen.isConnected || !dirty() || event.defaultPrevented || event.metaKey || event.ctrlKey || event.altKey || event.shiftKey) return;
    const target = event.target.closest('a[href^="#/"],[data-go],[data-settings-guide]');
    if (!target || target.closest('[data-cc-modal]') || target.target === '_blank') return;
    event.preventDefault();
    event.stopPropagation();
    if (!await confirmModal({ title: tr('放弃未保存的修改？'), confirmText: tr('放弃并离开'), danger: true })) return;
    if (!screen.isConnected || ctx.signal?.aborted) return;
    if (target.hasAttribute('data-settings-guide')) void openGuide(target, ctx);
    else ctx.go(target.dataset.go || target.hash.slice(2));
  };
  if (ctx.signal) {
    const root = screen.closest('.cc-app') || screen;
    root.addEventListener('click', guard, { capture: true, signal: ctx.signal });
    view.addEventListener('beforeunload', event => {
      if (screen.isConnected && dirty()) { event.preventDefault(); event.returnValue = true; }
    }, { signal: ctx.signal });
  }
  el.querySelector('[data-settings-guide]')?.addEventListener('click', (event) => void openGuide(event.currentTarget, ctx));
  if (section === 'aliases') {
    void mountAliases(el.querySelector('[data-settings-quick]'), ctx, admin);
    return;
  }
  if (section === 'providers') {
    const host = el.querySelector('[data-settings-quick]');
    void import('./provider-tree.js').then(m => m.mountProviderTree(host, ctx));
    return;
  }
  if (section === 'memory') {
    void mountMemorySettings(el.querySelector('[data-settings-quick]'), ctx, admin);
    return;
  }
  if (section === 'pools') {
    void mountPools(el.querySelector('[data-settings-quick]'), ctx, admin);
    return;
  }
  if (['scheme', 'work', 'chat', 'session', 'rule'].includes(section)) {
    void mountParameters(el.querySelector('[data-settings-quick]'), ctx, section, admin);
    return;
  }
  if (section === 'runtime') {
    void mountRuntimeConfig(el.querySelector('[data-settings-quick]'), ctx, admin);
    return;
  }
  if (section !== 'concurrency') {
    void mountQuickSettings(el.querySelector('[data-settings-quick]'), ctx, section, admin);
    return;
  }
  if (!admin) return; // admin-only：面板不可见即零装配（服务端同闸兜底）
  bindSpaceCleanup(el.querySelector('[data-space-cleanup]'), ctx.api);
  void paint(el, ctx);
  el.querySelector('[data-sys-scheduler]').addEventListener('click', (ev) => {
    const hit = ev.target && ev.target.closest
      ? ev.target.closest('[data-sys-save],[data-sys-restart],[data-sys-reload]') : null;
    if (!hit || !el.contains(hit)) return;
    ev.preventDefault();
    if (hit.hasAttribute('data-sys-reload')) { void paint(el, ctx); return; }
    if (!concurrencyValid(el)) return;
    if (hit.hasAttribute('data-sys-save')) { void saveOnly(el, ctx); return; }
    void saveAndRestart(el, ctx);
  });
}

/* ---------- 运行配置权威清单（2026-12-17 用户令：env→scheme 迁移收口） ----------
 * 三层口径（唯一权威，随本页静态在册 + GET /v1/scheme/tunable 现读活值）：
 *   ① 启动项=flag（只有最基础的启动命令才是 flag；env 可作 flag 缺省——部署事实）；
 *   ② 行为参数=必须 scheme 声明（runGovernance/pageAudit/notify/connectops/nodeExecute/
 *      innerJudge——2026-12-17 起 env 形态 CORE_SYSTEM_* 全部作废，cored 不读 env）；
 *   ③ 保留 env=凭据与外部服务锚（秘密不进 scheme/git——GH_TOKEN/MAGPIE_GATEWAY_KEY/
 *      FEISHU_*、CORE_SECRETS_DB、AUTH_TOKEN/AUTH_GRANTS_FILE 等部署事实）。 */
const RUNTIME_SCHEMA_LEAVES = [
  ['runGovernance.sweep.apply', '挂起 run 超时收敛是否真写（缺省 false=dry-run）'],
  ['runGovernance.sweep.archiveDays', '终态 run 归档天数（0=关闭，缺省 7）'],
  ['runGovernance.sweep.stuckTTL', 'running 无推进 sweep 候选阈值（缺省 6h）'],
  ['runGovernance.runRate.max', '产出限速窗口内最多受理 run 数（0=关断，缺省 30）'],
  ['runGovernance.runRate.window', '产出限速滑动窗口（缺省 1m）'],
  ['runGovernance.nodeExecute.timeout', '单节点执行预算（缺省 5m）'],
  ['runGovernance.service.suspendTimeout', 'service 会话挂起阈值（缺省 30m）'],
  ['runGovernance.service.probeInterval', '挂起 pid 探活先行间隔（缺省 5m）'],
  ['runGovernance.service.budget.default', '会话预算缺省档（缺省 60m）'],
  ['runGovernance.service.budget.large', '大件档会话预算（缺省 120m）'],
  ['runGovernance.sprint.enabled', '冲刺模式总开关（缺省 false）'],
  ['runGovernance.sprint.tickInterval', '冲刺期扫描轮间隔（缺省 5m）'],
  ['runGovernance.sprint.fanoutMaxConcurrent', '冲刺期派发并发上限（缺省 6）'],
  ['runGovernance.ingest.semanticDedup', 'Escalate 语义 dedup 总线（缺省 false；改后需重启）'],
  ['runGovernance.debug.fanoutJoin', 'fanout join 诊断日志（缺省 false；改后需重启）'],
  ['runGovernance.debug.sweep', 'sweep 扫描诊断（缺省 false；改后需重启）'],
  ['runGovernance.judgeOnlyVisibility', '仅判定 run 列表默认可见性（default-hidden/default-visible；缺省=收起）'],
  ['pageAudit.evidenceDir', '审计证据目录（空=包内临时目录）'],
  ['pageAudit.maxChrome', 'chrome 并发闸上限（缺省 2）'],
  ['notify.pushEvents', '用户推送白名单（空=默认不推送）'],
  ['notify.wake.cooldown', '唤醒点火节流（0=关闭）'],
  ['connectops.run', '交付类执行面挂接 on|off（fail-closed）'],
  ['nodeExecute.run', 'nodeExecute 执行单元挂接 on|off'],
  ['innerJudge.agent', '判决内置 agent 声明名'],
  ['innerJudge.timeout', '单次判决独立超时（缺省 60s）'],
];

const RUNTIME_FLAG_ITEMS = [
  ['--addr', 'HTTP 监听地址（env 缺省 CORE_SYSTEM_ADDR）'],
  ['--scheme', 'scheme 声明文件路径（env 缺省 CORE_SYSTEM_SCHEME）'],
  ['--docs', 'core_design 仓检出目录（env 缺省 CORE_SYSTEM_DOCS）'],
  ['--ops-db / --db-dsn', 'ops/runtime DB 路径（部署事实）'],
  ['--media-root / --skills-dir', '媒体与技能目录（部署事实）'],
  ['--allow-apply', '写面总闸（scheme 可调写/Apply 面前置）'],
];

const RUNTIME_ENV_KEEP = [
  ['CORE_SYSTEM_AUTH_TOKEN / AUTH_GRANTS_FILE', 'API 鉴权凭据（秘密不进 scheme/git）'],
  ['CORE_SECRETS_DB', 'secrets-db 路径（secretRef 解析锚——部署事实）'],
  ['GH_TOKEN / MAGPIE_GATEWAY_KEY / FEISHU_*', '外部服务凭据（env 注入，不入声明面）'],
  ['CORE_SYSTEM_SERVICE_SPAWN_ADDR / SELFHEAL_ADDR / WAKE_ADDR', 'spawn 桥地址（start-cored.sh 三源探活回写——启动接线）'],
  ['CORE_SYSTEM_SINGLE_INSTANCE', '单实例锁（仅排障绕过用）'],
];

/** 运行配置面板（活值随 GET /v1/scheme/tunable 现读；声明缺席=「未声明（落缺省）」）。 */
export async function mountRuntimeConfig(slot, ctx, admin) {
  if (!slot) return;
  const r = await ctx.api.request('v1/scheme/tunable', { signal: ctx.signal });
  if (!slot.isConnected || ctx.signal?.aborted) return;
  const values = (r.ok && r.data && r.data.values) || {};
  // tunable GET values 形态=段→叶子点路径键（"sweep.apply"）——平铺非嵌套。
  const valOf = (path) => {
    const i = path.indexOf('.');
    const sec = path.slice(0, i), leaf = path.slice(i + 1);
    const cur = values[sec] && values[sec][leaf];
    return cur == null || cur === '' ? '' : String(cur);
  };
  const rows = RUNTIME_SCHEMA_LEAVES.map(([p, desc]) => {
    const v = valOf(p);
    return '<tr><td class="mono small">' + esc(p) + '</td><td class="small">' + esc(desc) + '</td>' +
      '<td class="small mono">' + (v ? esc(v) : '<span class="faint">' + esc(tr('未声明（落缺省）')) + '</span>') + '</td></tr>';
  }).join('');
  const flagRows = RUNTIME_FLAG_ITEMS.map(([f, d]) =>
    '<tr><td class="mono small">' + esc(f) + '</td><td class="small">' + esc(d) + '</td></tr>').join('');
  const envRows = RUNTIME_ENV_KEEP.map(([e, d]) =>
    '<tr><td class="mono small">' + esc(e) + '</td><td class="small">' + esc(d) + '</td></tr>').join('');
  slot.innerHTML = '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('运行配置权威清单')) + '</span>' +
    '<span class="h-right">' + (admin ? schemeButton(tr('查看核心 Scheme')) : '') + '</span></div><div class="card-b">' +
    '<div class="small faint mb-1">' + esc(tr('三类配置各有各的入口：启动命令只管把进程启动来；日常行为参数都在核心配置里改（本页列出的每一项都可以在这里看到当前生效值）；只有凭据类秘密才用环境变量注入。')) + '</div>' +
    '<h3 class="sec-title">' + esc(tr('① 行为参数（在核心配置里声明与调整）')) + '</h3>' +
    '<div class="table-responsive"><table class="tbl"><thead><tr><th>' + esc(tr('配置项')) + '</th><th>' + esc(tr('说明')) + '</th><th>' + esc(tr('当前生效值')) + '</th></tr></thead><tbody>' + rows + '</tbody></table></div>' +
    '<h3 class="sec-title mt-2">' + esc(tr('② 启动项（flag——基础启动命令）')) + '</h3>' +
    '<div class="table-responsive"><table class="tbl"><thead><tr><th>' + esc(tr('flag')) + '</th><th>' + esc(tr('说明')) + '</th></tr></thead><tbody>' + flagRows + '</tbody></table></div>' +
    '<h3 class="sec-title mt-2">' + esc(tr('③ 保留 env（凭据/部署事实）')) + '</h3>' +
    '<div class="table-responsive"><table class="tbl"><thead><tr><th>' + esc(tr('env')) + '</th><th>' + esc(tr('说明')) + '</th></tr></thead><tbody>' + envRows + '</tbody></table></div>' +
    '</div></div>';
  slot.querySelector('[data-settings-scheme]')?.addEventListener('click', () => {
    void showSettingsScheme({
      ref: CORE_SCHEME_REF, title: '核心 Scheme（运行段）', route: 'system/scheme?group=runGovernance', routeLabel: tr('查看核心 Scheme'),
      description: tr('行为参数全部走 scheme 声明面；本页清单为唯一权威口径。'),
      fields: [], document: {},
    });
  });
}

async function openGuide(button, ctx) {
  button.disabled = true;
  try {
    const response = await ctx.api.request('v1/chat/guide');
    if (!button.isConnected || ctx.signal?.aborted) return;
    if (!response.ok) throw new Error(response.error || tr('引导暂不可读'));
    if (response.data.stage === 'done') {
      const confirmed = await confirmModal({
        title: tr('重新开启引导'), confirmText: tr('开启'),
        body: '<p>' + esc(tr('从填写项目目标重新开始引导。')) + '</p>',
      });
      if (!confirmed || ctx.signal?.aborted) return;
      const restart = await ctx.api.request('v1/chat/guide', { method: 'POST', body: { action: 'restart' } });
      if (!restart.ok) throw new Error(restart.error || tr('无法开启引导'));
    }
    if (button.isConnected && !ctx.signal?.aborted) ctx.go('chat/guide');
  } catch (error) {
    if (button.isConnected) toast(esc(error.message || tr('引导暂不可读')), 'error');
  } finally {
    button.disabled = false;
  }
}

async function paint(el, ctx, note) {
  const scheduler = el.querySelector('[data-sys-scheduler]');
  const r = await ctx.api.request('v1/scheme/tunable', { signal: ctx.signal });
  if (!scheduler?.isConnected || ctx.signal?.aborted) return;
  const admin = currentIsAdmin();
  if (!r.ok) {
    scheduler.innerHTML = concurrencyPanelHtml(null, { admin, error: String(r.status || 0) + (r.error ? ' · ' + String(r.error) : '') });
    const box = scheduler.querySelector('[data-sys-note]');
    if (box && note) { box.hidden = false; box.textContent = note; }
    return;
  }
  const data = r.data || {};
  scheduler.innerHTML = concurrencyPanelHtml(data, { admin });
  el.__sysBase = (data.values && data.values.taskScheduler) || {}; // diff 基准
  const schemeView = (changes) => {
    const values = Object.fromEntries(CONCURRENCY_LEAVES.map((key) => [key, el.__sysBase[key]]));
    const options = {
      ref: CORE_SCHEME_REF, description: tr('全局、服务和仓库限额共同决定任务何时可以启动。'),
      fields: CONCURRENCY_LEAVES.map((key) => ({
        label: concurrencyFields[key][0], help: concurrencyFields[key][1], path: 'spec.runtime.taskScheduler.' + key,
        value: values[key], next: changes && (changes[key] ?? values[key]), hotReload: true,
      })),
      document: { spec: { runtime: { taskScheduler: { ...values, ...changes } } } },
    };
    return changes ? { ...options, compare: true } : {
      ...options, title: '调度并发 Scheme', route: 'system/scheme?group=taskScheduler', routeLabel: '查看核心 Scheme',
    };
  };
  scheduler.querySelector('[data-settings-scheme]')?.addEventListener('click', () => {
    void showSettingsScheme(schemeView());
  });
  const preview = scheduler.querySelector('[data-settings-preview]');
  if (preview) {
    scheduler.querySelector('.sys-limits').addEventListener('input', () => {
      preview.disabled = !Object.keys(collectChanges(el)).length;
    });
    preview.addEventListener('click', () => {
      if (!preview.disabled && concurrencyValid(el)) void showSettingsScheme(schemeView(collectChanges(el)));
    });
  }
  if (note) {
    const box = el.querySelector('[data-sys-note]');
    if (box) { box.hidden = false; box.textContent = note; }
  }
}

function collectChanges(el) {
  const now = collectConcurrencyForm(el);
  return diffConcurrency(el.__sysBase || {}, now);
}

function designAckOf(el) {
  const box = el.querySelector('[data-sys-designack]');
  return !!(box && box.checked);
}

function setNote(el, text, isError) {
  const box = el.querySelector('[data-sys-note]');
  const state = el.querySelector('[data-sys-restart-state]');
  if (box) { box.hidden = !text; if (text) box.textContent = text; box.className = isError ? 'note error' : 'note'; }
  if (state && text) { state.textContent = text; state.style.color = isError ? 'var(--danger)' : ''; }
}

function saveErrWord(r) {
  let msg = tr('保存失败（') + String(r.status) + '）: ' + String(r.error || '');
  if (r.status === 409 && r.data && r.data.reason === 'design-first') {
    const dd = (r.data.designDoc && (r.data.designDoc.repo + '/' + r.data.designDoc.path)) || 'core_design/concepts/scheme.md';
    msg = tr('design 先行：scheme 字段改动默认必须先触发改设计文档——') +
      ' #/designdoc/' + encodeURIComponent(dd.split('/')[0]) + '/' + encodeURIComponent(dd.split('/').slice(1).join('/')) + '/edit' +
      tr(' 落文档后勾选确认重放。');
  }
  return msg;
}

async function saveTunable(el, ctx, changes) {
  const r = await ctx.api.request('v1/scheme/tunable', {
    method: 'POST',
    body: { values: { taskScheduler: changes }, fieldManager: 'console:system-page', reasonRef: 'issue#432', designAck: designAckOf(el) },
  });
  if (!el.isConnected) return { ok: false };
  if (!r.ok) {
    setNote(el, saveErrWord(r), true);
    toast(esc(saveErrWord(r)), 'error');
    return { ok: false };
  }
  return { ok: true, data: r.data || {} };
}

/** 仅保存（不重启）：三值差异 POST。 */
async function saveOnly(el, ctx) {
  const changes = collectChanges(el);
  if (!Object.keys(changes).length) { setNote(el, tr('无变更字段——未发送请求')); return; }
  const r = await saveTunable(el, ctx, changes);
  if (r.ok) await paint(el, ctx, tr('已保存并热生效（') + Object.keys(changes).join(', ') + tr('）——调度器每轮现读，下一轮生效零重启'));
}

/** 保存并重启：预读（running 数）→ 确认弹窗 → 保存 → POST restart → 轮询 commit → 重读展示新值。 */
async function saveAndRestart(el, ctx) {
  const changes = collectChanges(el);
  // 预读：running run 数 + supervisor 形态。
  const pre = await ctx.api.systemRestartPreview();
  if (!el.isConnected) return;
  if (!pre.ok) {
    setNote(el, tr('重启预读失败（') + String(pre.status || 0) + '）：' + String(pre.error || '') + tr('——未执行任何动作'), true);
    return;
  }
  const pd = pre.data || {};
  if (pd.supervised === false) {
    // 无 supervisor=诚实报「需手动启动」——不发重启请求。
    setNote(el, tr('无外部 supervisor（') + 'CORE_SYSTEM_RESTART_SUPERVISED' + tr(' 缺席）——本机退出后无人启动，需手动重启（SSH 跑 start-cored.sh）'), true);
    return;
  }
  const ok = await confirmModal({
    title: tr('保存并重启 cored'),
    body: restartConfirmBody(pd.runningRuns, pd.supervised === true, changes),
    confirmText: tr('确认重启'),
    danger: true,
  });
  if (!ok) return;
  if (Object.keys(changes).length) {
    const sr = await saveTunable(el, ctx, changes);
    if (!sr.ok) return; // 保存失败=中止重启（错误词已展示）
  }
  // 记录重启前 commit（轮询判据——缺席=空串走面恢复降级判据）。
  let prevCommit = '';
  try {
    const v = await ctx.api.version();
    if (v && v.ok && v.data) prevCommit = String(v.data.commit || '');
  } catch { /* 读面缺席=空串降级 */ }
  const rr = await ctx.api.systemRestart('console:system-page');
  if (!el.isConnected) return;
  if (!rr.ok) {
    setNote(el, tr('重启受理失败（') + String(rr.status || 0) + '）：' + String(rr.error || ''), true);
    return;
  }
  const rd = rr.data || {};
  setNote(el, tr('已受理——将中断 ') + String(Number(rd.runningRuns) || 0) + tr(' 个 running run（已落 on=config-restart 留痕）；轮询 /v1/version 等新进程就绪…'));
  const done = await pollVersionCommit(() => ctx.api.version(), prevCommit);
  if (!el.isConnected) return;
  if (!done.ok) {
    setNote(el, tr('重启等待超时（90s）——commit 未变化/面未恢复。请检查 start-cored.sh 是否启动新进程；配置已保存。'), true);
    return;
  }
  const after = await ctx.api.request('v1/scheme/tunable');
  const nowVals = (after.ok && after.data && after.data.values && after.data.values.taskScheduler) || {};
  const lines = CONCURRENCY_LEAVES.map((k) => k + '=' + String(nowVals[k] == null ? '（缺省）' : nowVals[k])).join(', ');
  setNote(el, tr('重启完成（commit ') + String(done.commit || tr('未注入')) + tr('）——新值生效：') + lines);
  await paint(el, ctx, tr('重启完成（commit ') + String(done.commit || tr('未注入')) + tr('）——新值生效：') + lines);
}
