/* ui/kit.js —— 组件库统一门面（R-UX-17 组件库纪律，2026-12-17 用户裁决）。
 * 「常见组件一律复用组件库，页面别自己写」：本模块是页面取用控件的**唯一入口**——
 * button 四变体 / chip / 卡 / 输入 / select / tabs / 空态 / 骨架 / 屏幕（modal）/ toast。
 * 底座：Bootstrap（src/library/theme.css 把 cc token 桥到 BS 变量）+ render/chips.js + modal.js。
 * 换肤纪律：一切视觉只走 styles/base.css 的 .cc-app token——改 token 一处，全站生效；
 * 页面零裸色值、零 inline style、零自造控件类（R-UX-17 验收判据）。 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { chip, chipGo, card, emptyBox, skeletonRows, screenHead, kindBadge, kv } from '../render/chips.js';
import { htmlModal, confirmModal, toast } from '../screens/modal.js';

/* ---------- button 四变体（style.md §3.1；Bootstrap 形态 + sm 尺寸） ----------
 * variant: primary（主操作，每屏至多一个）| secondary（次操作）| ghost（行内小操作）| chip（品牌帽）。 */
export function btn(label, { variant = 'secondary', type = 'button', sm = true, attrs = '', title = '', icon = '', route, menu = false, dropdown = false } = {}) {
  const cls = menu ? 'dropdown-item' + (variant === 'danger' ? ' kit-danger' : '') : 'btn ' + ({ primary: 'btn-primary', secondary: 'btn-secondary', ghost: 'btn-ghost', chip: 'btn-chip' }[variant] || 'btn-secondary') + (sm ? ' sm' : '') + (dropdown ? ' dropdown-toggle' : '');
  const start = route ? '<a href="#/' + esc(route) + '"' : '<button type="' + (type === 'submit' ? 'submit' : 'button') + '"';
  return start + ' class="' + cls + '"' + (title ? ' title="' + esc(title) + '"' : '') +
    (attrs ? ' ' + attrs : '') + '>' + (icon ? '<span aria-hidden="true">' + esc(icon) + '</span>' : '') +
    esc(tr(label)) + (route ? '</a>' : '</button>');
}

// Pass eligible actions in priority order. Infrequent and destructive
// commands stay in the dropdown even if a primary command is unavailable.
export function actionBar(id, actions) {
  const visible = [], more = [];
  let hasPrimary = false;
  for (const a of actions.filter(Boolean)) {
    if (a.heading) {
      more.push('<div class="dropdown-header">' + esc(tr(a.heading)) + '</div>');
      continue;
    }
    if (a.divider) {
      more.push('<div class="dropdown-divider"></div>');
      continue;
    }
    const menu = visible.length >= 3 || a.more || a.variant === 'danger';
    const variant = a.variant === 'primary' && hasPrimary ? 'secondary' : a.variant;
    if (!menu && variant === 'primary') hasPrimary = true;
    (menu ? more : visible).push(btn(a.label, { ...a, variant, menu }));
  }
  if (!visible.length && !more.length) return '';
  const popup = more.length ? '<div class="dropdown">' + btn('更多', {
    dropdown: true, attrs: 'data-kit-more aria-expanded="false" aria-controls="' + esc(id) + '"',
  }) + '<div class="dropdown-menu dropdown-menu-end" id="' + esc(id) + '" hidden>' + more.join('') + '</div></div>' : '';
  return '<div class="kit-actions">' + visible.join('') + popup + '</div>';
}

// Delegated once on the console host. Links keep native navigation and
// existing action handlers, including when toolbars are replaced by polling.
export function bindActionBars(root) {
  const expanded = () => root.querySelector('[data-kit-more][aria-expanded="true"]');
  const set = (button, open) => {
    const menu = button.nextElementSibling;
    button.setAttribute('aria-expanded', String(open));
    menu.hidden = !open;
    menu.classList.toggle('show', open);
    if (open) {
      menu.classList.remove('kit-align-start', 'kit-above');
      const rect = menu.getBoundingClientRect();
      const anchor = button.getBoundingClientRect();
      const height = button.ownerDocument.defaultView.innerHeight;
      if (rect.left < 8) menu.classList.add('kit-align-start');
      if (rect.bottom > height - 8 && anchor.top > height - anchor.bottom) menu.classList.add('kit-above');
    }
  };
  const dismiss = event => {
    const current = expanded();
    if (current && !current.parentElement.contains(event.target)) set(current, false);
  };
  root.addEventListener('focusin', dismiss);
  root.addEventListener('click', event => {
    dismiss(event);
    const button = event.target.closest('[data-kit-more]');
    if (button) set(button, button.getAttribute('aria-expanded') !== 'true');
    else if (event.target.closest('.kit-actions .dropdown-item')) {
      const current = expanded();
      if (current) {
        set(current, false);
        current.focus();
      }
    }
  }, true);
  root.addEventListener('keydown', event => {
    const button = event.target.closest('.kit-actions .dropdown')?.querySelector('[data-kit-more]');
    if (!button) return;
    const open = button.getAttribute('aria-expanded') === 'true';
    if (event.key === 'Escape' && open) {
      event.preventDefault();
      event.stopPropagation();
      set(button, false);
      button.focus();
    } else if (['ArrowDown','ArrowUp','Home','End'].includes(event.key)) {
      event.preventDefault();
      if (!open) set(button, true);
      const items = [...button.nextElementSibling.querySelectorAll('.dropdown-item:not(:disabled)')];
      const i = items.indexOf(event.target);
      const next = event.key === 'Home' ? 0 : event.key === 'End' ? items.length - 1 :
        event.key === 'ArrowUp' ? (i <= 0 ? items.length - 1 : i - 1) : (i + 1) % items.length;
      items[next]?.focus();
    }
  });
}

/** 链接版按钮（route=去 # 路径；data-go 全局委托接管）。 */
export function btnGo(label, route, opts = {}) {
  return btn(label, { ...opts, attrs: (opts.attrs || '') + ' data-go="' + esc(route) + '"' });
}

/* ---------- chip 族（转发 render/chips.js——页面不再直接 import chips 也可从 kit 取）。 */
export { chip, chipGo, card, emptyBox, skeletonRows, screenHead, kindBadge, kv };

/** 输入控件：input/textarea/select 三形。value 一律 esc。 */
export function input({ name = '', value = '', placeholder = '', type = 'text', mono = false, attrs = '' } = {}) {
  return '<input class="inp' + (mono ? ' mono' : '') + '" type="' + esc(type) + '"' +
    (name ? ' name="' + esc(name) + '"' : '') + ' value="' + esc(value) + '"' +
    (placeholder ? ' placeholder="' + esc(placeholder) + '"' : '') + (attrs ? ' ' + attrs : '') + '>';
}

export function textarea({ name = '', value = '', rows = 3, placeholder = '', mono = true, attrs = '' } = {}) {
  return '<textarea class="inp' + (mono ? ' mono' : '') + '" rows="' + Number(rows) + '"' +
    (name ? ' name="' + esc(name) + '"' : '') + (placeholder ? ' placeholder="' + esc(placeholder) + '"' : '') +
    (attrs ? ' ' + attrs : '') + ' spellcheck="false">' + esc(value) + '</textarea>';
}

/** select（options: [{value,label,selected}]）。 */
export function select({ name = '', options = [], attrs = '' } = {}) {
  return '<select class="inp"' + (name ? ' name="' + esc(name) + '"' : '') + (attrs ? ' ' + attrs : '') + '>' +
    options.map((o) => '<option value="' + esc(o.value) + '"' + (o.selected ? ' selected' : '') + '>' +
      esc(o.label != null ? o.label : o.value) + '</option>').join('') + '</select>';
}

/* ---------- tabs（形态与 chat-stage-tabs 同族；active 由调用方标）。 */
export function tabs(items, active = '') {
  return '<div class="kit-tabs">' + (items || []).map((it) =>
    '<button type="button" class="kit-tab' + (it.id === active ? ' on' : '') + '" data-kit-tab="' + esc(it.id) + '"' +
    (it.attrs ? ' ' + it.attrs : '') +
    (it.title ? ' title="' + esc(it.title) + '"' : '') + '>' + esc(it.label) + '</button>').join('') + '</div>';
}

/* ---------- 屏幕（modal）与确认：转发 modal.js——原生弹窗全站禁用（style.md §3.3）。 */
export { htmlModal as modal, confirmModal, toast };

export function suggestionButton(text) {
  return '<button type="button" class="kit-suggestion home-tool" data-home-sample="' +
    esc(text) + '">' + esc(tr(text)) + '</button>';
}

export function composerButton({ compact = false, can, running, mode, title } = {}) {
  if (compact) {
    return '<button type="button" class="kit-send-round" data-home-send aria-label="' +
      esc(tr('发送')) + '" title="' + esc(tr('发送')) + '"><span aria-hidden="true">↑</span></button>';
  }
  return '<button type="button" class="kit-send" data-cc-send data-ready="' + (can ? '1' : '0') + '" data-mode="' + esc(mode) + '"' +
    ((can && running) ? '' : ' disabled') +
    ' title="' + esc(title) + '">' +
    '<span class="chat-send-ico" aria-hidden="true">' + (running ? '■' : '↑') + '</span>' +
    /* #9 P1-7：停止语义出可见文字（旧版只在 title 里——icon-only 停止按钮语义弱）。 */
    '<span class="chat-send-word" data-cc-send-word' + (running ? '' : ' hidden') + '>' + esc(tr('停止')) + '</span>' +
    '<span class="chat-send-spin" data-cc-send-spin hidden></span></button>';
}
