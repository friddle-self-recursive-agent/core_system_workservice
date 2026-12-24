import { bindLogout } from './core/auth-navigation.js';
/* main.js —— 入口：装配 store+ws+router，挂载 app。
 * 产物形态（#260）：ESM 入口 + 按屏 dynamic import 分块；仍挂 window.CoreConsoleWeb
 * （dsh plugin 面消费；避开宿主原生 app 的 CoreConsole 全局——四次裁决期黑屏定位）。
 * 数据流（单向）：WS/轮询 → store → onChange → 当前屏整屏重绘（首版允许——编辑器
 * textarea 焦点态除外）；屏内异步注水以 location.hash 为 stamp，路由已变即丢弃。
 * 自动挂载：页面存在 [data-core-console] 或 #app 容器即引导；否则由宿主调 CoreConsoleWeb.mount。 */

import '../styles/palette.css';
import '../styles/base.css';
import './library/bootstrap.scss';
import './library/theme.css';
import '../styles/components.css';
import '@xterm/xterm/css/xterm.css';
import '../styles/agent-terminal.css';
import '../styles/home.css';
import '../styles/provider-tree.css';
import '../styles/theme-dsh.css';
import '../styles/motion.css';

import { esc } from './core/format.js';
import { icon as navIcon } from './library/icons.js';
import { createStore } from './core/store.js';
import { createApi, setSSOConfigured } from './core/api.js';
import { createRouter } from './core/router.js';
import { shareUrl } from './core/trace.js';
import { toast } from './screens/modal.js';
import { connectStream, wsUrlOf } from './core/ws.js';
import { snapshotQueryOf } from './core/page-data.js';

import { isUuid } from './core/session-lifecycle.js';
import { SRE_ROUTE, DEVOPS_HOME_ROUTE, DEVOPS_CHAT_ROUTE } from './screens/devops-sre-status.js';
import { DEV_ROUTE } from './screens/dev-status.js';

/* T-UI-01：待处理计数单一事实源——侧栏徽标读 GET /v1/inbox（模块内 30s 缓存），
 * 与首页胶囊/总览 KPI 同一响应同一函数（pendingCountOf）；不再各页自算口径。 */
import { pendingCountOf, refreshPendingInbox, cachedPendingInbox, rememberPendingInbox } from './core/pending-counts.js';

import { ensureLocale, getLocale, onLocaleChange, setLocale, t as tr } from './core/i18n.js';
import { getTheme, resolveTheme, systemPrefersDark, applyTheme, setTheme, onThemeChange, watchSystemTheme } from './core/theme.js';
import { BRAND } from './core/brand.js';
import { ATTENTION_OBJECT_ROUTE, objectBrowseRoute, tagRoute } from './core/object-browse-route.js';
import { SETTINGS_SECTIONS, settingsSectionOf } from './core/settings-sections.js';
import { parseAgentTerminalLocation } from './core/agent-terminal-route.js';
import { wireChatEditEntry } from './core/chat-edit-entry.js';
import { versionInfo, normalizeVersionPayload, mergeVersion, versionDrift, versionLabel, fullVersionString } from './core/build-version.js';

async function loadStyledScreen(screen, stylesheet) {
  const [module] = await Promise.all([screen, stylesheet.then((styles) => styles.load())]);
  return module;
}

function loadWorkspaceScreen(screen) {
  return loadStyledScreen(screen, import('./screens/console-workspace-styles.js'));
}

/* #260 分块加载：screens/* 一律走动态 import()——esbuild splitting 为每个屏产独立
 * `chunk-<name>.<hash8>.js`，路由命中时才拉（首屏只下载入口壳 + 当前屏）。
 * 壳层仍同步依赖的只有：审批徽标计数（approvals-model.js，零 DOM 判定）与
 * 两个路由常量模块（SRE_ROUTE/DEV_ROUTE）。login 的顶栏注水也是异步导入。
 * 屏名→loader 集中在此；新增屏只加一行，路由表照旧可读。 */
const SCREEN_LOADERS = Object.freeze({
  home: () => import('./screens/home.js'),
  login: () => loadWorkspaceScreen(import('./screens/login.js')),
  setup: () => loadWorkspaceScreen(loadStyledScreen(import('./screens/setup.js'), import('./screens/setup-styles.js'))),
  onboarding: () => loadWorkspaceScreen(loadStyledScreen(import('./screens/onboarding.js'), import('./screens/setup-styles.js'))),
  guide: () => loadWorkspaceScreen(loadStyledScreen(import('./screens/guide.js'), import('./screens/setup-styles.js'))),
  projectGuide: () => loadWorkspaceScreen(loadStyledScreen(import('./screens/project-guide.js'), import('./screens/setup-styles.js'))),
  welcome: () => loadWorkspaceScreen(import('./screens/welcome.js')),
  events: () => loadWorkspaceScreen(import('./screens/events.js')),
  workloadHistory: () => loadWorkspaceScreen(import('./screens/workload-history.js')),
  objects: () => loadWorkspaceScreen(import('./screens/objects.js')),
  secrets: () => loadWorkspaceScreen(import('./screens/secrets.js')),
  workTraces: () => loadWorkspaceScreen(import('./screens/work-traces.js')),
  workflowManagement: () => loadWorkspaceScreen(import('./screens/workflow-management.js')),
  textFork: () => loadWorkspaceScreen(import('./screens/text-fork.js')),
  builtins: () => loadWorkspaceScreen(import('./screens/builtins.js')),
  schemeDesign: () => loadWorkspaceScreen(import('./screens/scheme-design.js')),
  /* #304：schemeTunable 独立屏退役——路由重定向到 Scheme 对象编辑器，不再作为懒加载屏；
   * screens/scheme-tunable.js 保留纯函数（白名单元信息表 tunable diff 等）供对象编辑器复用。 */
  /* 2026-12-03 用户令「provider 做 skill 缓存。按设计」——Provider 面（能力面+技能缓存只读展示）。 */
  ticketLoop: () => loadWorkspaceScreen(import('./screens/ticket-loop.js')),
  tasks: () => loadWorkspaceScreen(import('./screens/tasks.js')),
  /* #432 系统页：调度并发面板 + 保存并重启 cored 一体按钮（admin-only）。 */
  concepts: () => loadWorkspaceScreen(loadStyledScreen(import('./screens/concepts.js'), import('./screens/design-reader-styles.js'))),
  system: () => loadWorkspaceScreen(import('./screens/system.js')),
  editor: () => loadWorkspaceScreen(import('./screens/editor.js')),
  designdocEdit: () => loadWorkspaceScreen(import('./screens/designdoc-edit.js')),
  /* #280 设计文档功能巡检写入屏（异常/优化/失效分 scope 核对 → 草稿）。 */
  docAlignment: () => loadWorkspaceScreen(import('./screens/doc-alignment.js')),
  designInspection: () => loadWorkspaceScreen(import('./screens/design-inspection.js')),
  chat: () => loadWorkspaceScreen(import('./screens/chat.js')),
  headlessChat: () => loadWorkspaceScreen(import('./screens/headless_chat.js')),
  approvals: () => loadWorkspaceScreen(import('./screens/approvals.js')),
  approvalDetail: () => loadWorkspaceScreen(import('./screens/approval-detail.js')),
  /* #357 复议屏（审批卡「复议」——文档 + LLM 编辑界面，对提案内容协商修改后再批）。 */
  approvalRevise: () => loadWorkspaceScreen(import('./screens/approval-revise.js')),
  workflows: () => loadWorkspaceScreen(import('./screens/workflows.js')),
  misc: () => loadWorkspaceScreen(import('./screens/misc.js')),
  designReader: () => loadStyledScreen(SCREEN_LOADERS.misc(), import('./screens/design-reader-styles.js')),
  tags: () => loadWorkspaceScreen(import('./screens/tags.js')),
  deployStatus: () => loadWorkspaceScreen(import('./screens/deploy_status.js')),
  devopsHome: () => loadWorkspaceScreen(import('./screens/devops-home.js')),
  userWorkbench: () => loadWorkspaceScreen(loadStyledScreen(import('./screens/user-workbench.js'), import('./screens/user-workbench-styles.js'))),
  devopsSre: () => loadWorkspaceScreen(import('./screens/devops-sre.js')),
  magpieMetric: () => loadWorkspaceScreen(import('./screens/magpie-metric.js')),
  workflowMetrics: () => loadWorkspaceScreen(import('./screens/workflow-metrics.js')),
  devOverview: () => loadWorkspaceScreen(import('./screens/dev-overview.js')),
});

/* 部署基路径注入（window.__CORE_CONSOLE_BASES__: api/ws/apply/drafts——直连同源部署缺省
 * 全空=内置词位不变；dsh 插件代理部署由壳页预置代理词位，见 plugin routes/console-web.ts）。 */
const BASES = (typeof window !== 'undefined' && window.__CORE_CONSOLE_BASES__) || {};
const store = createStore();
const api = createApi(BASES.api || '', { apply: BASES.apply, drafts: BASES.drafts });
const router = createRouter({ defaultRoute: 'welcome' });
const ctx = { store, api, router, go: (p) => router.go(p), params: {}, route: '' };
/* #120 剪贴板退化路径：非安全上下文 navigator.clipboard 缺席时用临时 textarea 兜底。 */
function copyTextFallback(text) {
  if (typeof document === 'undefined') return false;
  try {
    const ta = document.createElement('textarea');
    ta.value = text;
    ta.setAttribute('readonly', '');
    ta.style.position = 'fixed';
    ta.style.opacity = '0';
    document.body.appendChild(ta);
    ta.select();
    const ok = document.execCommand('copy');
    document.body.removeChild(ta);
    return !!ok;
  } catch { return false; }
}
/* 2026-11-27 D 批修复：console ctx 全局出借（sessionctx/chat-refs 消费面——此前只建不借，
 * 上下文条恒空壳「加载中」，引用条/详情弹窗无 api 面。），零新依赖。 */
if (typeof window !== 'undefined') {
  window.__CC_CONSOLE_CTX__ = ctx;
  /* 2026-12-17 用户实证「批准后侧栏徽标不消」：审批判定走 HTTP 零 WS 帧——apRerender
   * 刷完 pending-counts 缓存后经本钩子即时重绘侧栏树（approvalBadge 读强刷后的新值，
   * 数字即时消，不等下次切路由）。sidebarHtml 函数声明提升后此处可用。 */
  window.__CC_SIDEBAR_REPAINT__ = (tree) => {
    try { if (tree && typeof sidebarHtml === 'function') tree.innerHTML = sidebarHtml(); } catch { /* 忽略重绘失败 */ }
  };
}

/* 两级控制台（2026-11-26 用户裁决）：系统控制台=系统视角（总览大屏+操作面）；
 * 业务控制台=占位级（后续 ServiceAgent 登录的业务面，先不加东西）。
 * Batch 3 IA 重构（2026-11-26 全页扫描——以人为本 4 主线 + 系统底层折叠）：
 *   主线四入口按用户心智（首页/工作与流程/Agent 辅助/文档与资产），研发钻取面收进
 *   「系统底层」折叠组（默认收起）。标签存源形态（中文原文）——locale 切换靠
 *   sidebarHtml 渲染期 tr(label) 现译。 */
/* 三级菜单树（2026-11-26 四次裁决：学 dsh 原生侧栏——一级=分组头可折叠，二级=条目，
 * 三级=缩进子组；语言切换挪顶栏右上角）。标签存源形态；icon=单色 glyph。 */
/* #207（2026-12-01 用户裁决）两级路由：#/chat = 会话 list 全屏页（默认落点）；点条目
 * 才进详情（#/session/<id>）。侧栏「会话」入口直接落 list，不再拼默认 agent 深链——
 * 旧的 #/chat/<agent>（如 core-headless）仍可用，按「agent 形态=list」归并（见 chat.render）。 */
/* T-UI-01（2026-12-04 用户裁决）侧栏压减：19 项 → ~8 组。主线入口不再逐页平铺——
 *   开始 / 总览 / 工作流（工作与流程+流程运行+提案）/ 待处理（Agent 辅助+事件管控）/
 *   资产（文档与资产+设计文档+对象工作台+Skill+Provider+连接）/
 *   系统（系统树+标签+议题+关注报告+代码审核）+「系统底层」折叠组（会话+usage 追踪）。
 * 路由词全部保留（只重组 nav 数据结构，深链零变化）；子组折叠复用 foldState。 */
/* #280（2026-12-06 用户令）左侧导航三层重构（以人为本精简首屏）：
 *   L1=人最常用（≤5 项平铺：开始/总览/待处理/工作与流程/流程运行——概览待办审批运行置顶）；
 *   L2=常用（提案/事件管控/会话——次高频工作入口一组）；
 *   L3=折叠两组（「资料」「系统」，默认折叠——低频运维面不淹首屏）。
 * 形态沿用 #288 人话化清理结果不回退；路由词全保留（深链零变化）；折叠复用 foldState。 */
/* #391（2026-12-08 页面审计 #/home 判决）侧栏分组名去工程分面词（R-UX-3）：
 *   「工作面」是「X面」类分面词、「收纳」是工程行话——分组头改人话（常用/资料/系统）；
 *   L1 平铺与条目形态不动（深链零变化、折叠行为不变、折叠键与 data-fold 同步更名）。 */
/* #389（2026-12-09 用户裁决）：
 *   1) 「工作与流程」更名「任务中心」；
 *   2) 新增一级 tab「Workflow」——聚合 workflow 相关注册表（在册 workflow 清单/新建/
 *      清理 job——#376 的清理面归此处 workflows 页；run 视图入口同页两区），路由词保留
 *      （深链 #/workflows 零变化）；
 *   3) 设计文档移到 tab1（sys 首屏 L1 平铺）改名「文档」（#387 编辑设计通路第一入口）。
 * 视觉规格沿用 #377 三级导航体系（一级=分组头可折叠，二级=条目）。 */
const NAV_TREE = [
  {
    level: 'sys', label: BRAND, icon: '▣', home: 'welcome',
    items: [
      /* L1 人最常用（≤5）：首屏一眼可见。 */
      ['home', 'Welcome', '⌂'],
      ['approvals', '人机协同', '✓'],
      /* #389：更名「工作与流程」→「任务中心」。 */
      ['tasks', '任务中心', '⊞'],
      ...(typeof __FIO_TICKET_LOOP__ !== 'undefined' && __FIO_TICKET_LOOP__ ? [['ticket-loop', '工单系统', '⇄']] : []),
      /* #389：新增一级 tab「Workflow」——workflow 相关页签聚合（在册清单/新建/清理
       * job + run 视图入口，均在 #/workflows 页内）。 */
      { label: 'Workflow', icon: '⤳', items: [
        ['workflows', 'Workflow 运行', '⟳'],
        ['workflow-design', 'Workflow 管理', '✎'],
        ['builtins', '内置方案与版本', '▤'],
      ] },
      { label: 'Chat', icon: '◇', items: [
        ['agent-design', 'Agent 设计', '✎'],
        ['chatlist', 'Agent 会话', '✧'],
      ] },
      { label: '文档', icon: '▤', items: [
        ['designdoc', '设计文档', '✎'],
        ['obj', '对象工作台', '▭'],
        ['secrets', '秘密管理', '◆'],
      ] },
      { label: '工作台', icon: '◷', items: [
        ['work-traces', '工作报告', '◷'],
        ['proposals', '提案', '✦'],
      ] },
      { label: '系统', icon: '☷', items: [
        ['tree', '系统树', '▦'],
        ['concepts', '概念与依赖', '⎇'],
        ['events', '事件', '⚡'],
        ['tags', '标签', '#'],
      ] },
      { label: '设置', icon: '⚙', items: Object.entries(SETTINGS_SECTIONS).map(([id, { label, icon }]) =>
        ['system/' + id, label, icon]) },
    ],
  },
  {
    /* #116/#166：devops 工作台（第四域；权威=systems/devops/system.yaml pages）。
     * 侧栏树切到 devops 域条目：SRE 监控页（#116）+ 工作流页（#166——devops 声明的
     * builtin-devops-core 默认工作流运行面，复用已交付 workflows 模块，不重写）。 */
    level: 'devops', label: 'devops 工作台', icon: '◉', home: 'devops-home',
    items: [
      ['devops-home', '工作台首页', '⌂'],
      ['devops-sre', 'SRE 服务监控', '◉'],
      ['metrics', '指标', '◔'],
      /* #262（2026-12-02 用户裁决）：magpie-metric 读的是 llm-metric-system /
       * magpie-metric-system-instance（安装、运行时、容器、指标端点）——属 devops
       * 「装/跑/看运行时」面，不再挂 sys 的「系统底层」。路由词保留，老深链
       * #/magpie-metric 仍可用，且 paintNav 会按本表高亮到 devops 工作台。 */
      ['magpie-metric', 'LLM 指标', '◎'],
      ['workflows', '工作流运行', '⤳'],
    ],
  },
  {
    /* #139：dev 工作台（developer 域；权威=systems/builtin/developer-system/system.yaml
     * pages.dev-overview）。与 devops 工作台同级切换；SRE 之于 devops = 构建健康之于
     * developer（build 闸/push 回执/交付闸的指标面）。 */
    level: 'dev', label: 'dev 工作台', icon: '⌨', home: 'dev-overview',
    items: [
      [DEV_ROUTE, 'dev 工作台', '⌨'],
    ],
  },
  {
    level: 'user', label: '用户工作台', icon: '♙', home: 'user',
    items: [
      ['user/directory', '用户管理', '♙'],
      ['user/groups', '组管理', '◫'],
      ['user/roles', '角色管理', '◈'],
      ['user/sources', '身份来源', '⇄'],
      ['user/access', '我的权限', '◇'],
      ['user/credentials', '个人凭据', '⌑'],
      ['user/feishu', '飞书通讯录', '▤'],
    ],
  },
  {
    /* #107：左上角界面切换新增 deploy-system 界面（scope 相同，零臆造页面——
     * 唯一落点=已声明的部署视图；点击一级 Tab 直接进本界面首页。 */
    level: 'deploy', label: '部署视图', icon: '⇧', home: 'deploy-status',
    items: [
      ['deploy-status', '部署视图', '◈'],
    ],
  },
];
let curLevel = 'sys';
try { curLevel = (typeof localStorage !== 'undefined' && localStorage.getItem('cc.level')) || 'sys'; } catch { /* ignore */ }

/* #116/#157 工作台切换：品牌行副标题随当前工作台现译（按钮形态反映当前工作台），
 * 切换入口=#157 品牌行下拉；状态沿用 cc.level，刷新记忆；切回 sys 恢复原导航树。 */
const WORKBENCH_LABEL = Object.freeze({ sys: '系统工作台', devops: 'devops 工作台', dev: 'dev 工作台', deploy: '部署视图' });
/* #157：未来新增工作台自动进菜单后，按钮形态须与菜单同源——未登记 WORKBENCH_LABEL 的
 * 新 level 回退到 NAV_TREE 的 sec.label，不再错误落回「系统工作台」。 */
function workbenchLabel(level) {
  const sec = navTree().find((s) => s.level === level);
  return tr(WORKBENCH_LABEL[level] || (sec && sec.label) || WORKBENCH_LABEL.sys);
}
function paintWorkbenchLabel() {
  try {
    const el = document.querySelector('[data-workbench-label]');
    if (el) el.textContent = workbenchLabel(curLevel);
    /* #157：菜单项随工作台/语言重绘（active 态与现译同步）；菜单保持收起。 */
    const menu = document.querySelector('[data-workbench-menu]');
    if (menu) menu.innerHTML = workbenchMenuItemsHtml();
  } catch { /* 无 DOM 环境 */ }
}

/* #116 左栏整栏收起：窄条 icon-only，状态 localStorage 记忆；
 * 收起时 nav 项保留 title（原生 hover 浮出形态），点侧栏箭头即展开。 */
let sideCollapsed = typeof window !== 'undefined' && !!window.matchMedia?.('(max-width: 700px)').matches;
try {
  const savedSide = typeof localStorage !== 'undefined' ? localStorage.getItem('cc.sideCollapsed') : null;
  if (savedSide !== null) sideCollapsed = savedSide === '1';
} catch { /* ignore */ }
function paintSideCollapsed(root) {
  const scope = root || (typeof document !== 'undefined' ? document : null);
  if (!scope || !scope.querySelector) return;
  const app = scope.querySelector('.app');
  if (app) app.classList.toggle('side-collapsed', sideCollapsed);
  const btn = scope.querySelector('[data-side-collapse]');
  if (btn) {
    const title = tr(sideCollapsed ? '展开左栏' : '收起左栏');
    btn.title = title;
    btn.setAttribute('aria-label', title);
    btn.textContent = sideCollapsed ? '»' : '«';
  }
}

/* 顶栏右区 icon 控件（#159）：连接绿点 + 语言地球 + 主题三态；两个 icon 各带点击弹层。
 * 键盘可达：触发与选项均为原生 button（Tab 可达 / Enter·Space 触发），Esc 收起并回焦；
 * 语言选择记忆走 i18n 的 cc.locale，主题记忆走 theme.js 的 cc.theme。 */
const GLOBE_ICON = '<svg viewBox="0 0 24 24" aria-hidden="true">' +
  '<circle cx="12" cy="12" r="9"></circle>' +
  '<path d="M3 12h18M12 3c2.5 2.6 3.8 5.6 3.8 9s-1.3 6.4-3.8 9c-2.5-2.6-3.8-5.6-3.8-9S9.5 5.6 12 3z"></path></svg>';
const THEME_ICON = Object.freeze({
  light: '<svg viewBox="0 0 24 24" aria-hidden="true"><circle cx="12" cy="12" r="4"></circle>' +
    '<path d="M12 2v2M12 20v2M4.9 4.9l1.4 1.4M17.7 17.7l1.4 1.4M2 12h2M20 12h2M4.9 19.1l1.4-1.4M17.7 6.3l1.4-1.4"></path></svg>',
  dark: '<svg viewBox="0 0 24 24" aria-hidden="true"><path d="M20 14.5A8.5 8.5 0 0 1 9.5 4a8.5 8.5 0 1 0 10.5 10.5z"></path></svg>',
  system: '<svg viewBox="0 0 24 24" aria-hidden="true"><rect x="3" y="4" width="18" height="13" rx="2"></rect>' +
    '<path d="M8 21h8M12 17v4"></path></svg>',
});

function menuItemHtml(attr, value, label, selected) {
  return '<button class="topbar-menu-item' + (selected ? ' selected' : '') + '" role="menuitemradio" ' +
    'aria-checked="' + (selected ? 'true' : 'false') + '" ' + attr + '="' + esc(value) + '">' +
    esc(tr(label)) + (selected ? '<span class="topbar-menu-check" aria-hidden="true">✓</span>' : '') + '</button>';
}

function iconControlHtml(which, icon, title, items) {
  return '<span class="topbar-control">' +
    '<button class="topbar-icon" data-menu-toggle="' + which + '" title="' + esc(title) + '" aria-label="' + esc(title) +
    '" aria-haspopup="menu" aria-expanded="false">' + icon + '</button>' +
    '<div class="topbar-menu" data-menu-panel="' + which + '" role="menu" hidden>' + items + '</div></span>';
}

function langControlHtml() {
  const cur = getLocale();
  /* 语言名用各自母语。 */
  const items = ['zh', 'en'].map((id) => {
    const label = id === 'zh' ? '中文' : 'English';
    const on = cur === id;
    return '<button class="topbar-menu-item' + (on ? ' selected' : '') + '" role="menuitemradio" aria-checked="' +
      (on ? 'true' : 'false') + '" data-lang="' + id + '">' + label +
      (on ? '<span class="topbar-menu-check" aria-hidden="true">✓</span>' : '') + '</button>';
  }).join('');
  return iconControlHtml('lang', GLOBE_ICON, tr('切换语言'), items);
}

function themeControlHtml() {
  const cur = getTheme();
  const items = [['light', '浅色'], ['dark', '深色'], ['system', '跟随系统']]
    .map(([id, label]) => menuItemHtml('data-theme', id, label, cur === id)).join('');
  return iconControlHtml('theme', THEME_ICON[cur] || THEME_ICON.light, tr('切换主题'), items);
}

function topbarRightInnerHtml() {
  /* 连接态只剩一个绿点；状态词收进 hover tooltip（paintConn 维护 title/aria-label）。
   * #254：登录态槽位——#292：登录态探测是异步的，首帧不再直出「登录」按钮
   * （已登录首帧绿点+登录并存=形态矛盾）；探测结果由 paintAuthControl 注水：
   * 已登录=用户名+退出；未登录=显式「登录」入口；探测失败=保持登录入口。 */
  return '<button class="lamp off" type="button" data-conn-lamp-top></button>' +
    '<span class="topbar-auth" data-auth-slot hidden><button type="button" class="topbar-link" data-go="login">' +
    esc(tr('登录')) + '</button></span>' +
    langControlHtml() + themeControlHtml();
}

/* #157/#142 的 shellHtml 隔离求值测试把 langToggleHtml 作为桩注入；此处保留同名位，
 * 运行态返回整个顶栏右区内层（绿点 + 两 icon），测试桩仍只回语言 span。 */
function langToggleHtml() { return topbarRightInnerHtml(); }

/* 子栏目默认展开，以 data-fold 为键记住本次操作的折叠状态。 */
const foldState = {};

/* 审批徽标数（人一眼看到欠账）。
 * T-UI-01（2026-12-04）：口径=GET /v1/inbox（pendingCountOf 单源，与首页胶囊/总览 KPI
 * 同一响应）。旧「approvalLedgerItems(store) 自算」口径已退役——侧栏徽标曾与总览/审批页
 * 各数各的（五重计数打架）。数据由快照钩子 refreshPendingInbox 预热（30s 缓存共享）。 */
function approvalBadge() {
  try {
    const n = pendingCountOf(cachedPendingInbox() || store.inbox?.());
    return '<span class="nav-badge"' + (n ? '' : ' hidden') + '>' + n + '</span>';
  } catch { return ''; }
}

/* 侧栏：品牌行 + 三级分组树（一级 section 头=级别折叠；二级条目 icon+徽；三级缩进子组）。 */
function navTree() { return NAV_TREE; }

/* #157 工作台切换收进品牌行下拉：顶栏 level-tabs 整排退役（tab 行不许承载越来越多的工作台）。
 * 切换入口=侧栏品牌行「当前工作台 ▾」点击出下拉，列出全部一级 NAV_TREE 工作台
 * （sys/devops/dev/deploy/未来新增自动进菜单）；数据源恒为 navTree()，无页面名/面包屑。 */
function workbenchMenuItemsHtml() {
  return navTree().map((sec) => {
    const on = curLevel === sec.level;
    return '<button class="wb-menu-item' + (on ? ' active' : '') + '" data-level="' + esc(sec.level) + '">' +
      '<span class="nav-ico">' + sec.icon + '</span>' + esc(tr(WORKBENCH_LABEL[sec.level] || sec.label)) + '</button>';
  }).join('');
}
function workbenchMenuHtml() {
  return '<div class="wb-menu" data-workbench-menu hidden>' + workbenchMenuItemsHtml() + '</div>';
}
function closeWorkbenchMenu(root) {
  const scope = root || (typeof document !== 'undefined' ? document : null);
  if (!scope || !scope.querySelector) return;
  const menu = scope.querySelector('[data-workbench-menu]'); if (menu) menu.hidden = true;
  const toggle = scope.querySelector('[data-workbench-toggle]');
  if (toggle) toggle.setAttribute('aria-expanded', 'false');
}

/* 侧栏条目行（icon+形态+可选徽标；#116 title 供收起态 hover；nav-text 供窄条隐藏形态）。
 * #318 口径 tooltip：待处理徽标数=GET /v1/inbox approvals.pending（含挂起 run 闸/派单待批/
 * 待批提案/草稿待审+escalate 停等 run）；进页看到的「待你处理 N 件」清单与徽标同一投影
 * （inbox 行集逐行归类计数）——差异只可能来自快照与读面的时间差，不另立口径。 */
function currentUserNavRoute() {
  const pattern = router.current.pattern;
  return pattern === 'user' ? 'user/directory' : pattern.split('/').slice(0, 2).join('/');
}

function activeNavRoute(route, current = router.current.route) {
  const section = route.split('/')[0];
  if (section === 'user') return current === 'user' && route === currentUserNavRoute();
  if (section === 'system') return current === 'system' && route === 'system/' + settingsSectionOf(router.current.params?.section);
  return current === section || (section === 'home' && current === 'welcome') ||
    (section === 'tasks' && current === 'task') ||
    (section === 'events' && current === 'event') ||
    (section === 'workflows' && current === 'wf') ||
    (section === 'proposals' && (current === 'prop' || (current === 'doc' && router.current.params?.kind === 'Proposal'))) ||
    (section === 'approvals' && (current === 'approval' || current === 'inbox')) ||
    (section === 'obj' && (current === 'objlist' || (current === 'doc' && router.current.params?.kind !== 'Proposal'))) ||
    (section === 'chatlist' && (current === 'session' || current === 'chat'));
}

function navItemHtml(route, label, icon, cls) {
  const badge = route === 'approvals' ? approvalBadge() : '';
  const text = esc(tr(label));
  const title = route === 'approvals'
    ? esc(tr('数字表示收件箱中的审批通知数，含待核对的历史记录'))
    : text;
  const current = activeNavRoute(route);
  return '<a class="nav-item ' + cls + (current ? ' active' : '') + '" href="#/' + esc(route) + '" aria-label="' + text + '" title="' + title +
    '" data-nav="' + esc(route.split('/')[0]) + '" data-go="' + esc(route) + '"' + (current ? ' aria-current="page"' : '') +
    '><span class="nav-ico" aria-hidden="true">' + navIcon(route, icon) + '</span><span class="nav-text">' + text + '</span>' + badge + '</a>';
}

function navEntryHtml(entry) {
  if (Array.isArray(entry)) return navItemHtml(...entry, 'l2');
  const { label, icon, items } = entry;
  const closed = !!foldState[label];
  return '<button type="button" class="nav-sub-h" title="' + esc(tr(label)) + '" aria-label="' + esc(tr(label)) +
    '" aria-expanded="' + !closed + '" data-fold="' + esc(label) + '">' +
    '<span class="nav-ico" aria-hidden="true">' + icon + '</span><span class="nav-text">' + esc(tr(label)) + '</span>' +
    '<span class="fold-chev" aria-hidden="true"></span></button>' +
    (closed ? '' : '<div class="side-nav l3">' + items.map((item) => navItemHtml(...item, 'l3')).join('') + '</div>');
}

function sidebarHtml() {
  const section = navTree().find((item) => item.level === curLevel) || navTree()[0];
  return '<nav class="side-nav l2" aria-label="' + esc(tr('主导航')) + '">' + section.items.map(navEntryHtml).join('') + '</nav>';
}

function sideFootHtml() {
  // L-01：侧栏底角状态灯退役（顶栏单灯保留）。#158：底角=品牌+版本形态
  // `Fio vX.Y.Z (短sha)`（构建注入；缺席=「dev 未注入」），点击复制完整版本串。
  const info = versionInfo();
  return '<div class="side-foot">' +
    '<button type="button" class="side-foot-ver mono" data-build-ver title="' + esc(fullVersionString(info)) +
    '" data-ver-full="' + esc(fullVersionString(info)) + '">' + esc(versionLabel(info)) + '</button>' +
    '</div>';
}

/** #158 侧栏底角版本注水：构建注入值先展示，再读 GET /v1/version 以运行期真值回填
 * （部署后 bin 版本优先；读失败/未注入=保留构建值或诚实「dev 未注入」）。
 * #258：构建 commit 与运行期 commit 不同=部署未对齐——顶部黄条显式提示，不静默。 */
async function hydrateBuildVersion(root) {
  const btn = root && root.querySelector ? root.querySelector('[data-build-ver]') : null;
  if (!btn) return;
  const build = versionInfo();
  let info = build;
  let runtime = null;
  try {
    if (api && typeof api.version === 'function') {
      const r = await api.version();
      if (r && r.ok === true && r.data) {
        runtime = normalizeVersionPayload(r.data);
        info = mergeVersion(build, runtime);
      }
    }
  } catch { /* 读面缺席=保留构建注入值 */ }
  if (!btn.isConnected) return;
  const label = versionLabel(info);
  const full = fullVersionString(info);
  btn.textContent = label;
  btn.setAttribute('title', full);
  btn.setAttribute('data-ver-full', full);
  paintVersionDrift(root, versionDrift(build, runtime));
  paintVerifyGateWarning(root, runtime && runtime.verifyGate);
}

/** #258 部署未对齐黄条：前端构建 commit 与后端运行 commit 不同即显式提示。
 * 只提示、不拦截（读面仍可用）；重建控制台后自动消失。 */
function paintVersionDrift(root, drift) {
  if (!root || !root.querySelector) return;
  const wrap = root.querySelector('.main-wrap') || root;
  const old = wrap.querySelector('[data-ver-drift]');
  if (!drift) { if (old) old.remove(); return; }
  let el = old;
  if (!el) {
    el = document.createElement('div');
    el.className = 'ver-drift';
    el.setAttribute('data-ver-drift', '');
    el.setAttribute('role', 'alert');
    const topbar = wrap.querySelector('.topbar');
    if (topbar && topbar.parentNode === wrap) wrap.insertBefore(el, topbar.nextSibling);
    else wrap.insertBefore(el, wrap.firstChild);
  }
  el.textContent = tr('前端构建 ') + drift.buildCommit + tr(' 与后端运行 ') + drift.runtimeCommit +
    tr(' 版本不一致——部署未对齐，请重建控制台。');
}

/* opt-39：Verify 硬 gate 关闭时显式提示（读 /v1/version 的 verifyGate.on）。
 * 语义：任务「跑完」不等于「被验证过」——gate 关着＝任何改动都能标完成，包括没编译过的。
 * 只提示不拦截（读面仍可用），但绝不静默。 */
function paintVerifyGateWarning(root, gate) {
  if (!root || !root.querySelector || !gate) return;
  const wrap = root.querySelector('.main-wrap') || root;
  const off = gate.on === false;
  const old = wrap.querySelector('[data-verify-gate]');
  if (!off) { if (old) old.remove(); return; }
  let el = old;
  if (!el) {
    el = document.createElement('details');
    el.className = 'ver-drift';
    el.setAttribute('data-verify-gate', '');
    const topbar = wrap.querySelector('.topbar');
    const anchor = wrap.querySelector('[data-ver-drift]') || topbar;
    if (anchor && anchor.parentNode === wrap) wrap.insertBefore(el, anchor.nextSibling);
    else wrap.insertBefore(el, wrap.firstChild);
  }
  el.innerHTML = '<summary>' + esc(tr('自动验证未启用')) + '</summary><p>' +
    esc(tr('运行仍会执行，完成的结果需要人工核对。管理员可配置 cored --verify-target。')) + '</p>';
}

/* #157/#142：顶栏零 tab——当前页名由内容区 screenHead 出一份，工作台切换收进品牌行下拉。 */
function shellHtml() {
  return '<div class="app">' +
    '<aside class="sidebar" id="cc-sidebar">' +
    '<div class="side-logo"><span class="logo-mark">' + BRAND.charAt(0) + '</span>' +
    '<span class="logo-text"><span class="logo-name">' + BRAND + '</span><br>' +
    '<span class="wb-switch">' +
    '<button class="logo-sub wb-toggle" data-workbench-toggle aria-expanded="false" title="' + esc(tr('切换工作台')) + '">' +
    '<span data-workbench-label>' + esc(workbenchLabel(curLevel)) + '</span><span class="wb-caret">▾</span></button>' +
    workbenchMenuHtml() +
    '</span></span>' +
    '<button class="side-collapse-btn" data-side-collapse title="' + esc(tr(sideCollapsed ? '展开左栏' : '收起左栏')) +
    '" aria-label="' + esc(tr(sideCollapsed ? '展开左栏' : '收起左栏')) + '">' + (sideCollapsed ? '»' : '«') + '</button>' +
    '<button type="button" class="topbar-icon mobile-nav-close" data-mobile-nav-close aria-label="' +
    esc(tr('关闭菜单')) + '">×</button>' +
    '</div>' +
    '<div data-nav-tree>' + sidebarHtml() + '</div>' +
    sideFootHtml() +
    '</aside>' +
    '<div class="mobile-nav-backdrop" data-mobile-nav-close aria-hidden="true"></div>' +
    '<div class="main-wrap"><header class="topbar">' +
    '<button type="button" class="btn mobile-nav-toggle" data-mobile-nav-toggle aria-expanded="false" aria-controls="cc-sidebar">' +
    esc(tr('菜单')) + '</button>' +
    '<span class="topbar-right">' + langToggleHtml() + '</span>' +
    '</header>' +
    '<main class="main"><div class="view" id="view"></div></main></div></div>';
}

/* 导航高亮（route→nav 前缀映射；§19 R5：report 不再映射 tasks——双高亮残留）。 */
function paintNav(route) {
  /* #262：先按路由切一级归属，再统一高亮侧栏。旧深链 #/magpie-metric 从 sys 进入
   * devops 时，若先高亮旧树再重绘，新渲染的 devops 树会丢失 active（工作台切对了、
   * 条目却没高亮）——顺序反过来，工作台与条目都按同一张 NAV_TREE 收敛。 */
  const navRoute = route === 'welcome' ? 'home' : route;
  const wantLevel = (function () {
    const routesOf = (entry) => Array.isArray(entry)
      ? [entry[0]]
      : (entry && Array.isArray(entry.items) ? entry.items.filter(Array.isArray).map((it) => it[0]) : []);
    const hit = navTree().find((s) => s.items.some((entry) => routesOf(entry)
      .some((r) => r === navRoute || r.split('/')[0] === navRoute)));
    return hit ? hit.level : null;
  })();
  if (wantLevel && wantLevel !== curLevel) {
    curLevel = wantLevel;
    try { localStorage.setItem('cc.level', curLevel); } catch { /* ignore */ }
    const tree = document.querySelector('[data-nav-tree]'); if (tree) tree.innerHTML = sidebarHtml();
    paintWorkbenchLabel();
  }
  document.querySelectorAll('[data-nav]').forEach((item) => {
    const on = activeNavRoute(item.dataset.go, route);
    item.classList.toggle('active', on);
    if (on) item.setAttribute('aria-current', 'page');
    else item.removeAttribute('aria-current');
  });
}

/* 屏包装（params 注入+当前 route 记录+导航高亮；#142 页面名只由屏内 screenHead 出一份）。
 * F-02 错误边界：屏渲染抛错=显式错误卡（屏名+错误形态），导航照常 paintNav——
 * 不再静默卡 loading/整屏崩溃导航残留在上一页（loop-87 审计 F-02 收口）。 */
/* 屏渲染代际：懒加载 import 期间用户已换路由 → 丢弃过期结果（不把 A 屏画到 B 路由）。 */
let screenGen = 0;

function screenErrorHtml(msg) {
  return '<div class="view-inner"><div class="dh"><div class="dh-main"><div class="dh-title"><h1>Screen Error</h1></div>' +
    '<div class="dh-sub">该屏渲染失败——错误已显式呈现（不静默卡加载；返回或换屏即恢复）。</div></div></div>' +
    '<div class="card"><div class="card-b"><div class="small faint mono pre-wrap" >' +
    esc(String(msg || 'unknown')) +
    '</div><div class="mt-25" ><button class="btn btn-secondary sm" data-go="home">回对话</button> ' +
    '<button class="btn btn-ghost sm" data-retry-screen="1">重试本屏</button></div></div></div></div>';
}

function showScreenError(el, msg, onRetry) {
  try {
    el.innerHTML = screenErrorHtml(msg);
    const retry = el.querySelector('[data-retry-screen]');
    if (retry) retry.addEventListener('click', onRetry);
  } catch { /* 错误卡也失败=保留原 DOM */ }
}

function screenOf(fn) {
  return (el, params) => {
    const gen = ++screenGen;
    const { route, pattern, signal } = router.current;
    const screenCtx = { ...ctx, params, route, pattern, signal };
    try {
      fn(el, screenCtx);
    } catch (err) {
      showScreenError(el, (err && err.message) || err, () => {
        if (gen === screenGen) screenOf(fn)(el, params);
      });
    }
    paintNav(router.current.route);
  };
}

/* #260：按屏懒加载（dynamic import → esbuild splitting）。命中路由才拉对应 chunk；
 * 首帧先给加载态，导入完成后交回 screenOf 统一错误卡/导航高亮。 */
function lazyScreen(name, exportName = 'render') {
  const loader = SCREEN_LOADERS[name];
  return (el, params) => {
    if (!loader) {
      showScreenError(el, '未知屏：' + name, () => {});
      return;
    }
    const gen = ++screenGen;
    const current = router.current;
    paintNav(router.current.route);
    // Keep the sending bubble mounted until the session screen can take over.
    if (!(current.route === 'session' && el.querySelector?.('.home-opening'))) {
      el.innerHTML = '<div class="view-inner"><div class="empty"><div role="status" class="small faint cc-working">' + esc(tr('正在加载…')) + '</div></div></div>';
    }
    // opt-37：分块加载失败自动重试一次（300ms 后）——CDN/构建产物切换瞬间的 404 不该
    // 直接弹「加载失败」；仍失败才走手动重试面板。
    // #356：部署换 dist 后持旧壳的已开会话引用已删 chunk（chunk-*.js 404）曾直接
    // 「Screen Error」——重试仍 404 时自动强刷一次取新壳（index 壳页 no-store，刷新即新
    // manifest）；sessionStorage 哨兵防循环（刷新后仍 404=真坏，落手动重试面板）。
    const loadOnce = (attempt) => loader().catch((e) => {
      if (attempt >= 1) {
        try {
          const k = '__ccChunkHardReload';
          if (!sessionStorage.getItem(k)) {
            sessionStorage.setItem(k, String(Date.now()));
            location.reload();
            return new Promise(() => {}); // 刷新进行中——挂起不落错误面板
          }
          sessionStorage.removeItem(k);
        } catch { /* sessionStorage 拒访=跳过强刷 */ }
        throw e;
      }
      return new Promise((res) => setTimeout(res, 300)).then(() => loadOnce(attempt + 1));
    });
    Promise.all([loadOnce(0), ctx.preparePage?.(current)]).then(([mod]) => {
      if (gen !== screenGen || current.signal?.aborted) return;
      const fn = mod[exportName];
      if (typeof fn !== 'function') throw new Error('屏模块缺导出：' + name + '.' + exportName);
      screenOf(fn)(el, params);
    }).catch((err) => {
      if (gen !== screenGen || current.signal?.aborted) return;
      showScreenError(el, '屏模块加载失败（' + name + '）：' + ((err && err.message) || err), () => {
        if (gen === screenGen) lazyScreen(name, exportName)(el, params);
      });
    });
  };
}

/* 连接态绘制（#159：顶栏只剩绿点——状态词收进 hover tooltip，无常驻文字）。 */
let lastConnState = 'connecting';
function paintConn(state) {
  lastConnState = state;
  const tip = { connected: tr('已连接'), reconnecting: tr('重连中…'), degraded: tr('降级轮询（30s）'), connecting: tr('连接中…') }[state] || state;
  const cls = { connected: 'ok', reconnecting: 'warn', degraded: 'warn', connecting: 'off' }[state] || 'off';
  document.querySelectorAll('[data-conn-lamp-top]').forEach((lamp) => {
    lamp.className = 'lamp ' + cls + (state === 'connected' ? ' pulse-ok' : '');
    lamp.title = tip;
    lamp.setAttribute('aria-label', tip);
  });
}

/** #260：顶栏登录态注水也走懒加载——login 屏 chunk 只在需要时导入（失败=保持登录入口）。 */
async function paintLogin(root) {
  try {
    const mod = await SCREEN_LOADERS.login();
    await mod.paintAuthControl(root, ctx);
  } catch { /* chunk 缺席/网络失败=不阻断页面，保持「登录」入口 */ }
}

/* #254 登录态首帧：先问 SSO 是否已配置（已配置=未登录写面不落缺省操作员），再注水用户名。 */
async function bootstrapAuth(root, ctx) {
  try {
    const r = await api.authStatus();
    if (r && r.ok && r.data) {
      ctx.portal = r.data;
      setSSOConfigured(r.data.configured === true);
    }
  } catch { /* 读失败=保持单操作员缺省路径，不阻断页面 */ }
  await paintLogin(root);
}

/* 快照后正文预取（rv 变化才 fetch——docCache 语义；并发 4、单轮上限 24）。
 * #313 ConnectorOps N+1 收口：绑定/登记类对象（ConnectorOps/Agent/Provider/WorkService…）
 * 的正文只有对应工作台打开时才需要——此前首屏预热把它们逐个 GET（实测 wf 详情页 14×
 * ConnectorOps + 2×Agent 共 16 个请求全是预热，页面渲染零消费）。本类对象出预热队列
 * （工作台/editor 屏自带按需现读），预热只留真正会整页渲染正文的 Doc 族。 */
const PREFETCH_CONTENT_SKIP = new Set([
  'ConnectorOps', 'Agent', 'Provider', 'WorkService', 'ServiceInstance', 'ServiceDesc',
  'Notification', 'Ref', 'Role', 'Group',
]);
let hydrating = false;
async function hydrateDocs() {
  if (hydrating) return;
  hydrating = true;
  try {
    const stale = store.staleDocs(24).filter((r) => !PREFETCH_CONTENT_SKIP.has(String(r.kind || '')));
    let i = 0;
    const worker = async () => {
      while (i < stale.length) {
        const r = stale[i++];
        const res = await api.object(r.kind, r.scope, r.name);
        if (res.ok) {
          const data = res.data && typeof res.data === 'object' ? res.data : {};
          const content = data.content != null ? String(data.content) : (typeof res.data === 'string' ? res.data : JSON.stringify(res.data, null, 2));
          store.cacheDoc(r.kind, r.scope, r.name, r.rv, content);
        }
      }
    };
    await Promise.all(Array.from({ length: Math.min(4, stale.length) }, worker));
    if (stale.length && (router.current.route === 'tags' || router.current.route === 'obj')) {
      router.render();
    }
  } finally { hydrating = false; }
}

export function mount(root, opts = {}) {
  if (!root) return null;
  wireChatEditEntry(root); // 「编辑」=chat 对话编辑（R-UX-18 全局委托——任意屏注入的钮都接）
  root.classList.add('cc-app');
  const terminalRoute = parseAgentTerminalLocation((opts.location || root.ownerDocument.defaultView?.location)?.search);
  if (terminalRoute) {
    root.textContent = tr('正在连接 Agent 终端…');
    void import('./screens/agent-terminal.js')
      .then(({ mountAgentTerminal }) => mountAgentTerminal(root, terminalRoute))
      .catch(() => { root.textContent = tr('Agent 终端加载失败'); });
    return null;
  }
  root.innerHTML = shellHtml();
  const paintTheme = () => applyTheme(root, resolveTheme(getTheme(), systemPrefersDark(opts.window || (typeof window !== 'undefined' ? window : null))));
  paintTheme(); // #159：首帧套用记忆的主题（含跟随系统），不闪白
  /* #159 顶栏弹层互斥：同一时刻最多一个开；点外/Esc 收起。 */
  const closeTopMenus = () => {
    root.querySelectorAll('[data-menu-panel]').forEach((p) => { p.hidden = true; });
    root.querySelectorAll('[data-menu-toggle]').forEach((b) => b.setAttribute('aria-expanded', 'false'));
  };
  const mobileMenu = root.querySelector('[data-mobile-nav-toggle]');
  const setMobileNav = (open, restoreFocus = false) => {
    if (!mobileMenu) return;
    const app = mobileMenu.closest('.app');
    if (app.classList.contains('mobile-nav-open') === open) return;
    app.classList.toggle('mobile-nav-open', open);
    mobileMenu.setAttribute('aria-expanded', String(open));
    app.querySelector('.main-wrap').inert = open;
    if (open) app.querySelector('.mobile-nav-close').focus();
    else if (restoreFocus) mobileMenu.focus();
  };
  const shellWindow = opts.window || root.ownerDocument?.defaultView;
  shellWindow?.addEventListener?.('hashchange', () => setMobileNav(false));
  shellWindow?.matchMedia?.('(max-width: 900px)')?.addEventListener?.('change', () => setMobileNav(false));
  const menu = root.querySelector('[data-workbench-menu]');
  const prepareMetrics = ev => {
    if (shellWindow?.navigator?.connection?.saveData || !ev.target.closest('[data-level="devops"]')) return;
    void import('./screens/workflow-metrics.js').then(m => m.warmMetrics(api)).catch(() => {});
  };
  menu?.addEventListener('pointerover', prepareMetrics);
  menu?.addEventListener('focusin', prepareMetrics);
  paintSideCollapsed(root); // #116：首帧套用记忆的左栏收起态（刷新不回弹）
  void bootstrapAuth(root, ctx); // #254：SSO 配置 + 登录态注水（401=未登录形态）
  void hydrateBuildVersion(root); // #158：底角版本先构建注入、再运行期回读
  // 页面 title 首帧即品牌名（不只在 locale 切换后才写——#60 品牌面固化）。
  try { document.title = BRAND; } catch { /* 无 document 环境 */ }
  const view = root.querySelector('#view');
  const pageReads = new WeakMap();
  let eventStream;
  const stream = {
    close: () => eventStream?.close(),
    get state() { return eventStream?.state || store.conn; },
    send: (message) => eventStream?.send(message) ?? false,
  };
  ctx.preparePage = (current) => {
    const { signal, route, params } = current;
    const selection = snapshotQueryOf(route, params);
    if (!selection || !signal || signal.aborted) return;
    if (pageReads.has(signal)) return pageReads.get(signal);
    const receive = (data) => {
      if (signal.aborted) return;
      if (data?.inbox) {
        rememberPendingInbox(data.inbox);
        const tree = root.querySelector('[data-nav-tree]');
        if (tree) tree.innerHTML = sidebarHtml();
      }
      store.mergeSnapshot(data);
    };
    const read = () => api.snapshot(selection, { signal }).then((r) => {
      if (signal.aborted || !r.ok) return;
      receive(r.data);
      store.setConn('connected');
      paintConn('connected');
    });
    const ready = read().then(() => {
      if (signal.aborted) return;
      if (route === 'tags') void hydrateDocs();
      if (route !== 'events') return;
      const url = BASES.ws || wsUrlOf(opts.location || (typeof location !== 'undefined' ? location : null));
      const live = connectStream({
        url: url + (url.includes('?') ? '&' : '?') + selection,
        base: BASES.api || '',
        snapshotQuery: selection,
        onSnapshot: receive,
        onPatch: (patch, msg) => { if (!signal.aborted && !store.applyPatch(patch, msg)) void read(); },
        onState: (state) => { if (!signal.aborted) paintConn(state); },
      });
      eventStream = live;
      signal.addEventListener('abort', () => {
        live.close();
        if (eventStream === live) eventStream = undefined;
      }, { once: true });
    });
    pageReads.set(signal, ready);
    return ready;
  };

  /* store → 当前屏重绘（合帧已由 store 保证；编辑态焦点保真由 editor 屏自管）。
   * 2026-12-02 用户令「非实时数据不走 websocket，走 http；只有对话/需要实时的事件流走 ws」：
   * WS 帧只更新 store（数据面），**不再逐帧整屏重绘**——此前每个 patch 都 router.render()，
   * 引擎每发一个事件（trigger/delivery/service-session…）页面就整屏重建一次，看上去像不停重启。
   * 现在只有真正实时的屏（events 事件流）随帧重绘，且 3s 节流；其余屏进入时按 HTTP 拉取，
   * 需要新数据由人手动刷新（或屏内自己的 HTTP 轮询）。 */
  const LIVE_ROUTES = new Set(['events']);
  let lastLivePaint = 0;
  let lastBadgeCount = -1;
  store.subscribe(() => {
    const route = String((router.current && router.current.route) || '');
    const now = Date.now();
    if (view.isConnected && LIVE_ROUTES.has(route) && now - lastLivePaint > 3000) {
      lastLivePaint = now;
      router.render();
    }
    // L-07 首屏徽标时机：审批徽标随状态帧刷新（首屏徽标不再等 locale 切换才出现）。
    // T-UI-01：徽标数=GET /v1/inbox 单源（30s 缓存共享）；数变了才重绘侧栏，不打扰折叠态。
    try {
      void refreshPendingInbox(ctx.api).then((ib) => {
        if (!ib) return;
        const n = pendingCountOf(ib);
        if (n === lastBadgeCount && n === Number(root.querySelector('[data-nav=approvals] .nav-badge')?.textContent)) return;
        lastBadgeCount = n;
        const tree = root.querySelector('[data-nav-tree]');
        if (tree) tree.innerHTML = sidebarHtml();
      });
    } catch { /* 无 api 环境 */ }
  });

  // #120 复制链接（捕获阶段先于行选择/取消处理——按钮点击不误触发行导航）：
  // 行级 data-copy-link 带的是深链路由，拼上当前站点前缀=可新标签打开的可分享 URL。
  root.addEventListener('click', (ev) => {
    const btn = ev.target && ev.target.closest ? ev.target.closest('[data-copy-link]') : null;
    if (!btn) return;
    ev.preventDefault();
    ev.stopPropagation();
    const route = String(btn.dataset.copyLink || '').replace(/^#!?\/?/, '');
    const base = typeof location !== 'undefined'
      ? (location.origin || '') + (location.pathname || '') + (location.search || '') : '';
    const url = shareUrl(base, route);
    const ok = () => toast(tr('链接已复制——新标签打开回到同一视图'), 'accent');
    const bad = () => toast(tr('复制失败——请手动复制地址栏链接'), 'error');
    if (typeof navigator !== 'undefined' && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
      navigator.clipboard.writeText(url).then(ok).catch(() => { if (copyTextFallback(url)) ok(); else bad(); });
    } else if (copyTextFallback(url)) ok();
    else bad();
  }, true);

  // 点击路由委托（data-go 全仓统一入口——chip/行/按钮共用）
  root.addEventListener('click', (ev) => {
    if (ev.target.closest('[data-mobile-nav-toggle]')) {
      closeTopMenus();
      setMobileNav(true);
      return;
    }
    if (ev.target.closest('[data-mobile-nav-close]')) {
      setMobileNav(false, true);
      return;
    }
    /* #157 品牌行下拉菜单项：list all NAV_TREE 工作台，点选即切换并联动侧栏树。
     * 选择器限定在菜单内——其它屏的 data-level 状态点不再误触工作台切换。 */
    const lv = ev.target.closest('[data-workbench-menu] [data-level]');
    if (lv) { ev.preventDefault();
      const next = lv.dataset.level;
      if (navTree().some((s) => s.level === next)) {
        curLevel = next;
        try { localStorage.setItem('cc.level', curLevel); } catch { /* ignore */ }
        const tree = root.querySelector('[data-nav-tree]'); if (tree) tree.innerHTML = sidebarHtml();
        paintWorkbenchLabel();
        closeWorkbenchMenu(root);
        setMobileNav(false, true);
        const sec = navTree().find((s) => s.level === curLevel);
        router.go((sec && sec.home) || 'home');
      }
      return; }
    /* #116 左栏整栏收起/展开（localStorage 记忆；toggle 挂品牌行侧）。 */
    const collapse = ev.target.closest('[data-side-collapse]');
    if (collapse) { ev.preventDefault(); sideCollapsed = !sideCollapsed;
      try { localStorage.setItem('cc.sideCollapsed', sideCollapsed ? '1' : '0'); } catch { /* ignore */ }
      paintSideCollapsed(root); return; }
    /* #157 品牌行「当前工作台 ▾」点击出/收下拉（不再轮转切换）。 */
    const wb = ev.target.closest('[data-workbench-toggle]');
    if (wb) { ev.preventDefault();
      const menu = root.querySelector('[data-workbench-menu]');
      const open = !!(menu && menu.hidden);
      if (menu) menu.hidden = !open;
      wb.setAttribute('aria-expanded', open ? 'true' : 'false');
      return; }
    /* R-UX-11 §1 chip+抽屉收纳：ux11-chip 点击开玻璃抽屉；抽屉内「收起 ×」关闭。
     * 默认收起=chip 计数摘要（0 计数 chip 不渲染——§5 权重判据）。 */
    const dchip = ev.target.closest('[data-ux11-drawer]');
    if (dchip) { ev.preventDefault();
      const id = dchip.getAttribute('data-ux11-drawer') || '';
      const panel = root.querySelector('[data-ux11-drawer-panel="' + (window.CSS && CSS.escape ? CSS.escape(id) : id) + '"]');
      if (panel) { panel.hidden = false; panel.classList.add('open'); dchip.setAttribute('aria-expanded', 'true'); }
      return; }
    const dclose = ev.target.closest('[data-ux11-drawer-close]');
    if (dclose) { ev.preventDefault();
      const id = dclose.getAttribute('data-ux11-drawer-close') || '';
      const panel = root.querySelector('[data-ux11-drawer-panel="' + (window.CSS && CSS.escape ? CSS.escape(id) : id) + '"]');
      if (panel) { panel.hidden = true; panel.classList.remove('open'); }
      const chipBtn = root.querySelector('[data-ux11-drawer="' + (window.CSS && CSS.escape ? CSS.escape(id) : id) + '"]');
      if (chipBtn) chipBtn.setAttribute('aria-expanded', 'false');
      return; }
    const fold = ev.target.closest('[data-nav-tree] [data-fold]');
    if (fold) {
      const group = fold.dataset.fold;
      foldState[group] = !foldState[group];
      const tree = root.querySelector('[data-nav-tree]');
      tree.innerHTML = sidebarHtml();
      [...tree.querySelectorAll('[data-fold]')].find((button) => button.dataset.fold === group)?.focus();
      return;
    }
    const menuToggle = ev.target.closest('[data-menu-toggle]');
    if (menuToggle) { ev.preventDefault();
      const which = menuToggle.dataset.menuToggle;
      const panel = root.querySelector('[data-menu-panel="' + which + '"]');
      const opening = !!(panel && panel.hidden);
      closeTopMenus();
      if (opening) {
        panel.hidden = false;
        menuToggle.setAttribute('aria-expanded', 'true');
        const first = panel.querySelector('[role="menuitemradio"]');
        if (first) first.focus();
      }
      return; }
    const langBtn = ev.target.closest('[data-lang]');
    if (langBtn) { ev.preventDefault(); setLocale(langBtn.dataset.lang); return; }
    // 2026-12-02 血案：容器 .cc-app 自身带 [data-theme]（theme.js 供内部样式），
    // closest('[data-theme]') 对**任意点击**都会命中根容器 → 每一下都被当切主题 return，
    // 全站按钮点击无响应。判据收窄到主题菜单内的选项（[data-menu-panel] 之内）。
    const themeBtn = ev.target.closest('[data-menu-panel] [data-theme]');
    if (themeBtn) { ev.preventDefault(); setTheme(themeBtn.dataset.theme); return; }
    if (!ev.target.closest('[data-menu-panel]')) closeTopMenus();
    /* R-UX（2026-12-17 用户裁决）：系统外链接一律 window.open 新开 tab——
     * 不劫持同源跳转与 data-go 路由；无论标记处是否带 target。 */
    const extA = ev.target.closest && ev.target.closest('a[href]');
    if (extA && !extA.getAttribute('target')) {
      const href = extA.getAttribute('href') || '';
      if (/^https?:\/\//i.test(href)) {
        try {
          if (new URL(href, location.href).origin !== location.origin) {
            ev.preventDefault();
            window.open(extA.href, '_blank', 'noopener');
          }
        } catch { /* 非法 URL=交回默认行为 */ }
      }
    }
    /* #158 侧栏底角版本：点击复制完整版本串（含构建时刻/describe——排障可贴）。 */
    const buildVer = ev.target.closest('[data-build-ver]');
    if (buildVer) { ev.preventDefault();
      const text = String(buildVer.getAttribute('data-ver-full') || buildVer.textContent || '');
      const ok = () => toast(tr('版本串已复制'), 'accent');
      const bad = () => toast(tr('复制失败——请手动选择版本串'), 'error');
      if (typeof navigator !== 'undefined' && navigator.clipboard && typeof navigator.clipboard.writeText === 'function') {
        navigator.clipboard.writeText(text).then(ok).catch(() => { if (copyTextFallback(text)) ok(); else bad(); });
      } else if (copyTextFallback(text)) ok();
      else bad();
      return; }
    const t = ev.target.closest('[data-go]');
    /* 行内自有动作（删除/复制等带 [data-nogo] 的按钮）不触发行跳转：事件从 target 冒泡到
     * root 时本委托先于 document 级动作委托执行，没有这一跳会把「点删除」变成「点行」。
     * 2026-12-02 运行记录行尾删除按钮首用；复制链接图标同标签（此前误跳行）。 */
    if (t?.matches('a[href]') && (ev.ctrlKey || ev.metaKey || ev.shiftKey || ev.altKey)) return;
    if (t && !ev.target.closest('[data-nogo]')) {
      ev.preventDefault();
      setMobileNav(false, true);
      router.go(t.dataset.go);
    }
    /* #157 点空白处收起下拉（toggle/menu item 分支已 return，不误伤）。 */
    closeWorkbenchMenu(root);
  });

  // #159 Esc 收起顶栏弹层并把焦点还给触发 icon（键盘闭环）。
  root.addEventListener('keydown', (ev) => {
    if (ev.key === 'Enter' && !ev.defaultPrevented && ev.target.matches?.('.chip[data-go][role="link"]')) {
      ev.preventDefault();
      ev.target.click();
      return;
    }
    if (ev.key !== 'Escape') return;
    if (ev.target.closest('.mobile-nav-open .sidebar')) {
      setMobileNav(false, true);
      return;
    }
    const open = root.querySelector('[data-menu-panel]:not([hidden])');
    if (!open) return;
    const which = open.dataset.menuPanel;
    closeTopMenus();
    const trigger = root.querySelector('[data-menu-toggle="' + which + '"]');
    if (trigger) trigger.focus();
  });

  // locale 变更：侧栏整段重渲染（NAV/文案现译）+顶栏选中态刷新+连接灯恢复+当前屏重绘+标题
  onLocaleChange(() => {
    const tree = root.querySelector('[data-nav-tree]');
    if (tree) tree.innerHTML = sidebarHtml();
    paintWorkbenchLabel();
    paintSideCollapsed(root);
    if (mobileMenu) mobileMenu.textContent = tr('菜单');
    root.querySelector('.mobile-nav-close')?.setAttribute('aria-label', tr('关闭菜单'));
    const topRight = root.querySelector('.topbar-right');
    if (topRight) { topRight.innerHTML = topbarRightInnerHtml(); paintConn(lastConnState); void paintLogin(root); }
    if (view.isConnected) router.render();
    try { document.title = BRAND; } catch { /* 无 document 环境 */ }
  });

  // #159 主题变更：立即写容器/文档根 + 顶栏 icon 与选中态刷新；跟随系统随系统切换即时生效。
  onThemeChange(() => {
    paintTheme();
    const topRight = root.querySelector('.topbar-right');
    if (topRight) { topRight.innerHTML = topbarRightInnerHtml(); paintConn(lastConnState); void paintLogin(root); }
  });
  watchSystemTheme(() => { if (getTheme() === 'system') paintTheme(); },
    opts.window || (typeof window !== 'undefined' ? window : null));

  router
    /* issue #221：首启初始化向导（#/setup）。默认路由落 home，由 mount 末尾的首启探测
     * 自动跳转——不把五步向导塞进侧栏当日常入口。 */
    .route('setup', lazyScreen('onboarding'))
    .route('guide', lazyScreen('guide'))
    .route('setup/components', lazyScreen('setup'))
    .route('home', lazyScreen('home'))
    /* #254：登录页（SSO 回跳错误词 #/login?error=…；登录后回 #/home）。 */
    .route('login', lazyScreen('login'))
    .route('welcome', lazyScreen('home'))
    .route('overview', () => router.go('home'))
    .route('dev-home', () => router.go(DEV_ROUTE))
    .route('deploy-view', () => router.go('deploy-status'))
    .route('obj', lazyScreen('objects'))
    .route('obj/:kind', lazyScreen('objects'))
    .route('obj/:kind/:scope/:name', lazyScreen('objects'))
    .route('obj/:kind/:scope/:name/edit', lazyScreen('objects', 'renderEdit'))
    .route('secrets', lazyScreen('secrets'))
    .route('work-traces', lazyScreen('workTraces'))
    .route('fork', lazyScreen('textFork'))
    .route('builtins', lazyScreen('builtins'))
    .route('agent-design', lazyScreen('schemeDesign'))
    .route('chat-design', lazyScreen('schemeDesign'))
    .route('workflow-design', lazyScreen('workflowManagement'))
    .route('workflow-design/:scope/:name', lazyScreen('workflowManagement'))
    /* #261：Skill 面（global skill 清单/对话式创建/启停/dry-run）。 */
    /* #304：scheme 可调字段独立页退役——#/scheme-tunable 深链重定向到对应 Scheme 对象编辑器
     * （权威编辑入口；tunable 后端 GET/POST /v1/scheme/tunable API 保留不删，闸与审计照旧）。 */
    .route('scheme-tunable', () => router.go('obj/Scheme/builtin/default'))
    /* Provider 面：能力面（auth/config/models/档位映射）+ 该 Provider 的 Skill 缓存（只读）。 */
    /* #250：全局网络出口 / 镜像源配置页（Provider kind=network + MirrorSource）——
     * #261 后不占导航位置，路由保留给 Provider 面/深链（数据面修正见 #252）。 */
    .route('events', lazyScreen('events'))
    .route('event/:id', lazyScreen('events'))
    .route('workload/:kind/:namespace/:name', lazyScreen('workloadHistory'))
    .route('tasks', lazyScreen('tasks'))
    .route('ticket-loop', lazyScreen('ticketLoop'))
    /* #432：系统页（调度并发 + 保存并重启）。 */
    .route('system', lazyScreen('system'))
    .route('system/:section', lazyScreen('system'))
    .route('task/:id', lazyScreen('tasks'))
    .route('report', () => router.go(ATTENTION_OBJECT_ROUTE))
    .route('doc/:name', lazyScreen('editor'))
    .route('doc/:kind/:scope/:name', lazyScreen('editor'))
    /* #207 两级路由（2026-12-01 用户裁决）：#/chat=list 全屏页（默认落点，不再重定向拼 :agent）；
     * 详情页=#/session/:id 或 #/chat/<会话 uuid>（对话转录+composer 全宽，无侧栏）。
     * #/chat/<agent 形态>（如 core-headless）归并到 list——默认入口先见 list。 */
    /* #207 追补（2026-12-02 用户令）：list 与详情**路由分家**——
     *   #/chatlist[/:agent] = 会话 list（一级，canonical）
     *   #/session/:id      = 会话详情（二级，完整转录）
     * 旧 #/chat 与 #/chat/<agent> 只做归并跳转（agent 形态 → /chatlist/<agent>，
     * 会话 uuid → 详情），不再作为 list/详情入口出现在地址栏。 */
    .route('chat_edit', lazyScreen('objects', 'renderChatEdit'))
    .route('chatlist', lazyScreen('chat'))
    .route('chatlist/:agent', lazyScreen('chat'))
    .route('chat', (el, params) => {
      /* 「在会话中编辑」落点（R-UX-17 三段式批）：一次性投递目标在册=直开编辑会话，不重定向清单。 */
      if (typeof sessionStorage !== 'undefined' && sessionStorage.getItem('__CC_CHAT_EDIT_TARGET__')) return lazyScreen('chat')(el, params);
      return router.go('chatlist');
    })
    .route('chat/guide', lazyScreen('projectGuide'))
    .route('chat/:agent', (el, params) => {
      const a = String((params && params.agent) || '');
      if (isUuid(a)) return lazyScreen('chat')(el, params); // 旧深链 #/chat/<uuid> 仍进详情
      return router.go(a ? 'chatlist/' + encodeURIComponent(a) : 'chatlist');
    })
    .route('session/:id', lazyScreen('chat'))
    /* #51 run→session 下钻：执行体（headless agent）会话视图——复用 chat 渲染管线，
     * 与 chat 人挂会话分立；run 详情会话 chip 指向本路由。 */
    .route('headless/:sid', lazyScreen('headlessChat'))
    .route('approvals', lazyScreen('approvals'))
    /* 2026-12-03 用户实证：#/approvals/<id> 落到了**清单**（把 id 当「定位」参数），
     * 详情页 approval-detail 的整页三块（审核什么/对话什么/怎么决定）根本到不了。
     * 带 id 的深链语义就是「看这一条」——改投详情页（未命中时详情页自己有诚实空态 +
     * 收件箱反查 + 回清单入口，不比空清单差）。 */
    .route('approvals/:id', lazyScreen('approvalDetail'))
    /* #160：待批项整页详情（深链 #/approval/<item.key>——welcome/审批中心直达；run 类仍去 wf 详情）。 */
    .route('approval/:id', lazyScreen('approvalDetail'))
    /* #357：复议屏（#/approval-revise/<item.key>——审批卡「复议」直达；文档 + LLM 编辑）。 */
    .route('approval-revise/:id', lazyScreen('approvalRevise'))
    .route('inbox', lazyScreen('approvals'))
    .route('proposals', lazyScreen('misc'))
    .route('proposals/:name', lazyScreen('misc'))
    .route('prop/:name', lazyScreen('misc'))
    .route('proposal/:scope/:name', lazyScreen('misc'))
    .route('workflows', lazyScreen('workflows'))
    .route('wf/:name', lazyScreen('workflows'))
    .route('wf/:name/r/:n', lazyScreen('workflows'))
    .route('tree', lazyScreen('misc'))
    .route('concepts', lazyScreen('concepts'))
    .route('docs', () => {
      const query = new URLSearchParams(location.hash.split('?')[1] || '');
      if (query.get('view') === 'workflows') return router.go('workflows');
      const filters = Object.fromEntries(['kind', 'scope', 'tag', 'q', 'service', 'category']
        .filter((key) => query.has(key)).map((key) => [key, query.get(key)]));
      router.go(objectBrowseRoute(filters));
    })
    .route('docs/tag/:tag', (_el, { tag }) => router.go(tagRoute(tag)))
    .route('tags', lazyScreen('tags'))
    .route('designdoc', lazyScreen('misc'))
    .route('document-alignment', lazyScreen('docAlignment'))
    .route('designdoc-inspection/:repo/:path', lazyScreen('designInspection'))
    .route('designdoc/:repo/:path/edit', lazyScreen('designdocEdit'))
    .route('designdoc/:repo/:path', lazyScreen('designReader'))
    .route('connectors', () => router.go(objectBrowseRoute({ format: 'connection' })))
    .route('deploy-status', lazyScreen('deployStatus'))
    .route(DEVOPS_HOME_ROUTE, lazyScreen('devopsHome'))
    .route(DEVOPS_CHAT_ROUTE, lazyScreen('devopsHome', 'renderChat'))
    .route('user', lazyScreen('userWorkbench'))
    .route('user/directory', lazyScreen('userWorkbench'))
    .route('user/directory/actions/new', lazyScreen('userWorkbench'))
    .route('user/directory/:name', lazyScreen('userWorkbench'))
    .route('user/groups', lazyScreen('userWorkbench'))
    .route('user/groups/actions/new', lazyScreen('userWorkbench'))
    .route('user/groups/:name', lazyScreen('userWorkbench'))
    .route('user/roles', lazyScreen('userWorkbench'))
    .route('user/roles/:name', lazyScreen('userWorkbench'))
    .route('user/sources', lazyScreen('userWorkbench'))
    .route('user/access', lazyScreen('userWorkbench'))
    .route('user/credentials', lazyScreen('userWorkbench'))
    .route('user/credentials/:name', lazyScreen('userWorkbench'))
    .route('user/feishu', lazyScreen('userWorkbench'))
    .route(SRE_ROUTE, lazyScreen('devopsSre'))
    .route('metrics', () => router.go('metrics/workflows'))
    .route('metrics/workflows', lazyScreen('workflowMetrics'))
    /* #255：LLM 指标页（声明读面 + 建实例 + 一键安装 + metric-query）。 */
    .route('magpie-metric', lazyScreen('magpieMetric'))
    /* #139：dev 工作台路由接线（developer 域首屏——builtin-developer-system 的
     * pages.dev-overview；与 devops-sre 同形：模块自持读面，路由只挂渲染入口）。 */
    .route(DEV_ROUTE, lazyScreen('devOverview'))
    .route('s/:name', lazyScreen('misc'))
    .route('service/:name', lazyScreen('welcome', 'renderService'));
  bindLogout(ctx, shellWindow);
  router.mount(view);

  /* issue #339 追加 UE 规则 2：run 任务名右键重命名（全局一次绑定——事件委托免逐屏挂）。 */
  import('./screens/run-title.js').then((m) => m.bindRunTitleRename({ api, store, router }));

  /* issue #221：首启未初始化（无 scheme/无 Provider）→ 自动落 #/setup 向导。
   * 只接管裸 hash 与 #/home（有深链/正常部署不打断）；/v1/setup/state 缺席=普通模式。 */
  void (async () => {
    try {
      const r = await fetch((BASES.api || '') + '/v1/setup/state');
      if (!r.ok) return;
      const st = await r.json();
      if (!st?.needsSetup || !st?.needsGuide || sessionStorage.getItem('setupDismissed')) return;
      const loc = opts.location || (typeof location !== 'undefined' ? location : null);
      const h = String((loc && loc.hash) || '');
      if (h === '' || h === '#/' || h === '#/home') router.go('setup');
    } catch { /* 面缺席=普通部署，不报错 */ }
  })();

  return { store, api, router, stream };
}

/* 自动挂载：宿主容器约定 [data-core-console] 或 #app。
 * #260：EN 词典按需装载——locale=en 时先 await 词典再挂载（首帧即英文，不中文闪一下）。 */
if (typeof document !== 'undefined') {
  const boot = async () => {
    try { await ensureLocale(getLocale()); } catch { /* 词典缺席=回退中文键 */ }
    const root = document.querySelector('[data-core-console]') || document.getElementById('app');
    if (root && !root.classList.contains('cc-app')) mount(root);
  };
  const start = () => { void boot(); };
  if (document.readyState === 'loading') document.addEventListener('DOMContentLoaded', start);
  else start();
}

/* 全局形态（ESM 入口也显式挂 window.CoreConsoleWeb——dsh plugin 仍按全局装配；宿主原生 CoreConsole 名被占用）。 */
if (typeof window !== 'undefined') {
  window.CoreConsoleWeb = { mount, store, api, router, connectStream, wsUrlOf };
}
