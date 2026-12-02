/* issue244-publish-evidence.test.mjs —— #244 Publishing 派发失败证据机械回归：
 * 失败行显示原因 + 可展开的结构化证据（connector/op/params/HTTP 错误），空证据不编造，
 * 证据 HTML 转义，展开入口带 data-nogo（不误触整行跳转）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { wfFailureHtml, wfRunRowHtml } from '../src/screens/workflow-runs-ui.js';

const ev = '{"connector":"connectops-gh","op":"workflow-dispatch","params":{"workflow":"build-image.yml","ref":"main"},"error":"github REST: HTTP 504（gateway timeout）"}';

test('#244 无失败原因/证据=零 DOM（不编造）', () => {
  assert.equal(wfFailureHtml({ workflow: 'wf', run: 1, status: 'running' }), '');
  assert.equal(wfFailureHtml(null), '');
});

test('#244 失败原因人话随行；证据可展开且带防跳标记', () => {
  const html = wfFailureHtml({
    failureReason: 'connectops 挂起重试后仍无回执（05:41:14）',
    failureEvidence: ev,
    failurePhase: 'Publishing',
  });
  assert.match(html, /失败原因：Publishing · connectops 挂起重试后仍无回执/);
  assert.match(html, /<details class="wf-fail-ev" data-wf-fail-evidence="1" data-nogo="1">/);
  assert.match(html, /<summary class="small">失败证据<\/summary>/);
  assert.match(html, /workflow-dispatch/);
  assert.match(html, /build-image\.yml/);
  assert.match(html, /HTTP 504/);
});

test('#244 证据转义（错误响应体不注入 DOM）', () => {
  const html = wfFailureHtml({ failureReason: '派发失败', failureEvidence: '<script>alert(1)</script>' });
  assert.ok(!html.includes('<script>'), '原始标签必须转义');
  assert.match(html, /&lt;script&gt;/);
});

test('#244 运行行内挂载失败证据（不是独立横幅）', () => {
  const row = wfRunRowHtml({
    workflow: 'gh-issue-trigger', run: 1089, phase: 'Publishing', status: 'failed',
    failureReason: 'connectops 挂起重试后仍无回执', failureEvidence: ev, failurePhase: 'Publishing',
  });
  assert.match(row, /data-wf-fail-evidence="1"/);
  assert.match(row, /failure|失败原因/);
  assert.match(row, /#1089/);
});
