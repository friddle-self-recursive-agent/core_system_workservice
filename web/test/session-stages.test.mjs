import test from 'node:test';
import assert from 'node:assert/strict';
import {
  normalizeSessionConfig, normalizeWritebacks, normalizeStageChunks, normalizeStageArtifacts,
  writebackArtifacts, deriveStageState, renderStagesCard,
} from '../src/screens/session-stages.js';
import { dictOf , ensureLocale } from '../src/core/i18n.js';
import { extractDocRefs } from '../src/screens/chat-refs.js';

/* #260：EN 词典改为按需装载——测试先显式预载，再跑原有断言。 */
await ensureLocale('en');

test('normalizeSessionConfig：缺席字段归一 scheme 缺省 ∧ persistent 词形', () => {
  const m = normalizeSessionConfig(null);
  assert.equal(m.backgroundMaxChars, 5000);
  assert.equal(m.blockAttribution, true);
  assert.equal(m.metaAutoUpdate, true);
  assert.deepEqual(m.metaScope, ['ref', 'tag', 'importance', 'metainfo']);
  assert.equal(m.provider, 'openai-default');
  assert.equal(m.model, 'reasoning-tier');
  const m2 = normalizeSessionConfig({ config: { backgroundMaxChars: 3000, blockAttribution: false, metaScope: ['tag'] }, persistent: false });
  assert.equal(m2.backgroundMaxChars, 3000);
  assert.equal(m2.blockAttribution, false);
  assert.equal(m2.persistent, false);
  assert.deepEqual(m2.metaScope, ['tag']);
});

test('deriveStageState：ctx 缺席=第一段待 ∧ running=第二段进行中 ∧ 回整账=第三段完成', () => {
  const idle = deriveStageState({ ctxReady: false, running: false, writebacks: [] });
  assert.equal(idle[0].done, false);
  assert.equal(idle[0].active, true);
  assert.equal(idle[1].active, false);
  assert.equal(idle[2].done, false);
  const run = deriveStageState({ ctxReady: true, running: true, writebacks: [] });
  assert.equal(run[0].done, true);
  assert.equal(run[1].active, true);
  assert.equal(run[2].done, false);
  const done = deriveStageState({ ctxReady: true, running: false, writebacks: [{ resource: 'r/p.md', importanceDelta: 5, tagsAdded: ['a'] }] });
  assert.equal(done[1].done, true);
  assert.equal(done[2].done, true);
  assert.ok(String(done[2].detail).includes('r/p.md'));
  assert.equal(done[3].wb.resource, 'r/p.md');
});

test('normalizeStageChunks：ContextPack chunks → kind/scope/name/score（缺席空集）', () => {
  assert.deepEqual(normalizeStageChunks(null), []);
  const rows = normalizeStageChunks([
    { kind: 'Doc', scope: 'global', name: 'a.md', score: 72, why: '命中' },
    { kind: 'Rule', name: 'b.md', score: '30' },
    { name: '' },
  ]);
  assert.equal(rows.length, 2);
  assert.deepEqual(rows[1], { kind: 'Rule', scope: 'global', name: 'b.md', score: 30, why: '' });
});

test('normalizeStageArtifacts / writebackArtifacts：文档 chip 去重保序 ∧ 回整账词形', () => {
  const docs = normalizeStageArtifacts([
    { type: 'obj', kind: 'PlanDoc', scope: 'global', name: 'plan-a' },
    { type: 'obj', kind: 'PlanDoc', scope: 'global', name: 'plan-a' },
    { type: 'obj', kind: 'ImplDoc', scope: 'global', name: 'impl-a' },
  ]);
  assert.deepEqual(docs.map((d) => d.name), ['plan-a', 'impl-a']);
  const wb = writebackArtifacts([{ resource: 'Doc/global/report.md' }, { resource: 'r/p.md' }]);
  assert.deepEqual(wb[0], { type: 'obj', kind: 'Doc', scope: 'global', name: 'report.md', path: '', label: 'Doc/global/report.md', score: 0 });
  assert.equal(wb[1].scope, 'r');
});

test('#217 normalizeWritebacks：改动账三词随行归一（filesTouched/verdict/lessons——缺席=空集诚实缺席）', () => {
  const rows = normalizeWritebacks({ items: [
    { at: '2026-12-01T00:00:00Z', resource: 'core_system_workservice', verdict: 'done',
      filesTouched: ['internal/repository/session_config.go', 'cmd/cored/agentctx.go'],
      lessons: ['build 前先 go mod tidy', 'build 前先 go mod tidy'] },
    { at: '2026-12-01T01:00:00Z', resource: 'core_design/concepts/session.md', importanceDelta: 5 },
  ] });
  assert.deepEqual(rows[0].filesTouched, ['internal/repository/session_config.go', 'cmd/cored/agentctx.go']);
  assert.equal(rows[0].verdict, 'done');
  assert.deepEqual(rows[0].lessons, ['build 前先 go mod tidy', 'build 前先 go mod tidy']);
  assert.deepEqual(rows[1].filesTouched, []);
  assert.equal(rows[1].verdict, '');
  assert.deepEqual(rows[1].lessons, []);
});

test('deriveStageState：chunks/产物 chip 随阶段派生（零新增后端面）', () => {
  const s = deriveStageState({
    ctxReady: true, running: false,
    writebacks: [{ resource: 'Doc/global/回整报告.md' }],
    chunks: [{ kind: 'Doc', scope: 'global', name: 'ctx.md', score: 66 }],
    artifacts: [{ type: 'obj', kind: 'Doc', scope: 'global', name: 'plan.md' }],
  });
  assert.equal(s[0].chunks[0].name, 'ctx.md');
  assert.equal(s[1].artifacts[0].name, 'plan.md');
  assert.equal(s[2].artifacts[0].name, '回整报告.md');
});

test('renderStagesCard：更名 Agent 流程 + 阶段 aria-expanded/chevron + chunks/产物 chip 词形', () => {
  const cfg = normalizeSessionConfig(null);
  const stages = deriveStageState({
    ctxReady: true, running: false,
    writebacks: [{ resource: 'Doc/global/回整报告.md' }],
    chunks: [{ kind: 'Doc', scope: 'global', name: 'ctx.md', score: 66 }],
    artifacts: [{ type: 'obj', kind: 'Doc', scope: 'global', name: 'plan.md' }],
  });
  const html = renderStagesCard(cfg, stages, [stages[3].wb], true, new Set([1]));
  assert.ok(html.includes('Agent 流程'));
  assert.ok(!html.includes('三段式 Session'));
  assert.ok(html.includes('aria-expanded="true"') && html.includes('aria-expanded="false"'));
  assert.ok(html.includes('ex-chev'));
  assert.ok(html.includes('data-cc-stage-ref-name="ctx.md"'));
  assert.ok(html.includes('data-cc-doc-name="plan.md"'));
  assert.ok(html.includes('data-cc-doc-name="回整报告.md"'));
});

test('转录抽取：PlanDoc/ImplDoc 命中 ref 词表（阶段二产物 chip 源）', () => {
  const refs = extractDocRefs('见 PlanDoc/global/plan-64 与 ImplDoc/global/impl-64');
  assert.deepEqual(refs.map((r) => r.name), ['plan-64', 'impl-64']);
  assert.equal(normalizeStageArtifacts(refs).length, 2);
});

test('EN 词典：Agent 流程词形已注册（不再出现旧译）', () => {
  const d = dictOf('en');
  assert.equal(d.get('Agent 流程'), 'Agent Flow');
  assert.equal(d.get('Agent 流程现读中…'), 'Loading Agent Flow…');
  assert.equal(d.has('三段式 Session'), false);
  assert.equal(d.has('三段式 Session 现读中…'), false);
});
