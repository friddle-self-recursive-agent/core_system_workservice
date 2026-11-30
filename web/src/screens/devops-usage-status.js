/* devops-usage-status.js —— #202 devops usage plugin 前端声明与读面（纯函数，零 DOM）。
 * 权威：core_design systems/devops/system.yaml pages.devops-usage（defaultOn:false）+
 * core_system_instance runtime/usage-plugin.md §4（V1–V5）。三片：developer 产物片
 * （service-spawns 作业投影）/ 节点 session 片（history[].sessionId 深链 #/session/:id）/
 * usage 卡（token/model/耗时；缺 usageRef=诚实空态不伪造）。
 * 关=usage 卡不渲染 + 零 magpie 请求；产物片/节点 session 片（本系统自有数据）独立保留。
 * 本文件只声明与读，不自造审批、不发网络。 */

export const USAGE_PAGE = 'devops-usage';
export const DEV_SCOPE = 'devops';

/** 页面声明（与 system.yaml pages.devops-usage 逐字对齐）。 */
export const PAGE_DECL = Object.freeze({
  id: USAGE_PAGE,
  kind: 'native',
  section: 'devops',
  title: 'usage 追踪',
  selfControlled: true,
  defaultOn: false,
});

export const MAGPIE_CONNECTOR = 'connectops-magpie';
/** 三只读 op（运行面 tab 可读；零写/零探测）。 */
export const USAGE_OPS = Object.freeze(['session-list', 'session-get', 'session-usage']);
export const EMPTY_NO_REF = 'usage 锚未回填';
export const EMPTY_NO_CONN = 'magpie 连接器未装配';
export const OFF_REASON = 'usage 追踪未开启';

/** 读地址（词形与后端 routes_usage.go 对齐）。 */
export function usageStatusUrl() { return 'v1/usage/status'; }
export function usageSessionUrl(ref) { return 'v1/usage/session?ref=' + encodeURIComponent(String(ref || '')); }
export function usageToggleUrl() { return 'v1/usage/toggle'; }
/** 节点 session 深链（既有 #/session/:id 透链复用，零新机制）。 */
export function sessionRoute(id) { return 'session/' + encodeURIComponent(String(id || '')); }
/** scope=all workflow 详情深链（#/wf/:name/r/:n）。 */
export function wfRoute(name, n) {
  return 'wf/' + encodeURIComponent(String(name || '')) + '/r/' + encodeURIComponent(String(n || ''));
}

/** /v1/usage/status 载荷归一：失败=error（不冒充开启）；成功=判别式投影。 */
export function normalizeStatus(res) {
  if (!res || !res.ok) {
    return { state: 'error', enabled: false, defaultOn: false, ops: [], connector: '', schemeAdmission: '' };
  }
  const d = res.data && typeof res.data === 'object' ? res.data : {};
  return {
    state: 'ok',
    enabled: d.enabled === true,
    defaultOn: d.defaultOn !== false,
    ops: Array.isArray(d.ops) ? d.ops.slice() : [],
    connector: String(d.connector || ''),
    schemeAdmission: String(d.schemeAdmission || ''),
  };
}

/** /v1/usage/session 载荷归一：判别联合（off/empty/ok/error），数值缺席=0 但
 * state 非 ok 时 usage=null——绝不伪造 token 值（V3）。 */
export function normalizeUsage(res) {
  if (!res || !res.ok) {
    return { state: 'error', reason: String((res && res.error) || '读取失败'), usage: null };
  }
  const d = res.data && typeof res.data === 'object' ? res.data : {};
  const state = String(d.state || 'empty');
  const raw = d.usage && typeof d.usage === 'object' ? d.usage : null;
  const num = (v) => { const n = Number(v); return Number.isFinite(n) ? n : 0; };
  return {
    state,
    reason: String(d.reason || ''),
    usage: (state === 'ok' && raw) ? {
      promptTokens: num(raw.promptTokens),
      completionTokens: num(raw.completionTokens),
      totalTokens: num(raw.totalTokens),
      model: String(raw.model || ''),
      elapsedMs: num(raw.elapsedMs),
    } : null,
  };
}

/** usage 结果集按 sessionId 取（缺席=归一化的 error 态，不冒充 ok）。 */
export function usageOf(results, sessionId) {
  const r = results && typeof results === 'object' ? results[sessionId] : null;
  return normalizeUsage(r);
}

/** developer 产物片行（service-spawns 投影：程序名/issue 锚/commit/状态——
 * 既有作业列表复用，零新后端）。记录字段缺省=诚实空串。 */
export function artifactsOf(spawns) {
  const rows = (spawns && spawns.ok && spawns.data && Array.isArray(spawns.data.records))
    ? spawns.data.records
    : (Array.isArray(spawns) ? spawns : []);
  return rows.filter(Boolean).map((r) => ({
    node: String(r.Node || r.node || ''),
    run: Number(r.Run || r.run) || 0,
    workflow: String(r.Workflow || r.workflow || ''),
    sessionId: String(r.Session || r.sessionId || ''),
    logPath: String(r.LogPath || r.logPath || ''),
    status: String(r.Status || r.status || ''),
  }));
}

/** scope=all 节点行（run.history 投影：phase/sessionId/usageRef；无锚=空串）。 */
export function nodeRowsOf(runs) {
  const list = Array.isArray(runs) ? runs : (runs && Array.isArray(runs.recent) ? runs.recent : []);
  return list.filter(Boolean).flatMap((r) =>
    (Array.isArray(r.history) ? r.history : []).filter(Boolean).map((h) => ({
      workflow: String(r.workflow || ''),
      run: Number(r.run) || 0,
      phase: String(h.to || h.from || ''),
      sessionId: String(h.sessionId || ''),
      usageRef: String(h.usageRef || ''),
    }))
  ).filter((n) => n.sessionId); // 只展示有会话锚的节点行（scope=all 全量过滤后）
}
