import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { NODE_UNITS } from './workflow-spec.js';

export function nodeUnitOptions(declared) {
  // Only older servers omit nodeUnits. An explicit empty list must stay empty.
  if (!Array.isArray(declared)) return NODE_UNITS;
  return [...new Set(declared.filter(unit => NODE_UNITS.includes(unit)))];
}

const grid = inner => '<div class="kx-display-grid kx-grid-template-columns-repeat-auto-fit-minmax-150px-1fr kx-gap-6px kx-margin-top-6px">' + inner + '</div>';
function input(label, key, value, list = false) {
  const text = list ? (value || []).join(', ') : value ?? '';
  return '<label class="small faint">' + esc(tr(label)) + '<input class="inp mono w-100" data-nm="' +
    key + '" value="' + esc(String(text)) + '"' + (list ? ' data-list' : '') + '></label>';
}
function check(label, key, checked) {
  return '<label class="small"><input type="checkbox" data-nm="' + key + '"' +
    (checked ? ' checked' : '') + '> ' + esc(tr(label)) + '</label>';
}

function agentFields(n, provider) {
  return grid(
    input('执行方案 (agentRef)', 'agentRef', n.agentRef) +
    input('工作方案 (agentWorkRef)', 'agentWorkRef', n.agentWorkRef) +
    input('导入规则与记忆 (imports)', 'imports', n.imports, true) +
    input('工作输入 (contextPassing.fields)', 'contextPassing.fields', n.contextPassing?.fields, true)
  ) + '<p class="small faint">' + esc(tr('填写工作方案后，运行环境和工作内容由双引用提供。')) +
    ' <a class="lk" href="#/agent-design?tab=work">AgentWork规则</a></p>' + grid(
    input('Provider', 'provider', n.provider || provider || 'openai-default') +
    input('模型档位 (modelTier low/standard/high)', 'modelTier', n.modelTier || 'standard') +
    input('ref 文档 (refDocs 逗号分隔)', 'refDocs', n.refDocs, true) +
    input('ref 规则 (refRules)', 'refRules', n.refRules, true) +
    input('默认 ref tag (refTags)', 'refTags', n.refTags, true) +
    input('tag 规则 (tagRules)', 'tagRules', n.tagRules, true) +
    input('随身工具 (tools)', 'tools', n.tools, true) +
    input('入口事件 (entryEvents)', 'entryEvents', n.entryEvents, true)
  );
}

function serviceFields(n) {
  return grid(
    input('目标系统 (service)', 'service', n.service) +
    input('算子 (op)', 'op', n.op) +
    input('ConnectorOps', 'connector', n.connector) +
    input('权限 Role (permissionRole——P7 随文档授予)', 'permissionRole', n.permissionRole) +
    input('上一轮上下文字段 (contextPassing.fields)', 'contextPassing.fields', n.contextPassing?.fields, true) +
    check('传上一轮详细上下文', 'contextPassing.previousRound', n.contextPassing?.previousRound !== false)
  );
}

function connectorFields(n, provider) {
  return grid(
    input('ConnectorOps', 'connector', n.connector) +
    input('算子 (op)', 'op', n.op) +
    input('Provider', 'provider', n.provider || provider || 'openai-default') +
    input('模型档位 (modelTier)', 'modelTier', n.modelTier || 'low') +
    input('入口事件 (entryEvents)', 'entryEvents', n.entryEvents, true)
  );
}

function executionFields(n) {
  return grid(input('执行对象 (nodeExecute)', 'nodeExecute', n.nodeExecute) + input('算子 (op)', 'op', n.op));
}

function workflowFields(n) {
  return grid(input('子工作流 (workflow)', 'workflow', n.workflow) +
    input('入口节点 (entryNode)', 'entryNode', n.entryNode) +
    check('要求子工作流成功', 'requireChildSuccess', n.requireChildSuccess)) +
    '<p class="small faint">' + esc(tr('批量派发时填写 fanout，留空则使用单个子工作流。')) + '</p>' +
    grid(['from', 'key', 'entry', 'workflow'].map(key => input('fanout.' + key, 'fanout.' + key, n.fanout?.[key])).join(''));
}

function unitFields(n, provider) {
  switch (n.unit) {
    case 'connectops': return connectorFields(n, provider);
    case 'nodeExecute': return executionFields(n);
    case 'agent': return agentFields(n, provider);
    case 'service': return serviceFields(n);
    case 'workflow': return workflowFields(n);
    case 'gate': return grid(input('闸算子 (op)', 'op', n.op || 'approval-check'));
    default: return '';
  }
}

function commonFields(root, base) {
  const value = key => {
    const el = root.querySelector('[data-nm="' + key + '"]');
    return el.value === el.defaultValue ? base[key] : el.value.trim();
  };
  return { name: value('name') || base.name || 'node', phase: value('phase'), title: value('title'),
    unit: root.querySelector('[data-nm="unit"]').value };
}

// Mirror the unit-specific required fields in workflow.validateNode. The server
// still validates complete declarations, including hand-edited YAML.
function nodeError(n) {
  switch (n.unit) {
    case 'connectops': return (!n.connector || !n.op) && tr('请填写 connector 和 op。');
    case 'nodeExecute': return (!n.nodeExecute || !n.op) && tr('请填写 nodeExecute 和 op。');
    case 'service': return !n.service && tr('请填写目标系统 service。');
    case 'workflow': {
      const fanout = ['from', 'key', 'entry', 'workflow'].some(key => n.fanout?.[key]);
      if (n.requireChildSuccess && (fanout || !n.workflow)) return tr('要求子工作流成功时，请指定单个子工作流。');
      return !fanout && !n.workflow && tr('请指定子工作流 workflow 或填写 fanout。');
    }
    case 'agent':
      return n.agentWorkRef && (!n.agentRef?.startsWith('Agent/') || ! /^(AgentWorkScheme|WorkScheme)\//.test(n.agentWorkRef)) &&
        tr('请填写 Agent/ 和 AgentWorkScheme/ 开头的双引用。');
    default: return '';
  }
}

// Only read fields rendered by the selected component. Preserve unexposed fields
// (including params, rollback and prerequisiteRef) when editing an existing unit.
function readFields(root, base, existing) {
  const node = { ...base, ...commonFields(root, base), unit: base.unit };
  for (const el of root.querySelectorAll('[data-unit-fields] input')) {
    // Display defaults must not override implicit values in existing YAML.
    if (existing && (el.type === 'checkbox' ? el.checked === el.defaultChecked : el.value === el.defaultValue)) continue;
    const [key, child] = el.dataset.nm.split('.');
    const value = el.type === 'checkbox' ? el.checked : el.hasAttribute('data-list')
      ? el.value.split(/[，,]+/).map(x => x.trim()).filter(Boolean) : el.value.trim();
    const target = child ? { ...node[key] } : node;
    const field = child || key;
    if (value === '' || value?.length === 0) delete target[field];
    else if (value !== false || Object.hasOwn(target, field) || key === 'contextPassing') target[field] = value;
    if (child) {
      if (Object.keys(target).length) node[key] = target;
      else delete node[key];
    }
  }
  if (!existing && node.unit === 'agent') {
    node.params = { agentQuestions: true, ...node.params };
  }
  if (node.unit === 'agent' && node.agentWorkRef) {
    for (const key of ['op','connector','provider','model','modelTier','executor','dispatch','prompt','refDocs','refRules','refTags','tagRules','tools','outputs']) delete node[key];
  }
  return node;
}

// The studio already occupies the page dialog. Keep the draft inside it and
// commit to the workflow only on Save, including when adding or changing a unit.
export function editWorkflowNode(root, { node, units, provider, save, remove }) {
  const close = () => root.replaceChildren();
  const drafts = new Map();
  function paint(n) {
    const allowed = units.includes(n.unit);
    const options = (allowed ? units : [n.unit, ...units]).map(unit =>
      '<option value="' + esc(unit) + '"' + (unit === n.unit ? ' selected' : '') +
      (units.includes(unit) ? '' : ' disabled') + '>' + esc(unit) +
      (unit === 'gate' ? esc(tr('（控制节点）')) : '') + '</option>').join('');
    root.innerHTML = '<div class="card card-b" data-nm-fields>' +
      grid(input('节点名 (name)', 'name', n.name) + input('相位 (phase)', 'phase', n.phase || n.name || 'Idle') +
        input('职责说明 (title)', 'title', n.title) + '<label class="small faint">' + esc(tr('执行单元 (unit)')) +
        '<select class="inp w-100" data-nm="unit">' + options + '</select></label>') +
      '<div data-unit-fields>' + (allowed ? unitFields(n, provider) : esc(tr('当前 Scheme 不支持此执行单元，请重新选择。'))) + '</div>' +
      '<div class="d-flex gap-2 mt-2"><button type="button" class="btn btn-primary sm" data-nm-save' +
      (allowed ? '' : ' disabled') + '>' + esc(tr('保存节点')) + '</button>' +
      '<button type="button" class="btn btn-secondary sm" data-nm-cancel>' + esc(tr('取消')) + '</button>' +
      (remove ? '<button type="button" class="btn btn-ghost btn-danger sm" data-nm-del>' + esc(tr('删除节点')) + '</button>' : '') +
      '</div><span role="alert"></span></div>';
    const select = root.querySelector('[data-nm="unit"]');
    const read = () => readFields(root, n, !!remove && n.unit === node.unit);
    select.onchange = () => {
      const common = commonFields(root, n);
      drafts.set(n.unit, read());
      paint({ ...drafts.get(common.unit), ...common });
    };
    root.querySelector('[data-nm-cancel]').onclick = close;
    root.querySelector('[data-nm-save]').onclick = () => {
      if (!allowed) return;
      const draft = read();
      const error = nodeError(draft);
      if (error) {
        root.querySelector('[role=alert]').textContent = error;
        return;
      }
      if (save(draft) !== false) close();
    };
    if (remove) root.querySelector('[data-nm-del]').onclick = () => { if (remove() !== false) close(); };
    select.focus();
  }
  paint({ ...node, unit: node.unit || units[0] || 'connectops' });
}
