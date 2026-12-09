/* w7tags_three_states.test.mjs —— #95 标签屏三态诚实面机械回归：
 * 未加载=loading / 索引失败（含 503、fetch 异常）=显式「标签索引暂不可读（原因）」+重试入口 /
 * 索引可读且零命中=「暂无标签」。失败绝不吞成空；三态各有 DOM 锚。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  tagFaceStateOf, tagFaceReasonOf, tagRetryHtml, tagFaceNoteHtml, tagEmptyHtml,
  tagListHtml, tagDetailHtml, loadContextIndexDocs, render,
} from '../src/screens/tags.js';

const ERR = { ok: false, status: 503, docs: [], error: '503' };
const OK_EMPTY = { ok: true, docs: [] };
const LOADING = { loading: true, docs: [] };
const noteOf = (res) => tagFaceNoteHtml(res, true);
const faceOf = (res) => ({ status: tagFaceStateOf(res), reason: tagFaceReasonOf(res), noteHtml: noteOf(res) });

test('#95 三态解析：未加载/失败/成功互不串台，失败不归入空', () => {
  assert.equal(tagFaceStateOf(null), 'loading');
  assert.equal(tagFaceStateOf(LOADING), 'loading');
  assert.equal(tagFaceStateOf(OK_EMPTY), 'ok');
  assert.equal(tagFaceStateOf({ ok: true, docs: [{ name: 'g1' }] }), 'ok');
  assert.equal(tagFaceStateOf(ERR), 'error');
  assert.equal(tagFaceStateOf({ ok: false, status: 0, error: 'fetch failed' }), 'error');
  assert.equal(tagFaceReasonOf(ERR), '503');
  assert.equal(tagFaceReasonOf({ ok: false, error: 'fetch failed' }), 'fetch failed');
  assert.equal(tagFaceReasonOf(LOADING), '');
  assert.equal(tagFaceReasonOf(OK_EMPTY), '');
});

test('#95 三态注脚 DOM 锚：loading 不报故障/失败带原因+重试/ok 不混故障文案', () => {
  const loading = noteOf(LOADING);
  assert.ok(loading.includes('data-w4tags-loading="1"'));
  assert.ok(loading.includes('标签汇总读取中'));
  assert.ok(!loading.includes('暂无标签'));
  assert.ok(!loading.includes('暂不可读'));
  assert.ok(!loading.includes('data-w4tags-retry'));

  const error = noteOf(ERR);
  assert.ok(error.includes('data-w4tags-index-error="503"'));
  assert.ok(error.includes('标签索引暂不可读（503）'));
  assert.ok(error.includes('当前无法确认标签，稍后重试'));
  assert.ok(error.includes('data-w4tags-retry="1"'), '失败态必须给重试入口');
  assert.ok(!error.includes('暂无标签'));

  const ok = noteOf(OK_EMPTY);
  assert.ok(ok.includes('data-w4tags-index-ok="1"'));
  assert.ok(ok.includes('已收录 0 篇文档'));
  assert.ok(!ok.includes('data-w4tags-index-error'));
  assert.ok(!ok.includes('data-w4tags-retry'));

  assert.ok(tagFaceNoteHtml(LOADING, true, true).includes('标签关联资源汇总中'), '详情页 loading 词形');
  assert.ok(tagRetryHtml().includes('data-w4tags-retry="1"'));
});

test('#95 空态 DOM 锚：真空才断言「暂无标签」，失败/未加载各有独立锚', () => {
  const real = tagEmptyHtml('ok');
  assert.ok(real.includes('data-w4tags-empty-real="1"'));
  assert.ok(real.includes('暂无标签'));
  assert.ok(real.includes('还没有标签：文档尚未标注任何标签。'));
  assert.ok(!real.includes('data-w4tags-retry'));

  const unknown = tagEmptyHtml('error');
  assert.ok(unknown.includes('data-w4tags-empty-unknown="1"'));
  assert.ok(!unknown.includes('暂无标签'));
  assert.ok(!unknown.includes('还没有标签：文档尚未标注任何标签。'), '不得断言文档没标标签');
  assert.ok(unknown.includes('当前无法确认标签；稍后重试'));
  assert.ok(unknown.includes('data-w4tags-retry="1"'));

  const loading = tagEmptyHtml('loading');
  assert.ok(loading.includes('data-w4tags-loading="1"'));
  assert.ok(!loading.includes('暂无标签'));
  assert.ok(!loading.includes('暂不可读'));

  assert.ok(tagEmptyHtml('ok', 'right').includes('该类型下暂无标签'));
});

test('#95 列表屏：索引 503 + 三源零命中时错误注脚与未知空态都上屏，假空态清零', () => {
  const html = tagListHtml([], {}, {}, '', faceOf(ERR));
  assert.ok(html.includes('data-w4tags-index-error="503"'));
  assert.ok(html.includes('标签索引暂不可读（503）'));
  assert.ok(html.includes('data-w4tags-empty-unknown="1"'));
  assert.ok(html.includes('data-w4tags-retry="1"'));
  assert.ok(!html.includes('暂无标签'));
  assert.ok(!html.includes('还没有标签：文档尚未标注任何标签。'));

  const okHtml = tagListHtml([], {}, {}, '', faceOf(OK_EMPTY));
  assert.ok(okHtml.includes('data-w4tags-empty-real="1"'));
  assert.ok(okHtml.includes('暂无标签'));
  assert.ok(!okHtml.includes('暂不可读'));
  assert.ok(!okHtml.includes('data-w4tags-retry'));

  const loadHtml = tagListHtml([], {}, {}, '', faceOf(LOADING));
  assert.ok(loadHtml.includes('data-w4tags-loading="1"'));
  assert.ok(!loadHtml.includes('暂无标签'));
  assert.ok(!loadHtml.includes('暂不可读'));

  /* 降级源有标签时：展示已有标签，但失败注脚+重试仍在（sourceNote 全分支消费）。 */
  const rows = [{ tag: 'console', type: '未分组', n: 1, keys: ['Goal|s|g1'] }];
  const degraded = tagListHtml(rows, {}, {}, '', faceOf(ERR));
  assert.ok(degraded.includes('console'));
  assert.ok(degraded.includes('data-w4tags-index-error="503"'));
  assert.ok(degraded.includes('data-w4tags-retry="1"'));
  assert.ok(!degraded.includes('还没有标签：文档尚未标注任何标签。'));

  /* 原因转义：不得把后端错误串注成 HTML。 */
  const evil = tagListHtml([], {}, {}, '', faceOf({ ok: false, error: '<img src=x onerror=1>', status: 0 }));
  assert.ok(!evil.includes('<img'));
  assert.ok(evil.includes('&lt;img'));
});

test('#95 详情页：失败态空态与注脚同口径，ok 态保留原零命中空态', () => {
  const base = { tag: 'console', type: '', scope: '', service: '', q: '', categories: ['design'] };
  const meta = (res) => ({ total: 0, cats: null, face: faceOf(res), noteHtml: noteOf(res) });
  const failed = tagDetailHtml(base, [], {}, meta(ERR));
  assert.ok(failed.includes('data-w4tags-index-error="503"'));
  assert.ok(failed.includes('data-w4tags-empty-unknown="1"'));
  assert.ok(failed.includes('data-w4tags-retry="1"'));
  assert.ok(!failed.includes('没有带此标签的内容'));

  const ok = tagDetailHtml(base, [], {}, meta(OK_EMPTY));
  assert.ok(ok.includes('没有带此标签的内容'));
  assert.ok(!ok.includes('data-w4tags-index-error'));

  const loading = tagDetailHtml(base, [], {}, meta(LOADING));
  assert.ok(loading.includes('data-w4tags-loading="1"'));
  assert.ok(!loading.includes('没有带此标签的内容'));
});

test('#95 索引读取失败：503/fetch 异常保留原因，不返回 ok（失败不缓存）', async () => {
  const a = await loadContextIndexDocs({ contextIndex: async () => ({ ok: false, status: 503 }) });
  assert.equal(a.ok, false);
  assert.equal(a.status, 503);
  assert.equal(a.error, '503');

  const b = await loadContextIndexDocs({ contextIndex: async () => { throw new Error('fetch failed'); } });
  assert.equal(b.ok, false);
  assert.equal(b.error.includes('fetch failed'), true);

  const c = await loadContextIndexDocs({});
  assert.equal(c.ok, false);
  assert.equal(c.status, 503);
  assert.equal(c.error, 'api 缺席');
});

/** 无 DOM 环境的最小 element 桩：querySelector/innerHTML/addEventListener/isConnected。 */
function fakeEl() {
  const state = { html: '', bodyHtml: '', listeners: {}, connected: true };
  const body = {
    set innerHTML(v) { state.bodyHtml = v; },
    get innerHTML() { return state.bodyHtml; },
  };
  const el = {
    get innerHTML() { return state.html; },
    set innerHTML(v) {
      state.html = v;
      const mark = 'data-w4tags-body>';
      const i = v.indexOf(mark);
      state.bodyHtml = i >= 0 ? v.slice(i + mark.length) : '';
    },
    querySelector(sel) { return sel === '[data-w4tags-body]' ? body : null; },
    addEventListener(type, fn) { (state.listeners[type] ||= []).push(fn); },
    get isConnected() { return state.connected; },
  };
  return { el, state };
}

const flush = () => new Promise((resolve) => setImmediate(resolve));

test('#95 屏级集成：先 loading → 失败带重试 → 点重试转 ok 真空态', async () => {
  const { el, state } = fakeEl();
  let fail = true;
  let calls = 0;
  const api = { contextIndex: async () => { calls++; return fail
    ? { ok: false, status: 503 }
    : { ok: true, data: { docs: [] } }; } };
  const store = {
    kinds: () => [],
    objects: () => [],
    get: () => null,
    cachedDoc: () => null,
    staleDocs: () => [],
  };

  render(el, { store, api });
  assert.ok(state.bodyHtml.includes('data-w4tags-loading="1"'), '未加载先画 loading');
  assert.ok(!state.bodyHtml.includes('暂无标签'), 'loading 不冒充空');
  assert.ok(!state.bodyHtml.includes('暂不可读'), 'loading 不冒充失败');
  await flush();
  assert.ok(state.bodyHtml.includes('data-w4tags-index-error="503"'));
  assert.ok(state.bodyHtml.includes('data-w4tags-empty-unknown="1"'));
  assert.ok(!state.bodyHtml.includes('还没有标签：文档尚未标注任何标签。'));

  fail = false;
  const before = calls;
  for (const fn of state.listeners.click || []) {
    fn({ target: { closest: (sel) => (sel === '[data-w4tags-retry]' ? {} : null) } });
  }
  assert.ok(calls > before, '重试必须重新读索引');
  assert.ok(state.bodyHtml.includes('data-w4tags-loading="1"'), '重试先回 loading');
  await flush();
  assert.ok(state.bodyHtml.includes('data-w4tags-empty-real="1"'));
  assert.ok(state.bodyHtml.includes('暂无标签'));
  assert.ok(!state.bodyHtml.includes('data-w4tags-index-error'));
  assert.ok(!state.bodyHtml.includes('data-w4tags-retry'));
});
