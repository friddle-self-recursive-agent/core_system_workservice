import { isMap, parseDocument, Scalar } from 'yaml';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

export function parseScheme(text) {
  const doc = parseDocument(text, {intAsBigInt:true});
  if (doc.errors.length) throw doc.errors[0];
  if (!isMap(doc.contents) || !isMap(doc.get('spec'))) throw new Error(tr('请检查方案原文中的 spec'));
  return doc;
}

// Prose is edited once, as paragraphs. The remaining YAML stays editable
// without an option catalogue or an object-to-form projection.
const path = ['spec','docValidate','instructions'];
export function mountSchemeText(host, text, readOnly = false) {
  const doc = parseScheme(text);
  const validation = isMap(doc.getIn(['spec','docValidate']));
  const prose = doc.getIn(path) ?? '';
  if (validation) doc.deleteIn(path);
  host.innerHTML = (validation ? '<label>' + esc(tr('规则正文')) +
    '<textarea data-prose class="inp" rows="7" spellcheck="false"></textarea></label>' +
    '<p class="small faint">' + esc(tr('直接写项目要求。AI 复核会读取这些文字。类型、标签、关联和自动检查在方案原文中维护。')) +
    '</p><details><summary>' + esc(tr('方案原文')) + ' · YAML</summary>' : '') +
    '<textarea class="inp mono" data-declaration rows="20" aria-label="' + esc(tr('方案原文')) + '" spellcheck="false"></textarea>' +
    (validation ? '</details>' : '');
  const body = host.querySelector('[data-prose]');
  const area = host.querySelector('[data-declaration]');
  if (body) body.value = prose;
  area.value = validation ? doc.toString({lineWidth:0}) : text;
  for (const input of host.querySelectorAll('textarea')) input.readOnly = readOnly;
  return () => {
    if (!body) return area.value;
    const edited = parseScheme(area.value);
    if (edited.hasIn(path)) throw new Error(tr('请将 instructions 写在规则正文中，避免重复声明'));
    if (!isMap(edited.getIn(['spec','docValidate']))) throw new Error(tr('缺少 docValidate 文档规则'));
    if (edited.getIn(['spec','docValidate','inherit']) === true) {
      if (body.value.trim()) throw new Error(tr('恢复继承前请清空项目规则正文'));
    } else if (body.value) {
      const node = edited.createNode(body.value);
      node.type = Scalar.BLOCK_LITERAL;
      edited.setIn(path, node);
    }
    return edited.toString({lineWidth:0});
  };
}

// Reuse the object editor's review, draft and navigation guards on /obj/.../edit.
export function mountSchemeEditor(root, source, review, draft) {
  const host = root.querySelector('[data-of-section]');
  root.querySelector('nav').hidden = true;
  host.classList.add('text-declaration');
  const actions = root.querySelector('.of-actions');
  const reset = actions.querySelector('[data-of-reset]');
  let value;
  function sync(changed) {
    host.toggleAttribute('data-modified',changed);
    actions.hidden = !changed && !draft;
    reset.hidden = !changed;
    actions.querySelector('[role=status]').textContent = tr(changed ? '有未保存的修改' : '已载入草稿');
  }
  function load() {
    try {
      value = mountSchemeText(host,source);
    } catch {
      // Keep a malformed draft recoverable through the same raw editor.
      const area = host.ownerDocument.createElement('textarea');
      area.className = 'inp mono';
      area.rows = 20;
      area.value = source;
      area.setAttribute('aria-label',tr('方案原文'));
      host.replaceChildren(area);
      value = () => area.value;
    }
    const inputs = [...host.querySelectorAll('textarea')].map(node => [node,node.value]);
    host.oninput = () => sync(inputs.some(([node,original]) => node.value!==original));
    sync(false);
  }
  load();
  const current = () => host.hasAttribute('data-modified') ? value() : source;
  reset.onclick = load;
  actions.querySelector('[data-of-review]').onclick = () => review(current);
  return current;
}
