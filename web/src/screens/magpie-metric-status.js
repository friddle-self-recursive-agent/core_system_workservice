/* magpie-metric-status.js —— #255 llm-metric-system / magpie-metric-system-instance
 * 前端声明投影与读面归一（纯函数，零 DOM）。
 *
 * 权威：GET /v1/metric-system（internal/metricsystem.View）——声明原文、docker 部署形态、
 * 标准安装步骤（pull→up→health→metric）、指标示例；指标读面 GET /v1/connectops/magpie/
 * metric-query 的字段/单位以响应 units 为准。数值缺席=0 但 state 非 ok 时 metric=null——
 * 绝不伪造 token/耗时。写面 install 只在 ConnectorOps config.writeEnabled=true 时放行；
 * 关闭时后端 403（词形可见）。 */

export const METRIC_ROUTE = 'magpie-metric';
export const METRIC_PAGE = 'magpie-metric';
export const SYSTEM_ENDPOINT = 'v1/metric-system';
export const METRIC_ENDPOINT = 'v1/connectops/magpie/metric-query';
export const HEALTH_ENDPOINT = 'v1/connectops/magpie/health';
export const INSTALL_ENDPOINT = 'v1/connectops/magpie/install';

/** 窗口/维度词表（与 connectops-magpie metric.go parseWindow/normalizeGroupBy 同源）。 */
export const WINDOWS = Object.freeze(['1h', '24h', '7d', '30d']);
export const GROUP_BYS = Object.freeze(['provider', 'model', 'status']);
export const WRITE_DISABLED_REASON = '写面未开启（ConnectorOps config.writeEnabled=false）——install 被拒（403）';

/** 读地址（词形与后端 connectops_face.go / connectops_magpie 路由对齐）。 */
export function metricQueryUrl(window, groupBy) {
  const q = new URLSearchParams();
  q.set('window', String(window || '1h'));
  q.set('groupBy', String(groupBy || 'model'));
  return METRIC_ENDPOINT + '?' + q.toString();
}

/** 归一 docker 部署形态（Go 结构体无 json tag 时是 PascalCase；两种词形都收）。 */
export function deploymentOf(view) {
  const d = (view && view.deployment) || {};
  const pick = (a, b) => (d[a] != null ? d[a] : d[b]);
  return {
    image: String(pick('Image', 'image') || ''),
    containerName: String(pick('ContainerName', 'containerName') || ''),
    containerPort: Number(pick('ContainerPort', 'containerPort')) || 0,
    hostPort: Number(pick('HostPort', 'hostPort')) || 0,
    volumes: (pick('Volumes', 'volumes') || []).map(String),
    env: (pick('Env', 'env') || []).map(String),
    healthPath: String(pick('HealthPath', 'healthPath') || '/health'),
    metricsPath: String(pick('MetricsPath', 'metricsPath') || '/metrics'),
    secretRefs: (pick('SecretRefs', 'secretRefs') || []).map(String),
  };
}

/** 归一安装计划（view.installPlan；id/title/phase 缺省=诚实空串）。 */
export function installPlanOf(view) {
  const rows = view && Array.isArray(view.installPlan) ? view.installPlan : [];
  return rows.filter(Boolean).map((r) => ({
    id: String((r && r.id) || ''),
    title: String((r && r.title) || ''),
    phase: String((r && r.phase) || ''),
  }));
}

/** /v1/metric-system 载荷归一：失败=explicit error，成功=声明投影（不编造缺省）。 */
export function normalizeSystem(res) {
  if (!res || !res.ok) {
    return { state: 'error', reason: String((res && res.error) || '声明读取失败'), view: null };
  }
  const d = (res.data && typeof res.data === 'object') ? res.data : {};
  return {
    state: 'ok',
    reason: '',
    view: {
      system: String(d.system || ''),
      instanceName: String(d.instanceName || ''),
      scope: String(d.scope || ''),
      desc: String(d.desc || ''),
      instance: String(d.instance || ''),
      goal: String(d.goal || ''),
      descDoc: String(d.descDoc || ''),
      metricEndpoint: String(d.metricEndpoint || ''),
      healthEndpoint: String(d.healthEndpoint || ''),
      deployment: deploymentOf(d),
      installPlan: installPlanOf(d),
      metricExample: d.metricExample || null,
      instanceQueries: d.instanceQueries || {},
    },
  };
}

/** metric-query 载荷归一：state=ok|empty|error；单位表原样保留（消费方按 units 渲染）。 */
export function normalizeMetric(res) {
  if (!res || !res.ok) {
    return { state: 'error', reason: String((res && res.error) || '指标读取失败'), metric: null };
  }
  const d = (res.data && typeof res.data === 'object') ? res.data : {};
  const num = (v) => { const n = Number(v); return Number.isFinite(n) ? n : 0; };
  const agg = (a) => ({
    requests: num(a && a.requests),
    promptTokens: num(a && a.promptTokens),
    completionTokens: num(a && a.completionTokens),
    totalTokens: num(a && a.totalTokens),
    elapsedMs: num(a && a.elapsedMs),
    avgElapsedMs: num(a && a.avgElapsedMs),
  });
  const groups = (rows) => (Array.isArray(rows) ? rows : []).filter(Boolean).map((g) => ({
    key: String((g && g.key) || ''),
    ...agg(g),
  }));
  const state = String(d.state || (d.empty ? 'empty' : 'ok'));
  const units = (d.units && typeof d.units === 'object') ? d.units : {};
  return {
    state,
    reason: String(d.reason || ''),
    metric: {
      window: String(d.window || ''),
      groupBy: String(d.groupBy || ''),
      since: String(d.since || ''),
      until: String(d.until || ''),
      samples: num(d.samples),
      totals: agg(d.totals),
      groups: groups(d.groups),
      byProvider: groups(d.byProvider),
      byModel: groups(d.byModel),
      byStatus: groups(d.byStatus),
      units,
      source: String(d.source || ''),
    },
  };
}

/** install 回执归一：200=ok；403=write-disabled（词形可见）；502=带 steps/rollback 的失败。 */
export function normalizeInstall(res) {
  const data = (res && res.data && typeof res.data === 'object') ? res.data : {};
  const payload = (data.install && typeof data.install === 'object') ? data.install : data;
  const steps = (Array.isArray(payload.steps) ? payload.steps : []).filter(Boolean).map((s) => ({
    id: String((s && s.id) || ''),
    title: String((s && s.title) || ''),
    status: String((s && s.status) || ''),
    detail: String((s && s.detail) || ''),
    durationMs: Number((s && s.durationMs) || 0),
  }));
  const rollback = (Array.isArray(payload.rollback) ? payload.rollback : []).filter(Boolean).map((s) => ({
    id: String((s && s.id) || ''),
    title: String((s && s.title) || ''),
    status: String((s && s.status) || ''),
    detail: String((s && s.detail) || ''),
  }));
  if (res && res.ok) {
    return { state: 'ok', reason: '', steps, rollback, result: payload, rolledBack: !!payload.rolledBack };
  }
  if (res && Number(res.status) === 403) {
    return { state: 'write-disabled', reason: String(res.error || WRITE_DISABLED_REASON), steps, rollback, result: payload, rolledBack: false };
  }
  return { state: 'error', reason: String((res && res.error) || 'install 失败'), steps, rollback, result: payload, rolledBack: !!payload.rolledBack };
}

/** 指标卡片数据行（totals + 维度分组；空态诚实「无数据」）。 */
export function metricRows(metric) {
  if (!metric) return { totals: null, groups: [] };
  return { totals: metric.totals, groups: metric.groups || [] };
}
