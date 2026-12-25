/* Legacy document links share the object detail screen and its editor. */
import { emptyBox, screenHead } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';
import { renderEditor } from './objects.js';

function resolveRef(ctx) {
  const { kind, scope = 'global', name } = ctx.params || {};
  if (kind && name) return { kind, scope, name };
  if (!name) return null;
  const candidates = ctx.store.objects().filter((object) => object.name === name);
  return candidates.length === 1 ? candidates[0] : null;
}

export function render(el, ctx) {
  const ref = resolveRef(ctx);
  if (!ref) {
    el.innerHTML = '<div class="view-inner workspace-page">' + screenHead(tr('对象详情')) +
      emptyBox(tr('无法定位对象'), tr('请从对象清单选择要查看的对象。'),
        '<a class="btn btn-secondary sm" href="#/objlist">' + tr('对象清单') + '</a>') + '</div>';
    return;
  }
  return renderEditor(el, { ...ctx, legacyObjectRoute: true }, ref);
}
