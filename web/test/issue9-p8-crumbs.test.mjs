// issue9-p8-crumbs.test.mjs —— #9 P1-8 深链缺上下文：会话详情页面包屑。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { sessionCrumbsHtml } from '../src/screens/chat-stream.js';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';

const chatSrc = readFileSync(fileURLToPath(new URL('../src/screens/chat.js', import.meta.url)), 'utf8');

test('#9 P1-8 面包屑：agent 名在=「会话列表 / agent」两级', () => {
  for (const field of ['agent', 'agentName', 'rootAgent']) {
    const html = sessionCrumbsHtml({ [field]: 'core-developer' }, false);
    assert.match(html, /会话列表/, '返回清单入口');
    assert.match(html, /core-developer/, '归属 agent 名（' + field + ' 兜底链）');
    assert.match(html, /data-cc-back-list/, '复用既有返回清单委托锚');
  }
});

test('#9 P1-8 面包屑：行缺席/零 agent=宿主面判别词，不编造 agent 名', () => {
  assert.match(sessionCrumbsHtml(null, true), /系统会话/);
  assert.match(sessionCrumbsHtml(null, false), /Agent 会话/);
  assert.match(sessionCrumbsHtml({}, true), /系统会话/);
});

test('#9 P1-8 详情屏骨架带面包屑槽（清单权威注水前不占断言面）', () => {
  assert.match(chatSrc, /data-cc-crumbs/, 'screenShell 面包屑槽稳定锚');
});
