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
/** 节点相位链图（2026-11-27 三次裁决：多起点徽章/条件分叉边带 on 词形标签/侧轨虚线；
 * 纯渲染——输入 phases+transitions → HTML+SVG；节点盒 data-graph-node=点击弹窗编辑锚）。
 * 图键=相位词（transitions from/to=phase 词汇；节点盒显示 name/phase 双词形）。
 * 2026-11-28 #25：run 终态词（Failed）不渲染成链上节点——触及终态词的迁移边出链（声明原文/YAML
 * 仍保留该边供引擎驳回语义，仅图上不画）。 */
export function wfGraphHtml(phases, transitions) {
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
  const NW = 190, NH = 56, GX = 108, GY = 28;
  let maxRows = 1;
  cols.forEach((rows) => { maxRows = Math.max(maxRows, rows.length); });
  const colKeys = [...cols.keys()].sort((a, b) => a - b);
  const W = colKeys.length * (NW + GX) - GX + 8;
  const H = maxRows * (NH + GY) - GY + 10;
  const pos = new Map();
  colKeys.forEach((lv, ci) => {
    const rows = cols.get(lv);
    const yOff = Math.max(5, (H - (rows.length * (NH + GY) - GY)) / 2);
    rows.forEach((n, ri) => pos.set(n.key, { x: ci * (NW + GX) + 4, y: yOff + ri * (NH + GY) }));
  });
  const nodeDiv = (n) => {
    const p = pos.get(n.key);
    const unitCls = UNIT_CHIP[n.unit] || 'mute';
    const unitLabel = n.unit === 'gate' ? tr('控制节点') : n.unit === 'side' ? tr('侧轨') : n.unit;
    return '<div class="wf-graph-node' + (n.unit === 'side' ? ' wf-graph-side' : '') + '" style="left:' + p.x + 'px;top:' + p.y + 'px;width:' + NW + 'px;height:' + NH + 'px" data-graph-node="' + esc(n.name) + '" title="' + esc((n.title || n.name) + ' · ' + n.key) + '">' +
      '<div class="wf-graph-unit"><span class="chip ' + unitCls + ' tiny">' + esc(unitLabel) + '</span>' + (n.entryLabel ? ' <span class="chip acc tiny">' + esc(n.entryLabel) + '</span>' : '') + '</div>' +
      '<div class="wf-graph-name mono">' + esc(n.name) + ' <span class="faint small">' + esc(n.key) + '</span></div></div>';
  };
  const svg = drawn.map((e) => {
    const a = pos.get(phaseFirst.get(e.from)), b = pos.get(phaseFirst.get(e.to));
    if (!a || !b) return '';
    const x1 = a.x + NW, y1 = a.y + NH / 2, x2 = b.x, y2 = b.y + NH / 2;
    const mx = (x1 + x2) / 2;
    const d = 'M ' + x1 + ' ' + y1 + ' C ' + mx + ' ' + y1 + ', ' + mx + ' ' + y2 + ', ' + x2 + ' ' + y2;
    const branch = !(e.on === 'advance');
    const label = branch
      ? '<div class="wf-graph-elabel" style="left:' + mx + 'px;top:' + Math.round((y1 + y2) / 2 - 9) + 'px">' + esc(e.on) + '</div>'
      : '';
    return '<path d="' + d + '" class="wf-graph-edge' + (branch ? ' wf-graph-branch' : '') + '"></path>' + label;
  }).join('');
  return '<div class="wf-graph" style="width:' + W + 'px;height:' + H + 'px">' +
    '<svg width="' + W + '" height="' + H + '" style="position:absolute;left:0;top:0;pointer-events:none">' +
    '<defs><marker id="wfg-arrow" markerWidth="8" markerHeight="8" refX="7" refY="3" orient="auto"><path d="M0,0 L7,3 L0,6 Z" fill="var(--border-2)"></path></marker></defs>' +
    svg + '</svg>' +
    nodes.map(nodeDiv).join('') + '</div>';
}
