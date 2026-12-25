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
  const work = ['AgentWorkScheme','WorkScheme'].includes(doc.get('kind'));
  host.innerHTML = (work ? '<label><input type="checkbox" data-sync-context> ' +
    esc(tr('执行前同步只读文档目录')) + ' <code>syncctx</code></label> ' +
    '<label><input type="checkbox" data-remote-context> ' + esc(tr('执行中通过 HTTP 搜索和回读文档')) +
    ' <code>remote</code></label><p class="small faint">' +
    esc(tr('按计划版本同步会话文档、设计文档和规则。需执行器支持，可用 grep 搜索。')) + '</p>' : '') +
    (validation ? '<label>' + esc(tr('规则正文')) +
    '<textarea data-prose class="inp" rows="7" spellcheck="false"></textarea></label>' +
    '<p class="small faint">' + esc(tr('直接写项目要求。AI 复核会读取这些文字。类型、标签、关联和自动检查在方案原文中维护。')) +
    '</p><details><summary>' + esc(tr('方案原文')) + ' · YAML</summary>' : '') +
    '<textarea class="inp mono" data-declaration rows="20" aria-label="' + esc(tr('方案原文')) + '" spellcheck="false"></textarea>' +
    (validation ? '</details>' : '');
  const body = host.querySelector('[data-prose]');
  const area = host.querySelector('[data-declaration]');
  if (body) body.value = prose;
  area.value = validation ? doc.toString({lineWidth:0}) : text;
  if (work) {
    const sync = host.querySelector('[data-sync-context]');
    const remote = host.querySelector('[data-remote-context]');
    const base = ['spec','contextTemplate'];
    const refresh = () => {
      try {
        const current = parseScheme(area.value);
        const template = current.getIn(base);
        sync.checked = ['syncctx','sync'].some(k=>current.getIn([...base,k])===true);
        remote.checked = current.getIn([...base,'remote'])===true;
        sync.disabled = remote.disabled = readOnly || (template !== undefined && !isMap(template));
      } catch {
        sync.disabled = remote.disabled = true;
      }
    };
    area.addEventListener('input', refresh);
    for (const [toggle,key] of [[sync,'syncctx'],[remote,'remote']]) {
      toggle.addEventListener('change', () => {
        const current = parseScheme(area.value);
        if (key==='syncctx' && current.hasIn([...base,'sync'])) current.deleteIn([...base,'sync']);
        current.setIn([...base,key], toggle.checked);
        area.value = current.toString({lineWidth:0});
        area.dispatchEvent(new Event('input',{bubbles:true}));
      });
    }
    refresh();
  }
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
