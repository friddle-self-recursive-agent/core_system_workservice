import { btn } from '../ui/kit.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { icon } from '../library/icons.js';

const tabs = [
  ['overview', '概览', 'obj'], ['sessions', '会话', 'chatlist'], ['outputs', '执行产物', 'designdoc', '产物'],
  ['model', '模型与上下文', 'system/models', '模型'], ['events', '关联事件', 'events', '事件'], ['history', '执行日志', 'work-traces', '日志'],
];

export function nodeTabsHtml(contents, counts) {
  const shown = tabs.filter(([id]) => contents[id]);
  const buttons = shown.map(([id, text, glyph, short]) =>
    '<button type="button" data-node-tab="' + id + '" aria-pressed="' + (id === 'overview') + '">' +
    icon(glyph) + (short ? '<span class="rn-full">' + esc(tr(text)) + '</span><span class="rn-short">' +
      esc(tr(short)) + '</span>' : esc(tr(text))) + (counts[id] ? '<small>' + counts[id] + '</small>' : '') + '</button>');
  const pages = shown.map(([id, text]) =>
    '<section data-node-page="' + id + '" aria-label="' + esc(tr(text)) + '"' +
    (id === 'overview' ? '' : ' hidden') + '>' + contents[id] + '</section>');
  return (shown.length > 1 ? '<div class="run-node-tabs" role="group" aria-label="' + esc(tr('节点详情')) + '">' +
    buttons.join('') + '</div>' : '') + pages.join('');
}

function stepMark(tone, index) {
  const shapes = { done: 'm4 8 3 3 5-6', failed: 'm5 5 6 6m0-6-6 6', waiting: 'M8 4v4l3 2' };
  return '<span class="run-step-mark" aria-hidden="true">' + (shapes[tone]
    ? '<svg viewBox="0 0 16 16" width="16" height="16" stroke="currentColor" fill="none" stroke-width="1.8" stroke-linecap="round" stroke-linejoin="round"><path d="' +
      shapes[tone] + '"/></svg>' : index + 1) + '</span>';
}

export function inspectorHtml(steps, empty, other) {
  const reached = steps.filter(s => s.tone !== 'skipped');
  const selected = steps.find(s => s.current) || reached.findLast(s => s.tone === 'failed') || reached.at(-1) || steps[0];
  const arrow = (amount, label) => btn('',{variant:'ghost',icon:amount < 0 ? '‹' : '›',
    attrs:'data-node-move="' + amount + '" aria-label="' + esc(tr(label)) + '"',title:tr(label)});
  const nav = steps.map(({ key, title, status, tone, duration }, i) =>
    '<li data-node-tone="' + tone + '"><button type="button" data-node-pick="' + esc(key) + '">' +
    stepMark(tone, i) + '<span class="run-step-caption"><strong>' + esc(title) + '</strong>' +
    '<span class="run-step-meta"><span>' + esc(status) + '</span>' +
    (duration ? '<time>' + esc(duration) + '</time>' : '') + '</span></span>' + icon('next') + '</button></li>');
  const select = '<select class="run-node-select" aria-label="' + esc(tr('选择节点')) + '">' +
    steps.map((s, i) => '<option value="' + esc(s.key) + '">' + (i + 1) + '. ' + esc(s.title + ' · ' + s.status) +
      '</option>').join('') + '</select>';
  const counter = '<span class="run-step-total">' + esc(tr('已到达')) + ' ' + reached.length + ' / ' + steps.length + '</span>';
  const toolbar = '<div class="run-step-tools">' + btn('回到当前节点',{attrs:'data-node-follow hidden'}) +
    '<span data-node-position></span>' +
    arrow(-1, '上一节点') + arrow(1, '下一节点') + '</div>';
  return '<section class="run-flow" data-node-default="' + esc(selected?.key) + '">' +
    '<header class="run-flow-heading"><h2>' + esc(tr('执行过程')) + '</h2>' +
    (steps.length ? counter + toolbar : '') + '</header>' +
    (steps.length ? '<div class="run-flow-body"><nav class="run-steps" aria-label="' + esc(tr('执行过程')) +
      '"><ol>' + nav.join('') + '</ol>' + select + '</nav><ol class="run-node-list">' +
      steps.map(s => s.html).join('') + '</ol></div>' : '') +
    (steps.length ? '' : empty) + other + '</section>';
}

// Selection is local to this numbered run. Until the user inspects a node,
// follow the current phase. Polls must not move a reader to another attempt.
export function createNodeInspector(shell, hash, hydrate) {
  const pinned = new URLSearchParams(hash.split('?')[1]).get('node');
  let chosen = pinned;
  const choices = new Map();
  let flow, nodes, index;
  const remember = (key, page) => { chosen = key; choices.set(key, page); };

  function showPage(node, id) {
    const pages = [...node.querySelectorAll('[data-node-page]')];
    const page = pages.find(p => p.dataset.nodePage === id) || pages[0];
    for (const p of pages) p.hidden = p !== page;
    for (const button of node.querySelectorAll('[data-node-tab]')) {
      button.setAttribute('aria-pressed', String(button.dataset.nodeTab === page?.dataset.nodePage));
    }
    if (!page) return;
    // Single sessions, model snapshots and logs open directly from their tab.
    const items = page.querySelectorAll(':scope > details.run-output');
    if (items.length === 1 && ['sessions', 'model', 'events', 'history'].includes(page.dataset.nodePage)) {
      items[0].classList.add('run-inline-section');
      items[0].open = true;
    }
    for (const section of page.querySelectorAll('[data-run-section][open]')) void hydrate(section);
  }

  function select(key) {
    index = nodes.findIndex(n => n.dataset.runNode === key);
    if (index < 0) index = nodes.findIndex(n => n.dataset.runNode === flow.dataset.nodeDefault);
    const node = nodes[index];
    if (!node) return;
    for (const row of nodes) row.hidden = row !== node;
    const picks = [...flow.querySelectorAll('.run-steps [data-node-pick]')];
    for (const pick of picks) pick.setAttribute('aria-current', pick === picks[index] ? 'step' : 'false');
    const list = flow.querySelector('.run-steps ol');
    const active = picks[index];
    if (active && list.clientHeight) {
      const rect = active.getBoundingClientRect(), box = list.getBoundingClientRect();
      if (rect.bottom > box.bottom) list.scrollTop += rect.bottom - box.bottom;
      else if (rect.top < box.top) list.scrollTop -= box.top - rect.top;
    }
    flow.querySelector('.run-node-select').value = node.dataset.runNode;
    flow.querySelector('[data-node-position]').textContent = (index + 1) + ' / ' + nodes.length;
    flow.querySelector('[data-node-follow]').hidden = node.dataset.runNode === flow.dataset.nodeDefault;
    for (const arrow of flow.querySelectorAll('[data-node-move]')) arrow.disabled = !nodes[index + Number(arrow.dataset.nodeMove)];
    showPage(node, choices.get(node.dataset.runNode));
  }

  function navigate(key) {
    chosen = key;
    select(key);
    const details = nodes[index]?.querySelector('[data-run-node-toggle]');
    if (details) details.open = true;
    if (flow.getBoundingClientRect().top < -2) flow.scrollIntoView?.({ block: 'start' });
  }

  shell.addEventListener('change', e => {
    if (e.target.matches('.run-node-select')) navigate(e.target.value);
  });
  shell.addEventListener('click', e => {
    const button = e.target.closest('[data-node-pick],[data-node-tab],[data-node-follow],[data-node-move]');
    if (!button) return;
    const { nodePick, nodeTab, nodeMove } = button.dataset;
    if (nodeTab) {
      const node = button.closest('[data-run-node]');
      remember(node.dataset.runNode, nodeTab);
      showPage(node, nodeTab);
    } else if (nodeMove) navigate(nodes[index + Number(nodeMove)]?.dataset.runNode);
    else navigate(nodePick || null);
  });

  return {
    restore() {
      flow = shell.querySelector('.run-flow');
      nodes = [...shell.querySelectorAll('[data-run-node]')];
      if (nodes.length) select(chosen);
    },
    reveal(section) {
      const node = section.closest('[data-run-node]');
      const page = section.closest('[data-node-page]');
      if (node && page) {
        remember(node.dataset.runNode, page.dataset.nodePage);
        select(chosen);
      }
      void hydrate(section);
    },
  };
}
