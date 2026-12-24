import yaml from 'js-yaml';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listStateOf, listRoute } from '../core/paged-list.js';
import { diffLines, renderDiff } from '../render/diff.js';
import { workspaceHeading } from './workspace-heading.js';
import { confirmModal } from './modal.js';
import { designDocRoute } from './design-navigation.js';
import { request, endpoint, builtinRef, ruleText, changesOf, pickFact, saveProject, reviewAlignment, applyAlignment } from './doc-alignment-actions.js';

const t = key => esc(tr(key));
const link = (url, label) => `<a class="btn btn-chip sm" href="#/${esc(url)}">${t(label)}</a>`;
const button = (action, label, primary = false) => `<button type="button" class="btn sm ${primary ? 'btn-primary' : 'btn-secondary'}" data-align="${action}">${t(label)}</button>`;
const yamlText = spec => yaml.dump(spec, {lineWidth:-1, noRefs:true});
const option = key => `<option value="${esc(key)}">${esc(key)}</option>`;
const ruleLabel = r => t(ruleText[r] || r);

function settings(plan) {
  const {spec, ref, revision} = plan.policy;
  const {types, rules} = spec.docValidate;
  const check = (attr, value, label, checked) => `<label><input type="checkbox" ${attr} value="${esc(value)}" ${checked ? 'checked' : ''}> ${label}</label>`;
  return `<details class="workspace-surface da-settings"><summary>${t('文档需求与规则')}
    <span class="chip mute tiny">${ref === builtinRef ? t('继承内置规则') : t('项目自定义')} · v${revision}</span></summary>
    <p><code>${esc(ref)}</code> · ${t('修改只对当前系统生效。取消必需项会保留原有文件。')}</p>
    <fieldset data-quick>
      ${check('data-enabled', 'enabled', t('启用文档规则'), spec.enabled !== false)}
      <h3>${t('必需文档')}</h3><div class="da-checks">${types.map(row =>
        check('data-type', row.type, esc(row.title) + ' <small>' + esc(row.file) + '</small>', row.required)).join('')}</div>
      <h3>${t('校验与修复')}</h3><div class="da-checks">${plan.rules.map(rule =>
        check('data-rule', rule, ruleLabel(rule), rules?.includes(rule))).join('')}</div>
    </fieldset>
    <details data-advanced><summary>${t('编辑类型、职责、标签和关联（YAML）')}</summary>
      <textarea class="inp mono" rows="16" aria-label="docValidate" spellcheck="false">${esc(yamlText(spec.docValidate))}</textarea>
    </details>
    <div class="da-line">${button('save','保存项目规则',true)}${ref !== builtinRef ? button('inherit','恢复继承') : ''}
      <span role="status" data-save-note></span></div>
  </details>`;
}

function fileDiff(d) {
  return renderDiff(diffLines(d.content, d.next), Infinity, Infinity);
}

export function resultHTML(plan) {
  if (plan.policy.spec.enabled === false) return `<p>${t('文档规则已停用')}</p>`;
  if (!plan.repo) return `<p>${t('请选择已注册的设计仓后检查文档')}</p>`;
  const {documents, findings} = plan;
  const changes = changesOf(plan);
  const additions = changes.filter(d => !d.baseSha).length;
  const drafts = documents.filter(d => d.draft);
  const factOptions = (f,i) => {
    if (!plan.writable || drafts.length || plan.sessionId || !f.choices) return '';
    return f.choices.map(({value},j) => f.choices.findIndex(c => c.value===value) !== j ? '' :
      `<button type="button" class="btn btn-chip sm" data-fact="${i}" data-pick="${j}">${t('采用')} ${esc(value)}</button>`).join('');
  };
  const requirements = new Map(plan.policy.spec.docValidate.types.map(row => [row.type,row]));
  const rows = documents.map((d,i) => {
    const row = requirements.get(d.type);
    const changed = !d.blocked && d.content !== d.next;
    const title = row?.title || d.path.split('/').at(-1);
    const status = d.draft ? '有草稿' : d.blocked ? '待核对' : !d.baseSha ? '新增' : changed ? '更新' : '无变更';
    const route = designDocRoute({repo:plan.repo,path:d.path});
    return `<article><div class="da-line"><span class="chip tiny ${d.draft || d.blocked ? 'warn' : changed ? 'acc' : 'mute'}">${t(status)}</span>
      <b>${esc(title)}</b><code>${esc(d.path.split('/docs/').at(-1))}</code>
      <span class="da-end">${d.baseSha ? link(route,'原文') : ''}${d.draft || d.blocked ? link(route+'/edit','编辑') : ''}</span></div>
      ${changed ? `<details data-diff="${i}"><summary>${t('查看差异')} · ${[...(d.fixes || []).map(ruleLabel), ...(d.ai ? [t('AI 建议')] : [])].join(' / ')}</summary><div></div></details>` : ''}
    </article>`;
  }).join('');
  return `<section class="workspace-surface da-results">
    <div class="da-line"><h2>${t('修复预览')}</h2><span>${t('新增')} ${additions}　${t('更新')} ${changes.length-additions}　${t('待核对')} ${findings.length}</span>
      <span class="da-end">${button('refresh','重新检查')}</span></div>
    <p class="small faint">${t('规则检查覆盖文档结构、标签和同名字段。AI 复核会将这些文档的预览发送给当前模型，检查语义冲突并补充业务细节。')}</p>
    ${findings.length ? `<ul class="da-findings">${findings.map((f,i) =>
      `<li><b>${esc(f.path.split('/docs/').at(-1))}</b> · ${esc(f.message)}${factOptions(f,i)}</li>`).join('')}</ul>` : ''}
    ${drafts.length ? `<p role="alert">${t('请先在编辑器中处理已有草稿，再重新检查。')}</p>` : ''}
    ${!plan.writable ? `<p>${t('当前设计仓只读')}</p>` : ''}
    ${plan.review ? `<p class="da-review">${esc(plan.review)}</p>` : ''}
    ${rows || `<p>${t('暂无文档')}</p>`}
    <div class="da-line da-actions">
      ${plan.writable && !drafts.length && documents.some(d=>!d.blocked) && plan.policy.spec.docValidate.rules?.length ? button('ai','AI 复核与补全') : ''}
      ${plan.writable && !drafts.length && changes.length ? button('apply','确认修复',true) : ''}
      <span role="status" data-action-note></span>
    </div></section>`;
}

export async function render(el,ctx) {
  const initial = listStateOf();
  const tools = link(listRoute('designdoc',{system:initial.system}),'设计文档') +
    link('designdoc/cored-builtin/concepts%2Fsystem-doc-scheme.md','规则说明') +
    link(listRoute('builtins',{ref:builtinRef}),'内置规则方案');
  el.innerHTML = `<div class="view-inner workspace-page da-page">${workspaceHeading(tr('文档对齐修复'),tools)}
    <div data-source></div><p role="status" data-note>${t('读取中…')}</p><div data-panel></div></div>`;
  const root = el.querySelector('.da-page');
  const get = sel => root.querySelector(sel);
  const live = () => root.isConnected && !ctx.signal?.aborted;
  const panel = get('[data-panel]'), note = get('[data-note]');
  const action = key => get('[data-align="' + key + '"]');
  const mark = (node,text,error=false) => {
    node.textContent = text;
    node.classList.toggle('da-error',error);
  };
  let busy = false;
  async function run(node, task) {
    if (busy) return;
    busy = true;
    const controls = [...root.querySelectorAll('button:enabled,input:enabled,textarea:enabled,select:enabled')];
    controls.forEach(c => { c.disabled=true; });
    try { await task(); }
    catch (error) { if (live()) mark(node.isConnected ? node : note,error.message,true); }
    finally { busy=false; controls.forEach(c => { c.disabled=false; }); }
  }
  function bindResults(plan) {
    const results = get('[data-results]');
    results.innerHTML = resultHTML(plan);
    for (const details of results.querySelectorAll('[data-diff]')) {
      details.ontoggle = () => {
        const target = details.querySelector('div');
        if (details.open && !target.childNodes.length) target.innerHTML = fileDiff(plan.documents[Number(details.dataset.diff)]);
      };
    }
    const status = get('[data-action-note]');
    for (const btn of results.querySelectorAll('[data-fact]')) {
      btn.onclick = () => {
        try { bindResults(pickFact(plan,Number(btn.dataset.fact),Number(btn.dataset.pick))); }
        catch (error) { mark(status,error.message,true); }
      };
    }
    if (action('refresh')) action('refresh').onclick = () => run(note, () => load(plan.system,plan.repo));
    if (action('ai')) action('ai').onclick = () => run(status,async () => {
      mark(status,tr('正在复核文档，原文保持不变…'));
      const reviewed = await reviewAlignment(ctx, plan);
      if (live()) bindResults(reviewed);
    });
    if (action('apply')) action('apply').onclick = () => run(status, async () => {
      const changes = changesOf(plan);
      const body = `<p>${esc(plan.system)} · ${esc(plan.repo)} · ${changes.length} ${t('份文档')}</p><p>${t('全部文件预检通过后逐份保存。遇到冲突会停止，已保存的版本保留。')}</p>` +
        changes.map(d => `<details open><summary>${esc(d.path)}</summary>${fileDiff(d)}</details>`).join('');
      if (!await confirmModal({title:tr('确认修复'),confirmText:tr('保存全部修改'),body}) || !live()) return;
      let saved = 0;
      mark(status,tr('正在预检全部文件…'));
      try {
        await applyAlignment(ctx,plan,() => mark(status,tr('已保存 ') + (++saved) + ' / ' + changes.length));
      } catch(error) {
        throw new Error(tr('已保存 ') + saved + ' / ' + changes.length + ' · ' + error.message);
      }
      if (live()) await load(plan.system,plan.repo,tr('已保存 ') + saved + tr(' 份，已重新检查'));
    });
  }
  function bindSettings(plan) {
    const area = get('textarea'), quick = get('[data-quick]'), advanced = get('[data-advanced]');
    const status = get('[data-save-note]');
    const spec = structuredClone(plan.policy.spec);
    const update = () => {
      mark(status,tr('有未保存的规则修改'));
      get('[data-results]').hidden = true;
    };
    quick.onchange = () => {
      spec.enabled = get('[data-enabled]').checked;
      spec.docValidate.rules = [...quick.querySelectorAll('[data-rule]:checked')].map(c=>c.value);
      quick.querySelectorAll('[data-type]').forEach((c,i) => { spec.docValidate.types[i].required = c.checked; });
      area.value = yamlText(spec.docValidate);
      update();
    };
    area.oninput = () => {
      quick.disabled = true;
      update();
      mark(status,tr('将以 YAML 为准，保存后更新上方选项'));
    };
    const save = inherit => run(status,async () => {
      const next = inherit ? null : {...spec,docValidate:yaml.load(area.value)};
      if (!inherit && !next.docValidate?.types?.length) throw new Error(tr('请声明文档类型'));
      if (await saveProject(ctx,plan,next,inherit) && live()) await load(plan.system,plan.repo,tr('项目规则已保存'));
    });
    action('save').onclick = () => save(false);
    if (action('inherit')) action('inherit').onclick = () => save(true);
    if (!plan.repo || spec.enabled===false) advanced.parentNode.open=true;
  }
  async function load(system,repo,receipt='') {
    panel.replaceChildren();
    mark(note,tr('正在检查文档…'));
    const plan = await request(ctx,listRoute(endpoint,{system,repo}));
    if (!live()) return;
    mark(note,receipt);
    panel.innerHTML = settings(plan) + '<div data-results></div>';
    bindSettings(plan);
    bindResults(plan);
  }
  try {
    const {repos, systems} = await request(ctx,endpoint);
    if (!live()) return;
    const names = Object.keys(systems).sort();
    get('[data-source]').innerHTML = `<form class="da-line workspace-surface">
      <label>${t('系统')}<input class="inp" required list="da-systems" name="system" placeholder="${t('选择或输入系统名')}"></label>
      <datalist id="da-systems">${names.map(option).join('')}</datalist>
      <label>${t('设计仓')}<select class="inp" name="repo"><option value="">${t('仅配置规则')}</option>${repos.map(option).join('')}</select></label>
      <button class="btn btn-primary sm" type="submit">${t('检查文档')}</button></form>`;
    const form = get('form'), system = get('[name=system]'), repo = get('[name=repo]');
    system.value = initial.system || (names.length===1 ? names[0] : '');
    function chooseRepo() {
      const known = systems[system.value];
      repo.value = known?.length === 1 ? known[0] : repos.length === 1 ? repos[0] : '';
    }
    chooseRepo();
    if (repos.includes(initial.repo)) repo.value = initial.repo;
    system.oninput = () => { panel.replaceChildren(); chooseRepo(); mark(note,''); };
    repo.onchange = () => { panel.replaceChildren(); mark(note,''); };
    form.onsubmit = event => {
      event.preventDefault();
      run(note, () => load(system.value.trim(), repo.value));
    };
    if (system.value) await run(note, () => load(system.value,repo.value));
    else mark(note,tr('选择系统后可检查当前文档，也可为还没有文档的系统配置规则。'));
  } catch(error) { if (live()) mark(note,error.message,true); }
}
