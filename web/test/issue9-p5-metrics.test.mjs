// issue9-p5-metrics.test.mjs —— #9 P1-5 无意义指标收敛：tokens 噪音段不渲染 + 实现术语转译。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { ctxSummaryHtml } from '../src/screens/chat-dock.js';
import { CHAT } from '../src/screens/chat-state.js';

test('#9 P1-5 tokens>0 仍可见（预算占用是有用信息）', () => {
  const html = ctxSummaryHtml({
    query: { text: '', tags: [] }, tokens: 456,
    chunks: [{ kind: 'Doc', name: 'a-doc', score: 1.2, why: '命中' }],
  });
  assert.match(html, /约 456 tokens/);
});

test('#9 P1-5 tokens=0/缺席：整段不出——「约 0 tokens」「tokens —」两词形都绝迹', () => {
  for (const tokens of [0, null, undefined]) {
    const html = ctxSummaryHtml({
      query: { text: '', tags: [] }, tokens,
      chunks: [{ kind: 'Doc', name: 'a-doc', score: 1.2, why: '命中' }],
    });
    assert.ok(!/tokens/.test(html), 'tokens=' + tokens + ' 时零 tokens 词形');
  }
});

test('#9 P1-5 实现术语上屏转译：用户语言在版面，原词形只进 title', () => {
  const html = ctxSummaryHtml({
    query: { text: '', tags: [] }, tokens: 10,
    chunks: [{ kind: 'Doc', name: 'a-doc', score: 1.2, why: '命中' }],
  });
  const plain = html.replace(/<[^>]+>/g, ' ');
  assert.match(plain, /以上是本轮对话找到的参考内容/, '用户语言上屏');
  assert.ok(!/TopK|装配包|候选检索/.test(plain), '实现术语不占用户版面');
  assert.match(html, /title="[^"]*候选检索 · 索引 TopK/, '原词形收进 title 不静默抹掉');
});
