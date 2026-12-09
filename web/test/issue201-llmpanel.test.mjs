/* issue201-llmpanel.test.mjs —— #201 run 节点透明面板机械锚：
 * ① 快照缺席=显式「旧代 run」注记（不冒充已记录）；
 * ② 三 tab（Prompt/上下文/Refs）渲染词形：prompt 全文 mono+复制、截断徽标+hash、
 *    contextPack 可视化（cacheKey/degraded/tagSig/chunks+score）、refs chips+声明未注入对照；
 * ③ 节点过滤：nodeSnapshotsOf 按 key 精确命中、同名 name 回退一次；
 * ④ 抽屉骨架带 data-rn-llm 锚+「LLM 透明面板」标题（runScreen 注水器接线源码锚）；
 * ⑤ 脱敏（RedactSecrets）与快照落账（AttachLLMSnapshot）由 go test 承担（internal/workflow）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import {
  normalizeLLMSnapshots, promptBlockHtml, ctxTabHtml, refsTabHtml, llmPanelHtml, refChipHtml,
} from '../src/screens/llmpanel.js';
import { nodeSnapshotsOf, wfNodeDeclaredRefs } from '../src/screens/llmpanel-node.js';
import { wfNodeDrawerHtml, wfRunSpecNodes } from '../src/screens/workflow-parts.js';

const SNAP = {
  node: 'batch-judge', phase: 'Analyzing', op: 'judge-issues-batch', kind: 'judge',
  at: '2026-11-30T08:00:00Z',
  prompt: '你是 workflow 批量合判 judge', promptHash: 'abc123def456', promptTruncated: false,
  user: 'run=579 issue 批', userHash: 'aaa111bbb222', userTruncated: true,
  contextPack: {
    cacheKey: 'ui|docs|v7|mem0', degraded: true, tags: ['ui', 'docs'], docTypes: ['bugdoc'],
    chunks: [{ kind: 'Rule', scope: 'global', name: 'issue-judge', score: 72.4, why: 'tagSig 命中' }],
    concepts: [], rules: [{ kind: 'Rule', scope: 'global', name: 'ux-rules', score: 50 }],
    memories: [{ resource: 'Repository/global/core_system_workservice#198', note: '修复链回评', at: '2026-11-30T07:00:00Z' }],
  },
  refs: ['rule/issue-judge', 'Rule/global/ux-rules'],
  model: 'magpie-medium', provider: 'openai-default',
};

test('#201 缺席词形：零快照=显式「旧代 run 未留快照」注记，不冒充已记录', () => {
  const html = llmPanelHtml([]);
  assert.match(html, /未留快照/, '缺席注记在场');
  assert.match(html, /旧代 run/, '旧代词形在场');
  assert.match(html, /data-llm-absent/, '机读缺席锚在场');
  const norm = normalizeLLMSnapshots(undefined);
  assert.deepEqual(norm, [], 'undefined=空集不炸');
});

test('#201 normalizeLLMSnapshots：字段逐项归一，缺席=空串/false 不冒充', () => {
  const [s] = normalizeLLMSnapshots([SNAP]);
  assert.equal(s.node, 'batch-judge');
  assert.equal(s.promptHash, 'abc123def456');
  assert.equal(s.userTruncated, true);
  assert.equal(s.cacheKey, 'ui|docs|v7|mem0');
  assert.equal(s.degraded, true);
  assert.equal(s.chunks.length, 1);
  assert.equal(s.chunks[0].score, 72.4);
  assert.equal(s.refs.length, 2);
  const [empty] = normalizeLLMSnapshots([null]);
  assert.equal(empty.node, '');
  assert.equal(empty.degraded, false);
  assert.deepEqual(empty.refs, []);
});

test('#201 三 tab 渲染：Prompt 全文+复制+hash；截断徽标+注记；上下文 cacheKey/degraded/chunks+score', () => {
  const s = normalizeLLMSnapshots([SNAP])[0];
  const promptHtml = promptBlockHtml('Prompt', s.prompt, s.promptHash, false);
  assert.match(promptHtml, /data-llm-copy/, '复制按钮在场');
  assert.match(promptHtml, /data-llm-prompt/, 'mono 全文块在场');
  assert.match(promptHtml, /abc123def456/, 'hash 指纹在场');
  const truncHtml = promptBlockHtml('User', s.user, s.userHash, true);
  assert.match(truncHtml, /已截断/, '截断徽标在场');
  assert.match(truncHtml, /超长/, '截断注记在场');
  const ctxHtml = ctxTabHtml(s);
  assert.match(ctxHtml, /ui\|docs\|v7\|mem0/, 'cacheKey 在场');
  assert.match(ctxHtml, /degraded/, 'degraded 徽标在场');
  assert.match(ctxHtml, /issue-judge/, 'chunks 锚在场');
  assert.match(ctxHtml, /72/, 'score 在场');
  const emptyCtx = ctxTabHtml(normalizeLLMSnapshots([{}])[0]);
  assert.match(emptyCtx, /未携带 contextPack/, '空 pack=显式缺席词形');
});

test('#201 Refs tab：引用 chips 可深链 + 声明但未注入=显式缺口（RAG 修复建议输入）', () => {
  const s = normalizeLLMSnapshots([SNAP])[0];
  const html = refsTabHtml(s, ['rule/issue-judge', 'rule/never-injected']);
  assert.match(html, /issue-judge/, '已注入 ref 在场');
  assert.match(html, /声明但本次未注入/, '缺口词形在场');
  assert.match(html, /never-injected/, '缺口 ref 在场');
  const chipHtml = refChipHtml('Rule/global/ux-rules');
  assert.match(chipHtml, /data-go/, 'kind/name 词形可点对象工作台');
  assert.equal(refChipHtml('Repository/global/x#201').includes('data-go'), false, '# 锚=纯文本不冒充可点');
});

test('#201 面板体：多次调用=行选择器 + 默认 Prompt tab；抽屉骨架带 data-rn-llm 锚', () => {
  const two = [{ ...SNAP, node: 'batch-judge' }, { ...SNAP, node: 'merge-results', kind: 'inner' }];
  const html = llmPanelHtml(two, { declaredRefs: [] });
  assert.match(html, /data-llm-snap="0"/, '第一次调用行');
  assert.match(html, /data-llm-snap="1"/, '第二次调用行');
  assert.match(html, /data-llm-tab="prompt"/, 'Prompt tab');
  assert.match(html, /data-llm-tab="ctx"/, '上下文 tab');
  assert.match(html, /data-llm-tab="refs"/, 'Refs tab');
  const run = {
    run: 579, workflow: 'gh-issue-trigger', phase: 'Analyzing', status: 'running', llmSnapshots: [SNAP],
    nodes: [{ name: 'batch-judge', phase: 'Analyzing', title: '批量合判', unit: 'agent', executor: 'inner', op: 'judge-issues-batch' }],
  };
  const nodes = wfRunSpecNodes(run, { spec: { phases: ['Analyzing', 'Planning'] } });
  const judgeNode = nodes.find((n) => n.name === 'batch-judge') || nodes[0];
  const drawer = wfNodeDrawerHtml(run, judgeNode, null, undefined);
  assert.match(drawer, new RegExp('data-rn-llm="' + judgeNode.key + '"'), '面板锚=节点 key');
  assert.match(drawer, /LLM 透明面板/, '面板标题在场');
  assert.match(drawer, /快照现读中/, '骨架=注水前词形（不冒充已渲染）');
});

test('#201 nodeSnapshotsOf：key 精确命中；同名 name 回退一次；声明 ref 归一', () => {
  const run = { llmSnapshots: [{ node: 'batch-judge' }, { node: 'dev' }] };
  const node = { key: 'dev#', name: 'dev' };
  const hits = nodeSnapshotsOf(run, node);
  assert.equal(hits.length, 1, '同名回退命中 name 词形');
  assert.equal(nodeSnapshotsOf(run, { key: 'absent', name: 'absent' }).length, 0, '缺席=空集');
  assert.equal(nodeSnapshotsOf({}, { key: 'x', name: 'x' }).length, 0, '无快照 run=空集');
  const declared = wfNodeDeclaredRefs({ globalRuleRefs: ['rule/issue-judge'], ruleRefs: ['rule/a'], refDocs: ['Doc/global/d'] });
  assert.deepEqual(declared, ['rule/issue-judge', 'rule/a', 'Doc/global/d']);
  assert.deepEqual(wfNodeDeclaredRefs({}), []);
});

test('#201 源码锚：runScreen 注水器接 data-rn-llm + llmSnapshots 随 runs 载荷注水', () => {
  const wfSrc = readFileSync(new URL('../src/screens/workflows.js', import.meta.url), 'utf8');
  assert.match(wfSrc, /data-rn-llm=/, '注水器按面板锚回填');
  assert.match(wfSrc, /llmPanelHtml\(/, '面板体接线在场');
  assert.match(wfSrc, /run\.llmSnapshots = Array\.isArray\(full\.llmSnapshots\)/, 'runs 现读注水带快照');
  const partsSrc = readFileSync(new URL('../src/screens/workflow-parts.js', import.meta.url), 'utf8');
  assert.match(partsSrc, /wfNodeLLMPanelHtml\(run, node/, '抽屉骨架接线（四层第四块）');
});
