/* issue515-approvals-auth-proposal-split.test.mjs —— #515 已决记录按「授权[auth]/提案[proposal]」
 * 分型分列验收：
 * ① authLedgerRowsOf：GET /v1/authorizations grants → 授权 ledger 行投影（auth 标记/granted/字段随行；
 *   缺席=空集不假造）；
 * ② 授权行三分量（ledgerJudgementOf）：谁（grantedBy）→要什么（action）→结果（状态+有效期/永久）；
 * ③ 授权行详情全字段（ledgerDetailFields）：授权键/申请主体/system·scope/workflow/session/有效期；
 * ④ 词分型不混排：ledgerWordFilterRows 授权词只命中 auth 行，提案词不吞授权行；
 * ⑤ 已决提案详情挂 diff 注水槽（data-ap-ledger-pdiff）+ 复用 #379 读法（源面断言）。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';
import { fileURLToPath } from 'node:url';
import { setLocale } from '../src/core/i18n.js';

setLocale('zh');
const WEB = fileURLToPath(new URL('../', import.meta.url));
const src = (p) => readFileSync(WEB + p, 'utf8');

test('#515b 每型不同的询问：授权/提案/run 批/设计稿/判定 各自问句与后果词形', async () => {
  const m = await import('../src/screens/approvals.js');
  const auth = m.ledgerAskOf({ auth: true, judgedBy: 'agent/devops', system: 'devops', action: 'workflow:approve', workflow: 'global/dev-loop', session: 'session/abc', decision: 'granted' });
  assert.match(auth.ask, /agent\/devops 想要 devops 的 workflow:approve 权限/);
  assert.match(auth.ask, /因为 global\/dev-loop，session session\/abc/);
  assert.match(auth.effect, /免审/);
  const prop = m.ledgerAskOf({ obj: 'Proposal/global/p1', judgedBy: 'friddle', decision: 'rejected' });
  assert.match(prop.ask, /文档提案：friddle 提议把改动落到 p1/);
  assert.match(prop.effect, /文档保持原样/);
  const runRej = m.ledgerAskOf({ obj: 'Workflow/global/wf1', decision: 'rejected', fieldManager: 'console:approve' });
  assert.match(runRej.ask, /停在闸口/);
  assert.match(runRej.effect, /不会自动重新申请权限.*手动重新触发/);
  const runOk = m.ledgerAskOf({ obj: 'Workflow/global/wf1', decision: 'granted' });
  assert.match(runOk.effect, /继续执行/);
  const dd = m.ledgerAskOf({ obj: 'DesignDoc/core/x.md', decision: 'granted' });
  assert.match(dd.ask, /设计稿确认/);
  assert.match(dd.effect, /按稿落库/);
  const fallback = m.ledgerAskOf({ obj: 'Task/global/t', decision: 'rejected' });
  assert.match(fallback.ask, /判定留痕/);
});

test('#515b 已决行渲染每型问句 + 驳回 run 批带手动重新触发深链（源面断言）', () => {
  const ap = src('src/screens/approvals.js');
  assert.match(ap, /const ask = ledgerAskOf\(x\)/, '行渲染消费每型问句');
  assert.match(ap, /手动重新触发/, '驳回 run 批重拉深链词形在册');
  assert.ok(!/esc\(jd\.result\)/.test(ap), '统一 result 行已退役——不再千行一面');
});

test('#515 authLedgerRowsOf：授权账行投影（缺席=空集）', async () => {
  const m = await import('../src/screens/approvals.js');
  assert.deepEqual(m.authLedgerRowsOf(null), [], '读面缺口=空集，不假造');
  assert.deepEqual(m.authLedgerRowsOf({}), []);
  const rows = m.authLedgerRowsOf({
    grants: [{
      workflow: 'Workflow/global/dev-loop', scope: 'global', action: 'approve',
      grantedBy: 'agent/devops', grantedAt: '2026-12-17T08:00:00Z',
      expiresAt: '2026-12-18T08:00:00Z', status: 'recorded', session: 'session/abc', system: 'devops',
    }],
  });
  assert.equal(rows.length, 1);
  const r = rows[0];
  assert.equal(r.auth, true, '词形标记在册（ledgerWordOf → 授权）');
  assert.equal(r.decision, 'granted');
  assert.equal(r.workflow, 'Workflow/global/dev-loop');
  assert.equal(r.action, 'approve');
  assert.equal(r.session, 'session/abc', '因为哪个 session——溯源随行');
  assert.equal(r.judgedBy, 'agent/devops', '谁申请的——主体随行');
  assert.equal(r.system, 'devops');
  assert.equal(r.expiresAt, '2026-12-18T08:00:00Z');
});

test('#515 授权行三分量：谁→要什么→结果（状态+有效期/永久词形）', async () => {
  const m = await import('../src/screens/approvals.js');
  const jd = m.ledgerJudgementOf({
    auth: true, workflow: 'Workflow/global/dev-loop', scope: 'global', action: 'workflow:approve',
    grantedBy: 'agent/devops', system: 'devops', status: 'recorded', expiresAt: '', session: 'session/abc',
  });
  assert.match(jd.topic, /授权·dev-loop/);
  assert.equal(jd.what, 'workflow:approve');
  assert.match(jd.result, /永久/, '零值 expiresAt=永久词形（不冒充长窗）');
  assert.match(jd.obj, /^Workflow\/global\/dev-loop$/);
  const jdExp = m.ledgerJudgementOf({
    auth: true, workflow: 'global/wf2', scope: 'systems/devops', action: 'ops', system: 'devops',
    status: 'expired', expiresAt: '2026-12-18T08:00:00Z',
  });
  assert.match(jdExp.result, /已过期/);
  assert.match(jdExp.result, /2026-12-18/, '到期时刻回显');
});

test('#515 授权行详情全字段（键/主体/scope/workflow/session/有效期）', async () => {
  const m = await import('../src/screens/approvals.js');
  const fields = m.ledgerDetailFields({
    auth: true, workflow: 'Workflow/global/dev-loop', action: 'approve', grantedBy: 'agent/devops',
    system: 'devops', scope: 'global', grantedAt: '2026-12-17T08:00:00Z', expiresAt: '', status: 'recorded',
    session: 'session/abc',
  });
  const map = new Map(fields);
  assert.match(map.get('授权键'), /dev-loop × approve/);
  assert.equal(map.get('申请主体'), 'agent/devops');
  assert.match(map.get('system / scope'), /devops/);
  assert.equal(map.get('因为 session'), 'session/abc', 'session 溯源字段在册');
  const noSession = m.ledgerDetailFields({ auth: true, workflow: 'global/w', action: 'a' });
  assert.match(new Map(noSession).get('因为 session'), /未声明/, '缺席=诚实注记不编造');
});

test('#515 词分型不混排：授权词只命中 auth 行；提案词不吞授权行', async () => {
  const m = await import('../src/screens/approvals.js');
  const rows = [
    { auth: true, workflow: 'global/wf1' },
    { auth: true, workflow: 'global/wf2' },
    { obj: 'Proposal/global/p1' },
    { obj: 'Task/global/t1' },
  ];
  assert.equal(m.ledgerWordFilterRows(rows, '权限').length, 2);
  assert.equal(m.ledgerWordFilterRows(rows, '文档审批').length, 1);
  assert.equal(m.ledgerWordFilterRows(rows, '文档审批')[0].obj, 'Proposal/global/p1');
  assert.equal(m.ledgerWordFilterRows(rows, '权限')[0].workflow, 'global/wf1');
});

test('#515 已决提案详情挂 diff 注水槽 + 授权账并行读面（源面断言）', () => {
  const ap = src('src/screens/approvals.js');
  assert.match(ap, /data-ap-ledger-pdiff=/, '已决提案 diff 槽在册');
  assert.match(ap, /hydrateLedgerProposalDiff/, 'diff 注水函数在册');
  assert.match(ap, /hydrateProposalDiff\(ctx, \{ proposal: p \}/, '复用 #379 同一读法（零第二口径）');
  assert.match(ap, /ctx\.api\.authorizations\(\)/, '授权账 GET 读面已挂（并行现读）');
  assert.match(ap, /authLedgerRowsOf\(ar && ar\.ok \? ar\.data : null\)/, '读面缺口=空集降级');
  const api = src('src/core/api.js');
  assert.match(api, /authorizations: \(\) => request\('v1\/authorizations'\)/, 'api 读面在册');
});
