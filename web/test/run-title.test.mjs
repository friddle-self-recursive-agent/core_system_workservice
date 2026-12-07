import test from 'node:test';
import assert from 'node:assert/strict';
import { runDisplayTitle, runTitleSecondary, runTitleHtml, runManualBadge } from '../src/screens/run-title.js';
import { ensureLocale } from '../src/core/i18n.js';

test('#339 runDisplayTitle：title 优先，缺席回退 workflow@target（裸 id 不当主标题）', async () => {
  await ensureLocale('zh').catch(() => {});
  assert.equal(runDisplayTitle({ title: '#339 缺任务名', workflow: 'gh-issue-trigger', target: 'x' }), '#339 缺任务名');
  assert.equal(runDisplayTitle({ workflow: 'wf', target: 'dev-loop', run: 7 }), 'wf@dev-loop');
  assert.equal(runDisplayTitle({ workflow: 'wf', involved: 'Document/core/手册', run: 7 }), 'wf@Document/core/手册');
  assert.equal(runDisplayTitle({ workflow: 'wf', run: 7 }), 'wf@#7');
  assert.equal(runDisplayTitle(null), '');
});

test('#339 runTitleSecondary/runTitleHtml：次要小字 wf #run + manual 徽标 + 右键锚属性', async () => {
  await ensureLocale('zh').catch(() => {});
  assert.equal(runTitleSecondary({ workflow: 'wf', run: 5 }), 'wf #5');
  const html = runTitleHtml({ title: '修复审批链路', titleSource: 'manual', workflow: 'wf', run: 5 });
  assert.match(html, /data-run-title="1"/);
  assert.match(html, /data-run="5"/);
  assert.match(html, /已手动重命名/);
  assert.match(html, /wf #5/);
  assert.equal(runManualBadge({ titleSource: 'auto' }), '');
});
