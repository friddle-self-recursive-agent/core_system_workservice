// headless-chat.test.mjs —— #51 run→session 下钻：headless 执行会话复用 chat 管线 +
// 问人「通知+审批」双默认工具如实呈现 + run 详情 sessionId 行可点进会话视图。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { askHumanOf, askHumanHtml, renderHeadlessTranscript, headlessShellHtml, HEADLESS_PROFILE } from '../src/screens/headless_chat.js';
import { wfHeadlessChip, wfRunNodesHtml } from '../src/screens/workflows.js';

test('askHumanOf：通知+审批双默认工具识别（事件真带标记才认，不编造）', () => {
  const ev = { seq: 3, type: 'agent/ask', data: { question: '要不要 apply?', notified: true, needsApproval: true } };
  const a = askHumanOf(ev);
  assert.equal(a.notified, true);
  assert.equal(a.approval, true);
  assert.equal(a.question, '要不要 apply?');
  assert.equal(askHumanOf({ seq: 1, type: 'assistant/message', data: {} }), null);
});

test('askHumanHtml：双默认工具如实呈现（通知已送达 + 审批待处理）', () => {
  const html = askHumanHtml({ seq: 3, type: 'agent/ask', data: { question: '确认 PLAN？', notified: true, approval: true } });
  assert.match(html, /通知已送达/);
  assert.match(html, /审批待处理/);
  assert.match(html, /确认 PLAN/);
  assert.equal(askHumanHtml({ seq: 1, type: 'assistant/message', data: {} }), '');
});

test('renderHeadlessTranscript：复用 chat.js 管线（assistant 气泡）+ ask 行 + painted 增量', () => {
  const events = [
    { seq: 1, type: 'assistant/message', data: { content: [{ type: 'text', text: '分析完毕' }] } },
    { seq: 2, type: 'agent/ask', data: { question: '确认改哪份文档？', notified: true, approval: true } },
  ];
  const out = renderHeadlessTranscript(events);
  assert.match(out.html, /chat-msg-ai/, '复用 chat-views.nodeHtml 渲染助手气泡');
  assert.match(out.html, /headless-ask/, 'ask-human 行卡在册');
  assert.match(out.html, /分析完毕/);
  const again = renderHeadlessTranscript(events, out.painted);
  assert.equal(again.html, '', 'painted 续绘=零重复节点');
});

test('headlessShellHtml / HEADLESS_PROFILE：执行档标识与渲染容器在册', () => {
  const html = headlessShellHtml('session-abc');
  assert.equal(HEADLESS_PROFILE, 'headless');
  assert.match(html, /data-cc-col/);
  assert.match(html, /session-abc/);
  assert.match(html, /headless/);
});

test('wfHeadlessChip：仅真 session-* 给下钻入口；taskId 不冒充', () => {
  assert.match(wfHeadlessChip('session-real-1'), /data-go="headless\/session-real-1"/);
  assert.equal(wfHeadlessChip('a/b'), '');
  assert.equal(wfHeadlessChip(''), '');
});

test('wfRunNodesHtml：run 详情会话锚行含「下钻会话」入口（可点进 headless 视图）', () => {
  const run = {
    phase: 'Executing', phases: ['Executing'], involved: 'Task/s/x',
    history: [{ from: 'Idle', to: 'Executing', on: 'service-spawn', sessionId: 'session-run-1' }],
  };
  const html = wfRunNodesHtml(run, null, []);
  assert.match(html, /data-go="session\/session-run-1"/, '人会话屏链接仍在');
  assert.match(html, /data-go="headless\/session-run-1"/, 'run→session 下钻链接在册');
});
