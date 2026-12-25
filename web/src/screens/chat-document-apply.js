import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { renderMarkdown, splitFrontmatter } from '../render/md.js';
import { mapTranscript } from './chat-nodes.js';
import { LAST } from './chat-state.js';
import { diffLines, diffStats, renderDiff } from '../render/diff.js';
import { btn, input, select, textarea, screenHead } from '../ui/kit.js';
import { applyPreview, checkPreview, docHeader, editablePreview, previewTarget } from './chat-document-change.js';

const primary = (label, attrs) => btn(label, { variant: 'primary', attrs });
const label = (text, control) => '<label>' + esc(tr(text)) + control + '</label>';
const back = () => btn('返回修改', { attrs: 'data-preview-edit' });

function destination(doc, target, repos, types) {
  const content = doc.content;
  const form = document.createElement('form');
  form.className = 'chat-preview-form';
  form.innerHTML = '<div class="chat-preview-fields">' +
    label('操作', select({ name: 'operation', options: [
      { value: 'create', label: tr('新建文档') }, { value: 'update', label: tr('更新已有文档') },
    ] })) +
    label('文档类型', select({ name: 'docType', options: [
      { value: '', label: tr('保留原格式') }, ...types.map(t => ({ value: t.name })),
    ] })) +
    label('设计文档仓库', input({ name: 'repo', value: repos.length === 1 ? repos[0].name : '',
      placeholder: tr('选择或输入仓库'), attrs: 'list="preview-repos" required autocomplete="off"' })) +
    label('仓内路径', input({ name: 'path', placeholder: 'docs/example.md', attrs: 'list="preview-paths" required autocomplete="off"' })) +
    '</div><datalist id="preview-repos">' + repos.map(r => '<option value="' + esc(r.name) + '"></option>').join('') +
    '</datalist><datalist id="preview-paths"></datalist>' +
    label('Markdown 正文', textarea({ name: 'content', rows: 12, value: content, attrs: 'required' })) +
    '<div class="chat-preview-hint"></div>';
  const { operation, repo, docType, content: source } = form.elements;
  // Older previews have no type field. A standalone metadata line can
  // suggest a registered type. The operation always starts at create.
  const suggested = doc.docType || content.match(/^[ \t]*(?:[-*] )?\**类型\**[：:]\**[ \t]*([a-zA-Z][\w-]*)\b/m)?.[1];
  if (types.some(t => t.name === suggested)) docType.value = suggested;
  const path = form.elements.path;
  const slug = Array.from(doc.title.trim().replace(/[^\p{L}\p{N}_-]+/gu, '-').replace(/^-|-$/g, '')).slice(0, 48).join('');
  let suggestedPath = '';
  const suggest = () => {
    if (path.value !== suggestedPath) return;
    const folder = target.scope === 'global' ? (docType.value === 'Rule' ? 'rule' : 'concepts')
      : /^[\w-]+$/.test(target.scope) ? 'systems/' + target.scope + '/docs' : '';
    suggestedPath = operation.value === 'create' && folder && slug ? folder + '/' + slug + '.md' : '';
    path.value = suggestedPath;
  };
  docType.onchange = suggest;
  const updateOptions = () => {
    const updating = operation.value === 'update';
    const files = updating ? repos.find(r => r.name === repo.value.trim())?.files || [] : [];
    form.querySelector('#preview-paths').innerHTML = files.filter(f => !f.readOnly).map(f =>
      '<option value="' + esc(f.path) + '"></option>').join('');
    form.querySelector('.chat-preview-hint').textContent = tr(updating
      ? '将替换全文。草稿未包含文档头时会保留原文档头，请核对差异。'
      : '只新建文档，不覆盖已有文件。离开页面会丢弃未提交的修改。');
  };
  const updateType = () => {
    docType.disabled = !types.length || operation.value === 'update' || !!docHeader(source.value);
    if (docType.disabled) docType.value = '';
    suggest();
  };
  operation.onchange = () => { updateOptions(); updateType(); };
  repo.oninput = updateOptions;
  source.oninput = updateType;
  updateOptions();
  updateType();
  return form;
}

function summary(payload, status, detail) {
  return '<div class="chat-preview-summary"><strong>' + esc(tr(status)) + '</strong>' +
    '<code>' + esc(payload.repo + '/' + payload.path) + '</code><span>' + esc(detail) + '</span></div>';
}

function review({ original, payload }) {
  const lines = diffLines(original, payload.content);
  const { add, del } = diffStats(lines);
  const base = payload.baseSha ? payload.baseSha.slice(0, 10) + ' · ' : '';
  return summary(payload, payload.baseSha ? '更新已有文档' : '新建文档', base + '+' + add + ' −' + del) +
    renderDiff(lines, lines.length, Infinity);
}

// A direct link is keyed by the existing message, not by mutable editor state.
// Refreshing it only reads the authorized session and never replays a POST.
export async function render(el, ctx) {
  const { api, signal, params: { id: sessionId, seq } } = ctx;
  const id = encodeURIComponent(sessionId);
  const key = id + '/' + seq;
  if (el.querySelector('[data-preview-editor]')?.dataset.previewEditor === key) return;
  LAST.paramKey = ''; // Returning to the same session must remount its transcript.
  const root = document.createElement('div');
  root.className = 'view-inner workspace-page chat-preview-editor';
  root.dataset.previewEditor = key;
  el.replaceChildren(root);
  const backLink = btn('返回会话', { route: 'session/' + id });
  const current = () => !signal?.aborted && root.isConnected;
  const showError = text => {
    root.innerHTML = screenHead(tr('文档编辑'), '', backLink) + '<p role="alert">' + esc(text) + '</p>';
  };
  root.textContent = tr('正在读取文档…');
  try {
    const endpoint = 'v1/chat/sessions/' + id;
    const [transcript, state] = await Promise.all([
      api.request(endpoint, { signal }), api.request(endpoint + '/state', { signal }),
    ]);
    if (!current()) return;
    if (!state.ok || !transcript.ok) return showError(state.error || transcript.error || tr('无法读取会话。'));
    const session = { sessionId, state: state.data };
    const nodes = mapTranscript(transcript.data.events || []);
    const node = nodes.findLast(n => n.kind === 'assistant' && (seq === 'latest' || n.seq === Number(seq)) &&
      n.documentPreview?.content && !n.documentPreview.path && !n.documentPreview.repo);
    if (!node || state.data.sessionId !== sessionId || transcript.data.sessionId !== sessionId) {
      return showError(tr('找不到可编辑的会话草稿'));
    }
    if (!editablePreview(session)) return showError(tr('当前会话只读'));
    const [tree, scheme] = await Promise.all([api.designDocs(), api.request('v1/scheme/docTypes', { signal })]);
    if (!current()) return;
    const repos = (tree.data?.repos || []).filter(r => r.name && r.name !== 'cored-builtin');
    const types = (scheme.data?.docTypes || []).filter(t =>
      t.name && !['runtime', 'audit'].includes(t.category) && t.exportDefault !== false);
    const doc = node.documentPreview;
    const target = previewTarget(doc, state.data);
    root.innerHTML = screenHead(doc.title, target.label + ' · ' + tr('文档编辑'), backLink) +
      '<section class="card"><div class="chat-preview-actions"></div><div class="card-b"></div></section>';
    mountEditor(root, ctx, destination(doc, target, repos, types), node.seq,
      tree.ok ? '' : tree.error || tr('仓库列表不可用，可手动填写仓库。'));
  } catch (e) {
    if (current()) showError(e.message);
  }
}

function mountEditor(root, ctx, form, previewSeq, warning) {
  const { api, params: { id: sessionId }, signal } = ctx;
  const body = root.querySelector('.card-b');
  const toolbar = root.querySelector('.chat-preview-actions');
  const article = document.createElement('article');
  article.className = 'chat-md chat-document-preview';
  const panel = document.createElement('div');
  panel.className = 'chat-preview-columns';
  panel.append(form, article);
  const present = () => {
    article.innerHTML = renderMarkdown(splitFrontmatter(form.elements.content.value).body);
  };
  form.elements.content.addEventListener('input', present);
  const actions = (status, buttons = '') => {
    toolbar.innerHTML = '<span role="status">' + esc(tr(status)) + '</span>' + buttons;
  };
  let checked, busy = false;

  function edit(error) {
    checked = null;
    body.replaceChildren(panel);
    present();
    actions('确认前不会写入', primary('校验并查看差异', 'data-preview-check'));
    if (error) {
      const alert = document.createElement('div');
      alert.className = 'chat-preview-error';
      alert.setAttribute('role', 'alert');
      alert.textContent = error;
      body.prepend(alert);
    }
  }
  async function check() {
    if (!form.reportValidity()) return;
    const { operation, repo, path, docType, content } = form.elements;
    const input = { operation: operation.value, sessionId, previewSeq, repo: repo.value.trim(),
      path: path.value.trim(), docType: docType.value, content: content.value };
    form.inert = true;
    actions('正在校验…');
    try { checked = await checkPreview(api, input, signal); }
    finally { form.inert = false; }
    if (signal?.aborted) return;
    body.innerHTML = review(checked);
    const same = checked.original === checked.payload.content;
    actions(same ? '正文与当前版本一致' : '校验通过', back() + (same ? '' : primary('确认 Apply', 'data-preview-apply')));
  }
  async function commit() {
    if (!checked || checked.original === checked.payload.content) return;
    const { payload } = checked;
    actions('正在提交…');
    const data = await applyPreview(api, checked);
    if (signal?.aborted) return;
    checked = null;
    body.innerHTML = summary(payload, data.action === 'noop' ? '文档未变化' : '已应用设计文档', data.commit?.sha || data.sha);
    actions('已完成', btn('查看文档', { variant: 'primary',
      route: 'designdoc/' + encodeURIComponent(payload.repo) + '/' + encodeURIComponent(payload.path) }));
  }
  async function run(step) {
    if (busy || signal?.aborted || !root.isConnected) return;
    busy = true;
    try { await step(); }
    catch (e) { if (!signal?.aborted) edit(e.message); }
    finally { busy = false; }
  }
  edit(warning);
  form.onsubmit = e => { e.preventDefault(); run(check); };
  toolbar.onclick = e => {
    const button = e.target.closest('button');
    if (!button || busy) return;
    if (button.hasAttribute('data-preview-check')) run(check);
    if (button.hasAttribute('data-preview-edit')) edit();
    if (button.hasAttribute('data-preview-apply')) run(commit);
  };
}
