import yaml from 'js-yaml';
import { documentRefs, referenceGroupHtml } from './design-relations.js';
import { bindReferencePreviews } from './reference-preview.js';
import { documentMetadataHtml } from '../render/document-metadata.js';
import { frontMetaOf } from '../render/meta-header.js';
import { mountSchemeText } from './scheme-text.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { listRoute, listStateOf } from '../core/paged-list.js';
import { screenHead, objRoute } from '../render/chips.js';
import { diffLines, renderDiff } from '../render/diff.js';
import { confirmModal } from './modal.js';

const text = key => esc(tr(key));
const route = ref => '#/' + listRoute('builtins', { ref });
const groups = ['Chat', 'Workflow', '系统方案', '文档', '规则方案', '执行节点'];
const modeNames = { talk: '问答', direct: '直接交互', task: '提交任务', 'doc-edit': '改文档', debug: '记忆调试', install: '安装引导' };
function itemName(ref) {
  const key = ref.replace(/^DesignDoc\/cored-builtin\/|^Workflow\/global\/|^ChatMode\/global\/chat-mode-/, '').replace('/global/',' / ');
  return ref.startsWith('ChatMode/') && modeNames[key] ? tr(modeNames[key]) + ' · ' + key : key;
}
const group = ref => ref.startsWith('DesignDoc/') ? 3 : ref.startsWith('Workflow/') ? 1 :
  ref.startsWith('NodeExecuteOps/') ? 5 : ref.startsWith('RuleScheme/') ? 4 : /^(ChatMode|SessionScheme|ChatModeScheme|AgentWorkScheme|MemoryMode|ChatScheme|MemoryScheme|WorkScheme)\//.test(ref) ? 0 : 2;
const btn = (action, label, primary = false) => '<button type="button" class="btn sm ' +
  (primary ? 'btn-primary' : 'btn-secondary') + '" data-version-action="' + action + '">' + text(label) + '</button>';
const link = (href,label) => '<a class="btn btn-secondary sm" href="' + esc(href) + '">' + text(label) + '</a>';
const read = result => {
  if (!result?.ok) throw new Error(result?.data?.error || result?.error || tr('读取失败'));
  return result.data;
};
const yamlWithoutRev = raw => {
  const doc = yaml.load(raw);
  if (doc?.metadata) delete doc.metadata.resourceVersion;
  return yaml.dump(doc, { sortKeys: true, lineWidth: -1 });
};
export function versionPayload(ref, current, content) {
  const [kind, scope, ...tail] = ref.split('/');
  const name = tail.join('/');
  const common = { fieldManager: 'console:builtin', reasonRef: ref, content };
  if (kind === 'DesignDoc') return { ...common, repo: scope, path: name, baseSha: current.sha };
  const doc = yaml.load(content);
  if (doc?.kind !== kind || doc?.metadata?.name !== name || (doc.metadata.scope || 'builtin') !== scope)
    throw new Error(tr('不能更改内置项的类型、名称或作用域'));
  return { ...common, kind, scope, name, resourceVersion: current.resourceVersion, designAck: true };
}

function relatedLinks(ref, spec, keys) {
  const [kind, scope, ...tail] = ref.split('/');
  const name = tail.join('/');
  const targets = new Set([...(Array.isArray(spec?.imports) ? spec.imports : []),
    ...(Array.isArray(spec?.workflows) ? spec.workflows : [])]);
  for (const key of [spec?.sessionSchemeRef, spec?.memoryModeRef]) if (key) targets.add(key);
  if (kind === 'ChatScheme' || kind === 'ChatModeScheme') {
    for (const mode of spec?.modes || []) targets.add('ChatMode/global/chat-mode-' + mode);
  }
  if (kind === 'Workflow') for (const n of spec?.phases || []) {
    if (n.nodeExecute?.startsWith('NodeExecuteOps/')) targets.add(n.nodeExecute);
  }
  if (kind === 'ChatMode') targets.add('ChatModeScheme/global/default');
  if (kind.endsWith('Scheme')) targets.add('DesignDoc/cored-builtin/concepts/' + kind.toLowerCase() + '.md');
  if (kind === 'DesignDoc' && name.startsWith('chat-modes/')) targets.add('ChatMode/global/chat-mode-' + name.slice(11,-3));
  if (kind === 'DesignDoc' && name.startsWith('workflows/')) targets.add('Workflow/global/' + name.slice(10,-10));
  const url = kind === 'DesignDoc' ? 'designdoc/' + scope + '/' + encodeURIComponent(name)
    : kind === 'Workflow' ? 'workflow-design/' + scope + '/' + encodeURIComponent(name) : objRoute(kind,scope,name);
  const align = spec?.docValidate ? link('#/document-alignment', '文档对齐修复') : '';
  return align + link('#/' + url,kind === 'DesignDoc' ? '阅读文档' : '查看详情') + [...targets].filter(key => keys.includes(key))
    .map(key => link(route(key),key.startsWith('ChatMode/') ? itemName(key) : key.split('/').at(-1))).join('');
}

export async function render(el, ctx) {
  const selected = listStateOf().ref;
  el.innerHTML = '<div class="view-inner workspace-page builtin-page">' + screenHead(tr('内置方案与版本'),
    tr('初始化时补齐缺失项。修改和还原都会保留历史版本。'), link('#/agent-design','Agent 设计') + link('#/workflow-design','Workflow 管理')) +
    '<div data-builtin-body role="region">' + text('读取中…') + '</div></div>';
  const host = el.querySelector('[data-builtin-body]');
  const api = ctx.api;
  const active = () => host.isConnected && !ctx.signal?.aborted;
  try {
    const keys = read(await api.request('v1/builtins')).items.map(item => item.ref);
    if (!active()) return;
    const ref = selected || (keys.includes('ChatModeScheme/global/default') ? 'ChatModeScheme/global/default' : keys[0]);
    if (!keys.includes(ref)) throw new Error(tr('没有找到这个内置项'));
    const [kind, scope, ...tail] = ref.split('/');
    const name = tail.join('/');
    const doc = kind === 'DesignDoc';
    const versions = listRoute('v1/builtins', { ref });
    host.innerHTML = '<div class="builtin-layout"><aside class="workspace-surface builtin-index"><input class="inp" type="search" placeholder="' +
      text('搜索方案和文档') + '" aria-label="' + text('搜索方案和文档') + '">' +
      groups.map((label,i) => {
        const entries = keys.filter(key => group(key) === i);
        return '<details' + (group(ref) === i ? ' open' : '') + '><summary>' + text(label) + ' · ' + entries.length + '</summary>' +
          entries.map(key => '<a href="' + esc(route(key)) + '" data-ref="' + esc(key) + '"' + (ref === key ? ' aria-current="page"' : '') + '>' +
          esc(itemName(key)) + '</a>').join('') + '</details>';
      }).join('') + '</aside><section class="workspace-surface builtin-panel" aria-live="polite">' + text('读取中…') + '</section></div>';
    host.querySelector('input').oninput = event => {
      const q = event.target.value.trim().toLowerCase();
      for (const list of host.querySelectorAll('aside details')) {
        for (const a of list.querySelectorAll('a')) a.hidden = !(a.dataset.ref + ' ' + a.textContent).toLowerCase().includes(q);
        list.hidden = !list.querySelector('a:not([hidden])');
        list.open = !!q || !!list.querySelector('[aria-current]');
      }
    };
    const box = host.querySelector('.builtin-panel');
    const [info, current, records] = await Promise.all([
      api.request(versions).then(read),
      (doc ? api.designDoc(scope,name) : api.object(kind,scope,name,{editor:true})).then(read),
      doc ? null : api.docHistory(kind,scope,name).then(read),
    ]);
    if (!active()) return;
    const history = (records || info).history;
    const live = current.content;
    const initial = info.initial.content;
    const spec = doc ? null : yaml.load(live)?.spec;
    const enabledKey = kind === 'ChatMode' ? 'enable' : group(ref) < 2 || kind === 'RuleScheme' ? 'enabled' : '';
    const enabled = enabledKey && spec?.[enabledKey] !== false;
    const changed = doc ? initial !== live : yamlWithoutRev(initial) !== yamlWithoutRev(live);
    const writable = doc ? !current.readOnly : !!current.editable;
    const rev = doc ? history.find(row => row.sha === current.sha)?.rev : current.resourceVersion;
    let cycle = '';
    if (ref === 'Workflow/global/workflow-design-loop') {
      const repairRef = 'Workflow/global/workflow-bug-autofix';
      const [response, repair] = await Promise.all([
        api.request('v1/system/lifecycle/design-loop',{signal:ctx.signal}),
        keys.includes(repairRef) ? api.object('Workflow','global','workflow-bug-autofix',{editor:true}).catch(()=>null) : null,
      ]);
      if (!active()) return;
      const info = response?.data;
      const timer = spec?.triggers?.timer;
      const note = info?.ready ? tr('执行节点已就绪')+' · '+(timer?.interval || timer?.cron || tr('定时检查'))+' · '+tr('返工上限')+' '+info.maxRepairs :
        info?.reason || tr('无法确认执行节点状态');
      let repairState = '开关状态未知';
      if (repair?.ok) {
        try {
          const flag = yaml.load(repair.data.content)?.spec?.enabled;
          if (typeof flag === 'boolean') repairState = flag ? '已启用' : '已停用';
        } catch { /* Companion state is optional. Keep the primary workflow usable. */ }
      }
      cycle = '<div class="builtin-line cg-cycle"><span>'+esc(note)+'</span>' +
        link('#/concepts?designLoop=1','选择系统和验收项')+'</div>' +
        '<div class="builtin-line small">' + (keys.includes(repairRef)
          ? link(route(repairRef),'工作流故障自修复') + text(repairState) + ' · ' + text('失败和超时需单独配置事件路由、控制连接器和诊断 Agent。')
          : text('内置列表中未找到工作流故障自修复。')) + '</div>';
    }
    const state = changed ? '已修改' : '与初始版本一致';
    box.innerHTML = '<div class="builtin-line"><h2>' + esc(spec?.title || name) + '</h2>' +
      '<span class="chip tiny mute">v' + esc(String(rev ?? '—')) + ' · ' + text(state) + '</span>' +
      (enabledKey ? '<span class="chip tiny ' + (enabled ? 'ok' : 'mute') + '">' + text(enabled ? '已启用' : '已停用') + '</span>' : '') +
      '</div><div class="small faint">' + esc(ref) + '</div><div class="builtin-line" data-related-links></div>' +
      '<div data-builtin-refs></div>' + cycle + '<div class="builtin-line builtin-controls"><select class="inp" aria-label="' + text('查看版本') + '">' +
      '<option value="current">' + text('当前生效') + ' · v' + esc(String(rev ?? '—')) + '</option><option value="initial">' + text('初始版本（永久保留）') + '</option>' +
      history.filter(row => row.rev !== rev && row.rev !== info.initial.rev).map(row => '<option value="' + row.rev + '">v' + row.rev + ' · ' +
        esc(new Date(row.at).toLocaleString()) + ' · ' + esc(row.fieldManager) + '</option>').join('') + '</select>' +
      (writable ? btn('edit','编辑',true) + (enabledKey ? btn('toggle', enabled ? '停用' : '启用') : '') +
      btn('restore','还原初始版本') : '<span>' + text('只读') + '</span>') +
      btn('compare','对比差异') +
      ((doc || kind.endsWith('Scheme') || kind==='Workflow') ? '<a class="lk" data-fork>Fork</a>' : '') +
      '</div><div class="builtin-line" data-edit-controls hidden>' + btn('save','预检并保存',true) + btn('cancel','取消') + '</div>' +
      '<p class="small" role="status"></p><div data-version-body></div>';
    const pick = box.querySelector('select');
    const body = box.querySelector('[data-version-body]');
    const status = box.querySelector('[role=status]');
    const controls = box.querySelector('.builtin-controls');
    const editControls = box.querySelector('[data-edit-controls]');
    const action = name => box.querySelector('[data-version-action="' + name + '"]');
    let chosen = live;
    let busy = false;
    const restoreContent = () => pick.value === 'current' ? initial : chosen;
    function restoreState() {
      const button = action('restore');
      button.textContent = tr(['current','initial'].includes(pick.value) ? '还原初始版本' : '恢复所选版本');
      button.disabled = doc ? restoreContent() === live : yamlWithoutRev(restoreContent()) === yamlWithoutRev(live);
    }
    function draw() {
      const fork = box.querySelector('[data-fork]');
      if (fork) fork.href = '#/' + listRoute('fork', {ref, version:pick.value});
      const selectedSpec = doc ? null : yaml.load(chosen)?.spec;
      box.querySelector('[data-related-links]').innerHTML = relatedLinks(ref, selectedSpec, keys);
      const refsHost = box.querySelector('[data-builtin-refs]');
      const repo = doc ? scope : 'cored-builtin';
      const data = pick.value === 'current' ? current : { documentRefFields: current.documentRefFields };
      const model = documentRefs(chosen, data, { object: !doc, repo });
      refsHost.innerHTML = referenceGroupHtml(model, repo, null, true) +
        documentMetadataHtml(frontMetaOf(chosen, kind, scope, name), {
          design: doc, sidecar: data.meta, tagRelevanceDefault: current.tagRelevanceDefault,
        });
      void bindReferencePreviews(refsHost, ctx);
      body.innerHTML = '<pre tabindex="0">' + esc(chosen) + '</pre>';
      action('compare').textContent = tr('对比差异');
      if (writable) {
        action('edit').textContent = tr(pick.value === 'current' ? '编辑' : '以此版本编辑');
        restoreState();
      }
    }
    async function save(content,title) {
      if (!content.trim()) throw new Error(tr('内容不能为空'));
      const input = versionPayload(ref,current,content);
      const apply = data => doc ? api.request('v1/design-docs/apply',{method:'POST',body:data}) : api.apply(data);
      read(await apply({...input,dryRun:true}));
      if (!active() || !await confirmModal({ title:tr(title),confirmText:tr('确认提交'),body:'<p>' + esc(ref) +
        '</p><p>' + text('提交后将作为当前版本，之前的版本仍可查看。') + '</p>' + renderDiff(diffLines(live,content)) })) return;
      if (!active()) return;
      const result = read(await apply(doc ? {...input,designConfirmed:true} : input));
      if (!active()) return;
      await render(el,ctx);
      const notice = el.querySelector('.builtin-panel [role=status]');
      if (notice) notice.textContent = tr(result.action === 'noop' ? '内容没有变化' : '已保存，已读取最新版本');
    }
    async function run(fn) {
      if (busy) return;
      busy = true;
      status.textContent = '';
      box.querySelectorAll('button,select,textarea').forEach(node => { node.disabled = true; });
      try { await fn(); } catch (err) { status.textContent = err.message; }
      finally {
        busy = false;
        box.querySelectorAll('button,select,textarea').forEach(node => { node.disabled = false; });
        if (writable) restoreState();
      }
    }
    pick.onchange = () => run(async () => {
      const fork = box.querySelector('[data-fork]');
      fork?.removeAttribute('href');
      try {
        chosen = pick.value === 'current' ? live : pick.value === 'initial' ? initial :
          read(await (doc ? api.request(versions + '&rev=' + pick.value) : api.revContent(kind,scope,name,pick.value))).content;
      } catch (err) { pick.value='current'; chosen=live; draw(); throw err; }
      draw();
    });
    action('compare').onclick = () => {
      if (body.querySelector('[data-comparison]')) return draw();
      const before = pick.value === 'current' ? initial : chosen;
      const label = pick.value === 'current' ? tr('初始版本') : pick.selectedOptions[0].textContent;
      body.innerHTML = '<div data-comparison><p>' + esc(label) + ' → ' + text('当前版本') + '</p>' +
        renderDiff(diffLines(doc ? before : yamlWithoutRev(before), doc ? live : yamlWithoutRev(live))) + '</div>';
      action('compare').textContent = tr('查看原文');
    };
    if (writable) {
      let edited;
      action('edit').onclick = () => {
        controls.hidden = true;
        editControls.hidden = false;
        if (spec?.docValidate) {
          body.innerHTML = '<div class="text-declaration"></div>';
          edited = mountSchemeText(body.firstElementChild,chosen);
        } else {
          body.innerHTML = '<textarea class="inp mono" aria-label="' + text('编辑内容') + '" spellcheck="false"></textarea>';
          const area = body.querySelector('textarea');
          area.value = chosen;
          edited = () => area.value;
        }
        body.querySelector('textarea').focus();
      };
      action('cancel').onclick = () => { controls.hidden=false; editControls.hidden=true; status.textContent=''; draw(); };
      action('save').onclick = () => run(() => save(edited(),'确认保存修改'));
      action('restore').onclick = () => run(() => save(restoreContent(),action('restore').textContent));
      if (enabledKey) action('toggle').onclick = () => run(() => {
        const data = yaml.load(live);
        data.spec[enabledKey] = !enabled;
        return save(yaml.dump(data,{lineWidth:-1,noRefs:true}),enabled ? '确认停用' : '确认启用');
      });
    }
    draw();
  } catch (err) { if (active()) (host.querySelector('.builtin-panel') || host).textContent=err.message; }
}
