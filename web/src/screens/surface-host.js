/* surface-host.js —— 独立 Surface 展示页（?surface=<id>）。
 *
 * 数据面全部走 cored 源：GET /v1/surfaces/{id} → POST attach 换 ticket →
 * 终端走 /v1/surfaces/{id}/stream WS（xterm），网页走 /v1/surfaces/{id}/proxy/
 * （sandbox iframe），外部链接走 /v1/surfaces/{id}/open 受控跳转。页面不接触远端
 * 地址/token；未知 renderer 诚实提示，不伪造界面。 */
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { t as tr } from '../core/i18n.js';
import { surfaceKindLabel, surfaceSummaryHtml, parseScreenFrame } from '../core/surface-view.js';
import { parseModel, mountModelViewer } from '../core/surface-model.js';

async function jsonFetch(url, options) {
  const res = await fetch(url, Object.assign({ credentials: 'same-origin' }, options || {}));
  let data = null;
  try { data = await res.json(); } catch { /* non-JSON error body */ }
  if (!res.ok) {
    const err = new Error((data && (data.error || data.code)) || ('HTTP ' + res.status));
    err.code = data && data.code;
    err.status = res.status;
    throw err;
  }
  return data;
}

/** mountSurfaceHost：挂载独立界面页（由 main.js 的 ?surface= 入口调用）。 */
export async function mountSurfaceHost(root, id) {
  const doc = root.ownerDocument;
  const win = doc.defaultView;
  doc.title = tr('远程界面');
  const page = doc.createElement('main');
  page.className = 'surface-host-page';
  page.style.cssText = 'display:flex;flex-direction:column;height:100vh;padding:12px;gap:10px;box-sizing:border-box';
  const header = doc.createElement('header');
  header.style.cssText = 'display:flex;align-items:center;gap:10px;flex-wrap:wrap';
  const title = doc.createElement('h1');
  title.style.cssText = 'font-size:16px;margin:0';
  title.textContent = tr('远程界面');
  const status = doc.createElement('span');
  status.setAttribute('role', 'status');
  status.className = 'small faint';
  status.textContent = tr('正在读取界面…');
  const actions = doc.createElement('span');
  actions.style.cssText = 'display:flex;gap:6px;margin-left:auto;flex-wrap:wrap';
  const body = doc.createElement('div');
  body.style.cssText = 'flex:1;min-height:0;overflow:auto;border:1px solid var(--border, #ddd);border-radius:8px;padding:8px';
  header.append(title, status, actions);
  page.append(header, body);
  root.replaceChildren(page);

  let surface;
  try {
    surface = await jsonFetch('/v1/surfaces/' + encodeURIComponent(id));
  } catch (err) {
    status.textContent = tr('界面读取失败：') + (err.message || tr('未知错误'));
    return;
  }
  title.textContent = String(surface.title || surfaceKindLabel(surface.kind));
  doc.title = title.textContent + ' · ' + tr('远程界面');
  const summary = doc.createElement('div');
  summary.className = 'surface-host-summary';
  summary.innerHTML = surfaceSummaryHtml(surface);
  header.insertBefore(summary, status);

  const button = (label, onClick, primary) => {
    const b = doc.createElement('button');
    b.type = 'button';
    b.className = 'btn ' + (primary ? 'btn-primary' : 'btn-secondary') + ' sm';
    b.textContent = label;
    b.addEventListener('click', onClick);
    return b;
  };
  const closeButton = button(tr('关闭界面'), async () => {
    try {
      await jsonFetch('/v1/surfaces/' + encodeURIComponent(id) + '/close', { method: 'POST', body: '{}' });
      status.textContent = tr('界面已关闭');
      body.replaceChildren(doc.createTextNode(tr('界面已关闭。')));
    } catch (err) {
      status.textContent = tr('关闭失败：') + (err.message || '');
    }
  });
  actions.append(closeButton);

  if (surface.kind === 'link') {
    status.textContent = tr('外部页面需用户点击后打开');
    const target = surface.meta && surface.meta.destination ? String(surface.meta.destination) : '';
    const info = doc.createElement('div');
    info.style.cssText = 'display:flex;flex-direction:column;gap:10px;align-items:flex-start';
    const hint = doc.createElement('p');
    hint.textContent = (surface.hint ? surface.hint + ' — ' : '') + tr('目标域：') + (target || tr('未知'));
    const open = doc.createElement('a');
    open.className = 'btn btn-primary';
    open.rel = 'noopener noreferrer';
    open.target = '_blank';
    open.href = '/v1/surfaces/' + encodeURIComponent(id) + '/open';
    open.textContent = tr('打开外部页面');
    info.append(hint, open);
    body.replaceChildren(info);
    return;
  }

  let att;
  try {
    att = await jsonFetch('/v1/surfaces/' + encodeURIComponent(id) + '/attach', {
      method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ mode: 'control' }),
    });
  } catch (err) {
    status.textContent = tr('界面打开失败：') + (err.message || tr('未知错误'));
    const box = doc.createElement('div');
    box.style.cssText = 'padding:12px;color:var(--danger, #b42318)';
    box.textContent = (err.code ? '[' + err.code + '] ' : '') + (err.message || tr('未知错误'));
    body.replaceChildren(box);
    return;
  }
  if (att.surface) summary.innerHTML = surfaceSummaryHtml(att.surface);
  status.textContent = att.mode === 'observe' ? tr('只读观察') : tr('已连接');
  if (surface.interactive) {
    const controlBtn = button(tr('交回助手'), async () => {
      const action = controlBtn.dataset.control === 'released' ? 'take' : 'release';
      try {
        const res = await jsonFetch('/v1/surfaces/' + encodeURIComponent(id) + '/control', {
          method: 'POST', headers: { 'Content-Type': 'application/json' }, body: JSON.stringify({ action }),
        });
        const ctrl = res.surface && res.surface.control;
        controlBtn.dataset.control = ctrl && ctrl.controller ? 'taken' : 'released';
        controlBtn.textContent = controlBtn.dataset.control === 'taken' ? tr('交回助手') : tr('交给我');
        status.textContent = controlBtn.dataset.control === 'taken' ? tr('你正在操作') : tr('已交回助手');
      } catch (err) {
        status.textContent = tr('控制权切换失败：') + (err.message || '');
      }
    });
    controlBtn.dataset.control = 'taken';
    actions.prepend(controlBtn);
  }

  if (surface.kind === 'terminal' && att.renderer === 'xterm') {
    mountTerminal(win, doc, body, id, att, status);
    return;
  }
  if (surface.kind === 'web' && att.proxyPath) {
    const frame = doc.createElement('iframe');
    frame.title = surface.title || tr('网页界面');
    frame.style.cssText = 'width:100%;height:100%;min-height:60vh;border:0;background:#fff';
    frame.setAttribute('sandbox', 'allow-scripts allow-forms allow-downloads allow-modals');
    frame.src = att.proxyPath + '?ticket=' + encodeURIComponent(att.ticket);
    body.style.padding = '0';
    body.replaceChildren(frame);
    return;
  }
  if (surface.kind === 'screen') {
    mountScreen(win, doc, body, id, att, status, surface);
    return;
  }
  if (surface.kind === 'document') {
    mountDocument(win, doc, body, id, att, status, surface);
    return;
  }
  if (surface.kind === 'model') {
    mountModel(win, doc, body, id, att, status, surface);
    return;
  }
  const note = doc.createElement('div');
  note.style.cssText = 'padding:12px';
  note.textContent = tr('当前控制台暂未提供此类界面的渲染器：') + surfaceKindLabel(surface.kind);
  body.replaceChildren(note);
}

function artifactUrl(id, ticket) {
  return '/v1/surfaces/' + encodeURIComponent(id) + '/artifact/?ticket=' + encodeURIComponent(ticket);
}

function mountScreen(win, doc, body, id, att, status, surface) {
  const wrap = doc.createElement('div');
  wrap.style.cssText = 'position:relative;display:flex;align-items:center;justify-content:center;height:100%;min-height:60vh;background:#111;outline:none';
  wrap.tabIndex = 0;
  const img = doc.createElement('img');
  img.alt = surface.title || tr('屏幕界面');
  img.style.cssText = 'max-width:100%;max-height:100%;object-fit:contain;user-select:none;touch-action:none';
  wrap.appendChild(img);
  body.style.padding = '0';
  body.replaceChildren(wrap);
  const url = new URL(att.streamPath, win.location.origin);
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
  url.searchParams.set('ticket', att.ticket);
  const socket = new win.WebSocket(url);
  socket.binaryType = 'arraybuffer';
  let frameSize = { width: 1, height: 1 };
  let lastObjectURL = '';
  const send = (ev) => {
    if (socket.readyState !== win.WebSocket.OPEN || att.mode !== 'control') return;
    try { socket.send(JSON.stringify({ type: 'input', events: [ev] })); } catch { /* closing */ }
  };
  const coords = (e) => {
    const rect = img.getBoundingClientRect();
    if (!rect.width || !rect.height) return { x: 0, y: 0 };
    return {
      x: Math.max(0, Math.min(frameSize.width, (e.clientX - rect.left) / rect.width * frameSize.width)),
      y: Math.max(0, Math.min(frameSize.height, (e.clientY - rect.top) / rect.height * frameSize.height)),
    };
  };
  socket.onopen = () => {
    status.textContent = att.mode === 'observe' ? tr('只读观察') : tr('已连接');
    wrap.focus();
  };
  socket.onmessage = (event) => {
    const frame = parseScreenFrame(new Uint8Array(event.data));
    if (!frame) return;
    frameSize = { width: frame.width, height: frame.height };
    const objectURL = win.URL.createObjectURL(new win.Blob([frame.bytes], { type: frame.mime }));
    img.src = objectURL;
    if (lastObjectURL) win.URL.revokeObjectURL(lastObjectURL);
    lastObjectURL = objectURL;
  };
  socket.onclose = (event) => {
    status.textContent = event.code === 1000 ? tr('界面已关闭') : tr('界面连接已中断');
  };
  img.addEventListener('pointerdown', (e) => {
    const p = coords(e);
    img.setPointerCapture?.(e.pointerId);
    send({ type: 'pointer', action: 'down', x: p.x, y: p.y, button: e.button });
    wrap.focus();
  });
  img.addEventListener('pointermove', (e) => {
    if (e.buttons === 0) return;
    const p = coords(e);
    send({ type: 'pointer', action: 'move', x: p.x, y: p.y, buttons: e.buttons });
  });
  img.addEventListener('pointerup', (e) => {
    const p = coords(e);
    send({ type: 'pointer', action: 'up', x: p.x, y: p.y, button: e.button });
  });
  img.addEventListener('wheel', (e) => {
    e.preventDefault();
    send({ type: 'wheel', dx: e.deltaX, dy: e.deltaY });
  }, { passive: false });
  wrap.addEventListener('keydown', (e) => {
    const modifiers = [];
    if (e.altKey) modifiers.push('alt');
    if (e.ctrlKey) modifiers.push('control');
    if (e.metaKey) modifiers.push('meta');
    if (e.shiftKey) modifiers.push('shift');
    send({ type: 'key', action: 'down', code: e.code, key: e.key, modifiers });
    if (e.key.length === 1 && !e.ctrlKey && !e.metaKey && !e.altKey) send({ type: 'text', text: e.key });
    if (e.key !== 'Tab') e.preventDefault();
  });
  wrap.addEventListener('keyup', (e) => {
    const modifiers = [];
    if (e.altKey) modifiers.push('alt');
    if (e.ctrlKey) modifiers.push('control');
    if (e.metaKey) modifiers.push('meta');
    if (e.shiftKey) modifiers.push('shift');
    send({ type: 'key', action: 'up', code: e.code, key: e.key, modifiers });
  });
  win.addEventListener('pagehide', () => {
    socket.close();
    if (lastObjectURL) win.URL.revokeObjectURL(lastObjectURL);
  }, { once: true });
}

function mountDocument(win, doc, body, id, att, status, surface) {
  const meta = surface.meta && typeof surface.meta === 'object' ? surface.meta : {};
  const format = String(meta.format || '').toLowerCase();
  const src = artifactUrl(id, att.ticket);
  status.textContent = tr('文档界面');
  if (['pdf', 'html', 'htm'].includes(format) || !format) {
    const frame = doc.createElement('iframe');
    frame.title = surface.title || tr('文档界面');
    frame.style.cssText = 'width:100%;height:100%;min-height:70vh;border:0;background:#fff';
    if (format === 'html' || format === 'htm') frame.setAttribute('sandbox', 'allow-scripts allow-forms');
    frame.src = src;
    body.style.padding = '0';
    body.replaceChildren(frame);
    return;
  }
  if (['png', 'jpg', 'jpeg', 'gif', 'webp', 'svg'].includes(format)) {
    const img = doc.createElement('img');
    img.alt = surface.title || tr('文档界面');
    img.style.cssText = 'max-width:100%;max-height:80vh;display:block;margin:auto';
    img.src = src;
    body.replaceChildren(img);
    return;
  }
  if (['txt', 'md', 'markdown', 'json', 'yaml', 'yml', 'csv', 'log'].includes(format)) {
    const pre = doc.createElement('pre');
    pre.style.cssText = 'white-space:pre-wrap;word-break:break-word;margin:0;font-size:13px';
    pre.textContent = tr('正在读取文档…');
    body.replaceChildren(pre);
    fetch(src, { credentials: 'same-origin' }).then((res) => res.ok ? res.text() : Promise.reject(new Error(res.statusText)))
      .then((text) => { pre.textContent = text.slice(0, 512 * 1024); })
      .catch((err) => { pre.textContent = tr('文档读取失败：') + (err.message || ''); });
    return;
  }
  const info = doc.createElement('div');
  info.style.cssText = 'padding:12px;display:flex;flex-direction:column;gap:10px;align-items:flex-start';
  const p = doc.createElement('p');
  p.textContent = tr('当前浏览器不能直接预览该文档格式，可下载或由宿主转换后查看。格式：') + (format || tr('未知'));
  const a = doc.createElement('a');
  a.className = 'btn btn-secondary sm';
  a.href = src;
  a.target = '_blank';
  a.rel = 'noopener noreferrer';
  a.textContent = tr('下载文档');
  info.append(p, a);
  body.replaceChildren(info);
}

async function mountModel(win, doc, body, id, att, status, surface) {
  const meta = surface.meta && typeof surface.meta === 'object' ? surface.meta : {};
  const format = String(meta.format || '').toLowerCase();
  const src = artifactUrl(id, att.ticket);
  const wrap = doc.createElement('div');
  wrap.style.cssText = 'display:flex;align-items:center;justify-content:center;height:100%;min-height:60vh';
  body.style.padding = '0';
  body.replaceChildren(wrap);
  status.textContent = tr('正在读取模型…');
  try {
    const res = await fetch(src, { credentials: 'same-origin' });
    if (!res.ok) throw new Error('HTTP ' + res.status);
    const bytes = new Uint8Array(await res.arrayBuffer());
    const model = parseModel(format, bytes);
    const canvas = doc.createElement('canvas');
    canvas.style.cssText = 'width:100%;height:70vh;display:block';
    canvas.tabIndex = 0;
    wrap.replaceChildren(canvas);
    status.textContent = tr('拖动旋转 · 滚轮缩放');
    const viewer = mountModelViewer(canvas, model);
    const onResize = () => { try { viewer.draw(); } catch { /* detached */ } };
    win.addEventListener('resize', onResize);
    win.addEventListener('pagehide', () => win.removeEventListener('resize', onResize), { once: true });
  } catch (err) {
    status.textContent = tr('模型读取失败');
    const note = doc.createElement('div');
    note.style.cssText = 'padding:12px';
    note.textContent = tr('模型解析失败：') + (err.message || tr('未知错误')) + '（格式：' + (format || tr('未知')) + '）';
    const a = doc.createElement('a');
    a.className = 'btn btn-secondary sm';
    a.href = src;
    a.target = '_blank';
    a.rel = 'noopener noreferrer';
    a.textContent = tr('下载模型');
    wrap.replaceChildren(note, a);
  }
}

function mountTerminal(win, doc, body, id, att, status) {
  const term = new Terminal({ cursorBlink: true, scrollback: 5000, fontSize: 13 });
  const fit = new FitAddon();
  term.loadAddon(fit);
  const host = doc.createElement('div');
  host.style.cssText = 'width:100%;height:100%;min-height:60vh';
  body.style.padding = '0';
  body.replaceChildren(host);
  term.open(host);
  fit.fit();
  const url = new URL(att.streamPath, win.location.origin);
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
  const cols = Math.max(40, Math.min(240, term.cols));
  const rows = Math.max(12, Math.min(80, term.rows));
  if (cols !== term.cols || rows !== term.rows) term.resize(cols, rows);
  url.searchParams.set('ticket', att.ticket);
  url.searchParams.set('cols', cols);
  url.searchParams.set('rows', rows);
  const socket = new win.WebSocket(url);
  socket.binaryType = 'arraybuffer';
  const encoder = new TextEncoder();
  term.onData((data) => {
    if (socket.readyState === win.WebSocket.OPEN && att.mode === 'control') socket.send(encoder.encode(data));
  });
  const sendResize = () => {
    if (socket.readyState !== win.WebSocket.OPEN) return;
    try { socket.send(JSON.stringify({ type: 'resize', cols: term.cols, rows: term.rows })); } catch { /* closing */ }
  };
  socket.onopen = () => {
    status.textContent = att.mode === 'observe' ? tr('只读观察') : tr('已连接');
    term.focus();
    sendResize();
  };
  socket.onmessage = (event) => term.write(new Uint8Array(event.data));
  socket.onclose = (event) => {
    status.textContent = event.code === 1000 ? tr('界面已关闭') : tr('界面连接已中断');
  };
  const onResize = () => {
    try { fit.fit(); sendResize(); } catch { /* detached */ }
  };
  win.addEventListener('resize', onResize);
  win.addEventListener('pagehide', () => {
    win.removeEventListener('resize', onResize);
    socket.close();
    term.dispose();
  }, { once: true });
}
