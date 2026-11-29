/* verify24 —— #24 任务中心行链接语义复核：
 * 行主区=真 <a href="#/task/:id">（中键新标签/复制深链/键盘/读屏原生可达）；
 * 深链经 router 解析回同一任务 id；动作按钮不嵌在 <a> 内。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { taskIdOf, taskHref, taskRow, render } from '../src/screens/tasks.js';
import { parseHash, matchSegs } from '../src/core/router.js';

const T = { scope: 'self-recursive-core', name: 'link-probe', spec: { title: '链接探针' }, status: { phase: 'running' } };

test('#24 任务行主区真 <a href="#/task/<encoded id>">（不是 JS 绑定伪链接）', () => {
  const html = taskRow(T);
  assert.match(html, /<a class="task-main lk" href="#\/task\/self-recursive-core%2Flink-probe"/);
  assert.match(html, /title="进任务详情"/, '链接有可读目的');
  assert.ok(html.indexOf('</a>') < html.indexOf('class="task-acts"'), '动作区在 <a> 外，不嵌套交互元素');
  assert.equal((html.match(/<a /g) || []).length, 1, '行主区唯一链接');
  assert.doesNotMatch(html, /addEventListener/, '行导航不靠 JS 绑定');

  const spaced = taskRow({ taskId: 'scope/name with space' });
  assert.match(spaced, /href="#\/task\/scope%2Fname%20with%20space"/, 'id 整段单次编码');
});

test('#24 深链可直接分享：hash 解析回同一 task id', () => {
  const href = '#/' + taskHref(T);
  const segs = parseHash(href);
  const params = matchSegs('task/:id', segs);
  assert.deepEqual(segs, ['task', 'self-recursive-core/link-probe']);
  assert.equal(params.id, taskIdOf(T), '地址栏复制到新窗口=同一任务');
});

test('#24 任务中心渲染每一行都有链接；无行级 click 委托', () => {
  const el = {
    innerHTML: '', isConnected: true,
    querySelectorAll: () => [], querySelector: () => null,
  };
  const tasks = [T, { scope: 'global', name: 'second-probe', status: { phase: 'queued' } }];
  render(el, { store: { tasks: () => tasks, sessions: () => [] }, api: {}, params: {} });
  assert.equal((el.innerHTML.match(/<a class="task-main lk" href="#\/task\//g) || []).length, 2);
  assert.doesNotMatch(el.innerHTML, /data-task-row-click|onclick=/, '无伪链接行点击绑定');

  const src = readFileSync(new URL('../src/screens/tasks.js', import.meta.url), 'utf8');
  const screen = src.slice(src.indexOf('function tasksScreen'), src.indexOf('/* ---------- 最近动作'));
  assert.doesNotMatch(screen, /row\.addEventListener\('click'/, '行级 JS 点击绑定已退役');
  assert.match(screen, /data-task-cancel/, '动作区仅保留取消按钮局部监听');
});
