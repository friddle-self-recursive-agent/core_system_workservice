/* issue261-skills.test.mjs —— #261 `#/network` 位置改为 Skill 面：
 * global skill 清单（名称/描述/来源/更新/启停）+ 说需求建 skill 草稿预览 + 详情/试跑。
 * 机械验收：不再把镜像源表单当一级面；清单空态只在确实 0 行时出现；diff/启停词形在册。 */
import { test } from 'node:test';
import assert from 'node:assert/strict';
import { readFileSync } from 'node:fs';

import {
  skillRowsOf, skillSourceLabel, skillsScreenHtml, skillTableHtml,
  skillDetailHtml, skillDraftHtml, skillDiffHtml, SKILLS_ROUTE,
} from '../src/screens/skills-model.js';
import { setLocale } from '../src/core/i18n.js';
import { normalizeContext, renderSessionCtx } from '../src/screens/sessionctx.js';

setLocale('zh');
const SRC = (p) => readFileSync(new URL(p, import.meta.url), 'utf8');

const rows = [
  { name: 'patrol-drift', description: '每日巡检漂移', when: '巡检', source: 'global', enabled: true, updatedAt: '2026-12-02T16:00:00Z' },
  { name: 'disabled-one', description: '', when: '', source: 'builtin', enabled: false, updatedAt: '' },
];

test('#261 清单归一化：接受 {items} 与数组；坏行不冒充技能', () => {
  assert.equal(SKILLS_ROUTE, 'skills');
  assert.deepEqual(skillRowsOf({ items: rows }).map((r) => r.name), ['patrol-drift', 'disabled-one']);
  assert.deepEqual(skillRowsOf(rows).map((r) => r.name), ['patrol-drift', 'disabled-one']);
  assert.deepEqual(skillRowsOf({ items: [{ description: 'x' }, null] }), []);
  assert.equal(skillSourceLabel('builtin'), '内置');
  assert.equal(skillSourceLabel('project'), '项目');
  assert.equal(skillSourceLabel('global'), '全局');
});

test('#261 页面是 Skill 面（不是镜像源表单）：主按钮/清单/Provider 退场链接', () => {
  const html = skillsScreenHtml({ items: rows });
  assert.match(html, /data-cc-skills="1"/);
  assert.match(html, /data-skill-new/);
  assert.match(html, /说需求建 skill/);
  assert.match(html, /在册 2/);
  assert.match(html, /data-skill-open="patrol-drift"/);
  assert.match(html, /data-skill-toggle="patrol-drift"/);
  assert.match(html, /data-skill-dry="patrol-drift"/);
  /* 2026-12-03：Provider 面从「对象工作台 Provider 列表」升为独立 `#/providers` 屏
   * （能力面 + 该 Provider 的 Skill 缓存）——链接目标随之改词，断言语义不变。 */
  assert.match(html, /data-go="providers"/, '网络/镜像配置退到 Provider 面');
  assert.doesNotMatch(html, /data-net-provider-save|data-net-mirror-save/, '不再渲染镜像源表单');
});

test('#261 清单空态只来自确认 0 行；启用/停用词形可见', () => {
  assert.match(skillTableHtml([]), /data-skill-empty/);
  const html = skillTableHtml(rows);
  assert.match(html, /chip-ok[^>]*>启用|启用</);
  assert.match(html, /停用/);
  assert.match(html, /更新 2026-12-02T16:00:00Z/);
  assert.match(html, /内置/);
});

test('#261 详情：markdown 正文 + 编辑/保存/试跑/启停同弹窗', () => {
  const html = skillDetailHtml({ ...rows[0], body: '## 步骤\n1. 读运行记录\n2. 出建议' });
  assert.match(html, /data-skill-detail="patrol-drift"/);
  assert.match(html, /data-skill-edit-body/);
  assert.match(html, /data-skill-save/);
  assert.match(html, /data-skill-dry="patrol-drift"/);
  assert.match(html, /读运行记录/);
});

test('#261 对话式草稿：需求 → SKILL.md 预览 diff → 确认落盘', () => {
  const draft = {
    name: 'patrol-drift', description: '每天检查运行失败', when: '巡检',
    body: '# patrol-drift\n\n## 步骤\n1. 读运行记录\n2. 出建议',
  };
  const html = skillDraftHtml(draft);
  assert.match(html, /data-skill-draft="patrol-drift"/);
  assert.match(html, /data-skill-draft-body/);
  assert.match(html, /data-skill-save/);
  assert.match(html, /data-skill-draft-diff/);
  const diff = skillDiffHtml('', draft.body);
  assert.match(diff, /data-skill-diff-lines/);
  assert.match(diff, /读运行记录/);
  assert.doesNotMatch(skillDiffHtml('同一份', '同一份'), /data-skill-diff-lines/, '无变化不画假 diff');
});

test('#261 入口接线：侧栏 Skill（network 退场）、路由与 API 方法在册', () => {
  const main = SRC('../src/main.js');
  assert.match(main, /\['skills', 'Skill'/);
  assert.doesNotMatch(main, /\['network', '镜像源 \/ 网络代理'/);
  assert.match(main, /\.route\('skills', lazyScreen\('skills'\)\)/);
  assert.match(main, /\.route\('network', lazyScreen\('network'\)\)/, '网络配置路由保留给 Provider 面/深链');
  const api = SRC('../src/core/api.js');
  for (const m of ['skills:', 'skill:', 'skillDraft:', 'saveSkill:', 'toggleSkill:', 'dryRunSkill:']) {
    assert.ok(api.includes(m), `api.${m} 在册`);
  }
  const screen = SRC('../src/screens/skills.js');
  assert.match(screen, /data-skill-new/);
  assert.match(screen, /toggleSkill/);
  assert.match(screen, /dryRunSkill/);
  assert.match(screen, /saveSkill/);
});

test('#261 会话上下文面板同源：启用 skill 可见，停用后不出现', () => {
  const model = normalizeContext({ sessionId: 's-1', pack: { skills: [{ name: 'patrol-drift', description: '巡检' }] } });
  assert.equal(model.skills.length, 1);
  const html = renderSessionCtx(model);
  assert.match(html, /data-cc-ctx-skills="1"/);
  assert.match(html, /patrol-drift/);
  const empty = renderSessionCtx(normalizeContext({ sessionId: 's-2', pack: { skills: [] } }));
  assert.match(empty, /data-cc-ctx-skills="0"/);
  assert.doesNotMatch(empty, /data-cc-ctx-skills="1"/);
});
