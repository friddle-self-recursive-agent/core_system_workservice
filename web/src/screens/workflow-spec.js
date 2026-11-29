/* workflow-spec.js —— R-ENG-7 零语义变化拆分：Workflow 声明层单点（终态词集 + 默认骨架 +
 * YAML 序列化 + 相位链图）。从 workflow-config.js 原样搬移（行 14-269 / 277-279 / 379-493），
 * 不改任何函数体。单向依赖：studio → spec；config = 兼容门面（re-export）。禁止循环。 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
/** run 终态词（Failed 终点锚 / RunRecord.Status=failed）——状态词≠相位词（workflow.md 规则 14 / F-04）。
 * 相位链图只渲染 spec.phases 相位词；终态词不占链上节点位，另以徽标出链展示（#25）。 */
export const WF_TERMINAL_STATUS = new Set(['Failed']);

/** 默认 core-system-developer-loop 8 节点解释器声明骨架 */
export function defaultLoopSpec(name = 'core-system-developer-loop', existing = {}) {
  const s = existing && typeof existing === 'object' ? existing : {};
  const logSrc = s.logSource || {};
  const collector = logSrc.collector || {};
  const timer = logSrc.timer || (s.triggers && s.triggers.timer) || {};
  const approval = s.approval || {};
  const sysBind = s.systemBindings || {};
  const devSys = sysBind.developerSystem || {};
  const depSys = sysBind.deploySystem || {};
  const devConv = devSys.conventions || {};
  const ver = s.verification || {};
  const reg = s.regression || {};
  const llm = s.llm || {};

  const defaultConditions = [
    { id: 'lint-rules', kind: 'code', title: '代码 Lint 与规则审核 (R-PUB-1 / R-DOC-6 / R-ENG-7 ≤800行)', command: 'connectops-code-audit/audit', required: true },
    { id: 'unit-tests', kind: 'test', title: '后端与前端单元/集成测试全绿 (go test ./... & npm test)', command: 'go test ./... && npm test', required: true },
    { id: 'live-probe', kind: 'agent', title: '活体探针与页面无假数据/无报错验证', command: 'agent-verify', required: true },
  ];
  const defaultPostActions = [
    { id: 'bugdoc-lifecycle', kind: 'doc-lifecycle', targetDocType: 'BugDoc', action: reg.bugDocPolicy || 'invalidate', enabled: true, title: '临时 BugDoc 收尾处理（标记失效 invalidate / 删除 delete / 保留 keep，可增删此项）' },
    { id: 'status-insync', kind: 'status-writeback', targetPhase: 'InSync', enabled: true, title: '回写 ServiceInstance.status.phase = InSync（清零漂移）' },
  ];
  const defaultPhases = [
    { name: 'log-event', phase: 'Idle', title: '1. 监听日志与 Event', unit: 'connectops', connector: collector.connector || 'connectops-log-collector', op: collector.op || 'collect-logs', provider: llm.provider || 'openai-default', modelTier: 'low', entryEvents: ['BugReport', 'MetricThreshold', 'ExternalChanged', 'ReconcileTick', 'LoopRequested'] },
    { name: 'agent-judge', phase: 'Analyzing', title: '2. Agent 判断（评估修复价值/产出方案或 BugDoc）', unit: 'agent', op: 'judge-issue', provider: llm.provider || 'openai-default', modelTier: 'high', refRules: ['rule/rule_eng', 'rule/rule_doc'] },
    { name: 'approval-gate', phase: 'AwaitingApproval', title: '3. 审批 / 自动判断审批（控制节点）', unit: 'gate', op: 'approval-check' },
    { name: 'doc-apply', phase: 'Planning', title: '4. Doc Apply（对话改文档/BugDoc 第二切入点）', unit: 'agent', op: 'apply-doc', provider: llm.provider || 'openai-default', modelTier: 'standard', refDocs: ['goal'], refRules: ['rule/rule_doc', 'rule/rule_eng'], refTags: ['audit', 'fix'], tagRules: ['rule/tag_default'], entryEvents: ['DocApplied'] },
    { name: 'developer-system', phase: 'Executing', title: '5. developer-system 研发（service 内部 agent 执行）', unit: 'service', connector: devSys.connector || 'connectops-developer', op: devSys.op || 'develop', service: devSys.service || 'developer-system', contextPassing: { previousRound: true, fields: ['judge', 'plan', 'diff', 'approval'] }, permissionRole: 'role/developer-system-ops' },
    { name: 'verify', phase: 'Verifying', title: '6. 验收（developer-system Agent 验收 session）', unit: 'service', service: devSys.service || 'developer-system', op: 'acceptance', contextPassing: { previousRound: true, fields: ['diff', 'verifyConditions'] } },
    { name: 'deploy-system', phase: 'Deploying', title: '7. deploy-system 发版（service 内部 agent 执行）', unit: 'service', connector: depSys.connector || 'connectops-deploy', op: depSys.op || 'release', service: depSys.service || 'deploy-system', contextPassing: { previousRound: true, fields: ['verifyReport', 'release'] }, permissionRole: 'role/deploy-system-ops' },
    { name: 'report-archive', phase: 'Reporting', title: '8. 总结归档（解释执行 postActions + 回写 InSync）', unit: 'agent', op: 'archive-report', provider: llm.provider || 'openai-default', modelTier: 'low', tools: ['findings-read', 'doc-draft', 'tag-write'] },
  ];
  /* 迁移表=相位链图的边（多起点/条件分叉边——判断词形=LLM 分支输出；与 YAML transitions 同源联动）。 */
  const defaultTransitions = [
    { from: 'Idle', on: 'advance', to: 'Analyzing' },
    { from: 'Idle', on: 'entry:DocApplied', to: 'Planning' },
    { from: 'Analyzing', on: 'advance', to: 'AwaitingApproval' },
    { from: 'Analyzing', on: 'worth_fixing', to: 'AwaitingApproval' },
    { from: 'Analyzing', on: 'ignore', to: 'Reporting' },
    { from: 'AwaitingApproval', on: 'advance', to: 'Planning' },
    { from: 'AwaitingApproval', on: 'ApprovalGranted', to: 'Planning' },
    { from: 'AwaitingApproval', on: 'ApprovalRejected', to: 'Failed' },
    { from: 'Planning', on: 'advance', to: 'Executing' },
    { from: 'Executing', on: 'advance', to: 'Verifying' },
    { from: 'Verifying', on: 'advance', to: 'Deploying' },
    { from: 'Verifying', on: 'retry-develop', to: 'Executing' },
    { from: 'Deploying', on: 'advance', to: 'Reporting' },
  ];

  return {
    name,
    enabled: s.enabled != null ? Boolean(s.enabled) : false,
    immutableNodes: Boolean(s.immutableNodes),   // 2026-11-27 用户裁决：节点可加删（内置主干也不恒锁定）——前端节点表加节点/删节点/改参数，draft→apply 落账
    undeletable: name === 'core-system-developer-loop' || name === 'default-task' ? true : Boolean(s.undeletable),
    servicesInvolved: Array.isArray(s.services && s.services.involved) ? s.services.involved.join(', ') : 'self-recursive-core, developer-system, deploy-system',
    servicesMode: (s.services && s.services.mode) || 'act',
    provider: llm.provider || 'openai-default',
    defaultModel: llm.model || 'reasoning-tier',
    globalRuleRefs: Array.isArray(s.globalRuleRefs) ? s.globalRuleRefs.join(', ') : 'rule/rule_eng, rule/rule_doc, rule/rule_ux, rule/rule_ctx, rule/rule_pub',
    logEvents: Array.isArray(logSrc.events) ? logSrc.events.join(', ') : 'BugReport, MetricThreshold, ExternalChanged, ReconcileTick, LoopRequested',
    logMinLevel: logSrc.minLevel || 'warn',
    logServices: Array.isArray(logSrc.services) ? logSrc.services.join(', ') : 'self-recursive-core',
    logKeyword: logSrc.keywordMatch || 'ERROR|PANIC|FAIL|drift|unhealthy',
    timerEnabled: timer.enabled != null ? Boolean(timer.enabled) : true,
    timerInterval: timer.interval || timer.resync || '30m',
    timerCron: timer.cron || '*/30 * * * *',
    collectorConnector: collector.connector || 'connectops-log-collector',
    collectorOp: collector.op || 'collect-logs',
    collectorQuery: collector.query || 'level>=warn',
    docApplyEntryEnabled: true,
    docApplyDocTypes: 'Goal, Desc, Rule, WorkflowDesign, ImplDoc, VerifyDoc, BugDoc',
    approvalMode: approval.mode || 'agent',
    approvalCriteria: approval.autoCriteria || '单测全绿、符合全局 rule_eng/rule_doc 规范且不涉及破坏性高危删库操作时自动批准放行',
    approvalMaxRisk: approval.maxRiskLevel || 'low',
    devService: devSys.service || 'developer-system',
    devResolution: devSys.resolution || 'default',
    devConnector: devSys.connector || 'connectops-developer',
    devOp: devSys.op || 'develop',
    devBranchPrefix: devConv.branchPrefix || 'agent/',
    devWorktreeDir: devConv.worktreeDir || 'worktrees/',
    devMaxLines: devConv.maxFileLines || 800,
    deployService: depSys.service || 'deploy-system',
    deployResolution: depSys.resolution || 'default',
    deployConnector: depSys.connector || 'connectops-deploy',
    deployOp: depSys.op || 'release',
    verifyMode: ver.mode || 'both',
    verifyConnector: ver.connector || 'connectops-code-audit',
    verifyOp: ver.op || 'audit',
    verifyOnFail: ver.onFail || 'retry-develop',
    conditions: Array.isArray(ver.conditions) && ver.conditions.length ? ver.conditions : defaultConditions,
    bugDocPolicy: reg.bugDocPolicy || (reg.cleanTempBugDoc === true ? 'delete' : 'invalidate'),
    statusWriteback: reg.statusWriteback != null ? Boolean(reg.statusWriteback) : true,
    postActions: Array.isArray(reg.postActions) && reg.postActions.length ? reg.postActions : defaultPostActions,
    phases: (Array.isArray(s.phases) && s.phases.length && typeof s.phases[0] === 'object'
      ? s.phases.map((n) => (n && n.unit === 'session' ? { ...n, unit: 'agent' } : n))   // 旧 session 词形退役→agent（workflow.md §1.3）
      : defaultPhases),
    transitions: Array.isArray(s.transitions) && s.transitions.length
      ? s.transitions.map((t) => ({ from: t && t.from, on: t && t.on, to: t && t.to })).filter((t) => t.from && t.to)
      : defaultTransitions,
  };
}

/** 将结构化配置序列化为标准 Workflow YAML 文档（解释器唯一消费源） */
export function buildWorkflowYaml(cfg, scope = 'global') {
  const splitList = (v) => String(v || '').split(',').map((x) => x.trim()).filter(Boolean);
  const inv = splitList(cfg.servicesInvolved);
  const rules = splitList(cfg.globalRuleRefs);
  const logEvs = splitList(cfg.logEvents);
  const logSvcs = splitList(cfg.logServices);
  const docTypes = splitList(cfg.docApplyDocTypes);
  const q = (s) => JSON.stringify(String(s == null ? '' : s));

  const condLines = (cfg.conditions || []).map((c, idx) =>
    `      - {id: ${q(c.id || ('cond-' + (idx + 1)))}, kind: ${q(c.kind || 'code')}, title: ${q(c.title || '')}, command: ${q(c.command || '')}, required: ${Boolean(c.required)}}`
  ).join('\n');

  const actionLines = (cfg.postActions || []).map((a, idx) =>
    `      - {id: ${q(a.id || ('act-' + (idx + 1)))}, kind: ${q(a.kind || 'doc-lifecycle')}, targetDocType: ${q(a.targetDocType || 'BugDoc')}, action: ${q(a.action || cfg.bugDocPolicy || 'invalidate')}, enabled: ${Boolean(a.enabled)}, title: ${q(a.title || '')}}`
  ).join('\n');

  /* 节点行序列化（2026-11-27 用户裁决：执行单元三型 connectops|agent|service + gate 控制节点；
   * 节点表可加删——phases 从节点表实时生成，YAML=解释器权威源）。 */
  const nodeLine = (n) => {
    const p = [`name: ${n.name || 'node'}`, `phase: ${n.phase || 'Idle'}`, `title: ${q(n.title || n.name || '')}`, `unit: ${n.unit || 'connectops'}`];
    if (n.connector) p.push(`connector: ${n.connector}`);
    if (n.op) p.push(`op: ${n.op}`);
    if (n.service) p.push(`service: ${n.service}`);
    if (n.provider) p.push(`provider: ${n.provider}`);
    if (n.model) p.push(`model: ${q(n.model)}`);
    if (n.modelTier) p.push(`modelTier: ${n.modelTier}`);
    if (n.permissionRole) p.push(`permissionRole: ${n.permissionRole}`);
    ['refDocs', 'refRules', 'refTags', 'tagRules', 'tools', 'entryEvents'].forEach((k) => {
      if (Array.isArray(n[k]) && n[k].length) p.push(`${k}: [${n[k].map(q).join(', ')}]`);
    });
    if (n.contextPassing && (n.contextPassing.previousRound || (Array.isArray(n.contextPassing.fields) && n.contextPassing.fields.length))) {
      p.push(`contextPassing: {previousRound: ${n.contextPassing.previousRound !== false}, fields: [${(n.contextPassing.fields || []).map(q).join(', ')}]}`);
    }
    return `    - {${p.join(', ')}}`;
  };
  const phaseLines = (cfg.phases || []).map(nodeLine).join('\n');
  const nodeMappingLines = (cfg.phases || []).map((n) =>
    `      ${n.name}: {tier: ${n.modelTier || 'standard'}${n.model ? ', model: ' + q(n.model) : ''}}`
  ).join('\n');
  const transLines = (cfg.transitions || []).map((t) =>
    `    - {from: ${t.from}, on: ${q(String(t.on || 'advance'))}, to: ${t.to}}`
  ).join('\n');

  return `apiVersion: core/v1
kind: Workflow
metadata:
  name: ${cfg.name}
  scope: ${scope}
  labels:
    core/origin: builtin
spec:
  enabled: ${Boolean(cfg.enabled)}
  immutableNodes: ${Boolean(cfg.immutableNodes)}
  undeletable: ${Boolean(cfg.undeletable)}
  connector: connector-ops/${cfg.name}
  services:
    involved: [${inv.map(q).join(', ')}]
    mode: ${cfg.servicesMode || 'act'}
  llm:
    provider: ${cfg.provider || 'openai-default'}
    model: ${q(cfg.defaultModel || 'reasoning-tier')}
    tier: high
    nodeMapping:
${nodeMappingLines}
  globalRuleRefs: [${rules.map(q).join(', ')}]
  logSource:
    events: [${logEvs.map(q).join(', ')}]
    minLevel: ${cfg.logMinLevel || 'warn'}
    services: [${logSvcs.map(q).join(', ')}]
    keywordMatch: ${q(cfg.logKeyword || '')}
    timer:
      enabled: ${Boolean(cfg.timerEnabled)}
      interval: ${q(cfg.timerInterval || '30m')}
      cron: ${q(cfg.timerCron || '*/30 * * * *')}
    collector:
      connector: ${cfg.collectorConnector || 'connectops-log-collector'}
      op: ${cfg.collectorOp || 'collect-logs'}
      query: ${q(cfg.collectorQuery || 'level>=warn')}
      autoDevelopOnMissing: true
  triggers:
    events:
      types: [${logEvs.concat(cfg.docApplyEntryEnabled ? ['DocApplied'] : []).map(q).join(', ')}]
      minLevel: ${cfg.logMinLevel || 'warn'}
    timer:
      resync: ${q(cfg.timerInterval || '30m')}
      enabled: ${Boolean(cfg.timerEnabled)}
      interval: ${q(cfg.timerInterval || '30m')}
      cron: ${q(cfg.timerCron || '*/30 * * * *')}
  entryPoints:
    - {node: log-event, phase: Idle, enabled: true, events: [${logEvs.map(q).join(', ')}], description: "入口 1：监听日志/运行期 Bug/定时巡检事件从头流转"}
    - {node: doc-apply, phase: Planning, enabled: ${Boolean(cfg.docApplyEntryEnabled)}, events: ["DocApplied"], docTypes: [${docTypes.map(q).join(', ')}], description: "入口 2：用户对话修改文档或产出临时 BugDoc 触发 DocApplied 直接从节点 4 切入"}
  ingest:
    dedup: {window: 5m}
    group: {by: service, max: 20}
    filterLevels: [warn, error, fatal]
  approval:
    mode: ${cfg.approvalMode || 'agent'}
    autoCriteria: ${q(cfg.approvalCriteria || '')}
    maxRiskLevel: ${cfg.approvalMaxRisk || 'low'}
  systemBindings:
    developerSystem:
      service: ${cfg.devService || 'developer-system'}
      resolution: ${cfg.devResolution || 'default'}
      connector: ${cfg.devConnector || 'connectops-developer'}
      op: ${cfg.devOp || 'develop'}
      conventions:
        branchPrefix: ${q(cfg.devBranchPrefix || 'agent/')}
        worktreeDir: ${q(cfg.devWorktreeDir || 'worktrees/')}
        tmpDir: "tmp/"
        maxFileLines: ${Number(cfg.devMaxLines) || 800}
    deploySystem:
      service: ${cfg.deployService || 'deploy-system'}
      resolution: ${cfg.deployResolution || 'default'}
      connector: ${cfg.deployConnector || 'connectops-deploy'}
      op: ${cfg.deployOp || 'release'}
  verification:
    mode: ${cfg.verifyMode || 'both'}
    connector: ${cfg.verifyConnector || 'connectops-code-audit'}
    op: ${cfg.verifyOp || 'audit'}
    onFail: ${cfg.verifyOnFail || 'retry-develop'}
    conditions:
${condLines || '      []'}
  phases:
${phaseLines}
  transitions:
${transLines}
  onEscalate: {action: pause, notify: bind-role}
  onFailed:
    backoff: 30s*2^n
    maxAttempts: 3
    rollbackPolicy: by-step
    escalate: {to: root, notify: bind-role}
  brakes:
    cooldown: 2m
    maxMutationsPerTick: 10
    avoidRepeatFix: true
  regression:
    statusWriteback: ${Boolean(cfg.statusWriteback)}
    bugDocPolicy: ${cfg.bugDocPolicy || 'invalidate'}
    cleanTempBugDoc: ${cfg.bugDocPolicy === 'delete'}
    targetPhaseOnConverge: InSync
    postActions:
${actionLines || '      []'}
    reports: [DriftReport, SessionLog]
`;
}
/* ---------- 节点流转编辑（2026-11-27 用户裁决：执行单元三型 connectops/agent/service +
 * gate 控制节点；节点可加删「我要加节点或者我要去掉验收节点」；agent 点进即配 LLM/ref 文档/
 * ref 规则/ref tag/tag 规则/工具；service=调目标系统内部 agent 执行+上一轮详细上下文+
 * permissionRole）。节点细节=nodeFieldsHtml（弹窗体内）+ readNodeFields（保存/切 unit 共用）；
 * 相位链图=wfGraphHtml（相位词汇为图键、条件边取代同端点 advance）。 */
export const NODE_UNITS = ['connectops', 'agent', 'service', 'gate'];

export const UNIT_CHIP = { connectops: 'mute', agent: 'acc', service: 'warn', gate: 'llm', side: 'esc' };
/** #108 边型判据（只做视觉分型——不回写 transitions / 引擎 / 声明，零语义变化）。
 * 回边词（retry/onFailed/watch-fail）+ 层级倒退 → loop；汇聚词 → join；
 * 扇出词或 workflow 单元的出边 → fanout；entry: 词 → 入口；其余条件词 → judge。 */
const WFG_LOOP_RE = /(retry|onfailed|watch-fail|loop|rework|rollback|回退|重试)/i;
const WFG_JOIN_RE = /(fanout-complete|fan-in|fanin|join|merge|converge|汇聚)/i;
const WFG_FANOUT_RE = /(fanout|fan-out|扇出|spawn)/i;
const WFG_JUDGE_YES = new Set(['worth_fixing', 'approvalgranted', 'approval', 'release', 'up', 'proposal', 'watch-ok', 'pass', 'yes', 'grant', 'accept', 'true', 'ok', 'fix', 'approve']);
const WFG_JUDGE_NO = new Set(['ignore', 'approvalrejected', 'reject', 'rejected', 'defer', 'close', 'blacklist', 'bind', 'escalate', 'no', 'false', 'deny', 'decline', 'skip']);

function wfgEdgeKind(e, fromLevel, toLevel, srcUnit) {
  const w = String(e.on || 'advance').toLowerCase();
  if (WFG_LOOP_RE.test(w) || (toLevel <= fromLevel && w !== 'advance' && !w.startsWith('entry:'))) return { kind: 'loop', tone: '' };
  if (WFG_JOIN_RE.test(w)) return { kind: 'join', tone: '' };
  if (WFG_FANOUT_RE.test(w)) return { kind: 'fanout', tone: '' };
  if (w.startsWith('entry:')) return { kind: 'entry', tone: '' };
  if (w === 'advance') return { kind: srcUnit === 'workflow' ? 'fanout' : 'advance', tone: '' };
  if (WFG_JUDGE_YES.has(w)) return { kind: 'judge', tone: 'yes' };
  if (WFG_JUDGE_NO.has(w)) return { kind: 'judge', tone: 'no' };
  return { kind: 'judge', tone: 'neutral' };
}

/** 节点相位链图（2026-11-27 三次裁决：多起点徽章/条件分叉边带 on 词形标签/侧轨虚线；
 * 纯渲染——输入 phases+transitions → HTML+SVG；节点盒 data-graph-node=点击弹窗编辑锚）。
 * 图键=相位词（transitions from/to=phase 词汇；节点盒显示 name/phase 双词形）。
 * 2026-11-28 #25：run 终态词（Failed）不渲染成链上节点——触及终态词的迁移边出链（声明原文/YAML
 * 仍保留该边供引擎驳回语义，仅图上不画）。
 * 2026-11-29 #108：边型分色（advance/judge/loop/fanout/join）+ 回环独立通道 + hover 高亮 + 图例；
 * 只改渲染层，maxRetryLoops 仅作 loop 标签投影（缺省 2，与引擎 #39 缺省一致）。 */
export function wfGraphHtml(phases, transitions, opts = {}) {
  const maxLoops = Number(opts && opts.maxRetryLoops) || 2;
  /* 节点键=节点名（同相位多节点全部入图——子链复用父链相位词不再折叠；2026-11-28 用户裁决
   * 「workflow 页面展示一致强调的是图。因为肯定有交叉出口」）。列=相位（层化），列内节点堆叠；
   * 边=相位词→该相位首个节点（链锚）。 */
  const nodes = [];
  const seenKeys = new Set();
  const phaseFirst = new Map(); // 相位 → 首个节点 key（边端点锚——链语义首者胜）
  (phases || []).forEach((n) => {
    let name, phase;
    if (typeof n === 'string') { name = n; phase = n; }
    else if (!n || (!n.phase && !n.name)) return;
    else { name = String(n.name || ''); phase = String(n.phase || n.name || ''); }
    if (!phase) return;
    // #25 终态词不占链上节点位（调用方即使传入 spec.phases 原样也不误画 Failed）。
    if (WF_TERMINAL_STATUS.has(phase) || WF_TERMINAL_STATUS.has(name)) return;
    let key = name && !seenKeys.has(name) ? name : phase + '#' + nodes.length;
    while (seenKeys.has(key)) key = key + '#';
    seenKeys.add(key);
    nodes.push({ key, name: name || phase, phase, title: typeof n === 'object' ? (n.title || '') : '', unit: typeof n === 'object' && n.unit ? n.unit : 'connectops', entry: typeof n === 'object' && Array.isArray(n.entryEvents) && n.entryEvents.length > 0 });
    if (!phaseFirst.has(phase)) phaseFirst.set(phase, key);
  });
  const edges = [];
  (transitions || []).forEach((t) => {
    if (!t || !t.from || !t.to || t.from === t.to) return;
    // 终态词出链（#25）：Failed 是 run 状态词不是相位，不生成链上/侧轨节点与边
    if (WF_TERMINAL_STATUS.has(String(t.from)) || WF_TERMINAL_STATUS.has(String(t.to))) return;
    [t.from, t.to].forEach((k) => {
      if (!phaseFirst.has(k)) {
        const key = k + '#side';
        if (!seenKeys.has(key)) {
          nodes.push({ key, name: k, phase: k, title: tr('侧轨态（非正向主线）'), unit: 'side', entry: false });
          seenKeys.add(key);
          phaseFirst.set(k, key);
        }
      }
    });
    edges.push({ from: t.from, on: String(t.on || 'advance'), to: t.to });
  });
  /* 条件边与 advance 边同 from→to 时，advance 视觉被条件边取代（线重叠难读） */
  const branchPairs = new Set(edges.filter((e) => e.on !== 'advance').map((e) => e.from + '→' + e.to));
  const drawn = [];
  const seenPair = new Set();
  edges.forEach((e) => {
    const pair = e.from + '→' + e.to;
    if (e.on === 'advance' && branchPairs.has(pair)) return;   // 条件边取代同端点 advance
    if (seenPair.has(pair + '|' + e.on)) return;
    seenPair.add(pair + '|' + e.on);
    drawn.push(e);
  });
  if (!nodes.length) return '';
  /* 层化按相位（入度松弛，环边自然收敛）；列=相位、列内节点堆叠 */
  const phaseLevel = new Map();
  phaseFirst.forEach((k, ph) => phaseLevel.set(ph, 0));
  for (let pass = 0; pass < nodes.length; pass++) {
    let changed = false;
    drawn.forEach((e) => {
      const lf = phaseLevel.get(e.from) || 0;
      const lt = phaseLevel.get(e.to) || 0;
      if (lt < lf + 1 && lf + 1 < nodes.length) { phaseLevel.set(e.to, lf + 1); changed = true; }
    });
    if (!changed) break;
  }
  let entryNo = 0;
  nodes.forEach((n) => { if (n.entry) n.entryLabel = tr('入口') + (++entryNo); });
  const cols = new Map(); // level → [node...]
  const nodeLevel = new Map();
  nodes.forEach((n) => {
    const lv = phaseLevel.get(n.phase) || 0;
    nodeLevel.set(n.key, lv);
    if (!cols.has(lv)) cols.set(lv, []);
    cols.get(lv).push(n);
  });
  const NW = 190, NH = 56, GX = 124, GY = 28, CH = 22;
  let maxRows = 1;
  cols.forEach((rows) => { maxRows = Math.max(maxRows, rows.length); });
  const colKeys = [...cols.keys()].sort((a, b) => a - b);
  const nodeByKey = new Map(nodes.map((n) => [n.key, n]));
  /* #108 边型判定（层级收敛后再判——回边=on 词形命中或层级倒退；fanout=扇出词/workflow 单元出边） */
  drawn.forEach((e) => {
    const src = nodeByKey.get(phaseFirst.get(e.from)) || {};
    e.edge = wfgEdgeKind(e, phaseLevel.get(e.from) || 0, phaseLevel.get(e.to) || 0, src.unit);
  });
  /* 回边/汇聚独立通道槽位（同目标多回环自下而上错开——不重叠不穿盒） */
  const chanSlot = new Map();
  const chanCount = new Map();
  let chanSlots = 0;
  let hasLoop = false;
  drawn.forEach((e) => {
    if (e.edge.kind !== 'loop' && e.edge.kind !== 'join') return;
    if (e.edge.kind === 'loop') hasLoop = true;
    const i = chanCount.get(e.to) || 0;
    chanCount.set(e.to, i + 1);
    chanSlots = Math.max(chanSlots, i + 1);
    chanSlot.set(e.from + '→' + e.to, i);
  });
  const W = colKeys.length * (NW + GX) - GX + 8;
  const bandH = hasLoop ? chanSlots * (CH + 6) : 0;
  const H = maxRows * (NH + GY) - GY + bandH + 16;
  const pos = new Map();
  colKeys.forEach((lv, ci) => {
    const rows = cols.get(lv);
    const yOff = Math.max(6, (H - bandH - (rows.length * (NH + GY) - GY)) / 2);
    rows.forEach((n, ri) => pos.set(n.key, { x: ci * (NW + GX) + 4, y: yOff + ri * (NH + GY) }));
  });
  const nodeDiv = (n) => {
    const p = pos.get(n.key);
    const unitCls = UNIT_CHIP[n.unit] || 'mute';
    const unitLabel = n.unit === 'gate' ? tr('控制节点') : n.unit === 'side' ? tr('侧轨') : n.unit;
    return '<div class="wf-graph-node' + (n.unit === 'side' ? ' wf-graph-side' : '') + '" style="left:' + p.x + 'px;top:' + p.y + 'px;width:' + NW + 'px;height:' + NH + 'px" data-graph-node="' + esc(n.name) + '" data-graph-key="' + esc(n.key) + '" title="' + esc((n.title || n.name) + ' · ' + n.key) + '">' +
      '<div class="wf-graph-unit"><span class="chip ' + unitCls + ' tiny">' + esc(unitLabel) + '</span>' + (n.entryLabel ? ' <span class="chip acc tiny">' + esc(n.entryLabel) + '</span>' : '') + '</div>' +
      '<div class="wf-graph-name mono">' + esc(n.name) + ' <span class="faint small">' + esc(n.key) + '</span></div></div>';
  };
  /* #108 几何：正向=同行直线/异行软 S 曲线（跨列跨行时先检查逐盒投影——相交才让弧越顶绕行，
   * 保证长距正/判断边也不穿盒）；fanout 下锚出上锚入；loop 走底部独立通道绕行（竖直段只落在
   * 盒左缘 x 上——逐盒求交恒为空）；join 在目标列前间隙竖直汇聚。 */
  const f = (v) => Math.round(v * 10) / 10;
  /* 逐盒投影相交判定（弧越顶判据）：竖直线段 [ya,yb]@x 与 [xl,xr]@row 是否相交 */
  const segHit = (x, ya, yb, b) => x > b.x + 1 && x < b.x + NW - 1 && Math.min(ya, yb) < b.y + NH - 1 && Math.max(ya, yb) > b.y + 1;
  /* 逐盒整段相交判定（锚移判据）：控制点在盒内或盒角切割（贝塞尔包络采样 24 点——
   * 端段斜率大的长距边中段样点仍可能擦盒，粗采样漏判=真穿盒） */
  const curveHit = (x1, y1, mxc, x2, y2, b) => {
    for (let s = 0; s <= 24; s++) {
      const t = s / 24, u = 1 - t;
      const px = u * u * u * x1 + 3 * u * u * t * mxc + 3 * u * t * t * mxc + t * t * t * x2;
      const py = u * u * u * y1 + 3 * u * u * t * y1 + 3 * u * t * t * y2 + t * t * t * y2;
      if (px > b.x + 1 && px < b.x + NW - 1 && py > b.y + 1 && py < b.y + NH - 1) return true;
    }
    return false;
  };
  const fwdPath = (x1, y1, x2, y2, boxes, crossing) => {
    const mx = x1 + (x2 - x1) * 0.55;
    /* 同行直线：跨度间无盒才走直线（有盒=先试锚移软 S，再退弧越顶） */
    if (Math.abs(y1 - y2) < 2 && !boxes.some((b) => x2 > b.x + 1 && x1 < b.x + NW - 1 && Math.min(y1, y2) < b.y + NH - 1 && Math.max(y1, y2) > b.y + 1)) {
      return 'M ' + f(x1) + ' ' + f(y1) + ' L ' + f(x2 - 6) + ' ' + f(y1);
    }
    /* 软 S 直连先试：逐盒采样不擦任意盒即走中点控制点曲线（judge/advance 边同判——
     * 异行软 S 端段斜率大，同样可能擦邻列盒，普适采样判据） */
    if (!crossing && !boxes.some((b) => curveHit(x1, y1, mx, x2, y2, b))) {
      return 'M ' + f(x1) + ' ' + f(y1) + ' C ' + f(mx) + ' ' + f(y1) + ', ' + f(mx) + ' ' + f(y2) + ', ' + f(x2 - 6) + ' ' + f(y2);
    }
    /* 弧越顶（软 S 采样擦盒才走）：apex=全图盒顶之上 8px，长水平段贴顶+尾段压斜降入——
     * 反向斜跨=半径 26 圆角三段折线（列间隙横穿） */
    const r = 26, sign = Math.sign(y2 - y1) || 1;
    if (crossing) {
      return 'M ' + f(x1) + ' ' + f(y1) + ' L ' + f(x1 + r) + ' ' + f(y1) +
        ' Q ' + f(x1) + ' ' + f(y1) + ', ' + f(x1) + ' ' + f(y1 + sign * r) +
        ' L ' + f(x1) + ' ' + f(y2 - sign * r) +
        ' Q ' + f(x1) + ' ' + f(y2) + ', ' + f(x1 + r) + ' ' + f(y2) +
        ' L ' + f(x2 - 6) + ' ' + f(y2);
    }
    const ax = (x1 + x2) / 2;
    const apex = Math.min(6, ...boxes.map((b) => b.y)) - 8;   // 全图盒顶之上（盒顶最小值再抬 8px）
    const dy = y2 - apex;
    return 'M ' + f(x1) + ' ' + f(y1) +
      ' C ' + f(x1) + ' ' + f(apex) + ', ' + f(ax) + ' ' + f(apex) + ', ' + f(ax) + ' ' + f(apex) +
      ' L ' + f(x2 - 6 - dy * 0.6) + ' ' + f(apex) +
      ' C ' + f(x2 - 6 - dy * 0.25) + ' ' + f(apex) + ', ' + f(x2 - 6) + ' ' + f(apex + dy * 0.25) + ', ' + f(x2 - 6) + ' ' + f(y2);
  };
  /* 回环路径=①源盒左缘竖直降到通道（左缘穿过本列所有盒——恒安全）②通道水平回走
   * ③目标盒左缘-6 竖直回到目标盒底边高度 ④微弯进箭头（自下向上顶入底边）。
   * 两段竖直线的 x 都在盒左缘上（±0px 内），逐盒求交恒为空——「回边不穿节点盒」是几何不变量。 */
  const loopPath = (g, my) => {
    const xs = g.a.x - 6, ys1 = g.a.y + NH / 2;
    const xe = g.b.x - 6, ye = g.b.y + NH + 5;
    return 'M ' + f(xs) + ' ' + f(ys1) +
      ' C ' + f(xs) + ' ' + f(my) + ', ' + f(xs) + ' ' + f(my) + ', ' + f(xs) + ' ' + f(my) +
      ' L ' + f(xe) + ' ' + f(my) +
      ' C ' + f(xe) + ' ' + f(ye + 18) + ', ' + f(xe) + ' ' + f(ye + 18) + ', ' + f(xe) + ' ' + f(ye);
  };
  const joinPath = (x1, y1, x2, y2, slot) => {
    const mx = x2 - CH - 12 - slot * 12;
    return 'M ' + f(x1) + ' ' + f(y1) + ' C ' + f(mx) + ' ' + f(y1) + ', ' + f(mx) + ' ' + f(y2) + ', ' + f(x2 - 6) + ' ' + f(y2);
  };
  const chanY = (slot) => H - 8 - slot * (CH + 6) - CH / 2;
  const posArr = [...pos.values()];
  /* #108 箭头 marker 按边型分色（每型一个 def——同型边共色，判断/回退/扇出一眼可辨） */
  const WFG_MARK_FILL = { advance: 'var(--border-2)', judge: 'var(--llm)', entry: 'var(--ok)', fanout: 'var(--accent)', join: 'var(--accent)', loop: 'var(--warn)' };
  const defs = '<defs>' + Object.keys(WFG_MARK_FILL).map((k) =>
    '<marker id="wfg-arrow-' + k + '" markerWidth="8" markerHeight="8" refX="7" refY="3" orient="auto"><path d="M0,0 L7,3 L0,6 Z" fill="' + WFG_MARK_FILL[k] + '"></path></marker>'
  ).join('') + '</defs>';
  const edgeSvg = drawn.map((e) => {
    const a = pos.get(phaseFirst.get(e.from)), b = pos.get(phaseFirst.get(e.to));
    if (!a || !b) return '';
    const kind = e.edge.kind;
    const slot = chanSlot.get(e.from + '→' + e.to) || 0;
    const x1 = a.x + NW, x2 = b.x;
    const y1 = a.y + (kind === 'fanout' || kind === 'join' ? NH - 8 : NH / 2);
    const y2 = b.y + (kind === 'join' ? 8 : NH / 2);
    const d = kind === 'loop' ? loopPath({ a, b }, chanY(slot))
      : kind === 'join' ? joinPath(x1, y1, x2, y2, slot)
      : fwdPath(x1, y1, x2, y2, posArr.filter((p) => p !== a && p !== b), x2 < x1 - 10);
    const labelWord = kind === 'loop' ? '↻ ' + e.on + ' ×' + maxLoops
      : kind === 'judge' ? '⚖ ' + e.on
      : kind === 'fanout' ? '≫ fanout'
      : kind === 'join' ? '≪ ' + e.on
      : e.on;
    const lx = kind === 'loop' ? (a.x - 6 + b.x - 6) / 2
      : kind === 'join' ? x2 - CH - 12 - slot * 12
      : (x1 + x2) / 2;
    const ly = kind === 'loop' ? chanY(slot) : (y1 + y2) / 2;
    const label = kind === 'advance' ? ''
      : '<div class="wf-graph-elabel wf-graph-elabel-' + kind + (e.edge.tone ? ' wf-elabel-' + e.edge.tone : '') + '"' +
        ' data-graph-edge="' + esc(kind) + '" data-graph-from="' + esc(phaseFirst.get(e.from)) + '" data-graph-to="' + esc(phaseFirst.get(e.to)) + '"' +
        ' style="left:' + Math.round(lx) + 'px;top:' + Math.round(ly - 9) + 'px">' + esc(labelWord) + '</div>';
    return { path: '<path d="' + d + '" class="wf-graph-edge wf-edge-' + kind + '" data-graph-edge="' + esc(kind) + '"' +
      ' data-graph-from="' + esc(phaseFirst.get(e.from)) + '" data-graph-to="' + esc(phaseFirst.get(e.to)) + '"' +
      ' marker-end="url(#wfg-arrow-' + kind + ')"></path>', label };
  });
  /* 图例条（#108：四型边 + 侧轨/入口徽标——读图不再靠猜；线样=同款 CSS 类，所见即所线） */
  const legendLine = (k) => '<svg width="30" height="12" aria-hidden="true"><line x1="1" y1="6" x2="22" y2="6" class="wf-graph-edge wf-edge-' + k + '" marker-end="url(#wfg-arrow-' + k + ')"></line></svg>';
  const legendItem = (swatch, text) => '<span class="wf-legend-item">' + swatch + '<span>' + esc(text) + '</span></span>';
  const legend = '<div class="wf-graph-legend" data-graph-legend>' +
    legendItem(legendLine('advance'), tr('正向推进')) +
    legendItem(legendLine('judge'), tr('判断分支')) +
    legendItem(legendLine('loop'), tr('回退循环')) +
    legendItem(legendLine('fanout'), tr('扇出并行')) +
    legendItem(legendLine('join'), tr('汇聚收束')) +
    legendItem('<span class="wf-legend-side" aria-hidden="true"></span>', tr('侧轨')) +
    legendItem('<span class="chip acc tiny" aria-hidden="true">' + esc(tr('入口')) + '1</span>', tr('入口节点')) +
    '</div>';
  /* 标签层与 svg 平级（HTML 规范：svg 内出现 div 会 breakout 断链——旧版标签混排导致
   * 首个分叉标签之后的边全部解析成 HTML path 失效；#108 顺带修此结构病：path 层进 svg、
   * 词形标签层作为兄弟 div（elabels 层）与节点盒同级叠放）。 */
  return '<div class="wf-graph" data-graph-root style="width:' + W + 'px;height:' + H + 'px">' +
    '<svg width="' + W + '" height="' + H + '" style="position:absolute;left:0;top:0;pointer-events:none">' + defs + edgeSvg.map((x) => x.path).join('') + '</svg>' +
    '<div class="wf-graph-elabels" aria-hidden="true">' + edgeSvg.map((x) => x.label).join('') + '</div>' +
    nodes.map(nodeDiv).join('') + '</div>' + legend;
}

/** #108 图 hover 高亮：hover 节点盒 → 该节点相关边/标签点亮，其余降透明；移出还原。
 * 纯 DOM 事件层——读 data-graph- 属性连边，零解析零语义；类名 dimmed 由 CSS 接管视觉。 */
export function bindWfGraphHover(scope) {
  const root = scope && scope.querySelectorAll ? scope.querySelectorAll('[data-graph-root]') : [];
  root.forEach((graph) => {
    graph.querySelectorAll('.wf-graph-node').forEach((box) => {
      const key = box.getAttribute('data-graph-key');
      if (!key) return;
      const rel = graph.querySelectorAll('[data-graph-from="' + key + '"],[data-graph-to="' + key + '"]');
      box.addEventListener('mouseenter', () => {
        if (!rel.length) return;
        graph.classList.add('dimmed');
        rel.forEach((r) => r.classList.add('wf-edge-hit'));
      });
      box.addEventListener('mouseleave', () => {
        graph.classList.remove('dimmed');
        rel.forEach((r) => r.classList.remove('wf-edge-hit'));
      });
    });
  });
}
