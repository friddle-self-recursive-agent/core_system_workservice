/* deploy_status.js —— #107 部署视图（deploy-system 界面的 console 读面）。
 * 权威：D systems/builtin/deploy-system/{system.yaml,deploy-design.md,forkbind_contract.md}
 *   —— ops=[healthprobe, version]，rollout 的 healthGate/versionGate/askGate，
 *   以及 issue#98 fork-bind 询问契约。
 * 零臆造页面：只显示已声明的动作与真实可读的读数；健康探针读面未接入、安装/重启控制台
 *   无执行入口时，一律显式写「未接入 / 需经审批工作流」，不摆可点但无效的假按钮。
 * 版本读 GET /v1/version（构建注入）；健康/版本归一复用 web_deploy_status.js 纯函数。 */
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import {
  DEPLOY_OPS, DEPLOY_PAGE, DEPLOY_VERDICT,
  normalizeVersionResult, buildDeployViewModel,
} from './web_deploy_status.js';

export const DEPLOY_ROUTE = 'deploy-status';

/** 四个已声明动作（安装/重启来自 deploy job 作业面，健康/版本来自 system.yaml ops）。 */
const DECLARED_OPS = [
  ['安装', 'install', '先检查后安装；同模板重装不重复换装', '已声明 · 控制台无执行入口'],
  ['重启', 'restart', '换装后平滑重启，让新版本生效', '已声明 · 控制台无执行入口'],
  ['健康探针', 'healthprobe', '逐条只读判据，任一失败即阻塞', '读面未接入 · 未验证'],
  ['版本可见', 'version', '回读版本号与 commit，缺席不冒充', '由版本读面现读'],
];

const VERDICT_CLS = Object.freeze({ done: 'ok', blocked: 'esc', unverified: 'warn' });

function opRowHtml([label, op, desc, state]) {
  return '<div class="mini-row" data-deploy-op="' + esc(op) + '">' +
    '<div class="mr-main"><div><b>' + esc(tr(label)) + '</b> ' +
    '<code class="small faint">' + esc(op) + '</code>' +
    '<div class="small faint">' + esc(tr(desc)) + '</div></div></div>' +
    '<span class="small faint">' + esc(tr(state)) + '</span></div>';
}

/** 从 /v1/version 归一出版本读数（无注入=空版本，归为 empty，不冒充可见）。 */
function versionReadOf(res) {
  if (!(res && res.ok === true && res.data && typeof res.data === 'object')) {
    return normalizeVersionResult(null);
  }
  const d = res.data;
  const ver = typeof d.version === 'string' ? d.version.trim() : '';
  const sha = typeof d.shortCommit === 'string' && d.shortCommit.trim()
    ? d.shortCommit.trim()
    : (typeof d.commit === 'string' ? d.commit.trim() : '');
  return normalizeVersionResult({ ok: true, data: { ok: true, version: ver || sha, channel: 'build-injected' } });
}

/** 版本行注水：真实读数 + 验收结论；读失败=保留未验证缺省，不假装正常。 */
async function hydrateReads(el, ctx) {
  const api = ctx && ctx.api;
  const panel = el.querySelector('[data-deploy-read]');
  const verdict = el.querySelector('[data-deploy-verdict]');
  if (!panel || !verdict) return;
  if (!api || typeof api.version !== 'function') return;
  let res;
  try {
    res = await api.version();
  } catch { return; }
  if (!el.isConnected) return;
  const version = versionReadOf(res);
  // #392 健康探针读面接线：GET /v1/service/health 现读（声明×实例对账 + 桥活性 + 心跳
  // 新鲜窗口）；读面缺席/失败=unverified 诚实缺席，绝不当成常绿。
  let health = null;
  if (api && typeof api.serviceHealth === 'function') {
    try { health = await api.serviceHealth(); } catch { health = null; }
    if (!el.isConnected) return;
  }
  const hv = healthViewOf(health);
  // 归一进既有 verdict 模型：健康探针判据=「实例心跳」一条——全部声明系统有实例且心跳新鲜
  // 才 ok；读面缺席=unverified（不冒充健康）。版本可见为另一条独立判据。
  const healthRes = { ok: true, data: { ok: hv.state === 'ok', channel: 'service-health', checks: [
    { name: '实例心跳', ok: hv.state === 'ok', observed: hv.why },
  ] } };
  const vm = buildDeployViewModel(healthRes,
    { ok: true, data: { ok: version.state === 'ok', version: version.version, channel: version.channel } });
  const cls = VERDICT_CLS[vm.verdict] || 'mute';
  verdict.textContent = tr(vm.verdict === 'done' ? '完成' : vm.verdict === 'blocked' ? '阻塞' : '未验证');
  verdict.className = 'chip ' + cls;
  panel.innerHTML = '<div class="mini-row"><div class="mr-main"><div><b>' + esc(tr('版本可见')) + '</b> ' +
    (version.state === 'ok' ? '<code>' + esc(version.version) + '</code>' :
      '<span class="small faint">' + esc(tr('版本未注入')) + '</span>') +
    '</div></div></div>' +
    '<div class="mini-row" data-deploy-health><div class="mr-main"><div><b>' + esc(tr('健康探针')) + '</b> ' +
    '<span class="chip ' + (hv.state === 'ok' ? 'ok' : hv.state === 'blocked' ? 'esc' : 'warn') + '">' +
    esc(hv.label) + '</span> ' +
    '<span class="small faint">' + esc(hv.why) + '</span>' +
    '</div>' + (hv.systems.length
      ? '<div class="small mono faint" style="margin-top:2px">' + hv.systems.map(esc).join(' · ') + '</div>'
      : '') +
    '</div></div>';
}

/** #392 健康探针读数归一（纯函数，node 直测）：/v1/service/health 载荷 → {state, label, why, systems}。
 * ok=全部声明系统有实例且心跳新鲜；blocked=有声明但缺实例/心跳超窗；unverified=读面缺席或读失败。 */
export function healthViewOf(res) {
  const d = res && res.ok === true && res.data && typeof res.data === 'object' ? res.data : null;
  if (!d) return { state: 'unverified', label: '未验证', why: '健康读面缺席或读失败（GET /v1/service/health）——不判完成。', systems: [] };
  const rows = Array.isArray(d.systems) ? d.systems : [];
  const systems = rows.map((r) => {
    const svc = String((r && r.service) || '');
    const n = Array.isArray(r && r.instances) ? r.instances.length : 0;
    return svc + (r && r.healthy ? ' ✓' : ' ✗') + (n ? '（' + n + ' 实例）' : '（无实例）');
  });
  const bad = rows.filter((r) => r && !r.healthy);
  if (!rows.length) {
    return { state: 'blocked', label: '阻塞', why: '无在册 ServiceDesc 声明——声明面缺席，无从对账。', systems };
  }
  if (bad.length) {
    return { state: 'blocked', label: '阻塞', why: bad.length + '/' + rows.length + ' 系统不健康：' +
      bad.map((r) => String(r.service || '') + '（' + String(r.why || '') + '）').join('；'), systems };
  }
  return { state: 'ok', label: '健康', why: rows.length + ' 声明系统全部有实例且心跳新鲜。', systems };
}

/** #/deploy-status —— 部署视图（左上角 deploy 界面切换的落点）。 */
export function render(el, ctx) {
  el.innerHTML = '<div class="view-inner deploy-view" data-deploy-view>' +
    '<div class="dh"><div class="dh-main"><div class="dh-title"><h1>' + esc(tr('部署视图')) + '</h1></div>' +
    '<div class="dh-sub">' + esc(tr(DEPLOY_PAGE.title)) + ' · ' +
    esc(tr('已声明的动作与真实读数；没有证据即显示为未验证。')) + '</div></div></div>' +
    '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('验收结论')) + '</span></div>' +
    '<div class="card-b"><span class="chip warn" data-deploy-verdict>' + esc(tr('未验证')) + '</span> ' +
    '<span class="small faint">' + esc(tr('健康探针读面未接入时不判为完成。')) + '</span></div></div>' +
    '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('声明动作')) + '</span></div>' +
    '<div class="card-b">' + DECLARED_OPS.map(opRowHtml).join('') + '</div></div>' +
    '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('真实读数')) + '</span></div>' +
    '<div class="card-b" data-deploy-read><div class="mini-row"><div class="mr-main">' +
    '<span class="small faint">' + esc(tr('正在读取版本…')) + '</span></div></div></div></div>' +
    '<div class="card"><div class="card-h"><span class="h-title">' + esc(tr('安装后询问（#98）')) + '</span></div>' +
    '<div class="card-b"><div class="small faint">' +
    esc(tr('安装收尾主动发起 fork 询问，答复前保留原绑定；契约已声明，执行未接线。')) +
    '</div></div></div>' +
    '</div>';
  hydrateReads(el, ctx);
}

/** 机械验收面：声明的四个动作与结论词集（零 DOM）。 */
export function declaredOps() { return DECLARED_OPS.map(([label, op]) => ({ label, op })); }
export function deployVerdicts() { return DEPLOY_VERDICT.slice(); }
export function deployOps() { return DEPLOY_OPS.slice(); }
