/* issue239-builtin-chrome.test.mjs —— #239 内置会话（core-sessionchat）隐藏 dsh 专有 chrome。
 * 验收锚：内置会话不渲染 Agent 流程三段卡/「N 步完成」步数/预算行/资源 ×0；
 * 宿主会话（有 __CC.chatFaces 或 source 非 core-sessionchat）行为零变化。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';

import { CHAT, isBuiltinSession } from '../src/screens/chat-state.js';
import { paintStageTabs } from '../src/screens/chat-stage.js';
import { dockRailHtml, paintDock } from '../src/screens/chat-dock.js';
import { mountSessionStages } from '../src/screens/session-stages.js';

function resetChat() {
  CHAT.builtin = false;
  CHAT.sessionSource = '';
  CHAT.sessionId = 'sc-1';
  CHAT.stageTab = 2;
  CHAT.stageScheme = [];
  CHAT.stageLabels = [];
  CHAT.stageWritebacks = [];
  CHAT.lastNodes = [];
  CHAT.refs = { docs: [], files: [], chunks: [] };
  CHAT.refsChunks = [];
  CHAT.state = null;
  CHAT.dockTabs = [];
  CHAT.dockActive = '';
}

function fakeStageEl() {
  const slot = { innerHTML: 'Agent 流程现读中…', hidden: false };
  const panel = { innerHTML: 'old', hidden: false };
  const count = { textContent: '×0', hidden: false };
  const el = {
    attrs: {},
    setAttribute(k, v) { this.attrs[k] = String(v); },
    removeAttribute(k) { delete this.attrs[k]; },
    querySelector(sel) {
      if (sel === '[data-cc-stage-slot]') return slot;
      if (sel === '[data-stages-panel]') return panel;
      if (sel === '[data-cc-dock-count]') return count;
      return null;
    },
    querySelectorAll() { return []; },
  };
  return { el, slot, panel, count };
}

test('#239 判别：core-sessionchat / 无宿主面=内置；显式其他 source=宿主', () => {
  assert.equal(isBuiltinSession({ source: 'core-sessionchat' }), true);
  assert.equal(isBuiltinSession({ hostFaces: false }), true);
  assert.equal(isBuiltinSession({ hostFaces: true }), false);
  assert.equal(isBuiltinSession({ hostFaces: false, source: 'dsh-agent' }), false, '显式宿主 source 优先');
  assert.equal(isBuiltinSession({}), false, '无信号不臆测');
});

test('#239 内置会话：三段槽清空（无 Agent 流程/0 步完成），宿主会话照旧渲染', () => {
  resetChat();
  const { el, slot } = fakeStageEl();
  CHAT.builtin = true;
  paintStageTabs(el);
  assert.equal(slot.innerHTML, '', '内置会话阶段槽零内容');
  assert.equal(slot.hidden, true);
  assert.equal(el.attrs['data-cc-builtin'], '1', '内置会话显式标记（部署同步闸锚）');

  resetChat();
  const host = fakeStageEl();
  paintStageTabs(host.el);
  assert.match(host.slot.innerHTML, /data-stage-bar/, '宿主会话保留阶段条');
  assert.match(host.slot.innerHTML, /步完成/, '宿主会话保留步数词形');
  assert.equal(host.slot.hidden, false);
  assert.equal(host.el.attrs['data-cc-builtin'], undefined, '宿主会话不落内置标记');
});

test('#239 内置会话：右栏 Agent 流程卡不挂载/不清空缓存复活；宿主照常走挂载', async () => {
  resetChat();
  CHAT.builtin = true;
  const { el, panel } = fakeStageEl();
  await mountSessionStages(el, null);
  assert.equal(panel.innerHTML, '');
  assert.equal(panel.hidden, true);
});

test('#239 内置会话：资源零引用=空态（不写 ×0）；有引用照常计数；宿主恒 ×N', () => {
  resetChat();
  CHAT.builtin = true;
  assert.doesNotMatch(dockRailHtml(), /×0/, '初始骨架也不写 ×0');
  const { el, count } = fakeStageEl();
  paintDock(el);
  assert.equal(count.textContent, '');
  assert.equal(count.hidden, true);

  resetChat();
  CHAT.builtin = true;
  CHAT.refs = { docs: [{ kind: 'Doc', scope: 'global', name: 'a' }], files: [], chunks: [] };
  const withRef = fakeStageEl();
  paintDock(withRef.el);
  assert.equal(withRef.count.textContent, '×1');
  assert.equal(withRef.count.hidden, false);

  resetChat();
  const host = fakeStageEl();
  paintDock(host.el);
  assert.equal(host.count.textContent, '×0', '宿主会话保持既有 ×0 词形');
});
