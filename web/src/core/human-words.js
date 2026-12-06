/* human-words.js —— R-UX-11 §5 人话词典（机读；主标题恒人话、原名降次级徽章）。
 * 唯一维护面：内部词形（英文 kind / 事件名 / 相位 / 触发类型）→ 人话短词。
 * 消费口 render/chips.js humanWord() / humanBadgeHtml()；kindBadge 经此处出词。
 * 未登记词形=人话回退原名（零编造，R-UX-3 诚实纪律）；登记缺失补表即全局生效。 */

/** kind → 人话（对象分类与文档 kind）。 */
const KINDS = {
  ServiceDesc: '服务说明', WorkService: '工作服务', Workflow: '工作流', Runbook: '运行手册',
  Agent: '智能体', Provider: '模型接入', ConnectorOps: '外部连接', Doc: '文档', DesignDoc: '设计文档',
  Rule: '规则', Goal: '目标', BugDoc: '缺陷记录', DocReview: '文档评审', DriftReport: '漂移报告',
  Task: '任务', Proposal: '提案', Notification: '通知', Ref: '引用', Secret: '密钥',
  DocumentDiff: '改动判决', ContextPolicy: '上下文策略', TagCtxShard: '标签分片', Loop: '循环',
};

/** 内部事件/状态词 → 人话。 */
const EVENTS = {
  ApprovalNeeded: '等你批准', ApprovalGranted: '已批准', ApprovalRejected: '已驳回',
  Escalate: '升级上报', NeedsHuman: '需要人工', DocApplied: '文档已生效',
  TaskStateChanged: '任务状态变化', BugReport: '缺陷上报', MetricThreshold: '指标越界',
  ExternalChanged: '外部变化', ReconcileTick: '定时巡检', LoopRequested: '循环请求',
  DocReviewRequested: '文档待评审', TriggerFired: '触发命中',
};

/** 内部相位/状态 → 人话。 */
const PHASES = {
  AwaitingApproval: '等你批准', Suspended: '已挂起', Executing: '执行中', Feedback: '回读反馈',
  Converged: '已完成', Failed: '失败', Running: '运行中', Pending: '等待中', Unknown: '状态未知',
  completed: '已完成', running: '运行中', failed: '失败', canceled: '已取消',
  suspended: '已挂起', active: '运行中', idle: '空闲', ok: '正常', error: '失败',
  submitted: '已提交', approved: '已批准', rejected: '已驳回',
  bound: '已绑定', unbound: '未绑定',
  /* #292：session 消息正文机读枚举（大写下划线词形）——实证词先入表，未登记=原样回退（零编造）。 */
  DISPATCH_PACKAGE_READY: '分发包已就绪', BLOCKED_BY_EXECUTION_ACCESS: '被执行权限阻塞',
};

/** scope → 人话（对象寻址第二段）。 */
const SCOPES = { global: '全局' };

/** 查人话（纯函数，node 直测）：未登记=原样返回（零编造）。 */
export function humanWord(word) {
  const w = String(word == null ? '' : word).trim();
  if (!w) return '';
  return KINDS[w] || EVENTS[w] || PHASES[w] || w;
}

/** scope 段人话（#292：对象词形二段 global 不再直出）。 */
export function humanScope(scope) {
  const s = String(scope == null ? '' : scope).trim();
  if (!s) return '';
  return SCOPES[s] || s;
}

/** 是否已登记（判据：登记词 ≠ 原词）。 */
export function hasHumanWord(word) {
  const w = String(word == null ? '' : word).trim();
  return !!w && humanWord(w) !== w;
}

/** 人话主词 + 原名次级徽章（R-UX-11 §5 词形范式）：未登记=只出原名（降级不编造）。
 * tiny 徽标词形与 kindBadge 同构；主词恒人话。 */
export function humanBadgeHtml(word, cls = 'kind') {
  const w = String(word == null ? '' : word).trim();
  if (!w) return '';
  if (!hasHumanWord(w)) return '<span class="chip ' + cls + ' tiny">' + w + '</span>';
  return '<span class="chip ' + cls + ' tiny">' + humanWord(w) + '</span>' +
    '<span class="chip mute tiny mono hw-orig">' + w + '</span>';
}
