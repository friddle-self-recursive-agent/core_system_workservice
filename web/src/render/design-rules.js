import { t as tr } from '../core/i18n.js';

// Marked wraps loose list items in <p> but puts tight items directly in <li>.
// Read only flat records. Keep the original list if any content is ambiguous.
function readRule(item) {
  if (item.tagName !== 'LI' || item.querySelector('ul, ol, pre, table, div, blockquote, figure')) return null;
  const paragraph = item.firstElementChild;
  const content = paragraph?.tagName === 'P' && item.childElementCount === 1 &&
    item.textContent.trim() === paragraph.textContent.trim() ? paragraph : item;
  const lines = [[]];
  for (const node of content.childNodes) {
    if (node.nodeName === 'BR') lines.push([]);
    else lines.at(-1).push(node);
  }
  const fields = {};
  for (const [first, ...rest] of lines) {
    if (first?.nodeName !== '#text') return null;
    const match = /^(id|rule|source|mode):\s*/.exec(first.data);
    if (!match || fields[match[1]]) return null;
    const key = match[1];
    const value = first.data.slice(match[0].length);
    if (!value.trim() && !rest.length) return null;
    if (key === 'id' || key === 'mode') {
      if (rest.length) return null;
      fields[key] = value.trim();
    } else {
      fields[key] = [value, ...rest];
    }
  }
  const id = /^([^\s（(]+)(?:\s*[（(](.+)[）)])?$/.exec(fields.id || '');
  if (!id || !fields.rule) return null;
  return { ...fields, id: id[1], title: id[2] };
}

export function formatRuleLists(article) {
  if (!article?.classList.contains('design-rule-doc')) return;
  const part = (tag, name, ...children) => {
    const el = article.ownerDocument.createElement(tag);
    el.className = 'design-rule-' + name;
    el.append(...children);
    return el;
  };
  for (const list of article.querySelectorAll(':scope > ul')) {
    const items = [...list.children];
    const rules = items.map(readRule);
    if (!rules.length || rules.some(rule => !rule)) continue;
    list.classList.add('design-rules');
    list.setAttribute('role', 'list');
    items.forEach((item, i) => {
      const { id, title, mode, rule, source } = rules[i];
      const head = part('div', 'head', part('span', 'id', id));
      if (title) head.append(part('strong', 'title', title));
      if (mode) head.append(part('span', 'mode', tr('模式') + ' · ' + mode));
      // Move the already sanitised nodes, retaining inline code and repository links.
      item.replaceChildren(head, part('p', 'body', ...rule));
      if (source) item.append(part('div', 'source', part('span', 'label', tr('来源')), part('span', 'refs', ...source)));
    });
  }
}
