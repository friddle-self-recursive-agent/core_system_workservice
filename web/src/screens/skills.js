/* skills.js —— 控制台 Skill 面（issue #261）。
 *
 * 用户裁决（2026-12-02）：`#/network` 位置要的是 Skill 面——对话式沉淀 skill +
 * global skill 清单/启停，不是镜像源配置页。本屏：
 *   ① 清单：名称/描述/来源/最近更新/启停（数据面 GET /v1/skills）；
 *   ② 说需求建 skill：自然语言需求 → 后端生成 SKILL.md 草稿 → diff 预览 → 确认落盘；
 *   ③ 详情：按 ref 同族 markdown 渲染、可编辑保存、可试跑一次（dry-run 只投影步骤）、可启停。
 * 写面失败（403/405）如实显示；目录未接线（503）如实空态——不冒充技能存在。
 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { toast, htmlModal } from './modal.js';
import {
  skillsScreenHtml, skillDetailHtml, skillDraftHtml, skillDiffHtml, SKILLS_ROUTE,
} from './skills-model.js';
import { renderMarkdown } from '../render/md.js';

export { SKILLS_ROUTE };

/** 关闭承载 node 的弹窗（走既有 ✕ 通路，keydown 监听同步退场）。 */
function closeModal(node) {
  const modal = node && node.closest ? node.closest('[data-cc-modal]') : null;
  const x = modal && modal.querySelector('[data-cc-modal-x]');
  if (x) x.click();
}

function modalHostOf() {
  const holder = document.createElement('div');
  holder.hidden = true;
  holder.setAttribute('data-skill-park', '1');
  return holder;
}

/** 页面主体：先骨架、再注水；清单刷新只换 data-skill-list，事件委托挂屏根一次
 * （WeakSet 门：store 每帧重绘不叠监听器）。 */
const SKILLS_WIRED = new WeakSet();
export function render(el, ctx) {
  el.innerHTML = skillsScreenHtml(null);
  const loading = el.querySelector('[data-skill-list]');
  if (loading) loading.innerHTML = '<div class="small faint" data-skill-loading>' + esc(tr('技能清单现读中…')) + '</div>';
  if (!SKILLS_WIRED.has(el)) {
    SKILLS_WIRED.add(el);
    el.addEventListener('click', (ev) => {
      const hit = ev.target && ev.target.closest ? ev.target.closest('[data-skill-new],[data-skill-refresh],[data-skill-open],[data-skill-toggle],[data-skill-dry],[data-go]') : null;
      if (!hit || !el.contains(hit)) return;
      ev.preventDefault();
      if (hit.hasAttribute('data-go')) {
        const p = hit.getAttribute('data-go');
        if (p && ctx.go) ctx.go(p);
        return;
      }
      if (hit.hasAttribute('data-skill-new')) { openCreate(el, ctx); return; }
      if (hit.hasAttribute('data-skill-refresh')) { void paint(el, ctx); return; }
      const name = hit.getAttribute('data-skill-open');
      if (name) { void openDetail(el, ctx, name); return; }
      const dryName = hit.getAttribute('data-skill-dry');
      if (dryName) { void openDryRun(el, ctx, dryName); return; }
      const toggleName = hit.getAttribute('data-skill-toggle');
      if (toggleName) {
        const enabled = hit.getAttribute('data-enabled') === '1';
        void toggleSkill(el, ctx, toggleName, !enabled);
      }
    });
  }
  void paint(el, ctx);
}

async function paint(el, ctx, message = '') {
  const r = await ctx.api.skills();
  if (!el.isConnected) return;
  if (r.ok) {
    el.innerHTML = skillsScreenHtml(r.data, { message });
    return;
  }
  el.innerHTML = skillsScreenHtml(null, { message });
  const list = el.querySelector('[data-skill-list]');
  if (list) {
    list.innerHTML = '<div class="small faint" data-skill-offline>' +
      esc(tr('技能目录未接线或读取失败（') + String(r.status) + (r.error ? ' · ' + String(r.error) : '') + tr('）。')) +
      '</div>';
  }
  const msg = el.querySelector('[data-skill-msg]');
  if (msg) msg.textContent = tr('读取失败——不会把缺失伪装成空清单。');
}

async function toggleSkill(el, ctx, name, enabled) {
  const msg = el.querySelector('[data-skill-msg]');
  if (msg) msg.textContent = tr('正在切换启停…');
  const r = await ctx.api.toggleSkill(name, enabled);
  if (!r.ok) {
    if (msg) msg.textContent = tr('启停失败（') + String(r.status) + (r.error ? ' · ' + String(r.error) : '') + tr('）');
    return;
  }
  toast(esc(tr(enabled ? '已启用：' : '已停用：') + name), 'accent');
  await paint(el, ctx, tr(enabled ? '已启用——下一次 ContextPack 会注入' : '已停用——下一次 ContextPack 不再注入'));
}

/** 试跑一次：只展示步骤，不执行（后端 dry-run 词形）。 */
async function openDryRun(el, ctx, name) {
  const r = await ctx.api.dryRunSkill(name);
  if (!r.ok) {
    toast(esc(tr('试跑失败（') + String(r.status) + (r.error ? ' · ' + String(r.error) : '') + tr('）')), 'error');
    return;
  }
  const d = r.data || {};
  const steps = Array.isArray(d.steps) ? d.steps : [];
  const html = '<div data-skill-dry-run="' + esc(String(d.name || name)) + '">' +
    '<div class="small faint" style="margin-bottom:6px">' + esc(String(d.note || tr('dry-run 只展示步骤，不执行动作。'))) + '</div>' +
    (steps.length
      ? '<ol class="small">' + steps.map((s) => '<li>' + esc(String(s)) + '</li>').join('') + '</ol>'
      : '<div class="small faint">' + esc(tr('没有可投影的步骤（正文为空）')) + '</div>') +
    '<div class="small faint" style="margin-top:6px">' + esc(tr('状态：') + (d.enabled === false ? tr('停用') : tr('启用'))) + '</div></div>';
  const node = document.createElement('div');
  node.innerHTML = html;
  htmlModal({ title: tr('试跑 · ') + String(d.name || name), html, wide: false });
}

/** 对话式创建：说需求 → 生成 SKILL.md 草稿 → 预览 diff → 确认落盘。 */
function openCreate(el, ctx) {
  const holder = modalHostOf();
  const node = document.createElement('div');
  const formHtml = () => '<div data-skill-create="1">' +
    '<div class="small faint" style="margin-bottom:8px">' +
    esc(tr('说清这条流程要解决什么；agent 会整理成 SKILL.md 草稿，确认后落到 global skill 目录。')) + '</div>' +
    '<div style="display:grid;gap:8px">' +
    '<label class="small faint">' + esc(tr('技能名（小写字母/数字/连字符）')) +
    '<input class="inp mono" data-skill-name placeholder="patrol-drift" style="width:100%" /></label>' +
    '<label class="small faint">' + esc(tr('需求（自然语言）')) +
    '<textarea class="inp" data-skill-req rows="5" style="width:100%" placeholder="' +
    esc(tr('例：每天检查一次运行失败，分析原因并出修复建议文档')) + '"></textarea></label></div>' +
    '<div style="display:flex;gap:8px;margin-top:10px;align-items:center">' +
    '<button type="button" class="btn acc sm" data-skill-generate>' + esc(tr('生成 SKILL.md 草稿')) + '</button>' +
    '<span class="small faint" data-skill-create-msg></span></div></div>';
  node.innerHTML = formHtml();
  htmlModal({ title: tr('说需求建 skill'), node, holder, wide: true });
  bindCreateForm(node, el, ctx, holder);
}

function bindCreateForm(node, el, ctx, holder) {
  const gen = node.querySelector('[data-skill-generate]');
  if (!gen) return;
  gen.addEventListener('click', async () => {
    const msg = node.querySelector('[data-skill-create-msg]');
    const name = String((node.querySelector('[data-skill-name]') || {}).value || '').trim();
    const requirement = String((node.querySelector('[data-skill-req]') || {}).value || '').trim();
    if (!/^[a-z0-9][a-z0-9-]{0,63}$/.test(name)) {
      if (msg) msg.textContent = tr('技能名不合法：只允许小写字母/数字/连字符（1-64）。');
      return;
    }
    if (!requirement) {
      if (msg) msg.textContent = tr('先写一句需求——空需求生成的只是空骨架。');
      return;
    }
    if (msg) msg.textContent = tr('生成草稿中…');
    const r = await ctx.api.skillDraft({ name, requirement });
    if (!r.ok) {
      if (msg) msg.textContent = tr('生成失败（') + String(r.status) + (r.error ? ' · ' + String(r.error) : '') + tr('）');
      return;
    }
    node.innerHTML = skillDraftHtml(r.data);
    bindDraft(node, el, ctx, r.data);
  });
}

function bindDraft(node, el, ctx, draft) {
  const msg = node.querySelector('[data-skill-draft-msg]');
  const bodyEl = node.querySelector('[data-skill-draft-body]');
  const diff = node.querySelector('[data-skill-draft-diff]');
  if (bodyEl && diff) {
    bodyEl.addEventListener('input', () => { diff.innerHTML = skillDiffHtml('', bodyEl.value); });
  }
  node.querySelector('[data-skill-back]')?.addEventListener('click', () => { closeModal(node); openCreate(el, ctx); });
  node.querySelector('[data-skill-save]')?.addEventListener('click', async () => {
    const body = String((bodyEl || {}).value || '').trim();
    if (!body) { if (msg) msg.textContent = tr('正文不能为空。'); return; }
    if (msg) msg.textContent = tr('正在落盘…');
    const r = await ctx.api.saveSkill({
      name: draft.name, description: draft.description, when: draft.when,
      body, source: draft.source || 'global', enabled: true,
    });
    if (!r.ok) {
      if (msg) msg.textContent = tr('落盘失败（') + String(r.status) + (r.error ? ' · ' + String(r.error) : '') + tr('）');
      return;
    }
    toast(esc(tr('已落盘：') + String(draft.name)), 'accent');
    closeModal(node);
    await paint(el, ctx, tr('已新建 skill：') + String(draft.name));
  });
}

/** 详情：markdown 正文 + 编辑保存 + dry-run + 启停。 */
async function openDetail(el, ctx, name) {
  const r = await ctx.api.skill(name);
  if (!r.ok) {
    toast(esc(tr('读取失败（') + String(r.status) + (r.error ? ' · ' + String(r.error) : '') + tr('）')), 'error');
    return;
  }
  const entry = r.data || {};
  const holder = modalHostOf();
  const node = document.createElement('div');
  node.innerHTML = skillDetailHtml(entry);
  bindDetail(node, el, ctx, entry);
  htmlModal({ title: tr('Skill · ') + String(entry.name || name), node, holder, wide: true });
}

function bindDetail(node, el, ctx, entry) {
  const name = String(entry.name || '');
  const view = node.querySelector('[data-skill-view]');
  const edit = node.querySelector('[data-skill-edit-body]');
  const diff = node.querySelector('[data-skill-diff]');
  const msg = node.querySelector('[data-skill-detail-msg]');
  const btnEdit = node.querySelector('[data-skill-edit]');
  const btnSave = node.querySelector('[data-skill-save]');
  const btnCancel = node.querySelector('[data-skill-cancel]');
  const original = String(entry.body || '');

  const setEditing = (on) => {
    if (view) view.hidden = on;
    if (edit) edit.style.display = on ? '' : 'none';
    if (btnEdit) btnEdit.hidden = on;
    if (btnSave) btnSave.hidden = !on;
    if (btnCancel) btnCancel.hidden = !on;
    if (!on && diff) diff.innerHTML = '';
  };
  btnEdit?.addEventListener('click', () => { setEditing(true); if (edit) edit.focus(); });
  btnCancel?.addEventListener('click', () => { if (edit) edit.value = original; setEditing(false); });
  edit?.addEventListener('input', () => { if (diff) diff.innerHTML = skillDiffHtml(original, edit.value); });

  btnSave?.addEventListener('click', async () => {
    const body = String((edit || {}).value || '').trim();
    if (!body) { if (msg) msg.textContent = tr('正文不能为空。'); return; }
    if (msg) msg.textContent = tr('正在保存…');
    const r = await ctx.api.saveSkill({
      name, description: entry.description, when: entry.when,
      body, source: entry.source || 'global', enabled: entry.enabled !== false,
    });
    if (!r.ok) {
      if (msg) msg.textContent = tr('保存失败（') + String(r.status) + (r.error ? ' · ' + String(r.error) : '') + tr('）');
      return;
    }
    entry.body = body;
    if (view) view.innerHTML = renderMarkdown(body);
    setEditing(false);
    if (msg) msg.textContent = tr('已保存。');
    await paint(el, ctx);
  });

  node.querySelector('[data-skill-dry]')?.addEventListener('click', async () => {
    const r = await ctx.api.dryRunSkill(name);
    const out = node.querySelector('[data-skill-dry-out]');
    if (!r.ok) { if (out) out.textContent = tr('试跑失败（') + String(r.status) + tr('）'); return; }
    const steps = Array.isArray(r.data && r.data.steps) ? r.data.steps : [];
    if (out) {
      out.innerHTML = '<div>' + esc(String((r.data && r.data.note) || tr('dry-run 只展示步骤，不执行动作。'))) + '</div>' +
        (steps.length ? '<ol>' + steps.map((s) => '<li>' + esc(String(s)) + '</li>').join('') + '</ol>' : '');
    }
  });

  node.querySelector('[data-skill-toggle]')?.addEventListener('click', async () => {
    const enabled = entry.enabled !== false;
    const r = await ctx.api.toggleSkill(name, !enabled);
    if (!r.ok) {
      if (msg) msg.textContent = tr('启停失败（') + String(r.status) + (r.error ? ' · ' + String(r.error) : '') + tr('）');
      return;
    }
    entry.enabled = !enabled;
    const btn = node.querySelector('[data-skill-toggle]');
    if (btn) { btn.setAttribute('data-enabled', entry.enabled ? '1' : '0'); btn.textContent = entry.enabled ? tr('停用') : tr('启用'); }
    if (msg) msg.textContent = entry.enabled ? tr('已启用——下一次 ContextPack 会注入') : tr('已停用——下一次 ContextPack 不再注入');
    await paint(el, ctx);
  });
}
