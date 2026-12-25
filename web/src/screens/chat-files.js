import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { htmlModal, modalBlocked } from './modal.js';

const composerFiles = new WeakMap();
const fileLimit = 20 * 1024 * 1024;
const totalLimit = 50 * 1024 * 1024;
const mediaKinds = new Set(['image', 'audio', 'video', 'pdf', 'text', 'html', 'office']);

export const fileComposerHtml = ({ actions = true } = {}) =>
  '<div class="chat-files-composer" data-chat-files hidden>' +
    '<input type="file" data-chat-file-input multiple hidden>' +
    (actions ? '<div class="chat-files-actions">' +
      '<button type="button" class="btn btn-ghost sm" data-chat-file-add>' + esc(tr('添加文件')) + '</button>' +
      '<button type="button" class="btn btn-ghost sm" data-chat-file-link>' + esc(tr('从链接添加')) + '</button>' +
    '</div>' : '') + '<div class="chat-files-tray" data-chat-file-tray></div>' +
    '<div class="small faint" data-chat-file-status role="status"></div></div>';

const sizeWord = (bytes) => {
  if (bytes < 1024) return bytes + ' B';
  if (bytes < 1048576) return Math.round(bytes / 1024) + ' KB';
  return (bytes / 1048576).toFixed(bytes >= 10 * 1048576 ? 0 : 1) + ' MB';
};

const renderComposer = (state) => {
  state.tray.innerHTML = state.files.map((file, i) =>
    '<span class="chat-file-chip"><span title="' + esc(file.name) + '">' + esc(file.name) +
    '</span><small>' + sizeWord(file.size) + '</small>' +
    '<button type="button" class="btn btn-ghost sm" data-chat-file-remove="' + i +
    '" aria-label="' + esc(tr('移除文件') + ' ' + file.name) + '">×</button></span>').join('');
  state.submission = null;
  if (state.draft) { state.draft.files = state.files.slice(); delete state.draft.upload; }
  state.changed?.();
};

const addFiles = (state, files) => {
  if (!state.enabled() || state.locked || !state.box.isConnected) return;
  const next = state.files.concat(Array.from(files || []));
  if (next.length > 8 || next.some(file => file.size > fileLimit) ||
      next.reduce((sum, file) => sum + file.size, 0) > totalLimit) {
    state.status.textContent = tr('每条消息最多 8 个文件，单文件 20 MB，合计 50 MB');
    return;
  }
  state.files = next;
  state.status.textContent = '';
  renderComposer(state);
};

const fileURL = (raw) => {
  try {
    const url = new URL(String(raw || '').trim(), location.origin);
    if (!['https:', 'http:'].includes(url.protocol) || url.username || url.password) return null;
    url.hash = '';
    return url;
  } catch { return null; }
};

async function importFile(state) {
  if (!state.enabled() || state.locked || modalBlocked()) return;
  const form = document.createElement('form');
  form.innerHTML = '<label>' + esc(tr('文件链接')) +
    '<input type="url" name="url" required placeholder="https://…"></label>' +
    '<p class="small faint">' + esc(tr('支持浏览器有权读取的文件链接')) + '</p>' +
    '<div role="status" class="small"></div><button type="submit" class="btn btn-primary sm">' +
    esc(tr('添加')) + '</button>';
  const controller = new AbortController();
  const status = form.querySelector('[role=status]');
  const button = form.querySelector('button');
  const finished = htmlModal({ title: tr('从链接添加文件'), node: form });
  const input = form.elements.url;
  input.focus();
  form.addEventListener('submit', async event => {
    event.preventDefault();
    const url = fileURL(input.value);
    if (!url) { status.textContent = tr('请输入有效的 HTTP 或 HTTPS 文件链接'); return; }
    button.disabled = true;
    status.textContent = tr('正在读取文件…');
    try {
      const sessionFile = url.origin === location.origin && /^\/v1\/chat\/sessions\/[^/]+\/attachments\/[A-Z2-7]+$/.test(url.pathname);
      const res = await fetch(url, {
        credentials: sessionFile ? 'same-origin' : 'omit', referrerPolicy: 'no-referrer', signal: controller.signal,
      });
      if (!res.ok || !res.body) throw new Error();
      const chunks = [];
      let size = 0;
      const reader = res.body.getReader();
      while (true) {
        const { done, value } = await reader.read();
        if (done) break;
        size += value.byteLength;
        if (size > fileLimit) {
          await reader.cancel();
          status.textContent = tr('单个附件上限 20 MB');
          return;
        }
        chunks.push(value);
      }
      let name = url.pathname.split('/').filter(Boolean).pop() || 'attachment';
      try { name = decodeURIComponent(name); } catch { /* keep URL filename */ }
      const supplied = res.headers.get('content-disposition');
      const encoded = /filename\*=UTF-8''([^;]+)/i.exec(supplied || '');
      const plain = /filename="([^"]+)"/i.exec(supplied || '');
      if (plain) name = plain[1];
      if (encoded) {
        try { name = decodeURIComponent(encoded[1]); } catch { /* keep filename */ }
      }
      addFiles(state, [new File(chunks, name, { type: (res.headers.get('content-type') || '').split(';')[0] })]);
      form.closest('[data-cc-modal]')?.querySelector('[data-cc-modal-x]')?.click();
    } catch {
      if (!controller.signal.aborted) status.textContent = tr('浏览器无法读取该链接。可以先下载，再添加文件。');
    } finally {
      button.disabled = false;
    }
  });
  await finished;
  controller.abort();
}

export function mountFileComposer(el, text, { enabled, changed, dropTarget, draft } = {}) {
  const box = el.querySelector?.('[data-chat-files]');
  if (!box) return;
  if (composerFiles.get(el)?.box === box) return;
  const state = {
    box, changed, draft, enabled: enabled || (() => true), files: [], locked: false,
    tray: box.querySelector('[data-chat-file-tray]'), status: box.querySelector('[data-chat-file-status]'),
  };
  composerFiles.set(el, state);
  box.hidden = !state.enabled();
  if (draft?.files?.length && state.enabled()) {
    const upload = draft.upload;
    state.files = draft.files.slice();
    renderComposer(state);
    state.submission = draft.upload = upload;
  }
  const picker = box.querySelector('[data-chat-file-input]');
  state.add = el.querySelector('[data-chat-file-add]');
  if (state.add) state.add.hidden = box.hidden;
  state.add?.addEventListener('click', () => {
    if (!state.locked && state.enabled()) picker.click();
  });
  box.querySelector('[data-chat-file-link]')?.addEventListener('click', () => void importFile(state));
  picker?.addEventListener('change', () => { addFiles(state, picker.files); picker.value = ''; });
  box.addEventListener('click', event => {
    const button = event.target.closest('[data-chat-file-remove]');
    if (state.locked || !button) return;
    state.files.splice(Number(button.dataset.chatFileRemove), 1);
    state.status.textContent = '';
    renderComposer(state);
  });
  text?.addEventListener('paste', event => {
    const files = event.clipboardData?.files;
    if (!files?.length || !state.enabled() || state.locked) return;
    if (!event.clipboardData.getData('text/plain')) event.preventDefault();
    addFiles(state, files);
  });
  const target = dropTarget || text?.parentElement;
  target?.addEventListener('dragover', event => {
    if (!state.enabled() || !Array.from(event.dataTransfer?.types || []).includes('Files')) return;
    event.preventDefault();
    event.dataTransfer.dropEffect = state.locked ? 'none' : 'copy';
  });
  target?.addEventListener('drop', event => {
    if (!state.enabled() || !event.dataTransfer?.files.length) return;
    event.preventDefault();
    addFiles(state, event.dataTransfer.files);
  });
}

export const canSendFiles = el => (composerFiles.get(el)?.files.length || 0) > 0;

export function attachmentSubmission(el, text) {
  const state = composerFiles.get(el);
  if (!state?.files.length || !state.enabled()) return null;
  if (state.submission?.text === text) return state.submission;
  const key = globalThis.crypto?.randomUUID?.() || ('file-' + Date.now() + '-' + Math.random().toString(36).slice(2));
  state.submission = { text, files: state.files.slice(), key };
  if (state.draft) state.draft.upload = state.submission;
  return state.submission;
}

export function lockAttachmentComposer(el, locked, submission) {
  const state = composerFiles.get(el);
  if (!state) return;
  state.box.hidden = !state.enabled();
  state.locked = locked;
  if (state.add) { state.add.disabled = locked; state.add.hidden = state.box.hidden; }
  state.box.querySelectorAll('button').forEach(button => { button.disabled = locked; });
  if (submission && state.submission === submission) {
    state.files = [];
    renderComposer(state);
  }
}

export const attachmentPath = value => /^\/v1\/chat\/sessions\/[a-zA-Z0-9-]+\/attachments\/[A-Z2-7]+$/.test(value || '');

export function messageFilesHtml(files) {
  if (!Array.isArray(files) || files.length === 0) return '';
  const list = files.filter(file => attachmentPath(file?.url)).map(file => {
    const url = esc(file.url);
    const name = esc(file.name);
    return '<li><span class="chat-file-name" title="' + name + '">' + name + '</span><small>' +
      sizeWord(Number(file.size) || 0) + '</small>' +
      (mediaKinds.has(file.preview)
        ? '<button type="button" class="btn btn-ghost sm" data-chat-file-preview="' + url +
          '" data-preview-kind="' + esc(file.preview) + '" data-filename="' + name + '">' + esc(tr('预览')) + '</button>'
        : '') +
      '<a class="btn btn-ghost sm" href="' + url + '" download>' + esc(tr('下载')) + '</a></li>';
  }).join('');
  return list ? '<ul class="chat-message-files">' + list + '</ul>' : '';
}

const filePreviewBindings = new WeakSet();
export function bindMessageFiles(el) {
  if (filePreviewBindings.has(el)) return;
  filePreviewBindings.add(el);
  el.addEventListener('click', event => {
    const button = event.target.closest('[data-chat-file-preview]');
    if (button) void previewFile(button.dataset.chatFilePreview, button.dataset.previewKind, button.dataset.filename);
  });
}

async function previewFile(path, kind, name) {
  if (!attachmentPath(path) || !mediaKinds.has(kind) || modalBlocked()) return;
  const content = document.createElement('div');
  content.className = 'chat-file-preview';
  content.innerHTML = '<div data-file-viewer role="status"></div><p><a class="btn btn-secondary sm" href="' + esc(path) +
    '" download>' + esc(tr('下载原文件')) + '</a> <a class="btn btn-ghost sm" href="' + esc(path + '/preview') +
    '" target="_blank" rel="noopener noreferrer">' + esc(tr('新窗口打开预览')) + '</a></p>';
  const host = content.querySelector('[data-file-viewer]');
  const finished = htmlModal({ title: name, node: content, wide: true });
  const controller = new AbortController();
  let objectURL = '';
  finished.then(() => { controller.abort(); if (objectURL) URL.revokeObjectURL(objectURL); });
  let url = path + '/preview';
  const fail = () => { host.textContent = tr('当前浏览器或预览服务无法打开此文件，可以下载原文件。'); };
  try {
    if (kind === 'text' || kind === 'office') {
      host.textContent = tr('正在加载预览…');
      const res = await fetch(url, { credentials: 'same-origin', signal: controller.signal,
        headers: kind === 'text' ? { Range: 'bytes=0-65535' } : {} });
      if (!res.ok) {
        const data = await res.json().catch(() => null);
        host.textContent = data?.error || tr('预览暂不可用');
        return;
      }
      if (kind === 'text') {
        const pre = document.createElement('pre');
        const range = /^bytes \d+-(\d+)\/(\d+)$/.exec(res.headers.get('content-range') || '');
        const truncated = range && Number(range[1]) + 1 < Number(range[2]);
        pre.textContent = (await res.text()) + (truncated ? '\n…' : '');
        host.replaceChildren(pre);
        return;
      }
      objectURL = URL.createObjectURL(await res.blob());
      url = objectURL;
    }
    const tag = { image: 'img', audio: 'audio', video: 'video', pdf: 'iframe', html: 'iframe', office: 'iframe' }[kind];
    const element = document.createElement(tag);
    if (tag === 'img') element.alt = name;
    else if (tag === 'iframe') {
      if (kind === 'html') element.setAttribute('sandbox', '');
      else if (navigator.pdfViewerEnabled === false) { fail(); return; }
      element.title = name;
    } else {
      element.controls = true;
      element.preload = 'metadata';
    }
    element.addEventListener('error', fail, { once: true });
    host.replaceChildren(element);
    element.src = url;
  } catch {
    if (!controller.signal.aborted) fail();
  }
}
