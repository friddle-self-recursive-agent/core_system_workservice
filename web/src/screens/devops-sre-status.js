/* devops-sre-status.js —— 阶段 5：devops 域「服务状态」的前端声明与读面（纯函数，零 DOM）。
 * 权威：systems/devops/system.yaml（pages.devops-sre: kind native / section devops /
 * selfControlled true / defaultOn true）与 systems/devops/docs/devops-service-design.md §4。
 * 读面：GET /v1/metrics（清单）与 GET /v1/metrics/query?metric=&agg=&window=（窗口聚合）。
 * scope=devops 是声明归属（system.yaml concepts.metrics）；当前两个端点读进程内样本库，
 * 前端按六个声明指标过滤，缺样本=诚实空态，绝不补零、绝不冒充正常。
 * 服务相位只认 k8s 原始 phase（Running/Pending/Failed/Unknown）——不建状态机、不猜格式。
 * 本文件只声明与读，不自造审批：页面挂载闸走 BIZ-WF-3 人审（见页面契约文档）。 */

export const DEV_SCOPE = 'devops';

/** 路由名（main.js 注册位——该文件本波被占用，仅写 notes，不自行修改）。 */
export const SRE_ROUTE = 'devops-sre';

/** devops 工作台首页路由（2026-12-04：Chat + 能干啥；与 SRE 页同域）。
 * 常量放这里而不是 devops-home.js——main.js 静态 import 本文件（零 DOM 纯常量），
 * 静态 import 页面模块会把整页 + 其依赖拖进 entry 包，破首屏体积预算。 */
export const DEVOPS_HOME_ROUTE = 'devops-home';

/** 页面声明（与 system.yaml pages.devops-sre 逐字对齐）。mountGate 仅声明闸位，
 * 前端不提供任何审批动作——首次挂载/版本变更由业务控制台审批区人审。 */
export const PAGE_DECL = Object.freeze({
  id: 'devops-sre',
  kind: 'native',
  section: 'devops',
  title: 'SRE 服务监控',
  selfControlled: true,
  defaultOn: true,
  mountGate: 'page-mount/BIZ-WF-3',
});

export const K8S_PHASES = Object.freeze(['Running', 'Pending', 'Failed', 'Unknown']);

/** 六个声明指标 → 所在区与聚合口径。window 空=跨窗口全量（后端查询语义）；
 * 不编造窗口标签，生产者声明后再由配置传入。 */
export const SRE_METRICS = Object.freeze([
  Object.freeze({ id: 'service-up', zone: 'overview', label: '服务在线', agg: 'last', window: '' }),
  Object.freeze({ id: 'service-status', zone: 'overview', label: '服务相位', agg: 'last', window: '' }),
  Object.freeze({ id: 'service-runtime', zone: 'runtime', label: '已运行时长', agg: 'last', window: '' }),
  Object.freeze({ id: 'service-abnormal', zone: 'abnormal', label: '异常计数', agg: 'count', window: '' }),
  Object.freeze({ id: 'service-cpu', zone: 'resource', label: 'CPU 占用', agg: 'avg', window: '' }),
  Object.freeze({ id: 'service-memory', zone: 'resource', label: '内存占用', agg: 'avg', window: '' }),
]);

export const SRE_METRIC_IDS = Object.freeze(SRE_METRICS.map((m) => m.id));

/** 事件等级序（event.md：debug<info<warn<error<fatal）；异常告警区行下限=warn。 */
export const EVENT_LEVELS = Object.freeze(['debug', 'info', 'warn', 'error', 'fatal']);
export const SRE_EVENT_MIN_LEVEL = 'warn';

/** 等级下限判定：只认词表内等级，未知等级=不冒充达标（与后端 workflow.LevelAtLeast 同口径）。 */
export function eventLevelAtLeast(level, minLevel = SRE_EVENT_MIN_LEVEL) {
  const got = EVENT_LEVELS.indexOf(String(level == null ? '' : level).trim().toLowerCase());
  const min = EVENT_LEVELS.indexOf(String(minLevel == null ? '' : minLevel).trim().toLowerCase());
  return got >= 0 && min >= 0 && got >= min;
}

/** /v1/events 读地址（异常告警区事件行）：scope 随调用传入（缺省 devops），仅声明页面归属；
 * 后端按 event_log 归档读面过滤（默认隐 infra-tier），level>=warn 由前端逐行判定——与
 * service-abnormal 指标同源（同一归档同一等级下限，不两套账）。 */
export function eventsUrl(scope = DEV_SCOPE) {
  return 'v1/events?scope=' + encodeURIComponent(String(scope || DEV_SCOPE)) + '&limit=100';
}

/** /v1/events 载荷归一：失败=error（不拿失败当空）；成功按 level>=warn 过滤，保留
 * 时间/类型/等级/involved/事件 id 的诚实投影（无源不补行，空清单=空态不冒充无异常）。 */
export function normalizeSreEvents(res) {
  if (!res) {
    return { state: 'empty', status: 0, rows: [], total: 0 };
  }
  if (!res.ok) {
    return {
      state: 'error', status: Number(res.status) || 0,
      error: String(res.error || '读取失败'), rows: [], total: 0,
    };
  }
  const data = res.data && typeof res.data === 'object' ? res.data : {};
  const raw = Array.isArray(data.events) ? data.events : [];
  const rows = raw
    .filter((e) => e && typeof e === 'object' && eventLevelAtLeast(e.level))
    .map((e) => ({
      ts: String(e.ts || ''), type: String(e.type || ''), level: String(e.level || ''),
      involved: String(e.involved || ''), eventId: String(e.eventId || ''),
    }))
    .filter((r) => r.type);
  return {
    state: 'ok', status: 200, rows,
    total: Number.isFinite(Number(data.count)) ? Number(data.count) : rows.length,
  };
}

/** 四个 k8s phase 直读：只认原始值；其余一律空串（不映射、不猜测、不冒充正常）。 */
export function k8sPhaseOf(value) {
  if (typeof value !== 'string') return '';
  const v = value.trim();
  return K8S_PHASES.includes(v) ? v : '';
}

/** /v1/metrics 读地址。scope 随调用传入（缺省 devops）；后端当前不解析该参，
 * 前端仅用它声明归属，不假装后端已做域过滤。 */
export function metricsListUrl(scope = DEV_SCOPE) {
  return 'v1/metrics?scope=' + encodeURIComponent(String(scope || DEV_SCOPE));
}

/** /v1/metrics/query 读地址。metric 与 agg 必填；window 仅在有生产者标签时透传。 */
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

/** /v1/metrics 载荷归一：失败=error（不拿失败当空）；成功保留名字与样本数。 */
export function normalizeMetricsList(res) {
  if (!res || !res.ok) {
    return { state: 'error', status: (res && Number(res.status)) || 0, items: [], total: 0, byName: {} };
  }
  const data = res.data && typeof res.data === 'object' ? res.data : {};
  const raw = Array.isArray(data.metrics) ? data.metrics : [];
  const items = raw
    .filter((m) => m && typeof m.name === 'string' && m.name)
    .map((m) => ({ name: String(m.name), samples: Number.isFinite(Number(m.samples)) ? Number(m.samples) : 0 }));
  const byName = {};
  items.forEach((m) => { byName[m.name] = m.samples; });
  return {
    state: 'ok', status: 200, items, byName,
    total: Number.isFinite(Number(data.total)) ? Number(data.total) : items.length,
  };
}

/** /v1/metrics/query 载荷归一：404/无投影=empty（诚实空态）；其他失败=error；
 * 仅有限数值算有样本。 */
export function normalizeQueryResult(res) {
  if (!res || !res.ok) {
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

function phaseCandidate(res) {
  if (!res || !res.ok || !res.data || typeof res.data !== 'object') return null;
  const d = res.data;
  return [d.phase, d.status, d.value].find((x) => typeof x === 'string' && x.trim()) || null;
}

/** 服务相位：只有查询返回原始 k8s phase 字符串才算有相位；数值样本不是相位。 */
export function phaseOfQueryResult(res) {
  return k8sPhaseOf(phaseCandidate(res));
}

/** 未识别的上报值（仅用于诚实展示，绝不转成正常态）。 */
export function rawPhaseOfQueryResult(res) {
  const c = phaseCandidate(res);
  if (c != null) return String(c).trim();
  if (!res || !res.ok || !res.data || typeof res.data !== 'object') return '';
  const v = res.data.value;
  return v == null ? '' : String(v);
}

/** 一页视图模型：清单 + 六项查询 + 相位 + 异常事件行（各项独立成态，互不补值）。 */
export function buildSreViewModel(listRes, queryResults, eventsRes) {
  const catalog = normalizeMetricsList(listRes);
  const queries = {};
  SRE_METRICS.forEach((spec) => { queries[spec.id] = normalizeQueryResult(queryResults && queryResults[spec.id]); });
  const statusRes = queryResults && queryResults['service-status'];
  return {
    scope: DEV_SCOPE,
    catalog,
    queries,
    phase: phaseOfQueryResult(statusRes),
    phaseRaw: rawPhaseOfQueryResult(statusRes),
    events: normalizeSreEvents(eventsRes),
  };
}
