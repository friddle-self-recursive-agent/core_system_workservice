import { esc } from '../core/format.js';
import { t } from '../core/i18n.js';
import { authGeneration } from '../core/auth-navigation.js';
import { icon } from '../library/icons.js';
import { mentionModel } from './mention-adapters.js';

const composers = new WeakMap();
const text = key => esc(t(key));
let nextId = 0;
const last = ref => ref?.split('/').pop();

export function composerToolsHtml() {
  return '<div class="compose-tools" data-compose-tools>' +
    '<button type="button" class="compose-add" data-chat-file-add aria-label="' + text('上传文件') + '" title="' + text('上传文件') + '">' + icon('plus') + '</button>' +
    '<button type="button" data-picker="agent" aria-haspopup="dialog">' + icon('agent-design') + '<span>Agent</span></button>' +
    '<button type="button" data-picker="scope" aria-haspopup="dialog">' + icon('tree') + '<span>' + text('范围') + '</span></button></div>';
}

export function composerPanelHtml() {
  return '<div class="compose-refs" data-compose-refs></div><div class="compose-panel" data-compose-panel hidden></div>';
}

export function mentionAt(value, end) {
  const prefix = value.slice(0, end);
  const m = prefix.match(/(?:^|[^a-zA-Z0-9_.+@-])@([^@\r\n{}，。！？；,;]{0,120})$/u);
  if (!m || /^\s/.test(m[1])) return null;
  return { start: end - m[1].length - 1, end, query: m[1] };
}

export function composerOptions(el) {
  const c = composers.get(el);
  if (!c || c.generation !== authGeneration()) return {};
  c.close();
  return { ...(c.toAgent ? { toAgent: c.toAgent } : {}), ...(c.dirty ? { selection: { ...c.selection } } : {}), ...(c.override ? { schemeOverride: c.override } : {}) };
}

export function refreshDraft(el) {
  composers.get(el)?.refresh();
}

export function composerSent(el, sent) {
  const c = composers.get(el);
  if (!c) return;
  if (sent?.toAgent === c.toAgent) c.toAgent = '';
  if (sent?.schemeOverride === c.override) c.override = '';
  if (JSON.stringify(sent?.selection) === JSON.stringify(c.selection)) c.dirty = false;
  c.paint();
}

export function syncComposer(el, data) {
  const c = composers.get(el);
  if (!c || c.dirty || !data || c.generation !== authGeneration()) return;
  c.selection = { ...data.selection, agentRef: data.agentRef || data.selection?.agentRef || '' };
  c.paint();
}

const option = (value, label, current) => '<option value="' + esc(value) + '"' +
  (value === current ? ' selected' : '') + '>' + esc(label) + '</option>';
const select = (name, label, choices) => '<label>' + text(label) + '<select class="inp" name="' + name + '">' + choices + '</select></label>';
const choices = (rows, current, system) => (rows || []).filter(x => x.scope === 'global' || x.scope === system)
  .map(x => option(x.ref, x.name + ' · ' + x.scope, current)).join('');

function agentPicker(form, data, c) {
  const { agentRef, system } = c.selection;
  form.innerHTML = select('agent', '执行 Agent', option('', t('默认 Agent'), agentRef) + choices(data.agents, agentRef, system)) +
    select('scheme', '临时方案（仅本条）', option('', t('自动'), c.override) + choices(data.schemes, c.override, system));
  return () => {
    if (form.elements.agent.value !== (agentRef || '')) {
      c.selection.agentRef = form.elements.agent.value;
      c.dirty = true;
    }
    c.override = form.elements.scheme.value;
  };
}

function scopePicker(form, data, c) {
  const systems = Object.entries(data.systems || {}).sort(([a], [b]) => a.localeCompare(b));
  const groups = [...new Set(systems.map(([, group]) => group).filter(Boolean))].sort();
  const { system_group: group, system } = c.selection;
  form.innerHTML = select('group', '系统组', option('', t('全部系统组'), group) + groups.map(g => option(g, g, group)).join('')) +
    select('system', '系统', '');
  const draw = selected => {
    const group = form.elements.group.value;
    form.elements.system.innerHTML = option('', t('全部可见系统'), selected) +
      systems.filter(([, g]) => !group || g === group).map(([name]) => option(name, name, selected)).join('');
  };
  form.elements.group.onchange = () => draw('');
  draw(system);
  return () => {
    const system = form.elements.system.value;
    const system_group = form.elements.group.value || data.systems?.[system] || '';
    Object.assign(c.selection, { system_group, system });
    const applies = ref => !ref || ['global', system].includes(mentionModel(ref)?.scope);
    if (!applies(c.selection.agentRef)) c.selection.agentRef = '';
    if (!applies(c.override)) c.override = '';
    c.dirty = true;
  };
}

const pickers = { agent: agentPicker, scope: scopePicker };

export function mountChatComposer(el, ta, ctx, draft = {}) {
  const tools = el.querySelector('[data-compose-tools]');
  const panel = el.querySelector('[data-compose-panel]');
  const refs = el.querySelector('[data-compose-refs]');
  if (!tools || !panel || !refs || !ta) return;
  const doc = ta.ownerDocument;
  const id = 'mention-list-' + (++nextId);
  const box = ta.parentElement;
  let seq = 0, timer, items = [], active = -1, at;
  if (!ta.value && draft.text) ta.value = draft.text;
  const c = { selection: {}, generation: authGeneration(), dirty: false, override: '', ...draft.options, close, paint };
  c.refresh = () => { draft.text = ta.value; paint(); };
  c.draft = draft;
  composers.set(el, c);
  function valid(n) {
    return n === seq && panel.isConnected && !ctx.signal?.aborted && c.generation === authGeneration();
  }
  function close() {
    ++seq;
    clearTimeout(timer);
    panel.hidden = true;
    panel.replaceChildren();
    items = []; active = -1; at = undefined;
    ta.removeAttribute('aria-controls');
    ta.removeAttribute('aria-activedescendant');
    tools.querySelectorAll('[data-picker]').forEach(b => b.setAttribute('aria-expanded', 'false'));
  }
  function show() {
    close();
    const { top, bottom } = box.getBoundingClientRect();
    const below = doc.defaultView.innerHeight - bottom;
    panel.toggleAttribute('data-below', top < 280 && below > top);
    panel.style.setProperty('--compose-space', Math.max(120, (panel.hasAttribute('data-below') ? below : top) - 20) + 'px');
    panel.hidden = false;
    panel.textContent = t('加载中…');
    return seq;
  }
  function buttonLabel(key, value) {
    const b = tools.querySelector('[data-picker="' + key + '"]');
    b.querySelector('span').textContent = value;
    b.title = value;
  }
  function paint() {
    const { agentRef, system, system_group } = c.selection;
    buttonLabel('agent', (last(agentRef) || 'Agent') + (c.override ? ' · ' + last(c.override) : ''));
    buttonLabel('scope', [system_group, system].filter(Boolean).join(' / ') || t('范围'));
    refs.replaceChildren();
    const seen = new Set();
    for (const hit of ta.value.matchAll(/@\{([^{}\r\n]+)\}/g)) {
      const item = mentionModel(hit[1]);
      if (!item || !item.open || seen.has(item.ref) || seen.size >= 12) continue;
      seen.add(item.ref);
      const b = doc.createElement('button');
      b.type = 'button'; b.className = 'mention-link';
      const selected = c.toAgent === item.ref;
      b.textContent = (selected ? t('本条发给') : t(item.action)) + ' · ' + item.name + (selected ? ' ×' : '');
      b.title = item.ref;
      b.onclick = async () => {
        if (ta.readOnly || ta.disabled || c.generation !== authGeneration()) return;
        const n = show();
        const slot = doc.createElement('div');
        slot.className = 'compose-operation';
        panel.replaceChildren(slot);
        slot.textContent = t('加载中…');
        try {
          const { system, system_group } = c.selection;
          const check = await ctx.api.contextFind(item.ref, 1, { view: 'mentions', ref: item.ref, system, system_group }, ctx.signal);
          if (!valid(n)) return;
          if (!check?.ok || !check.data?.hits?.some(hit => hit.ref === item.ref)) throw new Error(t('当前范围内无法使用此对象'));
          await item.open({ item, ctx, panel: slot, close, chooseAgent(agent) {
            c.toAgent = selected ? '' : agent.ref;
            close(); paint(); ta.focus();
          } });
        } catch (error) { if (valid(n)) slot.textContent = error.message; }
      };
      refs.appendChild(b);
    }
    if (!seen.has(c.toAgent)) c.toAgent = '';
    draft.options = { selection: c.selection, override: c.override, dirty: c.dirty, toAgent: c.toAgent };
  }
  for (const button of tools.querySelectorAll('[data-picker]')) button.onclick = async () => {
    if (ta.readOnly || ta.disabled) return;
    if (button.getAttribute('aria-expanded') === 'true') { close(); return; }
    const n = show();
    button.setAttribute('aria-expanded', 'true');
    try {
      const r = await ctx.api.request('v1/context/find?view=composer', { signal: ctx.signal });
      if (!valid(n)) return;
      if (!r?.ok) throw new Error(r?.error || t('加载失败'));
      const form = doc.createElement('form');
      form.className = 'compose-picker';
      const apply = pickers[button.dataset.picker](form, r.data, c);
      form.insertAdjacentHTML('beforeend', '<div><button type="button" class="btn btn-ghost sm">' + text('取消') +
        '</button><button type="submit" class="btn btn-primary sm">' + text('确定') + '</button></div>');
      form.querySelector('button[type=button]').onclick = () => { close(); button.focus(); };
      form.onsubmit = e => { e.preventDefault(); apply(); close(); paint(); ta.focus(); };
      panel.replaceChildren(form);
      form.querySelector('select').focus();
    } catch (error) { if (valid(n)) panel.textContent = error.message; }
  };
  function choose(i) {
    if (!items[i] || !at || ta.selectionStart !== at.end || ta.value.slice(at.start, at.end) !== '@' + at.query) return;
    const token = '@{' + items[i].ref + '} ';
    ta.setRangeText(token, at.start, at.end, 'end');
    close();
    ta.focus();
    ta.dispatchEvent(new doc.defaultView.Event('input', { bubbles: true }));
  }
  function highlight(i) {
    active = (i + items.length) % items.length;
    panel.querySelectorAll('[role=option]').forEach((b, j) => b.setAttribute('aria-selected', String(j === active)));
    ta.setAttribute('aria-activedescendant', id + '-' + active);
    panel.querySelector('[aria-selected=true]')?.scrollIntoView?.({ block: 'nearest' });
  }
  function suggest(event) {
    close(); c.refresh();
    if (event.isComposing || ta.readOnly || ta.selectionStart !== ta.selectionEnd) return;
    const token = mentionAt(ta.value, ta.selectionStart);
    if (!token) return;
    const n = show();
    at = token;
    timer = setTimeout(async () => {
      try {
        const { system, system_group } = c.selection;
        const r = await ctx.api.contextFind(token.query, 20, { view: 'mentions', system, system_group }, ctx.signal);
        if (!valid(n)) return;
        if (!r?.ok) throw new Error(r?.error || t('加载失败'));
        items = (r.data?.hits || []).map(hit => ({ ...mentionModel(hit.ref), title: hit.title })).filter(m => m.ref);
        if (!items.length) { panel.textContent = t('未找到可引用的对象'); return; }
        panel.innerHTML = '<div role="listbox" id="' + id + '" aria-label="' + text('引用对象') + '">' +
          items.map((m, i) => '<button type="button" role="option" tabindex="-1" id="' + id + '-' + i + '">' +
            '<span>' + esc(m.label) + '</span><strong>' + esc(m.title || m.name) + '</strong><small>' + esc(m.ref) +
            '</small></button>').join('') + '</div>';
        panel.querySelectorAll('[role=option]').forEach((b, i) => {
          b.onmousedown = e => e.preventDefault();
          b.onclick = () => choose(i);
        });
        ta.setAttribute('aria-controls', id);
        highlight(0);
      } catch (error) { if (valid(n)) panel.textContent = error.message; }
    }, 120);
  }
  ta.addEventListener('input', suggest);
  ta.addEventListener('compositionend', suggest);
  ta.addEventListener('click', close);
  ta.addEventListener('keydown', e => {
    if (panel.hidden || e.isComposing || e.keyCode === 229 || e.shiftKey) return;
    if (e.key === 'Escape') close();
    else if (at && ['ArrowDown','ArrowUp','Enter','Tab'].includes(e.key)) {
      if (items.length && e.key.startsWith('Arrow')) highlight(active + (e.key === 'ArrowDown' ? 1 : -1));
      else if (items.length) choose(active);
      else if (e.key === 'Tab') { close(); return; }
      else if (e.key === 'Enter') close();
    } else { if (['ArrowLeft','ArrowRight','Home','End'].includes(e.key)) close(); return; }
    e.preventDefault(); e.stopImmediatePropagation();
  });
  panel.addEventListener('keydown', e => { if (e.key === 'Escape') { close(); ta.focus(); } });
  const outside = e => {
    if (!box.isConnected) doc.removeEventListener('pointerdown', outside);
    else if (!box.contains(e.target) && !e.target.closest?.('[role=dialog],dialog,[data-cc-modal]')) close();
  };
  doc.addEventListener('pointerdown', outside);
  ctx.signal?.addEventListener?.('abort', () => { close(); doc.removeEventListener('pointerdown', outside); }, { once: true });
  paint();
}
