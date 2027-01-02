import yaml from 'js-yaml';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { objRoute } from '../render/chips.js';
import { confirmModal } from './modal.js';
import { diffLines, renderDiff } from '../render/diff.js';
import { schemeButton, schemePreviewButton, showSettingsScheme } from './settings-scheme-view.js';

const t = (key) => esc(tr(key));
export function policyLink(ref, label = ref) {
  const parts = String(ref).split('/');
  const kind = parts.shift();
  const name = parts.pop();
  if (!parts.length || !name) return '<code>' + esc(ref) + '</code>';
  const route = kind === 'DesignDoc' ? 'designdoc/' + encodeURIComponent(parts.shift()) + '/' + encodeURIComponent([...parts, name].join('/'))
    : objRoute(kind, parts.join('/'), name);
  return '<a class="lk" href="#/' + esc(route) + '">' + esc(label) + '</a>';
}

const hints = {
  assemble: '读取规则、资料与可用记忆，保留来源。',
  draft: '按对话模式回答、生成草稿或委派任务。',
  reconcile: '设计文档提交成功后按策略更新元数据。',
  execute: '执行工作并校验规则要求的输入与产物。',
  record: '将结果与经验写入工作记录。',
};
export function policyStages(plan) {
  if (!plan?.stages) return '';
  return '<ol class="scheme-stages">' + ['s1', 's2', 's3'].map((id, i) => {
    const stage = plan.stages[id];
    return '<li><strong><span>0' + (i + 1) + '</span>' + t(stage.label) + '</strong><p>' +
      t(hints[stage.action] || stage.action) + '</p><small>' + esc(stage.outputs.join(' · ')) + '</small></li>';
  }).join('') + '</ol>';
}
export function effectiveHtml(e) {
  if (!e) return '';
  const m = e.memory;
  const refs = [...(e.plan?.refRules||[]),...(e.plan?.refDocs||[])];
  const dependencies = [e.plan?.sessionSchemeRef,...refs].filter(Boolean);
  const merged = dependencies.length?'<div class="scheme-memory"><b>'+t('生效的会话、规则与资料')+'</b><ul>'+dependencies.map(r=>'<li>'+policyLink(r)+'</li>').join('')+'</ul></div>':'';
  const ref = e.memoryRef;
  const quick = ref === 'MemoryScheme/global/default';
  return '<section class="scheme-overview"><header><h2>' + t('三段流程') + '</h2><code>' + esc(e.ref) + '</code></header>' +
    policyStages(e.plan) + merged + '<div class="scheme-memory"><b>' + t('记忆系统') + '</b> ' +
    (ref ? '<a class="lk" href="#/' + (quick ? 'system/memory' : esc(objRoute(ref.split('/')[0], ref.split('/').slice(1,-1).join('/'), ref.split('/').at(-1)))) +
    '">' + esc(ref) + '</a> · ' + t(e.versions[ref] ? '已保存' : '内置默认') : t('未导入')) +
    (ref && m.enabled ? '<p>' + esc((m.sources || []).join(' · ')) + ' · ' + t('记忆预算') + ' ' + esc(m.maxChars) + ' ' + t('字') +
      ' · ' + t('历史轮数') + ' ' + esc(m.historyTurns) + ' · ' + t('经验上限') + ' ' + esc(m.maxLessons) + '</p>' : ref ? ' · ' + t('已禁用') : '') +
    (e.plan.designApply ? '<p>' + t('设计文档 Apply') + ' · ' + t(e.plan.designApply === 'confirm' ? '最后一步弹窗确认' : '直接提交') + '</p>' : '') +
    Object.keys(e.versions).filter((r) => r.startsWith('RuleScheme/')).map((r) => '<a class="lk" href="#/agent-design?tab=rule&amp;ref='+encodeURIComponent(r)+'">'+esc(r)+'</a>').join(' ') +
    '</div></section>';
}

export async function savePolicy(ctx, doc, rv, before, content) {
  const input = { kind: doc.kind, name: doc.metadata.name, scope: doc.metadata.scope, content,
    resourceVersion: rv, fieldManager: 'console:agent-design', reasonRef: 'settings:' + doc.kind };
  const checked = await ctx.api.apply({ ...input, dryRun: true });
  if (!checked.ok) throw new Error(checked.data?.error || checked.error || tr('校验失败'));
  if (ctx.signal?.aborted || !await confirmModal({ title: tr('确认保存 Scheme'), confirmText: tr('保存'),
    body: '<p>' + esc([input.kind, input.scope, input.name].join('/')) + '</p>' + renderDiff(diffLines(before, content)) })) return false;
  if (ctx.signal?.aborted) return false;
  const saved = await ctx.api.apply(input);
  if (!saved.ok) throw new Error(saved.status === 409 ? tr('版本已变化，请刷新后再保存') : saved.data?.error || saved.error || tr('保存失败'));
  return true;
}
export async function mountMemorySettings(host, ctx, writable, saved = false, schemeName = 'default', overrideMode) {
  host.textContent = tr('读取中…');
  try {
    const [config, read] = await Promise.all([ctx.api.request('v1/session-policy'), ctx.api.object('MemoryScheme','global',schemeName,{ editor:true })]);
    if (!config.ok || (!read.ok && read.status !== 404)) throw new Error(tr('设置暂不可读'));
    if (!host.isConnected || ctx.signal?.aborted) return;
    const fallbackSpec = schemeName === 'graphiti' ? config.data.defaults.MemorySchemeGraphiti :
      schemeName === 'full' ? (config.data.defaults.MemorySchemeFull || config.data.defaults.MemoryScheme) : config.data.defaults.MemoryScheme;
    const doc = read.ok ? yaml.load(read.data.content) : { apiVersion:'core/v1',kind:'MemoryScheme',metadata:{scope:'global',name:schemeName},spec:fallbackSpec };
    const m = doc.spec;
    if (!m) throw new Error(tr('设置暂不可读'));
    const full = overrideMode !== undefined ? overrideMode : m.mode === 'full';
    const fields = [
      ['historyTurns', '历史对话轮数', 0, 50, '最多带入多少轮近期对话。0 表示不带入历史。'],
      ['maxChars', '记忆字数上限', 1, 50000, '每次交给模型的全部记忆最多包含多少字符。'],
      ['maxLessons', '跨任务经验条数', 0, 20, '每次最多读取多少条经验。0 表示不读取。'],
      ['ttlMinutes', '记忆有效期（分钟）', 1, 525600, '读取时跳过超过这个时间的记忆。'],
      ...(full ? [
        ['maxDocs', '相关资料条数（TopK）', 1, 50, '完全体：按相关性排序后最多带入多少条资料。'],
        ['minRelevance', '相关性门槛（0–100）', 0, 100, '完全体：低于该相关度的资料不进入装配。0 表示不过滤。'],
      ] : []),
    ];
    const sources = [['history', '近期对话'], ['CtxCache', '已缓存的相关资料'], ['session_writeback', '跨任务经验']];
    if (schemeName === 'graphiti' || m.sources?.includes('Graphiti')) sources.push(['Graphiti','时序知识图谱（Graphiti）']);
    const fullChecks = [['injectRules','随包装配规则锚'],['injectConcepts','随包装配概念锚'],['lessonsInChat','对话会话消费经验回读']];
    const canSave = writable && read.data?.editable !== false;
    const ref = 'MemoryScheme/global/' + schemeName;
    const check = (key,label,selected) => '<label><input type="checkbox" name="' + key + '"' + (selected ? ' checked' : '') + '> ' + t(label) + '</label>';
    host.innerHTML = '<section class="settings-quick-config memory-settings"><div class="settings-object-heading"><div><h2>' +
      t(schemeName === 'graphiti' ? '时序知识图谱（Graphiti）' : '默认记忆') + '</h2><code class="settings-ref small faint">' + esc(ref) + '</code></div>' + schemeButton() + '</div>' +
      '<p class="settings-help">' + t(read.ok ? '已保存的配置' : '正在使用内置默认值') + '</p>' +
      '<form data-memory-form><fieldset class="memory-fields"' + (canSave ? '' : ' disabled') + '>' +
      '<div class="memory-settings-group"><h3>' + t('方案') + '</h3><div class="scheme-switches">' +
      '<label>' + t('方案') + '<select class="inp" name="schemeName">' +
      ['default','full','graphiti'].map((n) => '<option value="' + n + '"' + (n === schemeName ? ' selected' : '') + '>' + t(n === 'graphiti' ? '时序知识图谱（Graphiti）' : n === 'default' ? '基础（default）' : '完全体（full）') + '</option>').join('') +
      '</select></label>' + check('fullMode','完全体模式',full) + '</div></div>' +
      '<div class="memory-settings-group"><h3>' + t('记忆开关') + '</h3><div class="scheme-switches">' +
      check('enabled','启用记忆',m.enabled) + check('writeback','允许保存工作经验',m.writeback) + '</div></div>' +
      (full ? '<div class="memory-settings-group"><h3>' + t('完全体装配') + '</h3><div class="scheme-switches">' +
      fullChecks.map(([key,label]) => check(key,label,m[key])).join('') + '</div></div>' : '') +
      '<div class="memory-settings-group"><h3>' + t('读取来源') + '</h3><div class="scheme-switches">' +
      sources.map(([key,label]) => check(key,label,m.sources?.includes(key))).join('') + '</div></div>' +
      '<div class="memory-settings-group"><h3>' + t('读取限制') + '</h3><div class="memory-grid">' +
      fields.map(([key,label,min,max,help]) => '<label>' + t(label) + '<input required class="inp" type="number" name="' +
        key + '" min="' + min + '" max="' + max + '" value="' + esc(m[key]) + '"><small>' + t(help) + '</small></label>').join('') +
      '</div></div></fieldset><div class="settings-actions"><span class="small faint" role="status">' + (saved ? t('Scheme 已保存') : '') +
      '</span>' + (canSave ? schemePreviewButton() + '<button class="btn btn-primary sm" type="submit" disabled>' + t('保存') + '</button>' : '') +
      '</div></form>' + '</section>';
    const projection = (values) => ({ enabled: values.enabled, writeback: values.writeback, sources: values.sources,
      ...(full ? { mode: 'full', injectRules: values.injectRules, injectConcepts: values.injectConcepts, lessonsInChat: values.lessonsInChat } : {}),
      ...Object.fromEntries(fields.map(([key]) => [key, values[key]])) });
    const sourceLabels = (values) => values?.map((key) => tr(sources.find(([id]) => id === key)?.[1] || key));
    const fieldRows = (next) => [
      { path: 'spec.enabled', label: '启用记忆', value: m.enabled, next: next?.enabled },
      { path: 'spec.writeback', label: '允许保存工作经验', value: m.writeback, next: next?.writeback },
      { path: 'spec.sources', label: '读取来源', value: sourceLabels(m.sources), next: sourceLabels(next?.sources) },
      ...fields.map(([key, label, , , help]) => ({ path: 'spec.' + key, label, help, value: m[key], next: next?.[key] })),
    ];
    host.querySelector('[data-settings-scheme]').addEventListener('click', () => void showSettingsScheme({
      ref, title: '记忆 Scheme', description: tr('引用这个 Scheme 的会话和工作节点共享这些规则。'),
      fields: fieldRows(), document: { spec: projection(m) },
      route: read.ok ? objRoute('MemoryScheme', 'global', schemeName) + '?from=system%2Fmemory' : '',
    }));
    const form = host.querySelector('form');
    const button = form.querySelector('button[type="submit"]');
    if (!button) return;
    const preview = form.querySelector('[data-settings-preview]');
    const fieldset = form.querySelector('fieldset');
    let saving = false;
    const readForm = () => ({ ...m, enabled: form.elements.enabled.checked, writeback: form.elements.writeback.checked,
      mode: form.elements.fullMode.checked ? 'full' : '',
      injectRules: full ? form.elements.injectRules.checked : m.injectRules,
      injectConcepts: full ? form.elements.injectConcepts.checked : m.injectConcepts,
      lessonsInChat: full ? form.elements.lessonsInChat.checked : m.lessonsInChat,
      sources: sources.filter(([key]) => form.elements[key].checked).map(([key]) => key),
      ...Object.fromEntries(fields.map(([key]) => [key, form.elements[key].valueAsNumber])) });
    const update = () => {
      const changed = JSON.stringify(projection(m)) !== JSON.stringify(projection(readForm()));
      const invalid = form.elements.Graphiti?.checked && (!form.elements.fullMode.checked || !form.elements.CtxCache.checked);
      if (form.elements.Graphiti) form.elements.Graphiti.setCustomValidity(invalid ? tr('Graphiti 需要启用完全体模式和已缓存的相关资料。') : '');
      preview.disabled = button.disabled = saving || !changed;
      fieldset.disabled = saving;
    };
    form.oninput = update;
    update();
    form.elements.schemeName.onchange = () => void mountMemorySettings(host, ctx, writable, false, form.elements.schemeName.value);
    form.elements.fullMode.onchange = () => void mountMemorySettings(host, ctx, writable, false, schemeName, form.elements.fullMode.checked);
    preview.onclick = () => {
      if (preview.disabled || !form.reportValidity()) return;
      const next = readForm();
      void showSettingsScheme({ ref, compare: true, fields: fieldRows(next), document: { spec: projection(next) } });
    };
    form.onsubmit = async (event) => {
      event.preventDefault();
      if (button.disabled || !form.reportValidity()) return;
      const next = readForm();
      saving = true;
      update();
      try {
        if (await savePolicy(ctx,doc,read.data?.resourceVersion || 0,read.data?.content || yaml.dump(doc),yaml.dump({...doc,spec:next}))) {
          await mountMemorySettings(host,ctx,writable,true,schemeName);
        }
      } catch (error) {form.querySelector('[role=status]').textContent=error.message;}
      finally { saving = false; update(); }
    };
  } catch(error) {host.textContent=error.message;}
}
