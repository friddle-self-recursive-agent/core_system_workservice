/* setup.js —— 首启初始化向导（issue #221；2026-12-02 用户裁决）。
 *
 * 现象：裸机首启没有 scheme/Provider，进程拒启、页面无路可走。裁决：什么都没有时
 * 默认落「初始化引导页」，把 key 配置、连通性测试、安装指南解析、目标与规模追问、
 * 联网组件推荐、提交安装全部收在页面上（零命令行）。
 *
 * 数据面：GET /v1/setup/state、POST /v1/setup/llm/test|guide|recommend|apply、
 * GET /v1/setup/install。五步一张状态机（step 1..5），每步都可用浏览器后退/刷新复原：
 * 进度真值在服务端（setup.json），页面只渲染，不在本地编造「已完成」。
 * 诚实红线：key 只报尾四位；联网搜索不可用=来源标 llm 并注明；安装步骤 MCP 调用
 * 标 mock=true。 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

const API = ''; // 同源

/* ---------- 纯函数（node 单测机械直测：无 DOM 依赖） ---------- */

/** 后端 state → 视图模型。 */
export function setupModelOf(st) {
  const s = (st && typeof st === 'object') ? st : {};
  return {
    initialized: !!s.initialized,
    needsSetup: s.needsSetup !== false && !s.initialized,
    phase: String(s.phase || ''),
    target: String(s.target || ''),
    scale: String(s.scale || ''),
    task: String(s.task || ''),
    run: Number(s.run || 0),
    secretMask: String(s.secretMask || ''),
    lastError: String(s.lastError || ''),
    execMode: s.execMode === 'docker' ? 'docker' : 'mock',
    execReady: s.execReady === true,
    execWhy: String(s.execWhy || ''),
    components: Array.isArray(s.components) ? s.components : [],
    steps: Array.isArray(s.steps) ? s.steps : [],
    rollbackPolicy: String(s.rollbackPolicy || ''),
    rollback: rollbackModelOf(s.rollback),
    upgrade: !!s.upgrade,
    running: !!s.running,
  };
}

/** 回滚投影 → 视图模型。 */
export function rollbackModelOf(rb) {
  if (!rb || typeof rb !== 'object') return null;
  return {
    policy: String(rb.policy || ''),
    pending: !!rb.pending,
    skipped: !!rb.skipped,
    mock: !!rb.mock,
    containers: Number(rb.containers || 0),
    images: Number(rb.images || 0),
    retainedContainers: Number(rb.retainedContainers || 0),
    retainedImages: Number(rb.retainedImages || 0),
    errors: Array.isArray(rb.errors) ? rb.errors.map(String) : [],
  };
}

/** 回滚摘要人话（页面「已回滚 N 项（容器 X / 镜像 Y）」的单一出处）。 */
export function rollbackSummaryOf(rb) {
  const r = rollbackModelOf(rb);
  if (!r) return '';
  const c = (r.pending || r.skipped) ? r.retainedContainers : r.containers;
  const i = (r.pending || r.skipped) ? r.retainedImages : r.images;
  if (r.pending) return tr('等待确认回滚（容器 ') + c + tr(' / 镜像 ') + i + '）';
  if (r.skipped) return tr('按 rollbackPolicy=') + r.policy + tr(' 保留现场（容器 ') + c + tr(' / 镜像 ') + i + '）';
  if (r.mock) return tr('模拟回滚 ') + (c + i) + tr(' 项（容器 ') + c + tr(' / 镜像 ') + i + tr('，无真实执行面）');
  return tr('已回滚 ') + (c + i) + tr(' 项（容器 ') + c + tr(' / 镜像 ') + i + '）';
}

/** 五步进度条模型（当前步之前的都算 done；当前步 running；之后 pending）。 */
export function stepsBarModel(cur) {
  const names = [tr('配置模型 key'), tr('解析安装指南'), tr('目标与规模'), tr('推荐组件'), tr('提交安装')];
  return names.map((label, i) => ({
    label, idx: i + 1,
    status: (i + 1) < cur ? 'done' : ((i + 1) === cur ? 'running' : 'pending'),
  }));
}

/** 安装进度行（相位词与 default-task 同名；MCP 调用如实标「模拟」）。 */
export function installRowOf(step) {
  const s = (step && typeof step === 'object') ? step : {};
  const mcp = s.mcp && typeof s.mcp === 'object' ? s.mcp : null;
  /* 相位标记行（phase-analyzing 等）不是 MCP 调用：不挂「模拟调用」徽标，避免把流程
   * 自身的相位推进说成一次模拟工具调用（#238 实证：实际执行时那三行看着最刺眼）。 */
  const isPhase = String(s.id || '').startsWith('phase-');
  return {
    id: String(s.id || ''),
    title: String(s.title || ''),
    phase: String(s.phase || ''),
    status: String(s.status || 'pending'),
    detail: String(s.detail || ''),
    at: String(s.at || ''),
    mcp: (mcp && !isPhase) ? {
      label: String(mcp.server || '') + ' · ' + String(mcp.tool || ''),
      args: mcp.args ? JSON.stringify(mcp.args) : '',
      mock: mcp.mock !== false,
      result: String(mcp.result || ''),
      ms: Number(mcp.ms || 0),
    } : null,
  };
}

/** 进度百分比（done/total，total=0 → 0）。 */
export function progressPct(steps) {
  const arr = Array.isArray(steps) ? steps : [];
  if (!arr.length) return 0;
  const done = arr.filter((s) => String((s && s.status) || '') === 'done').length;
  return Math.round((done / arr.length) * 100);
}

/** 执行模式视图模型（issue #241：mock=只走流程，docker=真拉镜像/起容器）。
 *  只回模式枚举与就绪原因，不提供任何部署侧资产（socket 路径由后端措辞给标准挂载提示）。 */
export function execModeModelOf(m) {
  const x = (m && typeof m === 'object') ? m : {};
  const mode = x.execMode === 'docker' ? 'docker' : 'mock';
  const ready = x.execReady === true;
  const why = String(x.execWhy || '');
  return {
    mode, ready, why,
    label: mode === 'docker' ? tr('实际执行（Docker Engine API）') : tr('模拟（部署未开 --install-exec=docker）'),
    short: mode === 'docker' ? tr('实际执行') : tr('模拟'),
    blocked: mode === 'docker' && !ready,
  };
}

/** 页面头固定一行的执行模式（两种部署截图一眼可辨；blocked 时把原因摊开）。 */
export function execModeHtml(m) {
  const x = execModeModelOf(m);
  return '<div class="setup-exec ' + x.mode + (x.blocked ? ' blocked' : '') +
    '" data-cc-setup-exec="' + x.mode + '"' + (x.blocked ? ' data-cc-setup-exec-blocked="1"' : '') + '>' +
    '<b>' + esc(tr('执行模式')) + '：</b><span class="setup-exec-mode">' + esc(x.label) + '</span>' +
    (x.blocked ? '<span class="setup-exec-why">' + esc(x.why || tr('Docker socket 不可用——挂载 socket 或加入 docker 组后重试')) + '</span>' : '') +
    '</div>';
}

/** 提交安装按钮旁的人话（mock=点明不会真装；docker 未就绪=提交前就报出来）。 */
export function applyHintOf(m) {
  const x = execModeModelOf(m);
  if (x.mode === 'mock') {
    return { blocked: false, text: tr('这次不会真的装，只走流程。') };
  }
  if (!x.ready) {
    return { blocked: true, text: tr('实际执行不可用：') + (x.why || tr('Docker socket 不可用——挂载 socket 或加入 docker 组后重试')) };
  }
  return { blocked: false, text: tr('实际执行会拉镜像、起容器并做健康探查。') };
}

export function submitHintHtml(m) {
  const x = execModeModelOf(m);
  const h = applyHintOf(m);
  return '<p class="setup-exec-hint' + (h.blocked ? ' blocked' : '') + '" data-cc-setup-apply-hint="1"' +
    (x.mode === 'mock' ? ' data-cc-setup-mock-hint="1"' : '') +
    (h.blocked ? ' data-cc-setup-apply-blocked="1"' : '') + '>' + esc(h.text) + '</p>';
}

/** 安装中的模拟提示（不让用户在「正在装/100%」里误以为真装了）。 */
export function installMockNoteHtml(m) {
  const x = (m && typeof m === 'object') ? m : {};
  if (execModeModelOf(x).mode !== 'mock' || x.phase === 'Done') return '';
  return '<p class="setup-exec-hint mock" data-cc-setup-mock-note="1">' +
    esc(tr('本次为模拟执行：不会实际安装任何组件。')) + '</p>';
}

/** 安装结束形态：模拟模式必须明确说「未实际安装」。 */
export function installResultHtml(m) {
  const x = (m && typeof m === 'object') ? m : {};
  if (x.phase !== 'Done') return '';
  if (execModeModelOf(x).mode === 'mock') {
    return '<div class="setup-ok mock" data-cc-setup-not-installed="1">' +
      esc(tr(x.upgrade ? '流程已走完——未实际升级（模拟模式）。' : '流程已走完——未实际安装（模拟模式）。')) +
      ' · <a href="#/home">' + esc(tr('回首页')) + '</a></div>';
  }
  return '<div class="setup-ok">' + esc(tr(x.upgrade ? '升级完成' : '安装完成')) +
    ' · <a href="#/home">' + esc(tr('回首页')) + '</a></div>';
}

/** 新实例自管自检结论（#248：从安装步骤的 selfcheck 行取，不在页面另造状态）。 */
export function selfManageOf(m) {
  const x = (m && typeof m === 'object') ? m : {};
  const steps = Array.isArray(x.steps) ? x.steps : [];
  const step = steps.find((s) => s && String(s.id || '').endsWith('/selfcheck'));
  if (!step) return { known: false, ok: false, status: '', detail: '' };
  const status = String(step.status || '');
  if (status !== 'done' && status !== 'failed') return { known: false, ok: false, status, detail: '' };
  if (execModeModelOf(x).mode !== 'docker') {
    // 模拟执行没有真容器，不能把 mock 的 done 说成「可自管」。
    return { known: false, ok: false, status, detail: String(step.detail || '') };
  }
  return {
    known: true,
    ok: status === 'done',
    status,
    detail: String(step.detail || ''),
  };
}

/** 安装结果里的「新实例可自管：是/否」（#248：装出来的实例不能再装自己=假绿）。 */
export function selfManageHtml(m) {
  const r = selfManageOf(m);
  if (!r.known) return '';
  const word = r.ok ? tr('是') : tr('否');
  return '<div class="setup-selfmanage ' + (r.ok ? 'ok' : 'bad') +
    '" data-cc-setup-selfmanage="' + (r.ok ? 'yes' : 'no') + '">' +
    '<b>' + esc(tr('新实例可自管')) + '：</b>' + esc(word) +
    (r.detail ? '<span class="setup-selfmanage-why">' + esc(r.detail) + '</span>' : '') +
    '</div>';
}

/** 单组件可执行规格视图（#240：镜像可拉取性/容器端口/宿主端口/卷/环境/健康路径）。 */
export function componentSpecOf(c) {
  const x = (c && typeof c === 'object') ? c : {};
  const state = x.imageState === 'ok' ? 'ok' : (x.imageState === 'missing' ? 'missing' : 'unknown');
  return {
    name: String(x.name || ''),
    image: String(x.image || ''),
    imageState: state,
    missing: state === 'missing',
    warnings: Array.isArray(x.warnings) ? x.warnings.map(String) : [],
    ports: Array.isArray(x.ports) ? x.ports.map(Number) : [],
    containerPort: Number(x.containerPort || 0),
    healthPath: String(x.healthPath || ''),
    volumes: Array.isArray(x.volumes) ? x.volumes.map(String) : [],
    env: Array.isArray(x.env) ? x.env.map(String) : [],
    extraHosts: Array.isArray(x.extraHosts) ? x.extraHosts.map(String) : [],
    extraNetworks: Array.isArray(x.extraNetworks) ? x.extraNetworks.map(String) : [],
    selfInstall: !!x.selfInstall || !!x.builtin,
    imageDigest: String(x.imageDigest || ''),
    networkMode: String(x.networkMode || ''),
  };
}

/** 组件参数 JSON（第 4 步就地编辑的单一草稿；与提交体同形，避免页面另造一套字段）。 */
export function componentsJsonOf(comps) {
  return JSON.stringify(Array.isArray(comps) ? comps : [], null, 2);
}

/** 镜像状态徽标（ok=绿、missing=红且可改、unknown=灰「未校验」）。 */
export function componentImageBadgeHtml(c) {
  const x = componentSpecOf(c);
  if (x.missing) return '<span class="chip bad" data-cc-setup-image="missing">' + esc(tr('镜像不存在')) + '</span>';
  if (x.imageState === 'ok') return '<span class="chip ok" data-cc-setup-image="ok">' + esc(tr('镜像可拉取')) + '</span>';
  return '<span class="chip" data-cc-setup-image="unknown">' + esc(tr('镜像未校验')) + '</span>';
}

/** 组件的端口/卷/健康路径摘要（把「可执行规格」摊在页面上，不再只显示名字）。 */
export function componentSpecLineHtml(c) {
  const x = componentSpecOf(c);
  const bits = [];
  if (x.containerPort > 0) bits.push(tr('容器端口 ') + x.containerPort);
  if (x.ports.length) bits.push(tr('宿主端口 ') + x.ports.join(','));
  if (x.healthPath) bits.push(tr('健康路径 ') + x.healthPath);
  if (x.volumes.length) bits.push(tr('卷 ') + x.volumes.length);
  if (x.env.length) bits.push(tr('环境变量 ') + x.env.length);
  if (x.extraHosts.length) bits.push(tr('hosts ') + x.extraHosts.length);
  if (x.extraNetworks.length) bits.push(tr('附加网络 ') + x.extraNetworks.join(','));
  if (x.networkMode) bits.push(tr('网络 ') + x.networkMode);
  if (x.imageDigest) bits.push(tr('digest ') + x.imageDigest.slice(0, 19));
  return '<span class="setup-comp-spec">' + esc(bits.join(' · ')) + '</span>';
}

/** 警告列表（端口被占/镜像未校验等自动修正必须让人看见，不静默改参数）。 */
export function componentWarningsHtml(c) {
  const x = componentSpecOf(c);
  if (!x.warnings.length) return '';
  return '<ul class="setup-warn">' + x.warnings.map((w) => '<li>' + esc(w) + '</li>').join('') + '</ul>';
}

/** 内置自装模板徽标（#243：第 4 步置顶且可辨「这是本系统自身」，不是模型编的周边件）。 */
export function componentSelfBadgeHtml(c) {
  const x = componentSpecOf(c);
  if (!x.selfInstall) return '';
  return '<span class="chip self" data-cc-setup-self="item">' + esc(tr('装本系统自身')) + '</span>';
}

/** 升级面板（#243：已装机器再装本系统自身=升级；先摊开停机窗口，再让人确认）。 */
export function upgradePanelHtml(m, confirming) {
  const x = (m && typeof m === 'object') ? m : {};
  // 模拟模式没有真正装过：不能给出「本系统自身已安装/升级」的结论（#241 诚实红线）。
  if (!x.initialized || x.phase !== 'Done' || x.running || execModeModelOf(x).mode !== 'docker') return '';
  if (!confirming) {
    return '<div class="setup-upgrade" data-cc-setup-upgrade="1">' +
      '<b>' + esc(tr('本系统自身已安装')) + '</b>' +
      '<p>' + esc(tr('再装一次走升级：拉新镜像 → 停旧容器（保留上一版本）→ 起新 → 健康通过后清理。数据卷不动。')) + '</p>' +
      '<div class="setup-actions"><button class="btn btn-secondary" data-act="upgrade">' + esc(tr('升级本系统')) + '</button></div>' +
      '</div>';
  }
  return '<div class="setup-upgrade confirm" data-cc-setup-upgrade-confirm="1">' +
    '<b>' + esc(tr('确认停机窗口')) + '</b>' +
    '<p class="setup-upgrade-warn">' + esc(tr('升级会短暂停掉当前 cored（通常 <30 秒，页面随后自动刷新）；健康没通过会自动恢复上一版本容器。')) + '</p>' +
    '<div class="setup-actions"><button class="btn btn-primary" data-act="upgrade-confirm"' +
    '>' + esc(tr('确认停机窗口并升级')) + '</button>' +
    '<button class="btn btn-secondary" data-act="upgrade-cancel">' + esc(tr('取消')) + '</button></div>' +
    '</div>';
}

/** 第 4 步就地编辑区（JSON 折叠区；改完先校验再提交）。 */
export function componentSpecEditorHtml(comps, draft) {
  const text = String(draft || '').trim() ? String(draft) : componentsJsonOf(comps);
  return '<details class="setup-spec" data-cc-setup-spec="1">' +
    '<summary>' + esc(tr('组件参数（可就地改：镜像/端口/卷/环境变量/健康路径）')) + '</summary>' +
    '<textarea data-json="components" rows="10" spellcheck="false">' + esc(text) + '</textarea>' +
    '<div class="setup-actions"><button class="btn btn-secondary" data-act="validate"' +
    (WIZ.busy === 'validate' ? ' disabled' : '') + '>' +
    esc(WIZ.busy === 'validate' ? tr('正在校验…') : tr('校验参数')) + '</button>' +
    '<button class="btn btn-secondary" data-act="reset-spec">' + esc(tr('还原推荐')) + '</button></div>' +
    '<p class="setup-hint">' + esc(tr('镜像不存在会标红；宿主机端口被占会自动移除并标黄。改完先校验，再提交安装。')) + '</p>' +
    '</details>';
}

/** 自装组件的网络配置视图（#249：extraHosts / env / extraNetworks 三项，安装前可改）。 */
export function networkConfigOf(comps) {
  const arr = Array.isArray(comps) ? comps : [];
  const self = arr.find((c) => c && (c.selfInstall || c.builtin))
    || arr.find((c) => c && c.name === 'cored') || null;
  const x = self && typeof self === 'object' ? self : {};
  return {
    name: String(x.name || ''),
    extraHosts: Array.isArray(x.extraHosts) ? x.extraHosts.map(String) : [],
    env: Array.isArray(x.env) ? x.env.map(String) : [],
    extraNetworks: Array.isArray(x.extraNetworks) ? x.extraNetworks.map(String) : [],
    networkMode: String(x.networkMode || ''),
  };
}

/** 多行/逗号分隔的输入 → 去空列表（extraHosts/extraNetworks 共用）。 */
export function splitListText(text) {
  return String(text || '').split(/[\n,]+/).map((s) => s.trim()).filter(Boolean);
}

/** 环境变量只按行拆：值里常有逗号（NO_PROXY=127.0.0.1,localhost），不能被拆坏。 */
export function splitEnvText(text) {
  return String(text || '').split(/\n+/).map((s) => s.trim()).filter(Boolean);
}

/** 把页面填的网络配置合并进自装组件（同 key/host/网络名覆盖，空字段保持原值）。 */
export function mergeNetworkConfig(c, form) {
  const out = Object.assign({}, c || {});
  const f = (form && typeof form === 'object') ? form : {};

  const hosts = Array.isArray(out.extraHosts) ? out.extraHosts.map(String) : [];
  for (const entry of splitListText(f.extraHosts)) {
    const host = entry.split(':')[0].toLowerCase();
    const i = hosts.findIndex((h) => String(h).split(':')[0].toLowerCase() === host);
    if (i >= 0) hosts[i] = entry; else hosts.push(entry);
  }
  if (hosts.length) out.extraHosts = hosts; else delete out.extraHosts;

  const env = Array.isArray(out.env) ? out.env.map(String) : [];
  for (const entry of splitEnvText(f.env)) {
    const key = entry.split('=')[0];
    const i = env.findIndex((e) => String(e).split('=')[0] === key);
    if (i >= 0) env[i] = entry; else env.push(entry);
  }
  if (env.length) out.env = env; else delete out.env;

  const nets = Array.isArray(out.extraNetworks) ? out.extraNetworks.map(String) : [];
  for (const n of splitListText(f.extraNetworks)) {
    if (!nets.includes(n)) nets.push(n);
  }
  if (nets.length) out.extraNetworks = nets; else delete out.extraNetworks;
  return out;
}

/** 网络配置草稿 → 组件清单（只改自装组件；没有内置模板=原样返回）。 */
export function applyNetworkConfig(comps, form) {
  const arr = Array.isArray(comps) ? comps : [];
  const idx = arr.findIndex((c) => c && (c.selfInstall || c.builtin || c.name === 'cored'));
  if (idx < 0) return arr;
  return arr.map((c, i) => (i === idx ? mergeNetworkConfig(c, form) : c));
}

/** 第 4 步网络配置面板（#249：extraHosts/代理 env/附加网络，缺省空，安装前可改）。 */
export function networkConfigHtml(comps, draft) {
  const n = networkConfigOf(comps);
  if (!n.name) return '';
  const d = (draft && typeof draft === 'object') ? draft : null;
  const val = (key) => (d && Object.prototype.hasOwnProperty.call(d, key) ? d[key] : n[key].join('\n'));
  return '<details class="setup-network" data-cc-setup-network="1">' +
    '<summary>' + esc(tr('网络配置（内网端点/宿主代理）')) + '</summary>' +
    '<p class="setup-hint">' + esc(tr('给新实例填宿主侧网络：extraHosts 每行一条 host:ip；env 每行一条 K=V（如 HTTPS_PROXY=...）；extraNetworks 每行一个网络名（host 模式忽略）。缺省空。')) + '</p>' +
    '<label class="setup-field"><span>' + esc(tr('extraHosts（host:ip，每行一条）')) + '</span>' +
    '<textarea data-net="extraHosts" rows="3" spellcheck="false" placeholder="&lt;内网域名&gt;:127.0.0.1">' +
    esc(val('extraHosts')) + '</textarea></label>' +
    '<label class="setup-field"><span>' + esc(tr('环境变量（K=V，每行一条）')) + '</span>' +
    '<textarea data-net="env" rows="3" spellcheck="false" placeholder="HTTPS_PROXY=http://127.0.0.1:7890">' +
    esc(val('env')) + '</textarea></label>' +
    '<label class="setup-field"><span>' + esc(tr('额外 Docker 网络（每行一个，非 host 模式）')) + '</span>' +
    '<textarea data-net="extraNetworks" rows="2" spellcheck="false" placeholder="core-net">' +
    esc(val('extraNetworks')) + '</textarea></label>' +
    '</details>';
}

/** 提交前的组件来源：有编辑草稿=用草稿（必须先校验通过），否则用推荐结果。 */
export function submitComponentsOf(recommend, draft) {
  const text = String(draft || '').trim();
  if (!text) return Array.isArray(recommend) ? recommend : [];
  try {
    const arr = JSON.parse(text);
    return Array.isArray(arr) ? arr : null;
  } catch {
    return null;
  }
}

/* ---------- HTTP ---------- */

async function post(path, body) {
  const r = await fetch(API + path, {
    method: 'POST', headers: { 'Content-Type': 'application/json' },
    body: JSON.stringify(body || {}),
  });
  let data = null;
  try { data = await r.json(); } catch { data = null; }
  return { ok: r.ok, status: r.status, data: data || {} };
}

async function getJSON(path, signal) {
  const r = await fetch(API + path, { signal });
  let data = null;
  try { data = await r.json(); } catch { data = null; }
  return { ok: r.ok, status: r.status, data: data || {} };
}

/* ---------- 视图 ---------- */

/* 表单记账用文档级委托：console 每次重绘会换掉视图容器，绑在 el 上的监听会随之失效
 * （用户实测：填完地址/模型再填 key，前两项被重绘清空）。文档级捕获监听只挂一次。 */
if (typeof document !== 'undefined' && !window.__CC_SETUP_INPUT_BOUND) {
  window.__CC_SETUP_INPUT_BOUND = true;
  document.addEventListener('input', (ev) => {
    const t = ev.target;
    if (!t || !t.getAttribute) return;
    const j = t.getAttribute('data-json');
    if (j === 'components') { WIZ.componentsDraft = String(t.value || ''); return; }
    const net = t.getAttribute('data-net');
    if (net) {
      WIZ.networkDraft = WIZ.networkDraft || { extraHosts: '', env: '', extraNetworks: '' };
      WIZ.networkDraft[net] = String(t.value || '');
      return;
    }
    const f = t.getAttribute('data-f');
    if (!f) return;
    WIZ.provider = WIZ.provider || {};
    WIZ.provider[f] = t.type === 'checkbox' ? !!t.checked : String(t.value || '');
  }, true);
}

const WIZ = { step: 1, provider: null, guide: null, recommend: null, originalComponents: null, componentsDraft: '', networkDraft: null, picked: {}, rollbackPolicy: 'auto', busy: '', err: '', poll: 0, confirmUpgrade: false };

/* 回滚策略选择（#242）：显式选择 never|auto|ask|by-step，缺省 auto；选择值不进 provider 草稿。 */
if (typeof document !== 'undefined' && !window.__CC_SETUP_RB_BOUND) {
  window.__CC_SETUP_RB_BOUND = true;
  document.addEventListener('change', (ev) => {
    const t = ev.target;
    if (t && t.getAttribute && t.getAttribute('data-rb')) WIZ.rollbackPolicy = String(t.value || 'auto');
  }, true);
}

function barHtml(cur) {
  return '<ol class="setup-bar">' + stepsBarModel(cur).map((s) =>
    '<li class="setup-bar-item ' + esc(s.status) + '"><b>' + s.idx + '</b>' +
    '<span>' + esc(s.label) + '</span></li>').join('') + '</ol>';
}

function errHtml() {
  return WIZ.err ? '<div class="setup-err" role="alert">' + esc(WIZ.err) + '</div>' : '';
}

function step1Html() {
  const p = WIZ.provider || {};
  return '<section class="setup-card">' +
    '<h2>' + esc(tr('先配一个模型 key')) + '</h2>' +
    '<p class="setup-hint">' + esc(tr('系统里的对话、审批判决、指南解析都要它。key 只进秘密库，页面只回尾四位。')) + '</p>' +
    '<label class="setup-field"><span>' + esc(tr('接口地址（OpenAI 兼容，含 /v1）')) + '</span>' +
    '<input data-f="baseUrl" value="' + esc(p.baseUrl || '') + '" placeholder="https://api.deepseek.com/v1" spellcheck="false"></label>' +
    '<label class="setup-field"><span>' + esc(tr('模型名')) + '</span>' +
    '<input data-f="model" value="' + esc(p.model || '') + '" placeholder="deepseek-chat" spellcheck="false"></label>' +
    '<label class="setup-field"><span>' + esc(tr('API key')) + '</span>' +
    '<input data-f="apiKey" type="password" value="" placeholder="sk-..." spellcheck="false" autocomplete="off"></label>' +
    '<label class="setup-check"><input type="checkbox" data-f="insecure"' + (p.insecure ? ' checked' : '') + '>' +
    '<span>' + esc(tr('自签/隧道端点跳过证书校验')) + '</span></label>' +
    '<div class="setup-actions">' +
    '<button class="btn btn-primary" data-act="test"' + (WIZ.busy === 'test' ? ' disabled' : '') + '>' +
    esc(WIZ.busy === 'test' ? tr('正在测…') : tr('测试连通')) + '</button>' +
    '<button class="btn btn-secondary" data-act="to-guide"' + ((WIZ.test && WIZ.test.ok) ? '' : ' disabled') + '>' + esc(tr('下一步')) + '</button>' +
    '</div>' + errHtml() +
    (WIZ.test ? '<div class="setup-ok">' + esc(tr('通了')) + ' · ' + esc(String(WIZ.test.latencyMs || 0)) + 'ms · ' +
      esc(WIZ.test.reply || '') + '</div>' : '') +
    '</section>';
}

function step2Html() {
  const g = WIZ.guide;
  if (!g) {
    return '<section class="setup-card"><h2>' + esc(tr('用 LLM 解析安装指南')) + '</h2>' +
      '<p class="setup-hint">' + esc(tr('把内置的安装指南读成「要问你什么 + 要装什么」，避免照着长文档猜。')) + '</p>' +
      '<div class="setup-actions"><button class="btn btn-primary" data-act="guide"' +
      (WIZ.busy === 'guide' ? ' disabled' : '') + '>' + esc(WIZ.busy === 'guide' ? tr('正在解析…') : tr('解析指南')) + '</button>' +
      '<button class="btn btn-secondary" data-act="back-1">' + esc(tr('上一步')) + '</button></div>' + errHtml() + '</section>';
  }
  return '<section class="setup-card"><h2>' + esc(tr('指南读完了')) + '</h2>' +
    '<p class="setup-sum">' + esc(g.summary || '') + '</p>' +
    '<ol class="setup-steps">' + (g.steps || []).map((s) => '<li>' + esc(s) + '</li>').join('') + '</ol>' +
    '<div class="setup-actions"><button class="btn btn-primary" data-act="to-ask">' + esc(tr('下一步：问目标与规模')) + '</button>' +
    '<button class="btn btn-secondary" data-act="back-1">' + esc(tr('上一步')) + '</button></div></section>';
}

function step3Html() {
  const qs = (WIZ.guide && WIZ.guide.questions) || [];
  const card = (q) => '<div class="setup-q" data-field="' + esc(q.field) + '"><b>' + esc(q.question) + '</b>' +
    '<div class="setup-opts">' + (q.options || []).map((o) =>
      '<button class="setup-opt' + (WIZ.answers && WIZ.answers[q.field] === o ? ' on' : '') + '" data-act="pick" data-field="' +
      esc(q.field) + '" data-val="' + esc(o) + '">' + esc(o) + '</button>').join('') + '</div>' +
    (q.default ? '<span class="small faint">' + esc(tr('缺省')) + '：' + esc(q.default) + '</span>' : '') + '</div>';
  const ready = qs.every((q) => (WIZ.answers || {})[q.field]);
  return '<section class="setup-card"><h2>' + esc(tr('这套装在哪、给谁用、多大规模')) + '</h2>' +
    qs.map(card).join('') +
    '<div class="setup-actions"><button class="btn btn-primary" data-act="recommend"' + (ready ? '' : ' disabled') + '>' +
    esc(WIZ.busy === 'recommend' ? tr('正在联网找…') : tr('下一步：推荐组件')) + '</button>' +
    '<button class="btn btn-secondary" data-act="back-1">' + esc(tr('上一步')) + '</button></div>' + errHtml() + '</section>';
}

function step4Html(m) {
  const r = WIZ.recommend;
  if (!r) return '<section class="setup-card"><p>' + esc(tr('还没有推荐结果')) + '</p></section>';
  const srcWord = r.source === 'web' ? tr('联网搜索 + 模型归纳')
    : (r.source === 'llm' ? tr('模型知识（本次没搜到网）') : tr('保守缺省清单'));
  const rows = (r.components || []).map((c) => {
    const on = WIZ.picked[c.name] !== false;
    const spec = componentSpecOf(c);
    return '<label class="setup-comp' + (on ? ' on' : '') + (spec.missing ? ' broken' : '') + '" data-name="' + esc(c.name) + '">' +
      '<input type="checkbox" data-act="toggle" data-name="' + esc(c.name) + '"' + (on ? ' checked' : '') + '>' +
      '<span class="setup-comp-main"><b>' + esc(c.name) + '</b> ' +
      '<span class="faint">' + esc(c.image || '') + (c.size ? ' · ' + esc(c.size) : '') + '</span> ' +
      componentSelfBadgeHtml(c) + componentImageBadgeHtml(c) +
      '<span class="setup-comp-why">' + esc(c.why || '') + '</span>' +
      componentSpecLineHtml(c) + componentWarningsHtml(c) +
      '</span></label>';
  }).join('');
  const hits = (r.hits || []).slice(0, 5).map((h) => '<li><a href="' + esc(h.url) + '" target="_blank" rel="noopener">' +
    esc(h.title) + '</a></li>').join('');
  const rb = WIZ.rollbackPolicy || 'auto';
  const rbOpt = (v, label) => '<option value="' + v + '"' + (rb === v ? ' selected' : '') + '>' + esc(label) + '</option>';
  return '<section class="setup-card"><h2>' + esc(tr('推荐的组件')) + '</h2>' +
    '<p class="setup-hint">' + esc(tr('来源')) + '：' + esc(srcWord) +
    (r.note ? ' · ' + esc(r.note) : '') + '</p>' +
    '<div class="setup-comps">' + rows + '</div>' +
    componentSpecEditorHtml(r.components || [], WIZ.componentsDraft) +
    networkConfigHtml(r.components || [], WIZ.networkDraft) +
    '<label class="setup-field"><span>' + esc(tr('失败回滚策略（缺省 auto：自动回滚已起容器）')) + '</span>' +
    '<select data-rb="1">' + rbOpt('auto', tr('auto：失败自动回滚已起容器')) +
    rbOpt('never', tr('never：保留现场不回滚')) + rbOpt('ask', tr('ask：先问人再回滚')) +
    rbOpt('by-step', tr('by-step：按步骤逐项回滚')) + '</select></label>' +
    (hits ? '<details class="setup-hits"><summary>' + esc(tr('搜索到的资料')) + '</summary><ul>' + hits + '</ul></details>' : '') +
    submitHintHtml(m) +
    '<div class="setup-actions"><button class="btn btn-primary" data-act="apply"' +
    (WIZ.busy === 'apply' || applyHintOf(m).blocked ? ' disabled' : '') + '>' +
    esc(WIZ.busy === 'apply' ? tr('正在提交…') : tr('提交安装')) + '</button>' +
    '<button class="btn btn-secondary" data-act="back-1">' + esc(tr('上一步')) + '</button></div>' + errHtml() + '</section>';
}

function rollbackHtml(m) {
  const rb = m.rollback;
  if (!rb) return '';
  const text = rollbackSummaryOf(rb);
  if (!text) return '';
  const errs = (rb.errors || []).slice(0, 3).map((e) => '<li>' + esc(e) + '</li>').join('');
  return '<div class="setup-rollback' + (rb.pending ? ' pending' : '') + '">' +
    '<span>' + esc(text) + '</span>' +
    (errs ? '<ul class="setup-rollback-errs">' + errs + '</ul>' : '') +
    (rb.pending ? '<button class="btn btn-secondary" data-act="rollback-now"' + (WIZ.busy === 'rollback-now' ? ' disabled' : '') + '>' +
      esc(WIZ.busy === 'rollback-now' ? tr('正在回滚…') : tr('确认回滚')) + '</button>' : '') +
    '</div>';
}

function failedHtml(m) {
  if (m.phase !== 'Failed') return '';
  return '<div class="setup-fail" role="alert">' +
    '<b>' + esc(tr('安装失败')) + '</b>' +
    (m.lastError ? '<p class="setup-fail-err">' + esc(m.lastError) + '</p>' : '') +
    rollbackHtml(m) +
    '<div class="setup-actions"><button class="btn btn-primary" data-act="retry"' +
    (WIZ.busy === 'retry' || m.running ? ' disabled' : '') + '>' +
    esc(WIZ.busy === 'retry' ? tr('正在重试…') : tr('重试这一步')) + '</button></div>' +
    '</div>';
}

function step5Html(m) {
  const pct = progressPct(m.steps);
  const phaseWord = m.phase || tr('排队中');
  const rows = m.steps.map((s) => {
    const r = installRowOf(s);
    return '<li class="setup-run ' + esc(r.status) + '"><span class="setup-run-dot"></span>' +
      '<span class="setup-run-main"><b>' + esc(r.title) + '</b>' +
      (r.mcp ? '<span class="setup-run-mcp">MCP ' + esc(r.mcp.label) +
        (r.mcp.mock ? ' <span class="chip warn">' + esc(tr('模拟调用')) + '</span>' : '') +
        (r.mcp.args ? '<code>' + esc(r.mcp.args) + '</code>' : '') + '</span>' : '') +
      '</span><span class="setup-run-phase small faint">' + esc(r.phase) + '</span></li>';
  }).join('');
  return '<section class="setup-card"><h2>' + esc(m.phase === 'Failed' ? tr('安装失败') : tr('正在装')) + '</h2>' +
    installMockNoteHtml(m) +
    '<div class="setup-progress"><div class="setup-progress-bar" data-width="' + pct + '"></div></div>' +
    '<p class="setup-hint">' + esc(tr('当前相位')) + '：<b>' + esc(phaseWord) + '</b> · ' + pct + '%' +
    (m.task ? ' · ' + esc(tr('任务')) + ' ' + esc(m.task) : '') +
    (m.run ? ' · ' + esc(tr('流程 run')) + ' <a href="#/wf/default-task/r/' + esc(String(m.run)) + '">#' +
      esc(String(m.run)) + '</a>' : '') + '</p>' +
    '<ul class="setup-runs">' + rows + '</ul>' +
    selfManageHtml(m) +
    failedHtml(m) +
    installResultHtml(m) +
    upgradePanelHtml(m, WIZ.confirmUpgrade) +
    '</section>';
}

/* ---------- 事件 ---------- */

function formValue(el, f) {
  const n = el.querySelector('[data-f="' + f + '"]');
  if (!n) return '';
  return n.type === 'checkbox' ? (n.checked ? 'true' : '') : String(n.value || '').trim();
}

function readProvider(el) {
  return {
    baseUrl: formValue(el, 'baseUrl'),
    model: formValue(el, 'model'),
    apiKey: formValue(el, 'apiKey') || ((WIZ.provider && WIZ.provider.apiKey) || ''),
    insecure: !!formValue(el, 'insecure'),
  };
}

function stepHtml(step, model) {
  switch (step) {
    case 1: return step1Html();
    case 2: return step2Html();
    case 3: return step3Html();
    case 4: return step4Html(model);
    default: return step5Html(model);
  }
}

function paint(el, ctx) {
  if (ctx.signal?.aborted || el.isConnected === false) return;
  /* 输入中不重绘：console 每帧重渲染（store 变化触发），重绘会清空未提交的表单值
   * （用户实测：填完地址再填模型，地址被清空）。输入值同步进 WIZ.provider 后，
   * 即使重绘也读得到；焦点在输入框内则直接跳过本次绘制。 */
  const ae = typeof document !== 'undefined' ? document.activeElement : null;
  if (ae && el.contains(ae) && /^(INPUT|TEXTAREA)$/.test(ae.tagName)) return;
  const m = ctx.model || setupModelOf(null);
  if (m.initialized && WIZ.step < 5) WIZ.step = 5;
  el.innerHTML = '<div class="setup workspace-page">' +
    '<header class="setup-head"><a href="#/home" class="btn btn-ghost sm">' + esc(tr('返回首页')) + '</a><h1>' + esc(tr('初始化这套系统')) + '</h1>' +
    '<p class="setup-sub">' + esc(tr('五步：配 key → 读安装指南 → 说目标与规模 → 挑组件 → 提交安装。全程在页面上，不用命令行。')) + '</p>' +
    execModeHtml(m) +
    barHtml(WIZ.step) + '</header>' +
    stepHtml(WIZ.step, m) +
    '</div>';
}

/* ---------- 渲染入口 ---------- */

export function render(el, ctx) {
  const load = async () => {
    const r = await getJSON('/v1/setup/state', ctx.signal);
    if (ctx.signal?.aborted || el.isConnected === false) return;
    ctx.model = setupModelOf(r.data);
    if (ctx.model.rollbackPolicy) WIZ.rollbackPolicy = ctx.model.rollbackPolicy;
    if (ctx.model.initialized) { WIZ.step = 5; startPoll(el, ctx); }
    paint(el, ctx);
  };
  void load().catch(() => {
    if (!ctx.signal?.aborted) {
      WIZ.err = tr('读取安装状态失败，请重试。');
      paint(el, ctx);
    }
  });

  /* 输入即记账（provider 草稿）——重绘/切步不丢，且 password 不回显到 HTML。 */
  el.oninput = (ev) => {
    const t = ev.target;
    const f = t && t.getAttribute && t.getAttribute('data-f');
    if (!f) return;
    WIZ.provider = WIZ.provider || {};
    WIZ.provider[f] = t.type === 'checkbox' ? !!t.checked : String(t.value || '');
  };

  el.onclick = async (ev) => {
    if (ctx.signal?.aborted) return;
    const btn = ev.target.closest('[data-act]');
    if (!btn) return;
    const act = btn.getAttribute('data-act');
    WIZ.err = '';
    switch (act) {
      case 'test': return testProvider(el, ctx);
      case 'guide': return loadGuide(el, ctx);
      case 'recommend': return recommendComponents(el, ctx);
      case 'validate': return validateComponents(el, ctx);
      case 'apply': return applyComponents(el, ctx);
      case 'upgrade-confirm': return confirmUpgrade(el, ctx);
      case 'retry': return retrySetup(el, ctx);
      case 'rollback-now': return rollbackSetup(el, ctx);
      case 'to-guide': WIZ.step = 2; break;
      case 'to-ask': WIZ.step = 3; break;
      case 'back-1': WIZ.step = Math.max(1, WIZ.step - 1); break;
      case 'upgrade': WIZ.confirmUpgrade = true; break;
      case 'upgrade-cancel': WIZ.confirmUpgrade = false; break;
      case 'pick':
        WIZ.answers ||= {};
        WIZ.answers[btn.getAttribute('data-field')] = btn.getAttribute('data-val');
        break;
      case 'toggle':
        WIZ.picked[btn.getAttribute('data-name')] = !btn.checked;
        break;
      case 'reset-spec':
        if (WIZ.originalComponents) {
          WIZ.recommend = { ...WIZ.recommend, components: structuredClone(WIZ.originalComponents) };
          WIZ.picked = Object.fromEntries(WIZ.originalComponents.map(c => [c.name, true]));
        }
        WIZ.componentsDraft = '';
        WIZ.networkDraft = null;
        break;
      default: return;
    }
    paint(el, ctx);
  };
}

async function testProvider(el, ctx) {
  WIZ.provider = readProvider(el);
  WIZ.busy = 'test'; paint(el, ctx);
  const r = await post('/v1/setup/llm/test', WIZ.provider);
  WIZ.busy = '';
  if (r.data && r.data.ok) { WIZ.test = r.data; WIZ.guide = null; }
  else { WIZ.err = (r.data && r.data.error) || ('HTTP ' + r.status); WIZ.test = null; }
  paint(el, ctx);
}

async function loadGuide(el, ctx) {
  WIZ.busy = 'guide'; paint(el, ctx);
  const r = await post('/v1/setup/guide', WIZ.provider);
  WIZ.busy = '';
  if (r.ok && r.data && (r.data.questions || r.data.summary)) { WIZ.guide = r.data; WIZ.answers = {}; }
  else WIZ.err = (r.data && r.data.error) || ('HTTP ' + r.status);
  paint(el, ctx);
}

async function recommendComponents(el, ctx) {
  const a = WIZ.answers || {};
  WIZ.busy = 'recommend'; paint(el, ctx);
  const r = await post('/v1/setup/recommend', Object.assign({}, WIZ.provider,
    { target: a.target || '', scale: a.scale || '', extra: a }));
  WIZ.busy = '';
  if (r.ok && r.data && r.data.components) {
    WIZ.recommend = r.data;
    WIZ.originalComponents = JSON.parse(JSON.stringify(r.data.components));
    WIZ.componentsDraft = '';
    WIZ.networkDraft = null;
    WIZ.picked = {};
    (r.data.components || []).forEach((c) => { WIZ.picked[c.name] = true; });
    WIZ.step = 4;
  } else WIZ.err = (r.data && r.data.error) || ('HTTP ' + r.status);
  paint(el, ctx);
}

async function validateComponents(el, ctx) {
  let draft = submitComponentsOf((WIZ.recommend && WIZ.recommend.components) || [], WIZ.componentsDraft);
  if (draft === null) { WIZ.err = tr('组件参数不是合法 JSON 数组'); paint(el, ctx); return; }
  if (WIZ.networkDraft) draft = applyNetworkConfig(draft, WIZ.networkDraft);
  WIZ.busy = 'validate'; paint(el, ctx);
  const r = await post('/v1/setup/components/validate', { components: draft });
  WIZ.busy = '';
  if (r.ok && r.data && r.data.components) {
    WIZ.recommend = Object.assign({}, WIZ.recommend, { components: r.data.components });
    WIZ.componentsDraft = '';
    WIZ.networkDraft = null;
    WIZ.picked = {};
    (r.data.components || []).forEach((c) => { WIZ.picked[c.name] = true; });
    WIZ.err = (r.data.errors && r.data.errors.length) ? r.data.errors.join('；') : '';
  } else {
    WIZ.err = (r.data && ((r.data.errors || []).join('；') || r.data.error)) || ('HTTP ' + r.status);
  }
  paint(el, ctx);
}

async function applyComponents(el, ctx) {
  // issue #241：实际执行未就绪=提交前就地报错（不等第一步失败）。
  const h = applyHintOf(ctx.model);
  if (h.blocked) { WIZ.err = h.text; paint(el, ctx); return; }
  const a = WIZ.answers || {};
  const draft = submitComponentsOf((WIZ.recommend && WIZ.recommend.components) || [], WIZ.componentsDraft);
  if (draft === null) { WIZ.err = tr('组件参数不是合法 JSON 数组'); paint(el, ctx); return; }
  WIZ.busy = 'apply'; paint(el, ctx);
  const netDirty = !!WIZ.networkDraft
    && Object.keys(WIZ.networkDraft).some((k) => String(WIZ.networkDraft[k] || '').trim());
  let comps = (String(WIZ.componentsDraft || '').trim() || netDirty)
    ? applyNetworkConfig(draft, WIZ.networkDraft) : draft;
  if (String(WIZ.componentsDraft || '').trim() || netDirty) {
    // 编辑过的参数必须先过服务端复验，不能把「看起来合理」的手填值直接送去拉取。
    const v = await post('/v1/setup/components/validate', { components: comps });
    if (!v.ok || !v.data || !v.data.components) {
      WIZ.busy = '';
      WIZ.err = (v.data && ((v.data.errors || []).join('；') || v.data.error)) || tr('组件参数校验未通过');
      paint(el, ctx); return;
    }
    comps = v.data.components;
    WIZ.recommend = Object.assign({}, WIZ.recommend, { components: comps });
    WIZ.componentsDraft = '';
    WIZ.networkDraft = null;
  }
  comps = comps.filter((c) => WIZ.picked[c.name] !== false);
  const r = await post('/v1/setup/apply', Object.assign({}, WIZ.provider,
    { target: a.target || '', scale: a.scale || '', components: comps,
      rollbackPolicy: WIZ.rollbackPolicy || 'auto' }));
  WIZ.busy = '';
  if (r.ok) { WIZ.step = 5; startPoll(el, ctx); }
  else WIZ.err = (r.data && r.data.error) || ('HTTP ' + r.status);
  paint(el, ctx);
}

async function confirmUpgrade(el, ctx) {
  WIZ.busy = 'upgrade'; paint(el, ctx);
  const r = await post('/v1/setup/upgrade', {});
  WIZ.busy = '';
  WIZ.confirmUpgrade = false;
  if (!r.ok) WIZ.err = (r.data && r.data.error) || ('HTTP ' + r.status);
  else { WIZ.step = 5; startPoll(el, ctx); }
  paint(el, ctx);
}

async function retrySetup(el, ctx) {
  WIZ.busy = 'retry'; paint(el, ctx);
  const r = await post('/v1/setup/retry', {});
  WIZ.busy = '';
  if (!r.ok) WIZ.err = (r.data && r.data.error) || ('HTTP ' + r.status);
  else startPoll(el, ctx);
  paint(el, ctx);
}

async function rollbackSetup(el, ctx) {
  WIZ.busy = 'rollback-now'; paint(el, ctx);
  const r = await post('/v1/setup/rollback', {});
  WIZ.busy = '';
  if (!r.ok) WIZ.err = (r.data && r.data.error) || ('HTTP ' + r.status);
  else startPoll(el, ctx);
  paint(el, ctx);
}

function startPoll(el, ctx) {
  if (WIZ.poll || ctx.signal?.aborted || el.isConnected === false) return;
  let timer;
  const stop = () => {
    clearTimeout(timer);
    if (WIZ.poll === stop) WIZ.poll = 0;
    ctx.signal?.removeEventListener('abort', stop);
  };
  const tick = async () => {
    try {
      const r = await getJSON('/v1/setup/install', ctx.signal);
      if (ctx.signal?.aborted || el.isConnected === false) { stop(); return; }
      if (r.ok) {
        const st = setupModelOf({ ...r.data, initialized: true });
        ctx.model = st;
        paint(el, ctx);
        if (st.phase === 'Done' || st.phase === 'Failed') { stop(); return; }
      }
    } catch { /* temporary failure retries while the installation page remains open */ }
    if (ctx.signal?.aborted || el.isConnected === false) { stop(); return; }
    timer = setTimeout(tick, 1200);
  };
  WIZ.poll = stop;
  ctx.signal?.addEventListener('abort', stop, { once: true });
  void tick();
}
