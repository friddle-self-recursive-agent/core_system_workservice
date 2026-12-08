/* issue359-sessionlog-ux.test.mjs —— #359 SessionLog 页样式四缺陷修复锚测（run29283 走查）。
 * 零 DOM 纯函数直测：
 *   ①【P1】装配上下文直出淹没对话——transcript 首轮「用户」消息=ContextPack 原文时折叠为
 *      「上下文包（N 行 / 约 X tokens）」可展开条（data-sesslog-ctxpack），正文不整包直出；
 *      真实用户输入（无装配词形）不折叠不误伤；
 *   ②【P1】检索命中的文档行不可点——锚词形行（Kind/scope/name、rule/*、concepts/*、
 *      systems/* 路径）链接化 data-go 可点；无路由词形纯文本降级不编造；
 *   ③【P2】标题无任务名——标题带 run 任务名（refs.title / 显式 runTitle / issue 锚合成）；
 *   ④【P2】关联文档链接截断不可辨——截断只影响显示词形，title 恒出全名、路由带全名。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';

import {
  parseSessionLog,
  parseSessionTurns,
  sessionLogTurnsHtml,
  sessionLogRefsHtml,
  sessionLogViewHtml,
  estimateTokens,
  primeDesignDocIndex,
} from '../src/screens/session-log-view.js';

const t = (s) => String(s);

const CTXPACK_PROMPT = `【装配上下文（RAG 检索，cacheKey=docs|ui#sessionlog#378）·全文用 context.find 按查】

【回答先过 ref 冲突判定（R-SESSION-1）】落稿前必须按顺序做 ref 比对。

【相关文档·id 标题 简述】
- connectops-docs ·ConnectorOps connectops-docs
- rule/rule_eng.md ·Rule — 工程规则（R-ENG）
- systems/devops/docs/verify-vlm-frontend-design.md ·verify-vlm-frontend 功能设计总览

【ConnectorOps 在册】agent-comm - connectops-gh - connectops-feishu

真实诉求：请修复会话页样式四缺陷。`;

const SAMPLE_YAML_WITH_CTXPACK = `apiVersion: core/v1
kind: SessionLog
metadata:
  name: session-raw-run29283-developer-system
  scope: global
spec:
  run: 29283
  workflow: builtin-devops-core
  node: developer-system
  phase: Executing
  status: completed
  capturedAt: "2026-12-08T03:50:00Z"
  format: raw
  prompt: |
${CTXPACK_PROMPT.split('\n').map((l) => '    ' + l).join('\n')}
  transcript: |
    【user】
    请修复会话页样式四缺陷。

    【assistant】
    已完成修复并全绿。
  refs:
    run: 29283
    workflow: builtin-devops-core
    node: developer-system
    phase: Executing
    involved: Repository/global/core_system_workservice#359
    title: "#359 ux(sessionlog): SessionLog 页样式四缺陷修复"
    issue:
      repo: core_system_workservice
      number: 359
      key: "359"
    docs:
      - kind: Workflow
        scope: global
        name: builtin-devops-core
      - kind: DocumentDiff
        scope: global
        name: inneragent-doc-apply-connectops-feishu-core-design-concepts-sessionlog-md
`;

/* ---------- ① 装配上下文折叠 ---------- */

test('#359 ① transcript 首轮=ContextPack 原文时折叠为上下文包条，不再整包直出', () => {
  const model = parseSessionLog(SAMPLE_YAML_WITH_CTXPACK, { kind: 'SessionLog', scope: 'global', name: 's1' });
  const parsed = parseSessionTurns(model);
  const html = sessionLogTurnsHtml(parsed, model);

  // 折叠条在场：data-sesslog-ctxpack + 行数/估算 tokens 摘要词形
  assert.ok(html.includes('data-sesslog-ctxpack'), '应渲染上下文包折叠条');
  assert.ok(html.includes('data-sesslog-ctxpack-summary'), '折叠条应有 summary 锚');
  assert.ok(/上下文包（/.test(html), '折叠条摘要应含「上下文包（」人话词形');
  assert.ok(/tokens）/.test(html), '折叠条摘要应含估算 tokens');

  // 原文不再整包直出：R-SESSION-1 条款长句不在首屏裸文（只在展开体内允许——details 内容默认不可见）
  const visible = html.split('data-sesslog-ctxpack-summary')[0];
  assert.ok(!visible.includes('R-SESSION-1'), '装配原文不得出现在折叠条之外（首屏）');

  // 真实对话轮次保留：user/assistant 分色卡仍在
  assert.ok(html.includes('data-sesslog-turn'), '真实对话轮次卡片保留');
  assert.ok(html.includes('请修复会话页样式四缺陷'), '真实用户输入不被吞');
});

test('#359 ① session-raw: 前缀首轮同样折叠（ArchiveShell 注入口径）', () => {
  const model = { prompt: 'session-raw: 请修复 #359（会话级注入）', transcript: '', raw: '' };
  const parsed = parseSessionTurns(model);
  assert.equal(parsed.turns[0].ctxPack, true, 'session-raw 前缀轮应标 ctxPack');
  const html = sessionLogTurnsHtml(parsed, model);
  assert.ok(html.includes('data-sesslog-ctxpack'), 'session-raw 前缀轮也应折叠为上下文包条');
});

test('#359 ① 真实用户输入（无装配词形）不折叠——保留首轮指令卡', () => {
  const model = { prompt: '请修复 #359 样式缺陷', transcript: '【assistant】\n好的。', raw: '' };
  const parsed = parseSessionTurns(model);
  assert.equal(parsed.turns[0].ctxPack, undefined, '普通输入不标 ctxPack');
  assert.equal(parsed.turns[0].text, '请修复 #359 样式缺陷');
  const html = sessionLogTurnsHtml(parsed, model);
  assert.ok(!html.includes('data-sesslog-ctxpack'), '无装配词形不得出现折叠条');
});

test('#359 ① estimateTokens 数量级口径（中文≈1 字 1 token，非中文≈4 字符 1 token）', () => {
  assert.ok(estimateTokens('四个汉字') >= 4, '中文按字计');
  assert.ok(estimateTokens('abcdefgh') >= 2 && estimateTokens('abcdefgh') <= 4, '8 ASCII≈2-4');
  assert.ok(estimateTokens(CTXPACK_PROMPT) > 100, '数百行装配包估算>100');
});

/* ---------- ② 锚词形链接化 ---------- */

test('#359 ② refs.involved 锚链接化为可点 chip（data-go 路由）', () => {
  const model = parseSessionLog(SAMPLE_YAML_WITH_CTXPACK, { kind: 'SessionLog', scope: 'global', name: 's1' });
  const html = sessionLogRefsHtml(model);
  // 结构化 issue 在场 → issue chips 为主；involved 兜底行不出现。改用无 issue 样例验兜底行。
  const noIssue = parseSessionLog(SAMPLE_YAML_WITH_CTXPACK.replace(/involved: .*#359/, 'involved: Workflow/global/builtin-devops-core').replace(/\n {4}issue:\n(?: {6}.*\n)+/, '\n'), { kind: 'SessionLog', scope: 'global', name: 's2' });
  const html2 = sessionLogRefsHtml(noIssue);
  assert.ok(html2.includes('data-go="obj/Workflow/global/builtin-devops-core"'), 'involved 对象词形应带对象工作台路由');
});

test('#359 ② 装配上下文块内文档/对象锚行可点（rule/*、systems/*、Kind/scope/name）', async () => {
  // 现读设计文档索引（装配块内路径词形 → designdoc 精确路由；GET /v1/design-docs 同词形）
  await primeDesignDocIndex({
    request: async (p) => (p === 'v1/design-docs' ? {
      ok: true,
      data: { count: 2, docs: [
        { repo: 'core_design', path: 'rule/rule_eng.md' },
        { repo: 'core_design', path: 'rule/rule_ctx.md' },
        { repo: 'devops', path: 'systems/devops/docs/verify-vlm-frontend-design.md' },
      ] },
    } : { ok: false }),
  });
  const model = parseSessionLog(SAMPLE_YAML_WITH_CTXPACK, { kind: 'SessionLog', scope: 'global', name: 's1' });
  const parsed = parseSessionTurns(model);
  const html = sessionLogTurnsHtml(parsed, model);

  assert.ok(html.includes('data-go="designdoc/core_design/rule%2Frule_eng.md"'), 'rule/rule_eng.md 应链接化到设计文档（索引精确命中）');
  assert.ok(html.includes('data-go="designdoc/devops/systems%2Fdevops%2Fdocs%2Fverify-vlm-frontend-design.md"'), 'systems 路径应链接化');
  assert.ok(html.includes('data-go="obj/ConnectorOps/global/connectops-docs"'), 'Kind/scope/name 三段对象词形应链接化');
});

test('#359 ② 索引缺席时已知前缀兜底（rule/* → core_design），歧义 basename 不猜', async () => {
  // 新模块态：只喂一条不同路径（避免上个用例缓存串扰——basename 唯一性按当前索引判）
  await primeDesignDocIndex({ request: async () => ({ ok: true, data: { docs: [{ repo: 'core_design', path: 'concepts/sessionlog.md' }] } }) });
  const model = { prompt: '【装配上下文】\n- rule/rule_sessionlog.md ·规则\n- concepts/sessionlog.md ·概念', transcript: '', raw: '' };
  const parsed = parseSessionTurns(model);
  const html = sessionLogTurnsHtml(parsed, model);
  assert.ok(html.includes('data-go="designdoc/core_design/rule%2Frule_sessionlog.md"'), 'rule 前缀兜底 core_design');
  assert.ok(html.includes('data-go="designdoc/core_design/concepts%2Fsessionlog.md"'), '索引精确命中 concepts/sessionlog.md');
});

test('#359 ② 设计文档面缺席=前缀兜底仍工作（cored 缺 --design-repo 时不失链）', async () => {
  await primeDesignDocIndex({ request: async () => ({ ok: false, status: 503 }) });
  const model = { prompt: '【装配上下文】\n- rule/rule_eng.md ·规则', transcript: '', raw: '' };
  const parsed = parseSessionTurns(model);
  const html = sessionLogTurnsHtml(parsed, model);
  assert.ok(html.includes('data-go="designdoc/core_design/rule%2Frule_eng.md"'), '前缀兜底路由在场');
});

test('#359 ② 无路由词形（裸 id/短词）纯文本降级，不编造跳转', () => {
  const model = { prompt: '【装配上下文】\n- opt-04-docs-kinds-all-count ·观察\n- wf-doc-converge', transcript: '', raw: '' };
  const parsed = parseSessionTurns(model);
  const html = sessionLogTurnsHtml(parsed, model);
  assert.ok(html.includes('data-sesslog-ctxpack'), '装配词形折叠条在场');
  assert.ok(!html.includes('data-go="obj/'), '裸 id 无路由不编造对象跳转');
  assert.ok(html.includes('wf-doc-converge'), '词形保留可读');
});

/* ---------- ③ 标题带任务名 ---------- */

test('#359 ③ 标题含任务名：refs.title 随落稿入档（新代落稿）', () => {
  const model = parseSessionLog(SAMPLE_YAML_WITH_CTXPACK, { kind: 'SessionLog', scope: 'global', name: 's1' });
  assert.equal(model.runTitle, '#359 ux(sessionlog): SessionLog 页样式四缺陷修复');
  const html = sessionLogViewHtml(model, SAMPLE_YAML_WITH_CTXPACK, {});
  assert.ok(/<h1 class="sesslog-title">[^<]*#359 ux\(sessionlog\)/.test(html), '标题应含任务名');
  assert.ok(html.includes('data-sesslog-head'), '页头结构保留');
});

test('#359 ③ 标题任务名兜底：显式 runTitle（trace 读面）优先，issue 锚合成次之', () => {
  const model = parseSessionLog(SAMPLE_YAML_WITH_CTXPACK, { kind: 'SessionLog', scope: 'global', name: 's1' });
  const html = sessionLogViewHtml(model, '', { runTitle: '#359 会话页样式四缺陷' });
  assert.ok(html.includes('#359 会话页样式四缺陷'), '显式 runTitle 优先于 refs.title');
  // issue 锚合成：无 title 落稿的旧代文档也有 repo#N 人读词形
  const legacy = parseSessionLog(SAMPLE_YAML_WITH_CTXPACK.replace(/ {4}title: .*\n/, ''), { kind: 'SessionLog', scope: 'global', name: 's3' });
  assert.equal(legacy.runTitle, '');
  const htmlLegacy = sessionLogViewHtml(legacy, '', {});
  assert.ok(htmlLegacy.includes('core_system_workservice#359'), '旧代落稿由 issue 锚合成任务词形');
});

test('#359 ③ 无 run 无 issue 也不塌：回退既有词形（node · run #N / 文档名）', () => {
  const bare = parseSessionLog('apiVersion: core/v1\nkind: SessionLog\nmetadata: {name: x}\nspec: {node: verify, run: 7}', { kind: 'SessionLog', scope: 'global', name: 'x' });
  const html = sessionLogViewHtml(bare, '', {});
  assert.ok(/<h1 class="sesslog-title">verify · run #7<\/h1>/.test(html), '回退词形保持');
});

/* ---------- ④ 关联文档截断可辨 ---------- */

test('#359 ④ 关联文档 chip：显示截断但 title 恒全名、路由带全名（hover 可辨）', () => {
  const model = parseSessionLog(SAMPLE_YAML_WITH_CTXPACK, { kind: 'SessionLog', scope: 'global', name: 's1' });
  const html = sessionLogRefsHtml(model);
  const longName = 'inneragent-doc-apply-connectops-feishu-core-design-concepts-sessionlog-md';
  assert.ok(html.includes('title="DocumentDiff/' + longName + '"'), 'hover title 恒出全名（kind/name 全词形）');
  assert.ok(html.includes('data-go="doc/DocumentDiff/global/' + encodeURIComponent(longName) + '"'), '路由带全名直达');
  assert.ok(html.includes('DocumentDiff/inneragent-doc-apply-…'), '显示词形截断防撑爆布局');
});
