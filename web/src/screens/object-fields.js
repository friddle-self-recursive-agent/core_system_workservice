import { isMap, isSeq, isScalar, parseDocument } from 'yaml';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

const captions = new Map(Object.entries({
  designRef: '设计文档引用', immutableNodes: '锁定节点', undeletable: '禁止删除',
  services: '关联服务', llm: '模型配置', globalRuleRefs: '全局规则',
  logSource: '日志来源', entryPoints: '入口', verification: '验证方式',
  onEscalate: '升级处理', onFailed: '失败处理', trustGate: '可信验证',
  brakes: '执行限制', regression: '回归检查', on: '触发事件',
  node: '节点', involved: '涉及服务', mode: '模式',
  provider: '服务商', model: '模型', tier: '级别',
  nodeMapping: '节点映射', events: '事件', timer: '定时器',
  minLevel: '最低级别', autoCriteria: '自动审批条件', maxRiskLevel: '最高风险等级',
  onFail: '验证失败时', conditions: '条件', action: '操作',
  notify: '通知', backoff: '重试间隔', maxAttempts: '最大尝试次数',
  rollbackPolicy: '回滚策略', escalate: '升级处理', verifierRef: '验证器',
  onReject: '拒绝时', cooldown: '冷却时间', maxMutationsPerTick: '单次变更上限',
  avoidRepeatFix: '避免重复修复', statusWriteback: '回写状态', bugDocPolicy: '缺陷文档策略',
  cleanTempBugDoc: '清理临时缺陷文档', targetPhaseOnConverge: '收敛后的阶段', postActions: '后续操作',
  reports: '报告',
  alias: '别名',
  title: '标题', description: '说明', summary: '摘要', enabled: '启用', trigger: '触发条件',
  triggers: '触发条件', nodes: '执行节点', steps: '执行步骤', phases: '阶段', initial: '初始阶段',
  transitions: '流转规则', edges: '连线', name: '名称', phase: '阶段', unit: '执行方式',
  connector: '连接器', op: '操作', prompt: '提示词', inputs: '输入', outputs: '输出',
  input: '输入', output: '输出', parameters: '参数', params: '参数', actions: '操作',
  metadata: '元数据', status: '运行状态', context: '上下文', condition: '条件',
  from: '起点', to: '终点', event: '事件', tags: '标签', labels: '标签', rules: '规则',
  scope: '作用域', kind: '类型', resourceVersion: '版本', timeout: '超时', spec: '配置',
  agent: '执行 Agent', workflow: '工作流', body: '正文', content: '内容', approval: '审批',
}));
function caption(key) { return captions.has(key) ? tr(captions.get(key)) : key; }
const collection = node => isMap(node) || isSeq(node);
const entries = node => isMap(node)
  ? node.items.map(pair => [String(pair.key?.value), pair.value])
  : isSeq(node) ? node.items.map((item, index) => [index, item]) : [];

// Keep source offsets even for single-line JSON. Only edited tokens are replaced.
export function parseDeclaration(source, format = '') {
  const front = format === 'frontmatter'
    ? /^(?:\uFEFF)?[ \t]*---[ \t]*\r?\n([\s\S]*?)^---[ \t]*(?:\r?\n|$)/m.exec(source) : null;
  if (format === 'frontmatter' && (!front || front.index !== 0)) throw Error(tr('请保留文档头部的声明和分隔线'));
  if (format === 'markdown') return { offset: 0, body: 0 };
  const yaml = front ? front[1] : source;
  const doc = parseDocument(yaml, { prettyErrors: true });
  if (doc.errors.length) throw Error(doc.errors[0].message);
  if (!isMap(doc.contents)) throw Error(tr('请输入一份完整的 YAML 或 JSON 对象'));
  return { doc, offset: front ? source.indexOf('\n') + 1 : 0, body: front?.[0].length };
}

export function validateDeclaration(ref, original, candidate, format = '') {
  if (!candidate.trim()) throw Error(tr('内容不能为空'));
  const { doc } = parseDeclaration(candidate, format);
  if (!doc) return;
  let base;
  try { base = parseDeclaration(original, format).doc; } catch { /* Allow a malformed source to be repaired. */ }
  const checks = [
    [['kind'], ref.kind], [['metadata', 'name'], ref.name], [['metadata', 'scope'], ref.scope || 'global'],
    [['name'], ref.name], [['scope'], ref.scope || 'global'],
  ];
  for (const [path, expected] of checks) {
    const prior = base?.getIn(path);
    const next = doc.getIn(path);
    if (path.length === 1 && path[0] !== 'kind' && prior === undefined) continue;
    if (next !== prior && next !== (prior ?? expected)) {
      throw Error(tr('对象标识不一致，请检查') + ' ' + path.join('.'));
    }
  }
  for (const path of [['metadata', 'resourceVersion'], ['resourceVersion']]) {
    const next = doc.getIn(path);
    if (next != null && String(next) !== String(base?.getIn(path) ?? ref.rv)) {
      throw Error(tr('版本不一致，请基于当前版本修改'));
    }
  }
  if (base?.has('spec') && !isMap(doc.get('spec', true))) throw Error(tr('请保留完整的 spec 配置'));
}

const locked = path => path[0] === 'status' ||
  (path.length === 1 && ['apiVersion', 'kind', 'name', 'scope', 'resourceVersion'].includes(path[0])) ||
  (path[0] === 'metadata' && ['name', 'scope', 'uid', 'resourceVersion', 'generation', 'creationTimestamp'].includes(path[1]));

export function fieldModel(source, format = '') {
  const { doc, offset, body } = parseDeclaration(source, format);
  const fields = [];
  function item(key, node, path) {
    if (collection(node)) {
      const children = entries(node).map(([k, n]) => item(k, n, [...path, k]));
      const title = typeof key === 'number' ? (isMap(node) &&
        (node.get('title') || node.get('name') || node.get('phase') ||
         (node.get('from') && node.get('to') && node.get('from') + ' → ' + node.get('to')))) : caption(key);
      return { path, title: String(title || tr('第 {n} 项').replace('{n}', String(key + 1))), children };
    }
    const value = node?.value;
    const start = node?.range?.[0] + offset;
    const end = node?.range?.[1] + offset;
    const canEdit = !locked(path) && isScalar(node) && end > start && value != null &&
      (typeof value !== 'number' || (Number.isFinite(value) && (!Number.isInteger(value) || Number.isSafeInteger(value))));
    const field = { id: fields.length, path, start, end, value: isScalar(node) ? value : source.slice(start, end),
      title: typeof key === 'number' ? String(key + 1) : caption(key), canEdit, block: node?.type?.startsWith('BLOCK_') };
    fields.push(field);
    return field;
  }
  const sections = [], basics = [], meta = [], extra = [];
  if (body !== undefined) {
    const text = { id: 0, path: [], title: tr('正文'), start: body, end: source.length, value: source.slice(body), canEdit: true, prose: true };
    fields.push(text);
    sections.push({ title: tr('正文'), children: [text] });
  }
  for (const [key, node] of entries(doc?.contents)) {
    if (key === 'spec' && isMap(node)) {
      for (const [k, n] of entries(node)) {
        const row = item(k, n, ['spec', k]);
        if (row.children) sections.push(row);
        else basics.push(row);
      }
    } else {
      const row = item(key, node, [key]);
      if (key === 'metadata' && row.children) meta.push(...row.children);
      else if (locked([key]) && key !== 'status') meta.push(row);
      else if (row.children) extra.push(row);
      else basics.push(row);
    }
  }
  if (basics.length) sections.splice(body === undefined ? 0 : 1, 0, { title: tr('基本信息'), children: basics });
  sections.push(...extra);
  if (meta.length) sections.push({ title: tr('元数据'), children: meta });
  return { fields, sections, source, format };
}

export function patchFields(model, edits) {
  let source = model.source;
  const patches = [];
  for (const [id, value] of edits) {
    const field = model.fields[id];
    if (!field?.canEdit || typeof field.value !== typeof value) throw Error(tr('该字段不可修改'));
    if (typeof value === 'number' && (!Number.isFinite(value) || (Number.isInteger(value) && !Number.isSafeInteger(value)))) {
      throw Error(tr('请输入有效数字') + ' · ' + field.title);
    }
    const { start, end } = field;
    if (field.value === value) continue;
    let text = field.prose ? value : JSON.stringify(value);
    if (field.block) {
      const raw = model.source.slice(start, end);
      const comment = raw.split('\n', 1)[0].match(/[ \t]+#.*$/)?.[0] || '';
      text += comment + (raw.match(/\r?\n$/)?.[0] || '');
    }
    patches.push({ start, end, text });
  }
  for (const { start, end, text } of patches.sort((a, b) => b.start - a.start)) {
    source = source.slice(0, start) + text + source.slice(end);
  }
  return source;
}

function renderRow(row, changes, writable, depth = 0) {
  if (row.children) {
    const value = row.children.find(f => ['on', 'unit', 'event'].includes(f.path.at(-1)))?.value;
    return `<details class="of-branch"${depth === 0 && row.children.length <= 5 && typeof row.path.at(-1) !== 'number' ? ' open' : ''}>
      <summary><span>${esc(row.title)}</span>${value ? `<small>${esc(String(value))}</small>` : ''}<small>${row.children.length}</small></summary>
      <div>${row.children.map(child => renderRow(child, changes, writable, depth + 1)).join('') || esc(tr('暂无字段'))}</div></details>`;
  }
  const { id, title, path, prose } = row;
  const key = path.at(-1);
  const value = changes.has(id) ? changes.get(id) : row.value;
  const attr = `data-of-field="${id}" aria-label="${esc(title)}"`;
  const text = value == null ? '—' : String(value);
  const label = `<span>${esc(title)}${typeof key === 'string' && title !== key ? `<small>${esc(key)}</small>` : ''}</span>`;
  let control;
  if (!writable || !row.canEdit) control = `<div class="of-value">${esc(text || '—')}</div>`;
  else if (typeof value === 'boolean') {
    const enabled = path.length === 2 && path[0] === 'spec' && key === 'enabled';
    control = `<input type="checkbox" role="switch" ${attr} ${enabled ? `data-objs-enabled="${value}"` : ''}${value ? ' checked' : ''}>`;
  } else if (typeof value === 'number') {
    control = `<input class="inp" type="number" step="any" ${attr} value="${esc(text)}">`;
  } else if (prose || text.length > 68 || text.includes('\n') || ['description','body','prompt','summary'].includes(key)) {
    control = `<textarea class="inp" ${attr} rows="${prose ? 18 : Math.min(10, Math.max(3, text.split('\n').length, Math.ceil(text.length / 54)))}">\n${esc(text)}</textarea>`;
  } else control = `<input class="inp" ${attr} type="text" value="${esc(text)}">`;
  return `<label class="of-field${prose ? ' of-prose' : ''}"${changes.has(id) ? ' data-modified' : ''}>${label}${control}</label>`;
}

export function fieldsShell(writable) {
  return `<div data-of-editor>
    <div class="of-layout"><nav aria-label="${esc(tr('字段分组'))}"></nav><section data-of-section tabindex="-1"></section></div>
    ${writable ? `<div class="of-actions" hidden><span role="status"></span>
    <button type="button" class="btn btn-ghost sm" data-of-reset>${esc(tr('撤销修改'))}</button>
    <button type="button" class="btn btn-primary sm" data-of-review>${esc(tr('预览变更'))}</button></div>` : ''}
  </div>`;
}

export function mountFields(root, source, format, writable, review, draft = false) {
  const nav = root.querySelector('nav');
  const pane = root.querySelector('[data-of-section]');
  const actions = root.querySelector('.of-actions');
  const edits = new Map();
  let active = 0;
  let model;
  try { model = fieldModel(source, format); } catch (e) {
    nav.hidden = true;
    pane.textContent = tr('无法解析文档') + ' · ' + e.message;
    return () => source;
  }
  const current = () => patchFields(model, edits);
  const sync = () => {
    if (!actions) return;
    actions.hidden = !edits.size && !draft;
    actions.querySelector('[role=status]').textContent = edits.size
      ? tr('已修改 {n} 个字段').replace('{n}', String(edits.size)) : tr('已载入草稿');
    actions.querySelector('[data-of-reset]').hidden = !edits.size;
  };
  function paint() {
    const section = model.sections[active];
    if (!section) { pane.textContent = tr('暂无字段'); return; }
    nav.hidden = model.sections.length < 2;
    const menu = model.sections.length > 5;
    nav.classList.toggle('of-many', menu);
    const picker = menu ? '<select class="inp" aria-label="' + esc(tr('切换分组')) + '">' +
      model.sections.map((s, i) => '<option value="' + i + '"' + (i === active ? ' selected' : '') + '>' +
        esc(s.title) + ' · ' + s.children.length + '</option>').join('') + '</select>' : '';
    nav.innerHTML = nav.hidden ? '' : picker + model.sections.map((s, index) =>
      `<button type="button" data-of-group="${index}"${active === index ? ' aria-current="true"' : ''}><span>${esc(s.title)}</span><small>${s.children.length}</small></button>`).join('');
    pane.setAttribute('aria-label', section.title);
    pane.innerHTML = section.children.map(row => renderRow(row, edits, writable)).join('') || esc(tr('暂无字段'));
    sync();
  }
  nav.addEventListener('change', e => {
    if (e.target.tagName !== 'SELECT') return;
    active = Number(e.target.value);
    paint();
    nav.querySelector('select').focus({ preventScroll: true });
  });
  nav.addEventListener('click', e => {
    const button = e.target.closest('[data-of-group]');
    if (!button) return;
    active = Number(button.dataset.ofGroup);
    paint();
    pane.focus({ preventScroll: true });
    if (pane.getBoundingClientRect().top < 0) pane.scrollIntoView({ block: 'start' });
  });
  pane.addEventListener('input', e => {
    const input = e.target.closest('[data-of-field]');
    if (!input || !writable) return;
    const id = Number(input.dataset.ofField);
    const field = model.fields[id];
    const value = input.type === 'checkbox' ? input.checked : input.type === 'number' ? input.valueAsNumber : input.value;
    if (field.value === value) edits.delete(id);
    else edits.set(id, value);
    input.closest('label').toggleAttribute('data-modified', edits.has(id));
    sync();
  });
  actions?.querySelector('[data-of-reset]').addEventListener('click', () => { edits.clear(); paint(); });
  actions?.querySelector('[data-of-review]').addEventListener('click', () => review(current));
  paint();
  return current;
}
