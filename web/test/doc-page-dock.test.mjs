/* doc-page-dock.test.mjs —— 文档编辑页「页面坞」（对着产品页面编辑文档）
 *
 * 机械验收：①地址记忆只存本机 localStorage（去重置顶、封顶 8 条、每文档末次）；
 * ②命令载荷通道 UTF-8 安全（中文账号密码 base64 后可还原）；③编辑页骨架带页面坞
 * 第 4 栏与开关（with-page 类驱动显隐）；④坞体交互：非法地址不发请求、
 * 打开成功后按 attach 回执接线、登录载荷经 command 事件一次性下发且密码不驻留 DOM。
 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { consoleDom } from './helpers/console-dom.mjs';
import { utf8b64, readRecentUrls, rememberUrl, readLastUrl, mountDocPageDock } from '../src/screens/doc-page-dock.js';
import { shellHtml } from '../src/screens/designdoc-edit.js';

function stubStorage(t) {
  const store = new Map();
  consoleDom(t); // 装 window/document 全局（happy-dom 自带 localStorage，但独立 stub 更可控）
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  Object.defineProperty(globalThis, 'localStorage', {
    configurable: true,
    writable: true,
    value: {
      getItem: (k) => (store.has(k) ? store.get(k) : null),
      setItem: (k, v) => store.set(k, String(v)),
      removeItem: (k) => store.delete(k),
    },
  });
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, 'localStorage', previous);
    else delete globalThis.localStorage;
  });
  return store;
}

test('地址记忆：去重置顶、封顶 8 条、每文档末次可回读', (t) => {
  stubStorage(t);
  for (let i = 0; i < 12; i++) rememberUrl('', 'https://example.com/' + i);
  const list = readRecentUrls();
  assert.equal(list.length, 8);
  assert.equal(list[0], 'https://example.com/11');
  rememberUrl('repo/a.md', 'https://cms.example.test/login');
  assert.equal(readLastUrl('repo/a.md'), 'https://cms.example.test/login');
  rememberUrl('repo/a.md', 'https://example.com/11');
  assert.equal(readRecentUrls()[0], 'https://example.com/11');
  assert.equal(readRecentUrls().filter((u) => u === 'https://example.com/11').length, 1);
});

test('地址记忆：无 localStorage（隐私模式）不抛、返回空', (t) => {
  const previous = Object.getOwnPropertyDescriptor(globalThis, 'localStorage');
  delete globalThis.localStorage;
  t.after(() => {
    if (previous) Object.defineProperty(globalThis, 'localStorage', previous);
  });
  assert.deepEqual(readRecentUrls(), []);
  assert.equal(readLastUrl('repo/a.md'), '');
  rememberUrl('repo/a.md', 'https://example.com/'); // 写失败静默
});

test('命令载荷通道：中文凭据 UTF-8 base64 往返无损', () => {
  const payload = JSON.stringify({ username: '管理员', password: 'p@ss中文', submit: true });
  const back = Buffer.from(utf8b64(payload), 'base64').toString('utf8');
  assert.equal(back, payload);
});

test('编辑页骨架：页面坞第 4 栏 + 开关按钮 + with-page 类驱动', () => {
  const html = shellHtml('demo', 'a.md', '', '', '', false);
  assert.match(html, /data-dde-page-toggle/);
  assert.match(html, /class="ddedit-pane ddedit-page"/);
  assert.match(html, /data-dde-page/);
  assert.match(html, /class="ddedit-grid "/);
  const open = shellHtml('demo', 'a.md', '', '', '', true);
  assert.match(open, /with-page/);
  const focused = shellHtml('demo', 'a.md', 'left', '', '', true);
  assert.match(focused, /focus-left with-page/);
});

test('页面坞交互：非法地址不发请求；成功链路按回执接线；登录走 command 事件且密码不驻留 DOM', async (t) => {
  const { window } = consoleDom(t);
  const calls = [];
  const requests = [];
  const api = {
    request(path, opts) {
      calls.push(path);
      requests.push(opts);
      if (path === 'v1/browser-sessions') {
        return Promise.resolve({ ok: true, data: { surface: { id: 'srf_0123456789abcdef' }, reused: false } });
      }
      if (path.startsWith('v1/surfaces/')) {
        return Promise.resolve({ ok: true, data: { ticket: 't123', streamPath: '/v1/surfaces/srf_0123456789abcdef/stream' } });
      }
      return Promise.resolve({ ok: true, data: {} });
    },
  };
  // 拦 mountScreenView 的真连 WS：stub win.WebSocket
  const sockets = [];
  window.WebSocket = class {
    constructor(url) {
      this.url = String(url);
      this.readyState = 0;
      sockets.push(this);
      this.sent = [];
      setTimeout(() => {
        this.readyState = 1;
        this.onopen && this.onopen();
      }, 0);
    }
    send(data) { this.sent.push(data); }
    close() { this.readyState = 3; }
  };
  window.WebSocket.OPEN = 1;
  const root = window.document.createElement('div');
  window.document.body.appendChild(root);
  const dock = mountDocPageDock({ win: window, doc: window.document, root, api, docKey: 'repo/a.md' });

  const urlInput = root.querySelector('[data-dpd-url]');
  const status = root.querySelector('[data-dpd-status]');
  urlInput.value = 'ftp://bad.example.com/';
  root.querySelector('[data-dpd-open]').click();
  await new Promise((r) => setTimeout(r, 10));
  assert.deepEqual(calls, [], '非法 scheme 不应发起请求');
  assert.match(status.textContent, /http/);

  urlInput.value = 'https://demo.example.com/login';
  root.querySelector('[data-dpd-open]').click();
  await new Promise((r) => setTimeout(r, 30));
  assert.ok(calls.includes('v1/browser-sessions'));
  assert.ok(calls.some((p) => p.startsWith('v1/surfaces/')));
  assert.equal(sockets.length, 1);
  assert.match(sockets[0].url, /streamPath=|\/v1\/surfaces\/srf_0123456789abcdef\/stream/);
  assert.equal(root.querySelector('[data-dpd-reload]').disabled, false, '连接后刷新可用');

  // 登录协助：command 事件（base64 UTF-8 载荷）经 WS 下发，密码框清空
  root.querySelector('[data-dpd-login]').click();
  root.querySelector('[data-dpd-user]').value = '管理员';
  root.querySelector('[data-dpd-pass]').value = 'p@ss中文';
  root.querySelector('[data-dpd-login-go]').click();
  await new Promise((r) => setTimeout(r, 10));
  assert.equal(sockets[0].sent.length, 1, '登录应发一条输入事件');
  const frame = JSON.parse(sockets[0].sent[0]);
  assert.equal(frame.type, 'input');
  assert.equal(frame.events[0].type, 'command');
  assert.equal(frame.events[0].code, 'login');
  const payload = JSON.parse(Buffer.from(frame.events[0].text, 'base64').toString('utf8'));
  assert.equal(payload.username, '管理员');
  assert.equal(payload.password, 'p@ss中文');
  assert.equal(payload.submit, true);
  assert.equal(root.querySelector('[data-dpd-pass]').value, '', '密码不应驻留 DOM');
  assert.match(status.textContent, /请在画面确认结果/);

  dock.destroy();
  assert.equal(root.querySelector('[data-dpd-url]'), null, '销毁后坞体清空');
});
