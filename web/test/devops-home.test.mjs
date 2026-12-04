// devops-home.test.mjs —— devops 工作台首页（Chat + 能干啥）验收：2026-12-04 用户令
// 「首页也是一致的也是 Chat 加能干啥；知识内核注入 workflow；弄一个 devops-core-agent 的 scheme 调用；
//   注入的文档和规则就是 devops scope 默认相关的（不限死，但为区分）」。
import { test } from 'node:test';
import assert from 'node:assert/strict';
import {
  DEVOPS_AGENT, DEVOPS_SCOPE, DEVOPS_ENTRIES, DEVOPS_HOME_ROUTE,
  parseAgentSpec, knowledgeChipHtml, entriesHtml, composerHtml, shellHtml,
  submitDevopsHome,
} from '../src/screens/devops-home.js';

const AGENT_CONTENT = `apiVersion: core/v1
kind: Agent
metadata: {name: devops-core-agent, scope: global}
spec:
  runtime: dsh
  defaultProvider: openai-default
  globalRuleRefs: [rule/rule_eng, rule/rule_ux]
  refs: [Workflow/builtin-devops-core, systems/devops/docs/sre-metrics.md]
  docsPolicy:
    read:
      - devops/**
    onDemand: true
  eventScopes: [devops]
  defaultTasks:
    - 这台机器现在有没有事？
    - 磁盘快满了怎么处置？
`;

function agentRes(content = AGENT_CONTENT) {
  return { ok: true, status: 200, data: { content } };
}

function fakeEl(boxes = {}) {
  const map = {
    '[data-dv-text]': { value: '', addEventListener: () => {}, focus: () => {} },
    '[data-dv-send]': { disabled: false, addEventListener: () => {} },
    '[data-dv-note]': { textContent: '' },
    ...boxes,
  };
  return {
    innerHTML: '',
    querySelector: (sel) => map[sel] || null,
    addEventListener: () => {},
    contains: () => true,
  };
}

/* ---------- 身份与入口 ---------- */

test('身份三处同名同源：路由词 / agent / scope', () => {
  assert.equal(DEVOPS_HOME_ROUTE, 'devops-home');
  assert.equal(DEVOPS_AGENT, 'devops-core-agent');
  assert.equal(DEVOPS_SCOPE, 'devops');
});

test('能干啥=devops 域四个面；工作流运行卡就地内嵌不跳转（2026-12-04 用户裁决）', () => {
  const html = entriesHtml();
  const routes = [...html.matchAll(/data-go="([^"]+)"/g)].map((m) => m[1]);
  assert.deepEqual(routes, DEVOPS_ENTRIES.filter((e) => !e.inline).map((e) => e.route));
  assert.deepEqual(routes, ['devops-sre', 'magpie-metric', 'devops-usage'], '工作流运行卡不再 data-go 跳 #/workflows');
  assert.match(html, /data-dv-wf-entry/, '工作流运行卡=就地内嵌入口');
  assert.match(html, /这台机器/);
  assert.match(html, /工作流运行/);
  assert.match(html, /devops 域工作流与运行记录（就地查看）/, '描述改为就地查看');
});

test('版型与主首页一致：大 composer + 示例 chips + 提示位', () => {
  const html = composerHtml([]);
  assert.match(html, /class="home-box/);
  assert.match(html, /data-dv-text/);
  assert.match(html, /data-dv-send/);
  assert.match(html, /data-dv-note/);
  assert.match(html, /data-dv-sample=/, '兜底三问在册');
  assert.match(shellHtml(), /devops 工作台/);
  const shell = shellHtml();
  assert.match(shell, /data-dv-kb-slot/, '知识内核位在册');
  /* 结论先说：体检条在输入框之前（打开这一页先看有没有事，再决定问什么）。 */
  assert.ok(shell.indexOf('data-dv-facts') < shell.indexOf('data-dv-box'), '体检条先于 composer');
});

/* ---------- 知识内核（Agent 声明的投影） ---------- */

test('parseAgentSpec：flow/block 两种列表都认，refs 拆成流程与文档', () => {
  const spec = parseAgentSpec(agentRes().data);
  assert.deepEqual(spec.rules, ['rule/rule_eng', 'rule/rule_ux']);
  assert.deepEqual(spec.workflows, ['Workflow/builtin-devops-core'], 'Workflow/ 前缀=流程');
  assert.deepEqual(spec.docs, ['systems/devops/docs/sre-metrics.md', 'devops/**'], 'refs 其余 + docsPolicy.read 都是文档');
  assert.deepEqual(spec.events, ['devops']);
  assert.equal(spec.tasks.length, 2, '块式列表识别');
});

test('知识内核条：ok 显示四类锚计数；声明缺席/为空各自显式提示', () => {
  const ok = knowledgeChipHtml(agentRes());
  assert.match(ok, /data-dv-kb="ok"/);
  assert.match(ok, /知识内核 · devops-core-agent/);
  assert.match(ok, /流程 1 · 规则 2 · 文档 2 · 事件域 1/);
  assert.match(ok, /Workflow\/builtin-devops-core/);

  const absent = knowledgeChipHtml({ ok: false, status: 404, error: 'not found' });
  assert.match(absent, /data-dv-kb="absent"/);
  assert.match(absent, /知识内核未接入/);
  assert.match(absent, /按普通模式回答/, '不假装已注入');

  const empty = knowledgeChipHtml(agentRes('spec:\n  runtime: dsh\n'));
  assert.match(empty, /data-dv-kb="empty"/);
  assert.match(empty, /知识内核为空/);
});

/* ---------- scheme 调用：建会话必须带 agent+scope ---------- */

test('发送=scheme 调用：create 带 {agent,scope} → send → 进会话屏', async () => {
  const prev = globalThis.window;
  const calls = { create: [], send: [] };
  globalThis.window = {
    __CC: {
      chatFaces: {
        sessions: async () => ({ status: 200, data: { items: [] } }),
        create: async (extra) => { calls.create.push(extra); return { status: 200, data: { sessionId: 'sc-1' } }; },
        send: async (sid, text) => { calls.send.push([sid, text]); return { status: 200, data: { ok: true } }; },
      },
    },
  };
  try {
    const el = fakeEl({ '[data-dv-text]': { value: '这台机器现在有没有事？', addEventListener: () => {}, focus: () => {} } });
    let went = '';
    const okRes = await submitDevopsHome(el, { go: (p) => { went = p; } });
    assert.equal(okRes, true);
    assert.deepEqual(calls.create, [{ agent: 'devops-core-agent', scope: 'devops' }], '建会话必须带 agent+scope');
    assert.deepEqual(calls.send, [['sc-1', '这台机器现在有没有事？']]);
    assert.equal(went, 'session/sc-1', '进会话屏（与主首页同一通路）');
  } finally {
    if (prev === undefined) delete globalThis.window; else globalThis.window = prev;
  }
});

test('空消息不发；创建失败显式词形（不静默）', async () => {
  const prev = globalThis.window;
  let created = 0;
  globalThis.window = {
    __CC: { chatFaces: { sessions: async () => ({ status: 200, data: {} }), create: async () => { created += 1; return { status: 500, data: {} }; }, send: async () => ({ status: 200, data: {} }) } },
  };
  try {
    const el = fakeEl();
    assert.equal(await submitDevopsHome(el, { go: () => {} }), false, '空消息直接返回 false');
    assert.equal(created, 0, '空消息不建会话');
    const el2 = fakeEl({ '[data-dv-text]': { value: '在吗', addEventListener: () => {}, focus: () => {} } });
    assert.equal(await submitDevopsHome(el2, { go: () => {} }), false);
    assert.match(el2.querySelector('[data-dv-note]').textContent, /新会话创建失败/);
  } finally {
    if (prev === undefined) delete globalThis.window; else globalThis.window = prev;
  }
});
