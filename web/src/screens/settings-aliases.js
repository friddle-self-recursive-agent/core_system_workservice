import { actionBar, btn } from '../ui/kit.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { icon } from '../library/icons.js';
import { objRoute } from '../render/chips.js';
import { filterSearch } from '../render/list-filters.js';
import { dumpYaml, loadYaml } from '../render/md.js';
import { readSettingsObjects } from './settings-objects.js';

const t = key => esc(tr(key));
const refOf = row => 'Alias/' + row.scope + '/' + row.name;
const segment = value => !!value && !/[\s/\\?#\x00-\x1f]/.test(value) && value !== '.' && value !== '..';
const validTarget = ref => {
  const parts = ref.split('/');
  return parts.length === 3 && parts.every(segment) && !/^alias$/i.test(parts[0]);
};

function aliasRow(row) {
  const href = objRoute('Alias', row.scope, row.name);
  const target = validTarget(row.target) ? '<a class="mono" href="#/' + esc(objRoute(...row.target.split('/'))) +
    '">' + esc(row.target) + '</a>' : '<span class="faint">' + t('目标暂不可读') + '</span>';
  return '<li class="alias-row"><div><a href="#/' + esc(href) + '">' + esc(row.name) + '</a>' +
    '<small>' + esc(row.scope) + '</small></div>' + icon('next') + '<div>' + target +
    (row.memo ? '<small>' + esc(row.memo) + '</small>' : '') + '</div>' +
    (row.editable ? '<a href="#/' + esc(href) + '/edit">' + t('编辑') + '</a>' : '') + '</li>';
}

function createHtml() {
  const field = (label, control) => '<label class="settings-field">' + t(label) + control + '</label>';
  return '<form data-alias-form hidden><fieldset><legend>' + t('创建 Alias') + '</legend><div class="alias-fields">' +
    field('别名', '<input class="inp" name="alias" required autocomplete="off" placeholder="primary-model">') +
    field('作用域', '<input class="inp" name="scope" required autocomplete="off" value="global" list="alias-scopes"><datalist id="alias-scopes"></datalist>') +
    field('目标类型', '<select class="inp" name="kind" required></select>') +
    field('目标对象', '<select class="inp" name="target" required></select>') +
    field('备注（选填）', '<input class="inp" name="memo" autocomplete="off">') +
    '</div><p class="alias-preview mono" data-alias-preview hidden></p>' +
    '<div class="alias-actions"><span class="small" role="status" data-alias-notice></span>' +
    actionBar('alias-create', [
      {label:'取消', attrs:'data-alias-cancel'},
      {label:'校验并预览', type:'submit', variant:'primary',attrs:'data-alias-submit disabled'},
    ]) +
    '</div></fieldset></form>';
}

export async function mountAliases(host, ctx, writable) {
  const { api, signal } = ctx;
  const current = () => host.isConnected && !signal?.aborted;
  const find = s => host.querySelector(s);
  const list = async kind => {
    const result = await api.request('v1/objects/' + encodeURIComponent(kind) + '?scope=', { signal });
    if (!result?.ok || !Array.isArray(result.data?.objects)) throw new Error('list');
    return result.data.objects.map(row => ({ ...row, scope: row.scope || 'global' }));
  };
  host.innerHTML = '<div class="settings-tools"><h2>Alias <span data-alias-count></span></h2>' +
    filterSearch({ label: tr('搜索别名、目标或备注') }) +
    (writable ? btn('创建 Alias', {variant:'primary',attrs:'data-alias-add',icon:'+'}) : '<span class="small faint">' + t('只读') + '</span>') + '</div>' +
    (writable ? createHtml() : '') + '<p class="alias-status" role="status" data-alias-status></p>' +
    '<ul class="alias-list" data-alias-list></ul>';
  const search = find('[type=search]'), status = find('[data-alias-status]');
  search.value = new URLSearchParams(host.ownerDocument.defaultView.location.hash.split('?')[1]).get('q') || '';
  const add = find('[data-alias-add]');
  let rows = [];
  const paint = () => {
    const query = search.value.trim().toLowerCase();
    const shown = rows.filter(row => [refOf(row), row.target, row.memo].join(' ').toLowerCase().includes(query));
    find('[data-alias-count]').textContent = query ? shown.length + ' / ' + rows.length : rows.length;
    find('[data-alias-list]').innerHTML = shown.map(aliasRow).join('') ||
      '<li class="settings-empty">' + t(query ? '没有匹配的别名' : '暂无别名') + '</li>';
  };
  async function load(created) {
    status.textContent = tr('读取中…');
    search.disabled = true;
    if (add) add.disabled = true;
    try {
      const refs = await list('Alias');
      const results = await readSettingsObjects(refs, signal, async row => {
        const res = await api.object('Alias', row.scope, row.name, { signal, editor: true });
        const spec = res?.ok && loadYaml(res.data.content)?.spec;
        return { target: String(spec?.target || ''), memo: String(spec?.memo || ''), editable: writable && res?.data?.editable === true };
      });
      if (!current()) return;
      rows = refs.map((ref, i) => ({ ...ref, target: '', memo: '', ...results[i]?.value }));
      const found = created && rows.find(row => refOf(row) === refOf(created));
      status.textContent = !created ? '' : found?.target === created.target ? tr('已创建') + ' ' + refOf(created) : tr('创建已受理，尚未回读到匹配的目标');
      paint();
      search.disabled = false;
      if (add) add.disabled = false;
    } catch {
      if (!current()) return;
      status.innerHTML = t(created ? '创建已受理，尚未回读到匹配的目标' : '读取失败') +
        ' <button type="button" class="btn btn-secondary sm">' + t('重新读取') + '</button>';
      status.querySelector('button').onclick = () => void load(created);
    }
  }
  await load();
  if (!current()) return;
  search.oninput = paint;
  if (!writable) return;

  const form = find('[data-alias-form]'), fields = form.elements;
  const notice = find('[data-alias-notice]'), preview = find('[data-alias-preview]');
  const submit = find('[data-alias-submit]'), kinds = fields.namedItem('kind'), targets = fields.namedItem('target');
  let generation = 0, checked = '', busy = false;
  const values = () => ({
    name: fields.namedItem('alias').value.trim(), scope: fields.namedItem('scope').value.trim(),
    target: targets.value, memo: fields.namedItem('memo').value.trim(),
  });
  function resetCheck() {
    checked = '';
    preview.hidden = true;
    notice.textContent = '';
    submit.textContent = tr('校验并预览');
    const v = values();
    const duplicate = rows.some(row => refOf(row) === refOf(v));
    if (duplicate) notice.textContent = tr('同一作用域已有此别名');
    else if ((v.name && !segment(v.name)) || (v.scope && !segment(v.scope))) notice.textContent = tr('名称与作用域不能包含空格或路径分隔符');
    submit.disabled = !!notice.textContent || !v.name || !v.scope || !validTarget(v.target);
    host.toggleAttribute('data-settings-dirty', !!(v.name || v.memo || v.target || v.scope !== 'global'));
  }
  async function loadTargets() {
    const version = ++generation;
    targets.disabled = true;
    targets.innerHTML = '<option value="">' + t('读取中…') + '</option>';
    resetCheck();
    try {
      const kind = kinds.value;
      const choices = await list(kind);
      if (!current() || version !== generation) return;
      targets.innerHTML = '<option value="">' + t(choices.length ? '选择目标对象' : '暂无可选目标') + '</option>' +
        choices.map(row => '<option value="' + esc(kind + '/' + row.scope + '/' + row.name) + '">' +
          esc(row.scope + ' / ' + row.name) + '</option>').join('');
      targets.disabled = !choices.length;
    } catch {
      if (version === generation) targets.innerHTML = '<option value="">' + t('读取失败') + '</option>';
    }
  }
  add.onclick = async () => {
    add.hidden = true;
    form.reset();
    form.hidden = false;
    status.textContent = '';
    kinds.innerHTML = targets.innerHTML = '';
    resetCheck();
    const version = ++generation;
    fields.namedItem('alias').focus();
    const scopes = new Set(['global', ...rows.map(row => row.scope), ...(ctx.store?.objects?.() || []).map(row => row.scope).filter(Boolean)]);
    find('#alias-scopes').innerHTML = [...scopes].map(scope => '<option value="' + esc(scope) + '"></option>').join('');
    const reg = await api.kinds().catch(() => null);
    if (!current() || version !== generation) return;
    const names = (reg?.ok ? reg.data?.kinds || [] : []).map(k => k.name || k.kind)
      .filter(k => k && !/^alias$/i.test(k)).sort();
    if (!names.length) { notice.textContent = tr('目标类型暂不可读'); return; }
    kinds.innerHTML = names.map(k => '<option>' + esc(k) + '</option>').join('');
    if (names.includes('Provider')) kinds.value = 'Provider';
    await loadTargets();
  };
  function close() {
    generation++;
    form.hidden = true;
    add.hidden = false;
    host.removeAttribute('data-settings-dirty');
    add.focus();
  }
  find('[data-alias-cancel]').onclick = close;
  kinds.onchange = loadTargets;
  form.oninput = resetCheck;
  targets.onchange = resetCheck;
  form.onsubmit = async event => {
    event.preventDefault();
    const v = values();
    if (busy || submit.disabled || !validTarget(v.target) || v.target.split('/')[0] !== kinds.value) return;
    const spec = { target: v.target, ...(v.memo ? { memo: v.memo } : {}) };
    const metadata = { scope: v.scope, name: v.name };
    const content = dumpYaml({ apiVersion: 'core/v1', kind: 'Alias', metadata, spec });
    const dryRun = !checked || checked !== content;
    if (!content) return;
    busy = true;
    find('fieldset').disabled = true;
    try {
      const result = await api.apply({ kind: 'Alias', ...metadata, content, createOnly: true, resourceVersion: 0,
        dryRun, fieldManager: 'console:aliases', reasonRef: 'settings:aliases' });
      if (!current()) return;
      if (!result?.ok) {
        resetCheck();
        notice.textContent = tr(result?.status === 409 ? '同一作用域已有此别名' :
          [403,405].includes(result?.status) ? '无写入权限或未开启写入' : '提交失败，请检查别名和目标对象');
      } else if (dryRun) {
        checked = content;
        preview.textContent = refOf(v) + ' → ' + v.target;
        preview.hidden = false;
        notice.textContent = tr('校验通过');
        submit.textContent = tr('确认创建');
      } else {
        close();
        search.value = '';
        await load(v);
      }
    } catch { notice.textContent = tr('请求失败，请刷新列表核对'); }
    finally { busy = false; find('fieldset').disabled = false; }
  };
}
