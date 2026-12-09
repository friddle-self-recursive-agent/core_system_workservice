/* dev-status.js —— developer 域「dev 工作台」的前端声明与读面（纯函数，零 DOM）。
 * 权威：D systems/builtin/developer-system/system.yaml（spec.domains=[dev] /
 * spec.pages.dev-overview / spec.concepts.metrics）与 concepts/business-scope.md §2
 * 域模型（SRE 之于 devops = 构建健康之于 developer）。
 * 数据取 scope=developer 的既有投影（零新后端）：
 *   在途 run/会话 ← snapshot.runs / snapshot.sessions（GET /v1/workflows/runs、
 *   /v1/sessions 同一构造）；build 闸 ← GET /v1/metrics/query（metric=build-gate）；
 *   产物版本 ← GET /v1/version（#107 构建注入）；待审交付 ← snapshot.deliveries。
 * 缺样本=诚实空态（#138 口径：零实现纪律文案上屏——零计数不冒充健康）。
 * 本文件只声明与读，不自造审批。 */

import { isTerminalRunStatus } from './run-identity.js';

export const DEV_SCOPE = 'developer';

/** 路由名（main.js 注册位；NAV level=dev 的 home 落点）。 */
export const DEV_ROUTE = 'dev-overview';

/** 页面声明（与 system.yaml spec.pages.dev-overview 逐字对齐）。 */
export const PAGE_DECL = Object.freeze({
  id: 'dev-overview',
  kind: 'native',
  section: 'dev',
  title: 'dev 工作台',
  selfControlled: true,
  defaultOn: true,
});

/** build 闸指标声明（与 system.yaml spec.concepts.metrics 逐字对齐）。
 * id=查询 metric 词；zone=页面分区；agg=聚合口径；label=上屏名。 */
export const DEV_METRICS = Object.freeze([
  Object.freeze({ id: 'build-gate.last', zone: 'build', label: '最近 build 闸', agg: 'last', window: '', ok: 'pass' }),
  Object.freeze({ id: 'build-gate.fail', zone: 'build', label: 'build 失败计数', agg: 'count', window: '', ok: 0 }),
  Object.freeze({ id: 'push-receipt.last', zone: 'build', label: '最近 push 回执', agg: 'last', window: '', ok: 'ok' }),
  Object.freeze({ id: 'delivery-verdict.last', zone: 'deliver', label: '最近交付结论', agg: 'last', window: '', ok: 'done' }),
]);

export const DEV_METRIC_IDS = Object.freeze(DEV_METRICS.map((m) => m.id));

/** /v1/metrics/query 读地址（agg 必填；window 仅在有声明时透传——devops-sre-status 同形）。 */
export function metricsQueryUrl(spec, scope = DEV_SCOPE) {
  const isStr = typeof spec === 'string';
  const metric = isStr ? spec : (spec && spec.id);
  const agg = (isStr ? 'last' : (spec && spec.agg)) || 'last';
  const window = isStr ? '' : ((spec && spec.window) || '');
  const q = new URLSearchParams({
    scope: String(scope || DEV_SCOPE),
    metric: String(metric || ''),
    agg: String(agg),
  });
  if (window) q.set('window', String(window));
  return 'v1/metrics/query?' + q.toString();
}

/** /v1/metrics 清单读地址（可见性账：声明项在数据面有几项在场）。 */
export function metricsListUrl(scope = DEV_SCOPE) {
  return 'v1/metrics?scope=' + encodeURIComponent(String(scope || DEV_SCOPE));
}

/** /v1/metrics 载荷归一：失败=error（不拿失败当空）；成功=名字→样本数。 */
export function normalizeMetricsList(res) {
  if (!res || !res.ok) {
    return { state: 'error', status: (res && Number(res.status)) || 0, byName: {} };
  }
  const data = res.data && typeof res.data === 'object' ? res.data : {};
  const raw = Array.isArray(data.metrics) ? data.metrics : [];
  const byName = {};
  raw.forEach((m) => {
    if (m && typeof m.name === 'string' && m.name) byName[m.name] = m.samples;
  });
  return { state: 'ok', status: 200, byName };
}

/** /v1/metrics/query 载荷归一：404/无投影/非数值=empty（诚实空态）；
 * 数值 0 是真实样本（不冒充无数据）——devops-sre-status.normalizeQueryResult 同口径。 */
export function normalizeQueryResult(res) {
  if (res == null) {
    return { state: 'empty', status: 0, value: null, error: '' }; // 读面缺席=诚实空态（不冒充故障）
  }
  if (!res.ok) {
    const status = (res && Number(res.status)) || 0;
    return status === 404
      ? { state: 'empty', status: 404, value: null, error: '' }
      : { state: 'error', status, value: null, error: String((res && res.error) || '读取失败') };
  }
  const data = res.data && typeof res.data === 'object' ? res.data : {};
  const v = Number(data.value);
  if (data.value == null || !Number.isFinite(v)) {
    return { state: 'empty', status: 200, value: null, raw: data };
  }
  return { state: 'ok', status: 200, value: v, raw: data };
}

/** build 闸读数判读（声明面词形闭集，零状态机）：
 * build-gate.last 期望 pass（1=最近一次 build/vet/test 全绿）；其余值诚实直读不翻译。
 * 失败计数期望 0；计数>0=有失败记录（显示数值，不推导「当前是坏的」）。 */
export function gateReadOf(spec, result) {
  const r = normalizeQueryResult(result);
  if (r.state !== 'ok') return r;
  if (typeof spec.ok === 'number') {
    return { ...r, verdict: r.value === spec.ok ? 'ok' : 'warn' };
  }
  return { ...r, verdict: r.value === 1 ? 'ok' : 'warn' };
}

/** 在途 run 行集（snapshot.runs.recent 同一构造——行有 run/workflow/phase/status）。 */
export function activeRunsOf(runsState) {
  const r = runsState == null ? null : runsState;
  const rows = Array.isArray(r) ? r : (r && Array.isArray(r.recent) ? r.recent : []);
  return rows.filter((x) => x && !isTerminalRunStatus(String(x.status || ''))); // #398 终态闭合集单点（run-identity 同源，补 cancelled/error）
}

/** developer 会话行（snapshot.sessions 过滤：involved=Session/cored/<id> 行集即
 * developer-loop 的会话活性投影；taskName/lastAction 原样——#144 口径机器账不翻译）。 */
export function devSessionsOf(sessionsState) {
  const rows = Array.isArray(sessionsState) ? sessionsState : [];
  return rows.filter((x) => x && (x.sessionId || x.id));
}

/** 待审交付行（snapshot.deliveries.deliveries 中 status=accepted 未完成的行）。 */
export function pendingDeliveriesOf(deliveriesState) {
  const d = deliveriesState && typeof deliveriesState === 'object' ? deliveriesState : null;
  const rows = d && Array.isArray(d.deliveries) ? d.deliveries : [];
  return rows.filter((x) => x && String(x.status || '') === 'accepted');
}

/** 版本读数归一（GET /v1/version 载荷——injected=false=未注入，不编造版本号）。 */
export function versionOf(res) {
  const data = res && res.ok === true && res.data && typeof res.data === 'object' ? res.data : null;
  if (!data || data.injected !== true) return { state: 'empty', version: '', commit: '', note: '版本未注入' };
  const v = typeof data.version === 'string' ? data.version.trim() : '';
  const c = typeof data.shortCommit === 'string' && data.shortCommit.trim()
    ? data.shortCommit.trim() : (typeof data.commit === 'string' ? data.commit.trim() : '');
  if (!v && !c) return { state: 'empty', version: '', commit: '', note: String(data.note || '版本未注入') };
  return { state: 'ok', version: v, commit: c, note: '' };
}

/** 一页视图模型：清单 + 四项查询 + 在途 run/会话/待审交付 + 版本（各项独立成态，互不补值）。 */
export function buildDevViewModel(input) {
  const i = input && typeof input === 'object' ? input : {};
  const queries = {};
  DEV_METRICS.forEach((spec) => { queries[spec.id] = gateReadOf(spec, i.queryResults && i.queryResults[spec.id]); });
  const catalog = normalizeMetricsList(i.listRes);
  const runs = activeRunsOf(i.runs);
  const sessions = devSessionsOf(i.sessions);
  const deliveries = pendingDeliveriesOf(i.deliveries);
  return {
    scope: DEV_SCOPE,
    catalog,
    queries,
    runs,
    sessions,
    deliveries,
    version: versionOf(i.versionRes),
  };
}
