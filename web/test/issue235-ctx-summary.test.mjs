/* issue235-ctx-summary.test.mjs —— #235 对话上下文引用未上屏：
 * ① 右栏 ContextPack 摘要卡有命中时含篇数/tokens/查询/kind/name/分数/why；
 * ② 空态显示后端 emptyHint（data-cc-ctx-empty），不再恒显示旧固定文案；
 * ③ refreshCtxChunks 从 CHAT.lastNodes 反向取最后一条 user 文本作为 q 传给 api.sessionContext；
 * ④ 资源清单 chunks 行紧凑显示 why/score/tokens。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  ctxSummaryHtml, dockRailHtml, lastUserQuery, refreshCtxChunks, resourceListHtml,
} from '../src/screens/chat-dock.js';
import { CHAT } from '../src/screens/chat-state.js';
import { createApi } from '../src/core/api.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

const OLD_EMPTY = '暂无相关文档或上下文——会话产生引用后会在这里出现。';

function resetChat() {
  CHAT.sessionId = 's-235';
  CHAT.lastNodes = [];
  CHAT.refs = {};
  CHAT.refsChunks = [];
  CHAT.ctxAssembly = null;
  CHAT.ctxSummary = {
    query: { text: '', tags: [] }, tokens: null, emptyReason: '', emptyHint: '',
    indexCount: 0, indexVersion: 0, tagSigSource: 'none', chunks: [], chunkCount: 0,
  };
}

function fakeEl() {
  return { isConnected: true, querySelector: () => null };
}

test('#235 摘要卡有命中：篇数/tokens/查询词/tag/kind/name/分数/why 全在', () => {
  assert.match(dockRailHtml(), /data-cc-ctx-summary/, 'dockRailHtml 在资源 chip 下留摘要卡容器');
  const html = ctxSummaryHtml({
    query: { text: '页面布局怎么调', tags: ['ui'] },
    tokens: 123,
    indexCount: 12,
    tagSigSource: 'derived',
    chunks: [
      { kind: 'Rule', name: 'ui-doc', score: 87.4, why: 'tag 命中 ui' },
      { kind: 'Doc', name: 'style-guide', score: 62.1, why: '标题/关键词重合' },
    ],
  });
  assert.match(html, /data-cc-ctx-summary-card/, '摘要卡稳定锚');
  assert.match(html, /data-cc-dock-drawer/, '摘要卡可点开资源抽屉（复用 data 属性绑定）');
  assert.match(html, /上下文候选 2 篇/, '候选篇数');
  assert.match(html, /约 123 tokens/, '预算占用（候选粗估）');
  assert.match(html, /查询「页面布局怎么调」/, '查询词回显');
  assert.match(html, /tag: ui/, '派生 tag 可见');
  assert.match(html, /规则/, '候选 kind（#292：人话词形，Rule→规则）');
  assert.match(html, /ui-doc/, '候选 name');
  assert.match(html, /style-guide/, '第二条候选也在');
  assert.match(html, /87\.4/, '分数保留一位小数');
  assert.match(html, /tag 命中 ui/, '命中原因 why');
  assert.match(html, /以上是本轮对话找到的参考内容/, '#9 P1-5：实现术语上屏转译成用户语言');
  assert.match(html, /候选检索 · 索引 TopK/, '#9 P1-5：原词形不抹掉——收进 title（排障仍可达）');
});

test('#235 摘要卡空态：显示后端 emptyHint + data-cc-ctx-empty，不再静默 ×0', () => {
  const html = ctxSummaryHtml({
    query: { text: 'zzz', tags: ['engine'] },
    tokens: null,
    chunks: [],
    emptyReason: 'no-hit',
    emptyHint: '未命中任何文档（索引 12 篇）',
    indexCount: 12,
  });
  assert.match(html, /data-cc-ctx-empty="no-hit"/, '空态稳定锚（原因可判定）');
  assert.match(html, /未命中任何文档（索引 12 篇）/, '显示 no-hit 原因');
  assert.match(html, /索引 12 篇/, '附带索引规模');
  assert.doesNotMatch(html, /上下文候选 0 篇/, '不把空态伪装成 0 篇候选');
});

test('#235 lastUserQuery：反向取最后一条 user 文本（trim + rune 截断 500）', () => {
  assert.equal(lastUserQuery([]), '');
  assert.equal(lastUserQuery([
    { kind: 'assistant', text: '先看文档' },
    { kind: 'user', text: '旧问题' },
    { kind: 'assistant', text: '答' },
    { kind: 'user', text: '  最新问题  ' },
    { kind: 'tool', text: 'tool output' },
  ]), '最新问题');
  const long = lastUserQuery([{ kind: 'user', text: '界'.repeat(600) }]);
  assert.equal(Array.from(long).length, 500, '按 rune 截断 500');
});

test('#235 refreshCtxChunks：把最后一条 user 文本作为第二个参数传给 api.sessionContext', async () => {
  resetChat();
  CHAT.lastNodes = [
    { kind: 'assistant', text: '旧答' },
    { kind: 'user', text: '  页面布局怎么调  ' },
  ];
  let captured = null;
  const prevWindow = globalThis.window;
  globalThis.window = {
    __CC_CONSOLE_CTX__: {
      api: {
        async sessionContext(...args) {
          captured = args;
          return {
            ok: true,
            status: 200,
            data: {
              pack: {
                query: { text: '页面布局怎么调', tags: ['ui'] },
                tokens: 42,
                emptyReason: '',
                emptyHint: '',
                indexCount: 9,
                indexVersion: 3,
                tagSigSource: 'derived',
                degraded: true,
                chunks: [{
                  kind: 'Rule', scope: 'core_system', name: 'ui-doc', title: '页面布局规范',
                  score: 88.2, why: 'tag 命中 ui', ref: 'Rule/core_system/ui-doc#index',
                  hash: 'rv:7', tokens: 21,
                }],
              },
            },
          };
        },
      },
    },
  };
  try {
    await refreshCtxChunks(fakeEl());
  } finally {
    globalThis.window = prevWindow;
  }
  assert.deepEqual(captured, ['s-235', '页面布局怎么调'], 'q=最后一条 user 文本，随第二个参数传给会话上下文读面');
  assert.equal(CHAT.ctxSummary.query.text, '页面布局怎么调', 'pack.query 存进 CHAT.ctxSummary');
  assert.deepEqual(CHAT.ctxSummary.query.tags, ['ui']);
  assert.equal(CHAT.ctxSummary.tokens, 42, 'pack.tokens 存进 CHAT.ctxSummary');
  assert.equal(CHAT.ctxSummary.indexCount, 9, 'pack.indexCount 存进 CHAT.ctxSummary');
  assert.equal(CHAT.ctxSummary.tagSigSource, 'derived');
  assert.equal(CHAT.ctxSummary.chunkCount, 1);
  assert.equal(CHAT.refsChunks[0].name, 'ui-doc', 'CHAT.refsChunks 保持 chunks 原义');
  assert.equal(CHAT.refsChunks[0].title, '页面布局规范', 'chunk 补 title');
  assert.equal(CHAT.refsChunks[0].tokens, 21, 'chunk 补 tokens');
  assert.equal(CHAT.refsChunks[0].ctx, true, 'chunk 标记用于资源清单元信息');
});

test('#235 refreshCtxChunks：面未接线给可见原因，不静默 ×0', async () => {
  resetChat();
  CHAT.lastNodes = [{ kind: 'user', text: '有问句' }];
  const prevWindow = globalThis.window;
  globalThis.window = {};
  try {
    await refreshCtxChunks(fakeEl());
  } finally {
    globalThis.window = prevWindow;
  }
  assert.equal(CHAT.ctxSummary.emptyReason, 'face-absent');
  assert.match(CHAT.ctxSummary.emptyHint, /上下文读面未接线/);
  assert.match(ctxSummaryHtml(CHAT.ctxSummary), /data-cc-ctx-empty="face-absent"/);
});

test('#235 资源清单 chunks 行紧凑显示 why/score/tokens', () => {
  resetChat();
  const html = resourceListHtml({
    chunks: [{
      kind: 'Rule', scope: 'core_system', name: 'ui-doc', score: 91.2,
      why: '标题/关键词重合', tokens: 42, ctx: true,
    }],
  }, false);
  assert.match(html, /ui-doc/);
  assert.match(html, /标题\/关键词重合/, 'why 可见');
  assert.match(html, /91\.2/, 'score 一位小数');
  assert.match(html, /42 tok/, 'tokens 可见');
});

test('#235 资源清单空态：优先显示当前 emptyHint，无原因才用旧兜底文案', () => {
  resetChat();
  CHAT.ctxSummary.emptyHint = '索引未就绪（0 篇文档）——先同步文档库';
  const html = resourceListHtml({}, false);
  assert.match(html, /索引未就绪（0 篇文档）——先同步文档库/, '显示具体原因');
  assert.doesNotMatch(html, new RegExp(OLD_EMPTY), '不再显示固定旧文案');

  CHAT.ctxSummary.emptyHint = '';
  const fallback = resourceListHtml({}, false);
  assert.match(fallback, new RegExp(OLD_EMPTY), '无原因才回落旧兜底文案');
});

test('#235 api.sessionContext 可选 q：非空才加 ?q=（encodeURIComponent）', async () => {
  const seen = [];
  const orig = globalThis.fetch;
  globalThis.fetch = async (url) => {
    seen.push(String(url));
    return { ok: true, status: 200, text: async () => '{"pack":{}}' };
  };
  try {
    const api = createApi();
    await api.sessionContext('s-1');
    await api.sessionContext('s-1', '  页面 布局  ');
    assert.deepEqual(seen, [
      '/v1/sessions/s-1/context',
      '/v1/sessions/s-1/context?q=' + encodeURIComponent('页面 布局'),
    ]);
  } finally {
    globalThis.fetch = orig;
  }
});
