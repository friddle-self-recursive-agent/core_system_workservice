/* deploy-metric.js —— 本机资源读数的前端实现面（模块自持）。
 *
 * 归属：builtin-deploy-metric（声明 core_system/systems/builtin/deploy-metric，
 * pages.host-metric 的 mount=devops-sre / zone=resource）。挂载方（devops-sre）只调
 * hostMetricBlockHtml() + hydrateHostMetric()，**不持有**本模块的口径/单位/定时器——
 * 2026-12-04 用户令：功能拆解时该属于哪个模块的实现就落在哪个模块，别塞进调用方。
 *
 * 口径与声明同源：GET /v1/host-metrics（/proc 采样；非 Linux=501 显式不可用，不编造 0），
 * 页面 10 秒刷新一次。未读数前显「现读…」，读失败/不可用各自成态，绝不画 0% 冒充机器空闲。
 * 纯字符串工厂零 DOM 依赖——node 单测可机械直测。 */

import { esc } from '../core/format.js';
import { chip } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

/** 读面地址（模块内唯一真源；挂载方不拼 URL）。 */
export const HOST_METRIC_PATH = 'v1/host-metrics';

/** 刷新周期（与声明 docs「页面 10 秒刷新一次」逐字对齐）。 */
export const HOST_METRIC_REFRESH_MS = 10000;

const hostPct = (v) => (v == null || !isFinite(v) ? '—' : (Math.round(v * 10) / 10) + '%');
const hostBytes = (b) => {
  if (b == null || !isFinite(b)) return '—';
  const gb = b / 1073741824;
  return gb >= 1 ? (Math.round(gb * 10) / 10) + ' GB' : Math.round(b / 1048576) + ' MB';
};
const hostRate = (v) => {
  if (v == null || !isFinite(v)) return '—';
  if (v >= 1048576) return (Math.round(v / 104857.6) / 10) + ' MB/s';
  const kb = v / 1024;
  /* 低流量保留一位小数：0.4 KB/s 被抹成 0 会读成「完全没流量」。 */
  return (kb >= 100 ? Math.round(kb) : Math.round(kb * 10) / 10) + ' KB/s';
};
const hostUptime = (s) => {
  if (s == null || !isFinite(s)) return '—';
  const d = Math.floor(s / 86400);
  const h = Math.floor((s % 86400) / 3600);
  return d > 0 ? d + ' 天 ' + h + ' 小时' : h + ' 小时 ' + Math.floor((s % 3600) / 60) + ' 分';
};

/** 块骨架（读数未回：显式「现读…」，不填 0）。 */
export function hostMetricBlockHtml() {
  return '<div class="sre-host" data-host-metrics>' +
    '<div class="small faint">' + esc(tr('本机资源现读…')) + '</div></div>';
}

/** 读数 → 四格（CPU / 内存 / 网络 / 运行时长）；单位与取整在本模块唯一收口。 */
export function hostMetricCellsHtml(d) {
  const x = d || {};
  const cell = (label, value, sub) => '<div class="hk">' +
    '<div class="small faint">' + esc(tr(label)) + '</div>' +
    '<div class="hv">' + esc(value) + '</div>' +
    '<div class="small faint">' + esc(sub) + '</div></div>';
  /* 磁盘是本机最常被撑爆的一项（日志/DB/镜像），单列一格；读不到=不出格（不显示 0%）。 */
  const diskWhere = x.diskPath && x.diskPath !== '/' ? ' · ' + x.diskPath : '';
  const diskCell = x.diskPath
    ? cell('磁盘', hostPct(x.diskPercent), hostBytes(x.diskUsedBytes) + ' / ' + hostBytes(x.diskTotalBytes) + diskWhere)
    : '';
  return cell('CPU', hostPct(x.cpuPercent),
    (x.cpuCount || '?') + ' 核 · load ' + (x.loadAvg1 == null ? '—' : x.loadAvg1)) +
    cell('内存', hostPct(x.memPercent), hostBytes(x.memUsed) + ' / ' + hostBytes(x.memTotal)) +
    diskCell +
    cell('网络', '↓ ' + hostRate(x.netRxRate), '↑ ' + hostRate(x.netTxRate) +
      ' · 累计 ↓' + hostBytes(x.netRxBytes) + ' ↑' + hostBytes(x.netTxBytes)) +
    cell('运行时长', hostUptime(x.uptimeSecond), '自本机开机起');
}

/** 读失败/不可用 → 成态文案（501=非 Linux 不可用，其余=读取失败 + HTTP 码）。 */
export function hostMetricErrorHtml(res) {
  const status = res && res.status;
  if (status === 501) {
    return '<div class="small">' + chip(tr('本机指标不可用'), 'mute') +
      ' <span class="small faint">' + esc(tr('仅支持 Linux 的 /proc 采样')) + '</span></div>';
  }
  return '<div class="small">' + chip(tr('本机指标读取失败') + ' HTTP ' + String(status || '?'), 'esc') +
    ' <span class="small faint">' + esc(String((res && (res.error || res.reason)) || '')) + '</span></div>';
}

/* 定时器由模块自持：挂载方重绘只调 hydrateHostMetric 一次，不叠表、不留悬挂定时器。 */
let hostTimer = null;

/** 停止刷新（挂载方在离屏/重绘前调用；元素被判离屏时本模块也会自停）。 */
export function stopHostMetric() {
  if (hostTimer) { clearInterval(hostTimer); hostTimer = null; }
}

/**
 * 挂载点注水：找到 el 内的 [data-host-metrics] 并每 10 秒刷新。
 * 元素被重绘/离屏（isConnected=false）即停表；读面缺席=显式成态，不静默留空。
 */
export function hydrateHostMetric(el, ctx) {
  stopHostMetric();
  if (!el || typeof el.querySelector !== 'function') return;
  const box = el.querySelector('[data-host-metrics]');
  if (!box || !ctx || !ctx.api || typeof ctx.api.request !== 'function') return;
  const tick = () => {
    if (!box.isConnected) { stopHostMetric(); return; }
    let p;
    try { p = ctx.api.request(HOST_METRIC_PATH); } catch (e) { p = Promise.reject(e); }
    Promise.resolve(p)
      .then((r) => {
        if (!box.isConnected) return;
        box.innerHTML = r && r.ok ? hostMetricCellsHtml(r.data || {}) : hostMetricErrorHtml(r || { status: 0 });
      })
      .catch(() => {
        if (box.isConnected) box.innerHTML = hostMetricErrorHtml({ status: 0 });
      });
  };
  tick();
  hostTimer = setInterval(tick, HOST_METRIC_REFRESH_MS);
  if (hostTimer && typeof hostTimer.unref === 'function') hostTimer.unref();
}
