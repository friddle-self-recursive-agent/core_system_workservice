/* surface-view.js —— 界面展示的纯函数（无 DOM/xterm 依赖，node 直测）+ 屏幕帧流共享
 * 挂载 mountScreenView（DOM 面；surface-host 页与文档编辑页页面坞共用同一协议）。 */
import { t as tr } from './i18n.js';
import { esc } from './format.js';

export function surfaceKindLabel(kind) {
  const labels = { terminal: '终端', web: '网页', screen: '屏幕', document: '文档', model: '3D 模型', link: '外部链接', custom: '界面' };
  return tr(labels[String(kind || '')] || '界面');
}

export function surfaceSummaryHtml(surface) {
  const s = surface && typeof surface === 'object' ? surface : {};
  const state = String(s.state || '');
  const trust = String(s.source && s.source.trustLevel || '');
  const dest = s.meta && s.meta.destination ? String(s.meta.destination) : '';
  const items = [
    '<span class="chip acc tiny">' + esc(surfaceKindLabel(s.kind)) + '</span>',
    '<span class="chip mute tiny">' + esc(state || tr('未知状态')) + '</span>',
    trust ? '<span class="chip mute tiny">' + esc(trust === 'external' ? tr('外部来源') : tr('受信来源')) + '</span>' : '',
    dest ? '<span class="small faint">' + esc(tr('目标域：')) + '<span class="mono">' + esc(dest) + '</span></span>' : '',
  ];
  return items.filter(Boolean).join(' ');
}


/** parseScreenFrame：解析 Host 屏幕帧封装 [codec:1][width:4][height:4][image]（大端）。 */
export function parseScreenFrame(input) {
  const bytes = input instanceof Uint8Array ? input : new Uint8Array(input || 0);
  if (bytes.length < 9) return null;
  const codec = bytes[0];
  if (codec !== 1 && codec !== 2) return null;
  const dv = new DataView(bytes.buffer, bytes.byteOffset, bytes.byteLength);
  const width = dv.getUint32(1);
  const height = dv.getUint32(5);
  if (!width || !height || width > 100000 || height > 100000) return null;
  return { codec, mime: codec === 1 ? 'image/png' : 'image/jpeg', width, height, bytes: bytes.slice(9) };
}

/** mountScreenView：屏幕帧流渲染 + 输入回传的共享挂载（surface-host 页与文档编辑页
 * 页面坞共用同一 renderer 协议）。root 被整体替换为画面容器。
 * 返回 { send, close, frameSize }：send 发一条输入/控制事件（JSON 帧），close 关 WS。 */
export function mountScreenView({ win, doc, root, streamPath, ticket, mode = 'control', alt = '', wrapStyle = '', onStatus }) {
  const wrap = doc.createElement('div');
  wrap.style.cssText = wrapStyle ||
    'position:relative;display:flex;align-items:center;justify-content:center;height:100%;min-height:60vh;background:#111;outline:none';
  wrap.tabIndex = 0;
  const img = doc.createElement('img');
  img.alt = alt || tr('屏幕界面');
  img.style.cssText = 'max-width:100%;max-height:100%;object-fit:contain;user-select:none;touch-action:none';
  wrap.appendChild(img);
  root.replaceChildren(wrap);
  const url = new URL(streamPath, win.location.origin);
  url.protocol = url.protocol === 'https:' ? 'wss:' : 'ws:';
  url.searchParams.set('ticket', ticket);
  const socket = new win.WebSocket(url);
  socket.binaryType = 'arraybuffer';
  let frameSize = { width: 1, height: 1 };
  let lastObjectURL = '';
  const status = (t) => { if (onStatus) onStatus(t); };
  const send = (ev) => {
    if (socket.readyState !== win.WebSocket.OPEN || mode !== 'control') return;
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
    status(mode === 'observe' ? tr('只读观察') : tr('已连接'));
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
    status(event.code === 1000 ? tr('界面已关闭') : tr('界面连接已中断'));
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
  return {
    send,
    frameSize: () => ({ ...frameSize }),
    close: () => {
      try { socket.close(); } catch { /* already closing */ }
      if (lastObjectURL) win.URL.revokeObjectURL(lastObjectURL);
    },
  };
}
