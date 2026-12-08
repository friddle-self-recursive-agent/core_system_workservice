/* issue317-service-session-superset.test.mjs —— #317 单一权威源机械验收：
 * ①service-session.mjs＝部署版 ∪ 仓内版超集（部署词形 contextPack/心跳/模型重试/异步 spawn/
 *   token + 仓内增量 回执 sessionId/transcriptPath/完成信号重试链，零回退）；
 * ②install.sh 安装语义（幂等 skip/漂移留 .bak/逐文件对账行）；
 * ③install.sh ARTIFACTS ≡ cmd/cored 指纹清单（同一份清单词形跨面对照——防两处分叉）。 */

import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

const SRC = (rel) => readFileSync(new URL(rel, import.meta.url), 'utf8');
const mjs = SRC('../../connectors/dsh/service-session.mjs');
const installSh = SRC('../../connectors/dsh/install.sh');
const goFp = SRC('../../cmd/cored/deploy_fingerprint317.go');

test('#317 ①超集·部署版词形全保留（contextPack/心跳/模型重试/异步 spawn/token）', () => {
  assert.match(mjs, /contextPack/, 'contextPack 注入词形（部署版 #198）');
  assert.match(mjs, /—— 装配上下文（RAG 检索·开工先读，相关以锚为准）——/, 'contextPack 首段词形');
  assert.match(mjs, /startHeartbeat/, '30s 心跳线程词形（部署版进度外显）');
  assert.match(mjs, /\/v1\/sessions\/heartbeat/, '心跳端点词形');
  assert.match(mjs, /MODEL_FAIL_RE/, '模型故障词形识别（部署版重试分类）');
  assert.match(mjs, /attempt=\$\{attempt\}\/3/, '退避重试 3 次词形');
  assert.match(mjs, /modelFailure/, 'modelFailure 分类上抛词形');
  assert.match(mjs, /import \{ spawn \} from 'node:child_process'/, '异步 spawn（部署版修复——不阻塞事件循环）');
  assert.doesNotMatch(mjs, /spawnSync\(/, '禁止回退 spawnSync( 调用词形（阻塞事件循环=心跳失效根因；注记词不算）');
  assert.match(mjs, /CORE_SYSTEM_AUTH_TOKEN/, 'T-SEC-01 token 词形');
  assert.match(mjs, /authorization: 'Bearer '/, 'Bearer 鉴权头词形');
});

test('#317 ①超集·仓内增量全保留（回执 sessionId/transcriptPath + 完成信号重试链）', () => {
  assert.match(mjs, /sessionId: dshSessionId \|\| undefined/, '#331 回执 sessionId 词形');
  assert.match(mjs, /transcriptPath: dshSessionId \? /, '#331 回执 transcriptPath 词形');
  assert.match(mjs, /retryBackoffsMs = \[0, 2000, 5000, 10000\]/, '#337 完成信号 4 次指数退避词形');
  assert.match(mjs, /cored\.addr/, 'addr 逐次重读词形（端口轮换防丢）');
  assert.match(mjs, /AbortSignal\.timeout\(10000\)/, '发布超时词形');
  assert.match(mjs, /完成信号最终未送达/, '重试尽显式词形（run 保持挂起缺口可见）');
  assert.match(mjs, /#317 单一权威源/, '权威源头注词形');
  assert.match(mjs, /\[decision:/, '判定词提取词形保留');
});

test('#317 ②install.sh 安装语义（skip/留 bak/对账行）', () => {
  assert.match(installSh, /ARTIFACTS="service-session\.mjs service-session\.sh task-spawn\.sh ignite-loop\.sh"/, '清单词形');
  assert.match(installSh, /\.bak-\$\{had:0:16\}/, '漂移覆盖前留 .bak-<前16hash> 词形（热改可回溯）');
  assert.match(installSh, /部署面与仓内一致，skip/, '幂等 skip 词形');
  assert.match(installSh, /install -m 755/, '安装动作词形');
  assert.match(installSh, /sha256=/, '逐文件对账行词形');
});

test('#317 ③install.sh ARTIFACTS ≡ cmd/cored 指纹清单（同一份清单跨面对照）', () => {
  const m = installSh.match(/ARTIFACTS="([^"]+)"/);
  assert.ok(m, 'install.sh 有 ARTIFACTS 清单');
  const shList = m[1].split(' ').sort();
  const goList = [...goFp.matchAll(/"([a-z0-9.-]+\.(?:mjs|sh))",/g)].map((x) => x[1]).sort();
  assert.ok(goList.length >= 4, 'Go 侧清单解析到宿主件（得 %d）'.replace('%d', goList.length));
  assert.deepEqual(goList, shList, '两处清单逐文件一致（安装与巡检同口径）');
  assert.match(goFp, /deployFingerprintArtifacts317/, 'Go 指纹清单词形在册');
});
