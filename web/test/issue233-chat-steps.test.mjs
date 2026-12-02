/* issue233-chat-steps.test.mjs —— #233 对话过程三段式步骤骨架。
 * 验收锚：① 节点切 S1 背景装配 / S2 任务执行（按用户消息分轮）/ S3 整理复盘；
 * ② step 头报真实计数（12 条命令 + 产出：3 文件 + 1 commit，缺席不编造）；
 * ③ 产出单独成区（文件/文档可点、commit 短 sha）；④ 命令默认折叠为一行（命令名+首行输出）；
 * ⑤ 统一状态条（进行中/失败/完成 + 停止/继续/重试）；⑥ 工具终态变化会重绘折叠（不再 78 条平铺）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { stepGroupsOf, stepStatusOf } from '../src/screens/chat-nodes.js';
import { stepCardHtml, renderTranscriptBody, stepOutputsOf, commandRowHtml } from '../src/screens/chat-views.js';
import { stageTabsHtml, stageTabModel, elapsedCompact } from '../src/screens/chat-stage.js';
import { applyIncremental } from '../src/screens/chat-stream.js';
import { CHAT } from '../src/screens/chat-state.js';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');

function sampleNodes() {
  const rows = [
    { kind: 'notice', seq: 1, title: '上下文注入', text: '背景装配' },
    { kind: 'user', seq: 2, text: '创建一个 workflow' },
    { kind: 'assistant', seq: 3, text: '开始执行' },
  ];
  for (let i = 0; i < 11; i += 1) {
    rows.push({ kind: 'tool', seq: 10 + i, name: 'bash', title: '运行命令', state: i === 0 ? 'running' : 'ok',
      args: JSON.stringify({ command: 'echo ' + i }), result: 'line ' + i + '\nsecond line' });
  }
  rows.push({ kind: 'tool', seq: 30, name: 'bash', title: '运行命令', state: 'ok',
    args: JSON.stringify({ command: 'git commit -m "feat: step"' }), result: '[main abc1234] feat: step' });
  rows.push({ kind: 'tool', seq: 31, name: 'write', title: '写入', state: 'ok', summary: 'web/a.js' });
  rows.push({ kind: 'tool', seq: 32, name: 'edit', title: '编辑', state: 'ok', summary: 'web/b.js' });
  rows.push({ kind: 'tool', seq: 33, name: 'write', title: '写入', state: 'ok', summary: 'web/c.js' });
  rows.push({ kind: 'turntail', seq: 34, reason: 'completed', durationMs: 1200 });
  rows.push({ kind: 'system', seq: 35, text: 'writeback filesTouched=a,b verdict=done' });
  return rows;
}

test('#233 ①：节点切三段（S1 注入 / S2 按用户消息分轮 / S3 末轮后系统行）', () => {
  const groups = stepGroupsOf(sampleNodes());
  assert.deepEqual(groups.map((g) => g.stage), [1, 2, 3], 'S1/S2/S3 三段');
  assert.equal(groups[1].key, 's2-1');
  assert.equal(groups[1].commands.length, 12, '12 条 bash 命令');
  assert.equal(groups[1].files.length, 3, '3 个写文件');
  assert.equal(groups[1].commits.length, 1, '1 个 commit');
  assert.equal(groups[1].commits[0].short, 'abc1234', 'commit 短 sha 从结果行提取');
  assert.equal(groups[1].status, 'running', '有运行中工具=进行中');
  assert.equal(stepStatusOf([{ kind: 'tool', state: 'error', name: 'bash' }, { kind: 'turntail', reason: 'completed' }]), 'failed');
});

test('#233 ②③：step 头「S2 任务执行 · 12 条命令 · 产出：3 文件 + 1 commit」，产出单独成区可点', () => {
  const step = stepGroupsOf(sampleNodes())[1];
  const html = stepCardHtml(step, null);
  assert.match(html, /data-step="s2-1"/);
  assert.match(html, /S2/);
  assert.match(html, /任务执行/);
  assert.match(html, /12 条命令/);
  assert.match(html, /产出：3 文件 \+ 1 commit/, 'step 头产出计数');
  assert.match(html, /data-step-out="s2-1"/, '产出单独成区');
  assert.match(html, /data-cc-doc-ref="file"[^>]*data-cc-doc-path="web\/a\.js"/, '文件产出可点');
  assert.match(html, /commit abc1234/, 'commit 短 sha 可见');
  assert.match(html, /chat-step-tools/, '命令折叠进所属 step');
  const outs = stepOutputsOf(step);
  assert.equal(outs.files.length, 3);
  assert.equal(outs.commits.length, 1);
});

test('#233 ④：命令行默认折叠为一行（命令名 + 首行输出），不刷屏', () => {
  const cmd = { kind: 'tool', seq: 1, name: 'bash', title: '运行命令', state: 'ok', result: 'first line\nsecond line' };
  const html = commandRowHtml(cmd);
  assert.match(html, /^<details class="chat-cmd"/, '单条命令=折叠 details');
  assert.match(html, /运行命令/);
  assert.match(html, /first line/);
  assert.doesNotMatch(html.split('</summary>')[0], /second line/, '收起态只显示首行');
  assert.match(html, /second line/, '展开体保留完整输出');
});

test('#233 ⑤：统一状态条——进行中/已用+停止；失败=原因+重试；完成=3/3', () => {
  const model = stageTabModel({ ctxReady: true, running: true, writebacks: [] });
  const running = stageTabsHtml(model, 2, null, { running: true, stage: 2, elapsedMs: 13 * 60000 });
  assert.match(running, /data-cc-chat-status/);
  assert.match(running, /进行中 · 第 2\/3 步/);
  assert.match(running, /已用 13m/);
  assert.match(running, /data-cc-chat-stop/, '进行中=停止按钮');
  assert.doesNotMatch(running, /data-cc-chat-continue/, '进行中不给继续');

  const failed = stageTabsHtml(stageTabModel({ ctxReady: true, running: false, writebacks: [] }), 2, null,
    { running: false, failed: true, stage: 2, reason: '运行命令 失败：boom' });
  assert.match(failed, /失败 · 第 2\/3 步/);
  assert.match(failed, /原因：运行命令 失败：boom/);
  assert.match(failed, /data-cc-chat-continue/, '失败=重试');
  assert.match(failed, />重试</);

  const done = stageTabsHtml(stageTabModel({ ctxReady: true, running: false,
    writebacks: [{ resource: 'Doc/global/x', at: '2026-12-02T00:00:00Z' }] }), 3, null,
    { running: false, failed: false, done: 3, stage: 3 });
  assert.match(done, /已完成 · 第 3\/3 步/);
  assert.equal(elapsedCompact(45 * 1000), '45s');
  assert.equal(elapsedCompact(13 * 60000), '13m');
  assert.equal(elapsedCompact(65 * 60000), '1h 5m');
});

function fakeApplyEl() {
  const col = {
    _html: '',
    get innerHTML() { return this._html; },
    set innerHTML(v) { this._html = v; },
    querySelectorAll: () => [],
    querySelector: () => null,
  };
  const box = { querySelector: (sel) => (sel === '[data-cc-col]' ? col : null), scrollHeight: 100, scrollTop: 100, clientHeight: 100 };
  const el = {
    isConnected: true,
    querySelector(sel) { return sel === '[data-cc-tr]' ? box : null; },
  };
  return { el, col };
}

test('#233 ⑥：工具「运行中→已结束」会重绘折叠（旧增量只 append，78 条永远平铺）', () => {
  for (const k of ['sessionId', 'readOnly', 'pending', 'failed', 'sending', 'state', 'lastSeq', 'painted', 'lastNodes', 'refs', 'paintRefs', 'renderSig']) {
    if (k === 'pending' || k === 'failed') CHAT[k] = [];
    else if (k === 'painted') CHAT[k] = new Set();
    else if (k === 'lastNodes' || k === 'refs') CHAT[k] = {};
    else if (k === 'lastSeq') CHAT[k] = 0;
    else if (k === 'sending' || k === 'readOnly') CHAT[k] = false;
    else CHAT[k] = '';
  }
  const nodes = [
    { kind: 'user', seq: 1, text: '做任务' },
    { kind: 'tool', seq: 2, name: 'bash', title: '运行命令', state: 'running', result: 'partial' },
  ];
  CHAT.lastNodes = nodes;
  const { el, col } = fakeApplyEl();
  applyIncremental(el, nodes);
  assert.match(col.innerHTML, /chat-step/, '首绘=step 卡');
  assert.match(col.innerHTML, /data-step="s2-1"/);
  assert.match(col.innerHTML, /chat-step-tools/, '命令进折叠区');
  const before = col.innerHTML;

  const settled = [nodes[0], { ...nodes[1], state: 'ok', result: 'done' }];
  CHAT.lastNodes = settled;
  applyIncremental(el, settled);
  assert.notEqual(col.innerHTML, before, '终态变化触发重绘');
  assert.match(col.innerHTML, /chat-step-tools/, '终态后仍在 step 折叠区（不平铺）');
  assert.match(col.innerHTML, /data-cc-chat-status|chat-step/, '步骤骨架保持');
});

test('#233 渲染总入口：renderTranscriptBody 零节点=空串（空态由既有 emptyState 负责）', () => {
  assert.equal(renderTranscriptBody([]), '');
  assert.match(renderTranscriptBody(sampleNodes()), /chat-step/);
});

test('#239×#233：内置会话 flat=只有对话节点，不渲染三段 step 卡；宿主仍走 step', () => {
  const rows = [
    { kind: 'user', seq: 1, text: '你好' },
    { kind: 'assistant', seq: 2, text: '在的' },
  ];
  const flat = renderTranscriptBody(rows, { flat: true });
  assert.doesNotMatch(flat, /chat-step|data-step=/, '内置会话不编造三段执行结构');
  assert.match(flat, /chat-msg-user/);
  assert.match(flat, /chat-msg-ai/);
  const host = renderTranscriptBody(rows);
  assert.match(host, /chat-step/);
  assert.match(host, /data-step="s2-1"/);
});
