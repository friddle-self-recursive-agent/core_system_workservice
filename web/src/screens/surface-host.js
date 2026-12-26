/* surface-host.js —— 独立 Surface 展示页（?surface=<id>）。
 *
 * 数据面全部走 cored 源：GET /v1/surfaces/{id} → POST attach 换 ticket →
 * 终端走 /v1/surfaces/{id}/stream WS（xterm），网页走 /v1/surfaces/{id}/proxy/
 * （sandbox iframe），外部链接走 /v1/surfaces/{id}/open 受控跳转。页面不接触远端
 * 地址/token；未知 renderer 诚实提示，不伪造界面。 */
import { Terminal } from '@xterm/xterm';
import { FitAddon } from '@xterm/addon-fit';
import { t as tr } from '../core/i18n.js';
import { surfaceKindLabel, surfaceSummaryHtml } from '../core/surface-view.js';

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
  const note = doc.createElement('div');
  note.style.cssText = 'padding:12px';
  note.textContent = tr('当前控制台暂未提供此类界面的渲染器：') + surfaceKindLabel(surface.kind);
  body.replaceChildren(note);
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
