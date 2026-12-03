/* skills-model.js —— 控制台 Skill 面纯函数（issue #261）。
 *
 * 用户裁决（2026-12-02）：`#/network` 位置要的是 Skill 面——对话式沉淀 + global skill
 * 清单/启停，不是镜像源配置页。本文件只做「数据归一化 / 清单投影 / 草稿预览」，
 * 零 DOM、零网络——页面接线在 skills.js，node 直测走这里。
 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { chip } from '../render/chips.js';
import { tagHeatOf, tagHeatHtml } from './docs-pane.js';
import { renderMarkdown } from '../render/md.js';
import { diffLines, renderDiff, hunksOf } from '../render/diff.js';

export const SKILLS_ROUTE = 'skills';

/** 清单归一化：接受 {items:[…]} 或数组；坏行（无 name）不冒充技能。 */
export function skillRowsOf(data) {
  const raw = Array.isArray(data) ? data : (data && Array.isArray(data.items) ? data.items : []);
  return raw
    .filter((x) => x && typeof x.name === 'string' && x.name.trim())
    .map((x) => ({
      name: x.name.trim(),
      description: String(x.description || ''),
      when: String(x.when || ''),
      source: String(x.source || 'global'),
      enabled: x.enabled !== false,
      updatedAt: String(x.updatedAt || ''),
      parseError: String(x.parseError || ''),
      tags: Array.isArray(x.tags) ? x.tags.map((t) => String(t)).filter(Boolean) : [],
    }));
}

/** 来源人话（builtin·global·项目；未知词形原样显示，不臆断）。 */
export function skillSourceLabel(source) {
  const s = String(source || '').trim();
  if (s === 'builtin') return tr('内置');
  if (s === 'project') return tr('项目');
  if (s === 'global' || s === '') return tr('全局');
  return s;
}

/** 页骨架：标题 + 主按钮「说需求建 skill」+ 清单槽（清单由 skillTableHtml 注水）。 */
export function skillsScreenHtml(data, opts = {}) {
  const rows = skillRowsOf(data);
  const msg = String(opts.message || '');
  return '<div class="view-inner" data-cc-skills="1">' +
    '<div class="card-h" style="margin-bottom:8px"><span class="h-title">' +
    esc(tr('Skill')) + '</span><span class="h-right">' + chip(tr('在册 ') + rows.length, 'mute') + '</span></div>' +
    '<div class="dh-sub" style="margin-bottom:12px">' +
    esc(tr('全局技能：说需求沉淀成 SKILL.md，清单里启停。停用后 agent 的 ContextPack 不再注入它。')) + '</div>' +
    '<section class="card" data-skill-card><div class="card-b">' +
    '<div style="display:flex;gap:8px;align-items:center;flex-wrap:wrap;margin-bottom:10px">' +
    '<button type="button" class="btn acc" data-skill-new>' + esc(tr('说需求建 skill')) + '</button>' +
    '<button type="button" class="btn btn-chip sm" data-skill-refresh>' + esc(tr('刷新')) + '</button>' +
    '<span class="small faint" data-skill-msg>' + esc(msg) + '</span></div>' +
    '<div data-skill-list>' + skillTableHtml(rows) + '</div>' +
    '<div class="small faint" style="margin-top:10px">' +
    esc(tr('网络/镜像配置已退到 Provider 面；能力→Provider→Skill 缓存也在那一面。')) +
    ' <span class="lk" data-go="providers">' + esc(tr('去 Provider 面')) + '</span></div>' +
    '</div></section></div>';
}

/** 清单表：名称 / 描述或触发词 / 来源 / 最近更新 / 启停 + 试跑。 */
export function skillTableHtml(rows) {
  const list = Array.isArray(rows) ? rows : [];
  if (!list.length) {
    return '<div class="small faint" data-skill-empty>' +
      esc(tr('还没有 global skill——点「说需求建 skill」沉淀第一条。')) + '</div>';
  }
  return '<div data-skill-table>' + list.map((r) => {
    const sub = r.description || r.when || tr('（未填描述）');
    const heat = tagHeatOf(rows, (x) => x.tags || []);
    const tagRow = (r.tags && r.tags.length) ? tagHeatHtml(r.tags, heat, {}) : '';
    const meta = [];
    if (r.when && r.description) meta.push(tr('适用：') + r.when);
    if (r.updatedAt) meta.push(tr('更新 ') + r.updatedAt);
    if (r.parseError) meta.push(tr('解析失败：') + r.parseError);
    return '<div class="mini-row" data-skill-row="' + esc(r.name) + '">' +
      '<span class="mr-main"><span class="lk" data-skill-open="' + esc(r.name) + '">' + esc(r.name) + '</span> ' +
      chip(skillSourceLabel(r.source), 'mute') + ' ' +
      chip(r.parseError ? tr('解析失败') : (r.enabled ? tr('启用') : tr('停用')), r.parseError ? 'warn' : (r.enabled ? 'ok' : 'mute')) +
      '<div class="mr-sub small" data-skill-desc="' + esc(r.name) + '">' + esc(sub) + '</div>' +
      (tagRow ? '<div style="margin-top:4px">' + tagRow + '</div>' : '') +
      (meta.length ? '<div class="mr-sub small faint">' + esc(meta.join(' · ')) + '</div>' : '') +
      '</span><span class="w-ev-time">' +
      '<button type="button" class="btn btn-chip sm" data-skill-dry="' + esc(r.name) + '">' + esc(tr('试跑')) + '</button> ' +
      '<button type="button" class="btn btn-chip sm" data-skill-toggle="' + esc(r.name) + '" data-enabled="' +
      (r.enabled ? '1' : '0') + '">' + esc(r.enabled ? tr('停用') : tr('启用')) + '</button>' +
      '</span></div>';
  }).join('') + '</div>';
}

/** 详情：正文按 ref 弹窗同族 markdown 渲染；编辑区/试跑区/启停同弹窗。 */
export function skillDetailHtml(entry) {
  const e = entry && typeof entry === 'object' ? entry : {};
  const name = String(e.name || '');
  const body = String(e.body || '');
  const meta = [skillSourceLabel(e.source)];
  if (e.updatedAt) meta.push(tr('更新 ') + e.updatedAt);
  meta.push(e.enabled === false ? tr('当前停用') : tr('当前启用'));
  return '<div data-skill-detail="' + esc(name) + '">' +
    '<div class="small faint" style="margin-bottom:8px">' + esc(meta.join(' · ')) + '</div>' +
    '<div class="chat-md" data-skill-view>' + renderMarkdown(body) + '</div>' +
    '<textarea class="inp mono" data-skill-edit-body rows="14" style="width:100%;display:none">' + esc(body) + '</textarea>' +
    '<div data-skill-diff></div>' +
    '<div class="small faint" data-skill-dry-out style="margin-top:8px"></div>' +
    '<div style="display:flex;gap:8px;flex-wrap:wrap;margin-top:10px">' +
    '<button type="button" class="btn btn-chip sm" data-skill-edit>' + esc(tr('编辑')) + '</button>' +
    '<button type="button" class="btn acc sm" data-skill-save hidden>' + esc(tr('保存修改')) + '</button>' +
    '<button type="button" class="btn btn-chip sm" data-skill-cancel hidden>' + esc(tr('取消')) + '</button>' +
    '<button type="button" class="btn btn-chip sm" data-skill-dry="' + esc(name) + '">' + esc(tr('试跑一次')) + '</button>' +
    '<button type="button" class="btn btn-chip sm" data-skill-toggle="' + esc(name) + '" data-enabled="' +
    (e.enabled === false ? '0' : '1') + '">' + esc(e.enabled === false ? tr('启用') : tr('停用')) + '</button>' +
    '<span class="small faint" data-skill-detail-msg></span></div></div>';
}

/** 草稿预览：可改正文 + diff（空基线=新增行）+ 确认落盘。 */
export function skillDraftHtml(draft) {
  const d = draft && typeof draft === 'object' ? draft : {};
  const body = String(d.body || '');
  const name = String(d.name || '');
  return '<div data-skill-draft="' + esc(name) + '">' +
    '<div class="small faint" style="margin-bottom:8px">' +
    esc(tr('草稿（未落盘）') + '：' + (d.description || name) + (d.when ? ' · ' + tr('适用：') + d.when : '')) + '</div>' +
    '<textarea class="inp mono" data-skill-draft-body rows="14" style="width:100%">' + esc(body) + '</textarea>' +
    '<div class="small faint" style="margin-top:6px">' + esc(tr('预览 diff——确认后写入 global skill 目录；可先改正文。')) + '</div>' +
    '<div data-skill-draft-diff>' + skillDiffHtml('', body) + '</div>' +
    '<div style="display:flex;gap:8px;flex-wrap:wrap;margin-top:10px">' +
    '<button type="button" class="btn acc sm" data-skill-save>' + esc(tr('确认落盘')) + '</button>' +
    '<button type="button" class="btn btn-chip sm" data-skill-back>' + esc(tr('返回改需求')) + '</button>' +
    '<span class="small faint" data-skill-draft-msg></span></div></div>';
}

/** 文本 diff（编辑/草稿预览同源；空串=纯新增）。 */
export function skillDiffHtml(oldBody, newBody) {
  const lines = diffLines(String(oldBody || ''), String(newBody || ''));
  if (!lines.length || hunksOf(lines) === 0) return '<div class="small faint">' + esc(tr('正文无变化')) + '</div>';
  return '<div data-skill-diff-lines="' + String(hunksOf(lines)) + '">' + renderDiff(lines, 120) + '</div>';
}
