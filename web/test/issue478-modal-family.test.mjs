/* issue478-modal-family.test.mjs —— #478 审批弹窗族五处塌陷修复验收：
 * ① stripHtml：上游富文本摘要纯文本化（标签剥除+实体解码），纯文本输入原样通过；
 * ② draftLastSaveNoteOf 摘要经 stripHtml（确认弹窗不再字面渲染 </div><div…>）；
 * ③ 批注 textarea 规格化：全宽 + min-height（≥3 行）+ 自动聚焦在挂载后；
 * ④ 模态互斥：confirmModal/htmlModal/remarkConfirmModal 三入口 modalBlocked 守卫在册，
 *    已有弹窗在场=拒绝开第二个（resolve 取消语义）；
 * ⑤ remarkConfirmModal：挂 modalHost（不再裸挂 body）+ ESC 关闭；
 * ⑥ 人话：批注块/按组弹窗「已决成员自动跳过」→「已处理的自动跳过」。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const WEB = fileURLToPath(new URL('../', import.meta.url));
const src = (p) => readFileSync(WEB + p, 'utf8');

test('#478 stripHtml：富文本摘要→纯文本；纯文本原样通过', async () => {
  const { stripHtml } = await import('../src/core/format.js');
  const dirty = '</div><div style="line-height:1.55">摘要：改了三处\n\n<b>影响</b>：无&nbsp;副作用 &amp; 可回滚';
  const out = stripHtml(dirty);
  assert.ok(!/[<>]/.test(out), '零标签残留');
  assert.ok(out.includes('摘要：改了三处'), '正文保留');
  assert.ok(out.includes('无 副作用 & 可回滚'), '实体解码（&nbsp;/&amp;）');
  const plain = stripHtml('普通文本\n\n第二段');
  assert.equal(plain, '普通文本\n\n第二段', '纯文本零改动');
});

test('#478 draftLastSaveNoteOf 摘要经 stripHtml——弹窗/回执不再字面渲染 HTML', async () => {
  const { draftLastSaveNoteOf } = await import('../src/screens/approvals.js');
  const note = draftLastSaveNoteOf({
    summary: '</div><div style="line-height:1.55">摘要：修 #466 路由词形',
    fieldManager: 'console:revise',
  });
  assert.ok(!/[<>]/.test(note), '回执词形零标签');
  assert.match(note, /^摘要：/, '前缀词形保留');
});

test('#478 批注 textarea 规格化：全宽 + min-height≥3行 + 挂载后自动聚焦', async () => {
  const { remarkBlockHtml } = await import('../src/screens/approval-remark.js');
  const html = remarkBlockHtml('approve', 'ctx');
  assert.match(html, /width:100%/, 'textarea 全宽');
  assert.match(html, /min-height:5\.5em/, 'min-height ≥3 行（5.5em≈3 行行高）');
  const rm = src('src/screens/approval-remark.js');
  assert.match(rm, /appendChild\(modal\)[\s\S]{0,200}ta\.focus\(\)/, '自动聚焦在挂载后（先聚焦=落空，首次输入不进框）');
});

test('#478 模态互斥：三入口 modalBlocked 守卫在册', () => {
  const modal = src('src/screens/modal.js');
  assert.match(modal, /export function modalBlocked/, '守卫导出在册');
  const rm = src('src/screens/approval-remark.js');
  assert.match(modal, /if \(modalBlocked\(\)\) \{ resolve\(false\); return; \}/, 'confirmModal 互斥');
  assert.match(modal, /if \(modalBlocked\(\)\) \{ resolve\(\); return; \}/, 'htmlModal 互斥');
  assert.match(rm, /if \(modalBlocked\(\)\)/, 'remarkConfirmModal 互斥');
});

test('#478 remarkConfirmModal：挂 modalHost（.cc-app 样式树）+ ESC 关闭', () => {
  const rm = src('src/screens/approval-remark.js');
  assert.match(rm, /modalHost\(\)\.appendChild\(modal\)/, '挂 .cc-app 样式树（挂 body=裸奔无遮罩）');
  assert.ok(!/document\.body\.appendChild\(modal\)/.test(rm), '零 body 直挂');
  assert.match(rm, /key === 'Escape'/, 'ESC 关闭在册');
});

/* #478 弹窗运行时断言用 FakeEl 扁平 DOM（doc-chat.test.mjs 同族——不引 jsdom 依赖）。 */
class FakeEl {
  constructor(tag) {
    this.tagName = String(tag || 'div').toUpperCase();
    this.children = []; this.parentElement = null; this.className = '';
    this.attrs = {}; this.listeners = {}; this.hidden = false; this._html = ''; this._lookup = [];
  }
  setAttribute(k, v) { this.attrs[k] = v; }
  set innerHTML(v) {
    this._html = String(v == null ? '' : v); this._lookup = [];
    for (const m of this._html.matchAll(/<([a-zA-Z]+)([^>]*)>/g)) {
      const el = new FakeEl(m[1]);
      const attr = m[2] || '';
      const cls = /class\s*=\s*"([^"]*)"/.exec(attr);
      if (cls) el.className = cls[1];
      for (const a of attr.matchAll(/(data-[\w-]+)(?:=\s*"([^"]*)")?/g)) el.attrs[a[1]] = a[2] ?? '';
      this._lookup.push(el);
    }
  }
  get innerHTML() { return this._html; }
  querySelector(sel) {
    if (sel.startsWith('.')) return this._lookup.find((el) => el.className.split(/\s+/).includes(sel.slice(1))) || null;
    const m = /^\[(data-[\w-]+)\]$/.exec(sel);
    return m ? (this._lookup.find((el) => Object.hasOwn(el.attrs, m[1])) || null) : null;
  }
  addEventListener(t, fn) { (this.listeners[t] ||= []).push(fn); }
  dispatch(t, ev) { (this.listeners[t] || []).forEach((fn) => fn(ev || {})); }
  appendChild(c) { c.parentElement = this; this.children.push(c); return c; }
  remove() {
    if (this.parentElement) {
      const i = this.parentElement.children.indexOf(this);
      if (i >= 0) this.parentElement.children.splice(i, 1);
      this.parentElement = null;
    }
    this.children = [];
  }
  focus() {}
}

test('#478 弹窗运行时：遮罩+居中容器+点外关闭+互斥可观测（FakeEl）', async () => {
  const prevDoc = globalThis.document;
  const prevWin = globalThis.window;
  const app = new FakeEl('div'); app.className = 'cc-app';
  globalThis.document = {
    createElement: (tag) => new FakeEl(tag),
    querySelector: (sel) => sel === '.cc-app' ? app
      : sel === '[data-cc-modal]:not([hidden])' ? (app.children.find((c) => c.attrs['data-cc-modal'] && !c.hidden) || null)
      : null,
    addEventListener: () => {}, removeEventListener: () => {},
    body: new FakeEl('body'),
  };
  globalThis.window = {};
  try {
    const { confirmModal, modalActive } = await import('../src/screens/modal.js');
    const hiddenReference = new FakeEl('div');
    hiddenReference.setAttribute('data-cc-modal', '1');
    hiddenReference.hidden = true;
    app.appendChild(hiddenReference);
    assert.equal(modalActive(), false, '隐藏引用弹窗不占位');
    const p1 = confirmModal({ title: '一', body: 'x' });
    await Promise.resolve();
    const modal = app.children.find((c) => c.attrs['data-cc-modal'] && !c.hidden);
    assert.ok(modal, '第一个弹窗挂进 .cc-app');
    assert.ok(modal.querySelector('[data-cc-modal-mask]'), '遮罩在册');
    assert.ok(modalActive(), '互斥位=占用');
    assert.equal(await confirmModal({ title: '二', body: 'y' }), false, '第二个弹窗被拒（取消语义）');
    assert.equal(app.children.filter((c) => c.attrs['data-cc-modal'] && !c.hidden).length, 1, '弹窗仍只有一个');
    modal.querySelector('[data-cc-modal-mask]').dispatch('click');
    assert.equal(await p1, false, '点遮罩=取消');
    assert.equal(app.children.filter((c) => c.attrs['data-cc-modal'] && !c.hidden).length, 0, '关闭后清场（互斥位释放）');
  } finally {
    globalThis.document = prevDoc;
    globalThis.window = prevWin;
  }
});

test('#478 人话：批注/按组弹窗「已处理的自动跳过」——零「已决成员」黑话', () => {
  const ap = src('src/screens/approvals.js');
  assert.ok(!ap.includes('已决成员自动跳过'), '黑话清零');
  assert.match(ap, /已处理的自动跳过/, '人话词形在册');
});
