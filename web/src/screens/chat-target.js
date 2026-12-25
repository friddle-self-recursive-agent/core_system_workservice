/* chat-target.js —— #232 会话目标对象与定稿落地（R-UX-10 同族）。
 * 现象：会话详情头部「不在册关联——这是独立会话」，三段式没有绑定目标，对话产出
 * 只留文本、没有 Proposal/WorkflowDesign 草稿，也没有「去审批 / 去 docApply」入口。
 * 本模块把「绑哪个对象 → 改它 → 定稿成草稿」接成可操作闭环：
 *   - 目标对象选择（Kind + 名称，留空=自由会话；绑定持久化到会话面，宿主缺席回退本机）；
 *   - 自由对话不按关键词预绑，用户可手动指定草稿保存位置；
 *   - 定稿：把对话正文按 Kind 生成草稿（Proposal=frontmatter markdown；WorkflowDesign=YAML），
 *     走既有 POST /v1/drafts 草稿面（不旁路 Apply），并给审批/文档 Apply 深链。
 * 纯函数（normalize/targetFromText/draft）零 DOM；DOM 只在本文件挂载函数里。
 * 依赖单向：chat-state 叶子 + 既有 format/i18n/modal；不 import 门面/stream/dock。 */

import { esc, trunc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { humanWord, humanScope } from '../core/human-words.js';
import { htmlModal, toast } from './modal.js';
import { btn, btnGo } from '../ui/kit.js';
import { interactionHtml, interactionHistory, latestInteraction, modeLabel, readTaskOutput, receiptBar } from './chat-interaction.js';
import { completedTask, hasTaskReceipt } from './chat-deliverable.js';
import { CHAT, faces } from './chat-state.js';

/** 可选目标 Kind（与 scheme 对象族同形态；用户也可手填名称）。 */
export const TARGET_KINDS = ['Proposal', 'WorkflowDesign', 'Doc', 'Rule', 'Goal', 'Task', 'Runbook', 'DesignDoc'];

const STORE_KEY = 'cc.chat.targets';
let TARGET_SEQ = 0;

const encSeg = (v) => encodeURIComponent(String(v == null ? '' : v));

/** 目标归一：kind 为空=自由会话（null）；scope 缺省 global；name/label 去空白。 */
export function normalizeTarget(raw) {
  const r = raw && typeof raw === 'object' ? raw : null;
  if (!r) return null;
  const kind = String(r.kind || '').trim();
  if (!kind) return null;
  return {
    kind,
    scope: String(r.scope || 'global').trim() || 'global',
    name: String(r.name || '').trim(),
    label: String(r.label || '').trim(),
    auto: r.auto === true,
  };
}

/** 目标展示词：Kind/scope/name（name 空=待命名，不编造对象名）。 */
export function targetLabelOf(target) {
  const t = normalizeTarget(target);
  if (!t) return '';
  return t.kind + '/' + t.scope + (t.name ? '/' + t.name : '') + (t.name ? '' : tr(' · 待命名'));
}

/** #292 目标展示词·人话面：kind/scope 过 human-words（文档/全局），机读形态不展示。
 * name 空=待命名（不编造对象名）；未登记形态=原样回退（零编造）。 */
export function targetDisplayLabel(target) {
  const t = normalizeTarget(target);
  if (!t) return '';
  return humanWord(t.kind) + '/' + humanScope(t.scope) + (t.name ? '/' + t.name : '') + (t.name ? '' : tr(' · 待命名'));
}

/** 目标对象工作台深链（name 空=无对象可点，返回空串）。 */
export function targetObjectRoute(target) {
  const t = normalizeTarget(target);
  return t && t.name ? 'obj/' + [t.kind, t.scope, t.name].map(encSeg).join('/') : '';
}

/** 意图识别（纯函数）：命中创建/修改 + 已知 Kind → 预绑模板（auto=true，首条回复后自动生成草稿）。
 * 明确「workflow/工作流」优先 WorkflowDesign；「提案」优先 Proposal；名称只从引号/「名为」抽，
 * 抽不到=待命名（不拿整句当前缀编造对象名）。 */
export function targetFromText(text) {
  const s = String(text || '');
  if (!s.trim()) return null;
  if (!/(创建|新建|生成|设计|写一?[个份篇]?|修改|更新|改成|做一个|搞一个|搭建)/.test(s)) return null;
  const aliases = [
    [/(workflow\s*design|工作流设计)/i, 'WorkflowDesign'],
    [/(workflow|工作流)/i, 'WorkflowDesign'],
    [/(proposal|提案)/i, 'Proposal'],
    [/(rule|规则)/i, 'Rule'],
    [/(goal|目标)/i, 'Goal'],
    [/(task|任务)/i, 'Task'],
    [/(runbook|运行手册)/i, 'Runbook'],
    [/(design\s*doc|设计文档)/i, 'DesignDoc'],
    [/(doc|文档)/i, 'Doc'],
  ];
  const hit = aliases.find(([re]) => re.test(s));
  if (!hit) return null;
  const quoted = /[《「"“]([^》」"”]{1,60})[》」"”]/.exec(s);
  const named = /(?:名为|叫做|命名为|名称(?:是|为)?)\s*([A-Za-z0-9_.\-\u4e00-\u9fff]{1,40})/.exec(s);
  const name = String((quoted && quoted[1]) || (named && named[1]) || '').trim();
  return { kind: hit[1], scope: 'global', name, label: name, auto: true };
}

function readStore() {
  try {
    if (typeof localStorage === 'undefined') return {};
    const raw = localStorage.getItem(STORE_KEY);
    const obj = raw ? JSON.parse(raw) : {};
    return obj && typeof obj === 'object' ? obj : {};
  } catch { return {}; }
}

function writeStore(map) {
  try {
    if (typeof localStorage !== 'undefined') localStorage.setItem(STORE_KEY, JSON.stringify(map || {}));
  } catch { /* 隐私模式/无 localStorage=本次内存态，不阻断会话 */ }
}

/** 本机回退绑定（服务端目标面缺席的宿主/旧部署；键=sessionId）。 */
export function loadStoredTarget(sessionId) {
  const sid = String(sessionId || '');
  if (!sid) return null;
  const t = normalizeTarget(readStore()[sid]);
  /* auto 只是本次意图（首条回复后落一次）；刷新后不重放，避免重复生成草稿。 */
  return t ? { ...t, auto: false } : null;
}

export function saveStoredTarget(sessionId, target) {
  const sid = String(sessionId || '');
  if (!sid) return;
  const map = readStore();
  const t = normalizeTarget(target);
  if (t) map[sid] = t; else delete map[sid];
  writeStore(map);
}

/** 头部状态：未绑定=可操作入口（「未绑定 · 点此选择目标对象」）；已绑定=对象链接。
 * 不再输出「不在册关联——这是独立会话」这种死形态。 */
export function targetHeaderHtml(target) {
  const t = normalizeTarget(target);
  if (!t) {
    return '<button type="button" class="chat-target-head unbound" data-cc-target-open title="' +
      esc(tr('选择目标对象（Kind + 名称；留空=自由会话）')) + '">' +
      esc(tr('未绑定 · 点此选择目标对象')) + '</button>';
  }
  const route = targetObjectRoute(t);
  const label = targetDisplayLabel(t);
  const chip = route
    ? '<span class="chip acc tiny click" data-go="' + esc(route) + '" title="' + esc(tr('打开目标对象工作台')) + '">' + esc(label) + '</span>'
    : '<span class="chip acc tiny" title="' + esc(tr('已绑模板——生成草稿时落具体对象名')) + '">' + esc(label) + '</span>';
  return '<div class="chat-target-head bound" data-cc-target-head-box>' +
    '<span class="small faint">' + esc(tr('目标对象')) + '</span> ' + chip + ' ' +
    '<button type="button" class="btn btn-ghost sm" data-cc-target-open>' + esc(tr('更改')) + '</button>' +
    '</div>';
}

/** #452 B2 去审批断链修复：草稿产物的「去审批」必须携带草稿锚直达审批详情，
 *  不再裸跳 `approvals` 清单（该页快照未刷新 + 草稿脱节 → 新草稿在列表里找不到）。
 *  锚形态与 approvals-model.draftKey 同形（`draft|Kind|scope|name`，单段整体编码）：
 *  `approvals/:id` 投到 approvalDetail，findApprovalItem 以 it.key 精确命中该草稿。
 *  保持本模块零新依赖（不 import 审批面），仅复刻键形态；纯函数、缺席=空串。 */
export function targetApprovalRouteOf(artifact) {
  const a = artifact && typeof artifact === 'object' ? artifact : null;
  if (!a || !a.kind || !a.name) return '';
  const key = 'draft|' + a.kind + '|' + (a.scope || 'global') + '|' + a.name;
  return 'approvals/' + encSeg(key);
}

export function targetArtifactHtml(artifact) {
  const approval = targetApprovalRouteOf(artifact);
  if (!approval) return '';
  const route = 'doc/' + [artifact.kind, artifact.scope || 'global', artifact.name].map(encSeg).join('/');
  return interactionHtml(artifact.kind, artifact.name,
    btnGo('编辑草稿', route, { attrs: 'data-cc-target-artifact' }) + btnGo('去审批', approval, { variant: 'primary' }), '已生成草稿');
}

export function targetSelectorHtml(target, turn, saving) {
  const t = normalizeTarget(target);
  if (!t) return interactionHtml();
  const ready = turn?.readyNodes;
  const action = ready ? btn('确认', { variant: 'primary', title: tr('确认保存草稿'),
    attrs: 'data-cc-target-confirm="' + Number(turn.endSeq) + '"' + (saving ? ' disabled' : '') }) : '';
  return interactionHtml(t.kind, t.name || tr('待命名'), action, saving ? '保存中…' : ready ? '待确认' : '');
}

export function syncTaskOutput(el, previousSeq) {
  const bar = el.querySelector('[data-cc-target-bar]');
  const row = latestInteraction(bar);
  if (!bar || !hasTaskReceipt(row)) return;
  const fresh = completedTask(row) && Number.isSafeInteger(previousSeq) && row.seq > previousSeq;
  void readTaskOutput(el, row, paintTarget, fresh ? 'new' : 'restore');
  if (fresh) return row.seq;
}

export function viewTaskOutput(el, seq) {
  return readTaskOutput(el, CHAT.lastNodes.find(n => n.seq === seq), paintTarget, 'manual');
}

export function canEditChatDocs(route) {
  if (!Array.isArray(route?.modes)) return true;
  return route.modes.some((mode) => mode.enabled &&
    (!route.fixed || route.fixed === mode.name) && mode.capabilities?.['doc-edit'] === true);
}

export function paintTarget(el) {
  if (!el || typeof el.querySelector !== 'function') return;
  const bar = el.querySelector('[data-cc-target-bar]');
  if (!bar) return;
  const row = latestInteraction(bar);
  const editable = !CHAT.readOnly && canEditChatDocs(CHAT.state?.chatMode);
  const control = row ? receiptBar(row, bar) :
    CHAT.artifact && !CHAT.destinationTurn?.readyNodes ? targetArtifactHtml(CHAT.artifact) :
      targetSelectorHtml(editable && CHAT.target, CHAT.destinationTurn, CHAT.landing);
  if (bar.__targetControl !== control) {
    bar.__targetControl = control;
    bar.innerHTML = control;
  }
}

export function openTargetPicker(el, ctx) {
  const editable = !CHAT.readOnly && canEditChatDocs(CHAT.state?.chatMode);
  const current = normalizeTarget(CHAT.target);
  const sid = CHAT.sessionId;
  const form = document.createElement('form');
  form.className = 'chat-target-form';
  form.innerHTML = '<label><span class="form-label">' + esc(tr('交互模式')) + '</span><select class="form-select" name="kind">' +
    '<option value="">' + esc(tr('直接对话')) + '</option>' +
    TARGET_KINDS.map((kind) => '<option value="' + esc(kind) + '">' +
      esc(modeLabel(kind)) + '</option>').join('') +
    '</select></label><label data-cc-target-name><span class="form-label">' + esc(tr('交互物名称')) + '</span>' +
    '<input class="form-control" name="name" list="cc-target-names" placeholder="' + esc(tr('留空时自动命名')) + '"></label>' +
    '<datalist id="cc-target-names"></datalist>' +
    '<div class="chat-target-form-actions">' + btn('确认', { type: 'submit', variant: 'primary', sm: false }) + '</div>';
  if (!editable) {
    form.innerHTML = '<span>' + esc(tr('只读')) + '</span>';
    interactionHistory(form, el, viewTaskOutput);
    void htmlModal({ title: tr('交互模式'), node: form });
    return;
  }
  interactionHistory(form, el, viewTaskOutput);
  const kind = form.elements.namedItem('kind');
  const name = form.elements.namedItem('name');
  kind.value = current?.kind || '';
  name.value = current?.name || '';
  const updateNames = () => {
    name.disabled = !kind.value;
    form.querySelector('[data-cc-target-name]').hidden = name.disabled;
    form.querySelector('datalist').innerHTML = [...new Set(targetNamesOf(ctx.store, kind.value))]
      .slice(0, 200).map((value) => '<option value="' + esc(value) + '"></option>').join('');
  };
  updateNames();
  kind.addEventListener('change', updateNames);
  form.addEventListener('submit', (event) => {
    event.preventDefault();
    if (CHAT.sessionId !== sid || CHAT.readOnly || CHAT.landing || !canEditChatDocs(CHAT.state?.chatMode)) return;
    const target = normalizeTarget({
      kind: kind.value, name: name.value,
      scope: current?.kind === kind.value ? current.scope : 'global',
    });
    void bindTarget(el, faces(), target);
    form.closest('[data-cc-modal]')?.querySelector('[data-cc-modal-x]')?.click();
  });
  void htmlModal({ title: tr('交互模式'), node: form });
  if (form.isConnected) kind.focus();
}

/** 绑定入库：本机先写（交互不等待网络）→ 服务端目标面（宿主/core）成功即权威。
 * 返回服务端结果。 */
export async function bindTarget(el, faces, target) {
  const sid = CHAT.sessionId;
  if (CHAT.readOnly || CHAT.landing) return null;
  const t = normalizeTarget(target);
  TARGET_SEQ += 1;
  CHAT.target = t;
  CHAT.destinationTurn = null;
  CHAT.artifact = null;
  const bar = el?.querySelector?.('[data-cc-target-bar]');
  if (bar) {
    bar.selection = { sid, seq: CHAT.lastNodes?.at(-1)?.seq || 0 };
    bar.task = null;
  }
  paintTarget(el);
  if (!sid) return null;
  saveStoredTarget(sid, t);
  const f = faces || (CHAT.ctx && CHAT.ctx.faces) || null;
  if (f && typeof f.bindSessionTarget === 'function') {
    try {
      const r = await f.bindSessionTarget(sid, t || { kind: '' });
      if (!r || r.status !== 200) {
        toast(esc(tr('目标已保存在本机；服务端保存失败（') + String((r && (r.error || r.status)) || '?') + tr('）')), 'error');
        return r;
      }
      return r;
    } catch (e) {
      toast(esc(tr('目标已保存在本机；服务端保存失败（') + String((e && e.message) || e) + tr('）')), 'error');
      return null;
    }
  }
  return null;
}

/** 会话切换/建档后注水：先用本机绑定即时展示，再以服务端 target 面权威复核。 */
export async function hydrateTarget(el, faces) {
  const sid = String(CHAT.sessionId || '');
  if (!sid) { CHAT.target = null; CHAT.artifact = null; paintTarget(el); return; }
  const seq = ++TARGET_SEQ;
  const local = loadStoredTarget(sid);
  CHAT.target = local;
  paintTarget(el);
  const f = faces || (CHAT.ctx && CHAT.ctx.faces) || null;
  if (!f || typeof f.sessionTarget !== 'function') return;
  try {
    const r = await f.sessionTarget(sid);
    if (seq !== TARGET_SEQ || String(CHAT.sessionId || '') !== sid) return; // 用户已改绑/切走
    if (r && r.status === 200 && r.data && Object.prototype.hasOwnProperty.call(r.data, 'target')) {
      CHAT.target = normalizeTarget(r.data.target);
      saveStoredTarget(sid, CHAT.target);
      paintTarget(el);
    }
  } catch { /* 面不可达=保留本机绑定 */ }
}

/** 目标 Kind 名称候选（本屏已加载对象名；缺席=空集，用户仍可手填）。 */
export function targetNamesOf(store, kind) {
  try {
    const rows = store && typeof store.objects === 'function' ? (store.objects() || []) : [];
    return rows.filter((o) => o && String(o.kind || '') === String(kind || ''))
      .map((o) => String(o.name || '')).filter(Boolean);
  } catch { return []; }
}

/** 对话节点 → 需求/对话文本（只取用户与助手正文；不把工具输出谎称需求）。 */
function conversationOf(nodes) {
  const rows = Array.isArray(nodes) ? nodes : [];
  const users = rows.filter((n) => n && n.kind === 'user' && String(n.text || '').trim())
    .map((n) => String(n.text).trim());
  const assistants = rows.filter((n) => n && n.kind === 'assistant' && String(n.text || '').trim())
    .map((n) => String(n.documentPreview?.content || n.text).trim());
  return { users, assistants };
}

function yamlQuote(s) {
  return JSON.stringify(String(s == null ? '' : s));
}

function yamlBlock(text, indent) {
  const pad = ' '.repeat(indent);
  return String(text || '').split('\n').map((l) => pad + l).join('\n') || pad;
}

/* ── #370 草稿正文分行结构：多条需求逐条独立成行，段落间空行 ──
 * 会话里「1) …2) …3) …」常连排成一段——读的人要自己断句。这里把编号项切到独立行；
 * 多条用户消息各占一段（空行分隔），渲染面 pre-line 保留换行。 */
export function splitNumberedItems(text) {
  const t = String(text || '').trim();
  if (!t) return '';
  // 含「1) … 2) …」编号连排（至少 1) 与 2) 两项）才切行——日期/零散括号不误切
  if (!/\b1\)[\s\S]*\b2\)/.test(t)) return t;
  return t.split(/(?=\b\d+\)\s)/).map((s) => s.trim()).filter(Boolean).join('\n');
}

export function requirementLinesOf(users) {
  const rows = (Array.isArray(users) ? users : [])
    .map((u) => splitNumberedItems(String(u || '')))
    .filter((s) => s && s.trim());
  return rows.join('\n\n');
}

/** #370 设计段非空校验：设计产出=助手正文（不拿占位文案谎称设计说明）。 */
export function designTextOf(assistants) {
  return (Array.isArray(assistants) ? assistants : [])
    .map((a) => String(a || '').trim()).filter(Boolean).join('\n\n');
}

/** 默认草稿名（目标未命名时）：kind 前缀 + 会话 id 末 8 位，稳定可复现。 */
export function defaultDraftName(kind, sessionId) {
  const k = String(kind || 'Proposal');
  const prefix = (k === 'WorkflowDesign' ? 'workflow' : k.toLowerCase().replace(/[^a-z0-9]+/g, '-').replace(/^-|-$/g, '')) || 'draft';
  const tail = String(sessionId || '').replace(/[^A-Za-z0-9]/g, '').slice(-8) || String(Date.now()).slice(-8);
  return prefix + '-' + tail;
}

/** 对话 → 草稿正文（纯函数）：
 * Proposal/Task=对象 YAML（scheme 必填段 title/status 齐备——批准 apply 不再必败 400，
 * 2026-12-17 用户实证「Task 稿缺 title 批准必败→DocReview 徽标永不消」）；
 * Goal/Rule/Doc=markdown frontmatter（对象族既有载体）；
 * WorkflowDesign=YAML 规格（flows 留空数组=人可继续在编辑器补，不编造执行结构）。 */
export function targetDraftContent(kind, target, nodes, sessionId) {
  const t = normalizeTarget(target) || { kind: kind || 'Proposal', scope: 'global', name: '' };
  const k = String(t.kind || kind || 'Proposal');
  const sid = String(sessionId || '');
  const { users, assistants } = conversationOf(nodes);
  const requirement = requirementLinesOf(users); // #370 编号项分行、多条分段
  const design = designTextOf(assistants);       // #370 设计段=助手正文，无则空串（不落空稿）
  const reply = design;
  const title = t.label || t.name || (requirement ? trunc(requirement.split('\n')[0], 40) : k + ' 草稿');
  if (k === 'WorkflowDesign') {
    return 'apiVersion: core/v1\n' +
      'kind: WorkflowDesign\n' +
      'metadata:\n' +
      '  name: ' + yamlQuote(t.name) + '\n' +
      '  scope: ' + yamlQuote(t.scope) + '\n' +
      'spec:\n' +
      '  title: ' + yamlQuote(title) + '\n' +
      '  status: draft\n' +
      '  source: ' + yamlQuote('chat/' + sid) + '\n' +
      '  requirements: |\n' + yamlBlock(requirement || '（对话尚未产生明确需求）', 4) + '\n' +
      '  proposedDesign: |\n' + yamlBlock(reply || '（对话尚未产生设计说明）', 4) + '\n' +
      '  flows: []\n';
  }
  if (k === 'Task' || k === 'Proposal') {
    const out = 'apiVersion: core/v1\n' +
      'kind: ' + k + '\n' +
      'metadata:\n' +
      '  name: ' + yamlQuote(t.name) + '\n' +
      '  scope: ' + yamlQuote(t.scope) + '\n' +
      'spec:\n' +
      '  title: ' + yamlQuote(title) + '\n' +
      '  status: ' + (k === 'Task' ? 'draft\n' : 'draft\n') +
      '  summary: |\n' + yamlBlock(requirement || '（对话尚未产生明确需求）', 4) + '\n' +
      '  description: |\n' + yamlBlock(design || '（对话尚未产生设计说明）', 4) + '\n';
    return k === 'Proposal' ? out +
      '  acceptance: []\n' +
      '  priority: normal\n' +
      '  proposer: ' + yamlQuote('chat/' + sid) + '\n' : out;
  }
  const body = [
    '# ' + title,
    '',
    '## 需求',
    requirement || '（对话尚未产生明确需求）',
    '',
    '## 设计/对话产出',
    reply || '（对话尚未产生设计说明）',
    '',
    '## 对话记录',
    ...users.map((u, i) => '### 用户 ' + (i + 1) + '\n' + u),
    ...assistants.map((a, i) => '### 助手 ' + (i + 1) + '\n' + a),
  ].join('\n');
  return '---\n' +
    'kind: ' + k + '\n' +
    'name: ' + yamlQuote(t.name) + '\n' +
    'scope: ' + yamlQuote(t.scope) + '\n' +
    'status: draft\n' +
    'source: ' + yamlQuote('chat/' + sid) + '\n' +
    '---\n\n' + body + '\n';
}

/** 定稿载荷（POST /v1/drafts 形状；fieldManager=console:chat，不自动 Apply）。 */
export function targetDraftPayload(target, nodes, sessionId) {
  const t = normalizeTarget(target) || { kind: 'Proposal', scope: 'global', name: '' };
  const name = t.name || defaultDraftName(t.kind, sessionId);
  const out = { ...t, name };
  const content = targetDraftContent(t.kind, out, nodes, sessionId);
  /* 同源锚（req-proposal-discuss-and-reapply）：目标已有对象名时，草稿属于该来源意图——
   * 多会话/多对象改稿同 anchor，重新 apply 前由 supersede 收敛；目标待命名=不标锚（按草稿键退化）。 */
  const anchor = t.name ? t.kind + '/' + t.scope + '/' + t.name : '';
  return {
    kind: t.kind,
    scope: t.scope,
    name,
    content,
    fieldManager: 'console:chat',
    reasonRef: 'chat:' + String(sessionId || ''),
    summary: tr('会话生成草稿：') + (t.label || name),
    anchor,
  };
}

/** #370 设计段非空校验（纯函数）：对话尚无助手正文=拒绝写入（不落空稿，同 #301 纪律）。
 * 返回 null=可写入；否则返回拒绝原因词。 */
export function draftLandingBlockReasonOf(nodes) {
  const rows = Array.isArray(nodes) ? nodes : [];
  const hasDesign = rows.some((n) => n && n.kind === 'assistant' && String(n.text || '').trim());
  if (!hasDesign) return tr('请先在对话中获得方案说明，再确认设计。');
  return null;
}

/** 定稿落草稿（可测单点：交给既有草稿写面，边界异常收敛为 {ok:false}）。 */
export async function saveFinalizedDraft(api, target, nodes, sessionId) {
  /* #370 写入前校验：设计/对话产出段不得是占位——无设计说明=拒绝写入并提示补设计。 */
  const blocked = draftLandingBlockReasonOf(nodes);
  if (blocked) {
    return { ok: false, status: 0, error: blocked, payload: null };
  }
  if (!api || typeof api.saveDraft !== 'function') {
    return { ok: false, status: 0, error: tr('草稿写面未注入——无法保存草稿。'), payload: null };
  }
  const payload = targetDraftPayload(target, nodes, sessionId);
  try {
    const r = await api.saveDraft(payload);
    return { ...(r && typeof r === 'object' ? r : { ok: false }), payload };
  } catch (e) {
    return { ok: false, status: 0, error: String((e && e.message) || e), payload };
  }
}

/** 只保存用户确认的那一轮。轮询、重复点击、旧按钮都不能触发新的写入。 */
export async function finalizeTarget(el, seq) {
  const turn = CHAT.destinationTurn;
  if (!turn?.readyNodes || turn.endSeq !== seq || !CHAT.sessionId || !CHAT.target || CHAT.landing ||
      CHAT.readOnly || CHAT.state?.workflowAuthoring || !canEditChatDocs(CHAT.state?.chatMode)) return null;
  const api = CHAT.ctx && CHAT.ctx.api;
  if (!api || typeof api.saveDraft !== 'function') {
    toast(esc(tr('草稿写面未注入——无法保存草稿。')), 'error');
    return null;
  }
  const sid = String(CHAT.sessionId || '');
  const boundTarget = CHAT.target;
  const target = normalizeTarget(boundTarget);
  CHAT.landing = true;
  paintTarget(el);
  const r = await saveFinalizedDraft(api, target, turn.readyNodes, sid);
  if (String(CHAT.sessionId || '') !== sid) return r;
  CHAT.landing = false;
  if (CHAT.target !== boundTarget || CHAT.destinationTurn !== turn) { paintTarget(el); return r; }
  const payload = r && r.payload;
  if (!r || !r.ok || !payload) {
    /* auto 意图失败一次即停（不让轮询每轮重试打写面）；用户仍可手点生成草稿。 */
    if (CHAT.target && CHAT.target.auto) { CHAT.target.auto = false; saveStoredTarget(sid, CHAT.target); }
    paintTarget(el);
    toast(esc(tr('生成草稿失败（') + String((r && (r.error || r.status)) || '?') + tr('）——草稿未保存。')), 'error');
    return r || null;
  }
  CHAT.destinationTurn = null;
  CHAT.artifact = { seq, kind: payload.kind, scope: payload.scope, name: payload.name, at: Date.now() };
  CHAT.target = { ...target, name: payload.name, auto: false };
  saveStoredTarget(sid, CHAT.target);
  const f = faces();
  if (f && typeof f.bindSessionTarget === 'function') {
    try { await f.bindSessionTarget(sid, CHAT.target); } catch { /* 本机已保留，不阻断定稿 */ }
  }
  paintTarget(el);
  toast(esc(tr('已生成草稿：') + payload.kind + '/' + payload.scope + '/' + payload.name), 'accent');
  return r;
}

/** 自动定稿就绪（纯函数）：必须已有助手正文，且本轮 turn/end 已到账并正常完成。
 * 不在首条回复时抢跑——工具轮/中间说明只是过程稿，等本轮收口再落草稿；
 * 失败/中断不自动写面（用户仍可手点「生成草稿」）。 */
export function autoLandReady(nodes) {
  const rows = Array.isArray(nodes) ? nodes : [];
  if (!rows.some((n) => n && n.kind === 'assistant' && String(n.text || '').trim())) return false;
  let tail = null;
  for (const n of rows) if (n && n.kind === 'turntail') tail = n;
  if (!tail) return false;
  let reason = tail.reason;
  if (reason && typeof reason === 'object') reason = reason.kind || (reason.reason && reason.reason.kind) || '';
  reason = String(reason || '');
  return reason === '' || reason === 'complete' || reason === 'completed' ||
    reason === 'end_turn' || reason === 'stop-sequence';
}

/** 只对明确绑定保存位置后发出的新消息落稿，历史、运行回执和意图建议不写入。 */
export function maybeAutoLand(el) {
  if (CHAT.landing || CHAT.readOnly || CHAT.state?.workflowAuthoring || !canEditChatDocs(CHAT.state?.chatMode)) return;
  const turn = CHAT.destinationTurn;
  if (turn && !turn.readyNodes) {
    const rows = CHAT.lastNodes || [];
    const index = rows.findIndex((node) => Number(node.seq) > turn.afterSeq &&
      node.kind === 'user' && String(node.text || '').trim() === turn.text);
    if (index < 0) return;
    const nextUser = rows.findIndex((node, i) => i > index && node.kind === 'user');
    const response = rows.slice(index + 1, nextUser < 0 ? rows.length : nextUser);
    const end = response.findIndex((node) => node.kind === 'turntail');
    if (end < 0) return;
    const result = response.slice(0, end + 1);
    if (!autoLandReady(result) || result.some(n => n.run || n.proposedWorkflow || n.documentPreview ||
        (n.kind === 'intent' && n.mode !== 'doc-edit'))) {
      CHAT.destinationTurn = null;
      return;
    }
    turn.endSeq = response[end].seq;
    turn.readyNodes = [rows[index], ...result];
    paintTarget(el);
  }
}
