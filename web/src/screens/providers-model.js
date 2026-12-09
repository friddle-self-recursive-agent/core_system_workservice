/* providers-model.js —— Provider 面纯函数（能力→Provider→Skill 缓存）。
 *
 * 设计依据：
 *   - core_system/concepts/provider.md §1 四要素（auth/config/connector/secret）+ §6 规则 8
 *     （能力→Provider→Skill 缓存；Provider 契约变更 → 对应 Skill 默认作废）；
 *   - 2026-11-27 用户裁决「点击任意 Provider 徽章即可弹出 OpenAIProvider 配置抽屉」——
 *     本面就是那个抽屉的**只读展示版**：账号/密钥引用、Base 地址、可用模型清单、档位映射、
 *     任务→模型映射，外加「这个能力沉淀了哪些技能」。
 *
 * 为什么只读：provider.md §6 规则 1「Provider 变更走人审」——Provider 是钥匙集合的索引，
 * 高危。改声明只有一条路：对话或对象工作台 apply（人审）。本面不提供第二个写入口。
 *
 * 零 DOM、零网络：清单/能力/缓存三段全是纯投影，node 直测走这里；页面接线在 providers.js。
 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { chip, chipGo } from '../render/chips.js';
import { loadYaml } from '../render/md.js';

export const PROVIDERS_ROUTE = 'providers';

/** Provider 清单归一化：接受 {objects:[…]} / {items:[…]} / 数组；坏行（无 name）不冒充。 */
export function providerRowsOf(data) {
  const raw = Array.isArray(data) ? data
    : (data && Array.isArray(data.objects) ? data.objects
      : (data && Array.isArray(data.items) ? data.items : []));
  return raw
    .filter((x) => x && typeof x.name === 'string' && x.name.trim())
    .map((x) => ({
      name: x.name.trim(),
      scope: String(x.scope || 'global'),
      rv: Number(x.resourceVersion != null ? x.resourceVersion : x.rv) || 0,
    }))
    .sort((a, b) => a.name.localeCompare(b.name));
}

/** Provider 声明 → 能力投影（YAML 解析失败=空能力，不编造字段）。 */
export function capabilityOf(yamlText) {
  let tree = null;
  try { tree = loadYaml(String(yamlText == null ? '' : yamlText)); } catch { tree = null; }
  const root = (tree && typeof tree === 'object') ? tree : {};
  const spec = (root.spec && typeof root.spec === 'object') ? root.spec : {};
  const meta = (root.metadata && typeof root.metadata === 'object') ? root.metadata : {};
  const auth = (spec.auth && typeof spec.auth === 'object') ? spec.auth : {};
  const secret = (auth.secret && typeof auth.secret === 'object') ? auth.secret : {};
  const config = (spec.config && typeof spec.config === 'object') ? spec.config : {};
  const tiers = (config.modelTiers && typeof config.modelTiers === 'object') ? config.modelTiers : {};
  const mapping = (config.taskModelMapping && typeof config.taskModelMapping === 'object') ? config.taskModelMapping : {};
  return {
    name: String(meta.name || ''),
    scope: String(meta.scope || 'global'),
    rv: Number(meta.resourceVersion) || 0,
    kind: String(spec.kind || ''),
    // 未声明=缺省 trusted（provider.md 规则 9）；但**不编造行**——空串表示本对象没写这一行。
    trustLevel: String(spec.trustLevel || ''),
    authScheme: String(auth.scheme || ''),
    secretRef: String(secret.source || ''),
    rotation: String(secret.rotation || ''),
    baseUrl: String(config.baseUrl || ''),
    models: Array.isArray(config.models) ? config.models.map((m) => String(m)) : [],
    tiers: {
      low: String(tiers.low || ''),
      standard: String(tiers.standard || ''),
      high: String(tiers.high || ''),
    },
    mapping: Object.keys(mapping).sort().map((k) => ({ task: k, model: String(mapping[k] == null ? '' : mapping[k]) })),
    connector: String(spec.connector || ''),
    tool: String(config.tool || ''),
    org: String(config.org || ''),
  };
}

/** 能力 → 展示行（人话标签；空值不占行——不拿「—」堆版面）。 */
export function capabilityRows(cap) {
  const c = cap && typeof cap === 'object' ? cap : {};
  const rows = [];
  const add = (label, value, hint) => {
    const v = String(value == null ? '' : value).trim();
    if (!v) return;
    rows.push({ label, value: v, hint: String(hint || '') });
  };
  add(tr('能力类型'), c.kind, c.trustLevel === 'external' ? tr('外部系统（内容需过 trustGate）') : '');
  add(tr('可信级别'), c.trustLevel);
  add(tr('认证方式'), c.authScheme);
  add(tr('密钥引用'), c.secretRef, tr('只出引用名，明文永不入库（规则 2）'));
  add(tr('轮换'), c.rotation);
  add(tr('Base 地址'), c.baseUrl);
  add(tr('本地工具'), c.tool);
  add(tr('组织'), c.org);
  add(tr('连接器'), c.connector, c.connector ? '' : tr('空=直连（本地工具/无接口能力）'));
  if (Array.isArray(c.models) && c.models.length) add(tr('可用模型'), c.models.join('、'));
  return rows;
}

/** 档位映射行（low/standard/high —— workflow 节点 modelTier 的落点）。 */
export function tierRows(cap) {
  const t = (cap && cap.tiers) || {};
  return ['low', 'standard', 'high']
    .map((k) => ({ tier: k, label: tr(k === 'low' ? '低（重复性任务）' : (k === 'standard' ? '标准（常规任务）' : '高（设计/评审）')), model: String(t[k] || '') }))
    .filter((r) => r.model);
}

/** Skill 缓存行归一化（GET /v1/skills?provider=…）：只认带 provider 出处的条目。 */
export function skillCacheRowsOf(data) {
  const raw = Array.isArray(data) ? data : (data && Array.isArray(data.items) ? data.items : []);
  return raw
    .filter((x) => x && typeof x.name === 'string' && x.name.trim() && String(x.provider || '').trim())
    .map((x) => ({
      name: x.name.trim(),
      provider: String(x.provider || ''),
      sourceOps: String(x.sourceOps || ''),
      origin: String(x.origin || ''),
      providerRv: Number(x.providerRv) || 0,
      when: String(x.when || ''),
      description: String(x.description || ''),
      cachedAt: String(x.cachedAt || ''),
      updatedAt: String(x.updatedAt || ''),
      stale: x.stale === true,
      staleReason: String(x.staleReason || ''),
      enabled: x.enabled !== false,
    }))
    .sort((a, b) => (a.stale === b.stale ? a.name.localeCompare(b.name) : (a.stale ? 1 : -1)));
}

/** 缓存汇总（Provider 面标题行——「沉淀了几条、失效几条」）。 */
export function cacheSummaryOf(rows) {
  const list = Array.isArray(rows) ? rows : [];
  const stale = list.filter((r) => r.stale).length;
  return { total: list.length, fresh: list.length - stale, stale };
}

/* 一行「标签 → 值」：复用既有 mr-sub/mini-row 词形（不新造 CSS 类）。 */
function rowHtml(r) {
  return '<div class="mini-row"><span class="mr-main"><span class="mr-sub small">' +
    '<span class="faint">' + esc(r.label) + '</span> ' + esc(r.value) + '</span>' +
    (r.hint ? '<span class="mr-sub small faint">' + esc(r.hint) + '</span>' : '') +
    '</span></div>';
}

/** 左侧 Provider 清单（点一行切右侧）。 */
export function providerListHtml(rows, selected) {
  const list = Array.isArray(rows) ? rows : [];
  if (!list.length) {
    return '<div class="small faint" data-provider-empty>' +
      esc(tr('还没有 Provider——Provider 是「谁拿钥匙」的答案，登记走人审：对话或对象工作台新建。')) + '</div>';
  }
  return '<div data-provider-list>' + list.map((r) => {
    const on = String(selected || '') === r.name;
    /* T-UI-01（2026-12-04）：只读页也给每个 Provider 一个「编辑」入口——复用对象工作台
     * 的既有路由（#/obj/Provider/global/<name>，chipGo 同一条 data-go 委托），零新通路。 */
    const edit = chipGo(tr('编辑'), 'obj/Provider/' + esc(r.scope || 'global') + '/' + esc(r.name),
      'mute', true, tr('在对象工作台打开该 Provider'));
    return '<div class="mini-row" data-provider-row="' + esc(r.name) + '"' + (on ? ' data-selected="1"' : '') + '>' +
      '<span class="mr-main"><span class="lk" data-provider-open="' + esc(r.name) + '">' + esc(r.name) + '</span> ' +
      chip('r' + r.rv, 'mute') + ' ' + edit +
      '<div class="mr-sub small faint">' + esc(r.scope) + '</div></span></div>';
  }).join('') + '</div>';
}

/** 右侧：能力面 + 档位 + 任务映射 + 技能缓存（只读展示；改声明走人审）。 */
export function providerDetailHtml(provider, cap, cacheRows) {
  const p = provider && typeof provider === 'object' ? provider : null;
  if (!p) {
    return '<div class="small faint" data-provider-hint>' + esc(tr('选左边一个 Provider 看它的能力面与技能缓存。')) + '</div>';
  }
  const c = cap && typeof cap === 'object' ? cap : {};
  const caps = capabilityRows(c);
  const tiers = tierRows(c);
  const mapping = Array.isArray(c.mapping) ? c.mapping : [];
  const rows = Array.isArray(cacheRows) ? cacheRows : [];
  const sum = cacheSummaryOf(rows);

  let html = '<div data-provider-detail="' + esc(p.name) + '">';
  html += '<div class="small faint" style="margin-bottom:8px">' +
    esc(tr('能力面（只读）') + ' · ' + p.scope + '/' + p.name + ' · r' + (c.rv || p.rv) +
      ' · ' + tr('Provider 变更走人审')) + ' ' +
    chipGo(tr('编辑'), 'obj/Provider/' + esc(p.scope || 'global') + '/' + esc(p.name),
      'mute', true, tr('在对象工作台打开该 Provider')) + '</div>';

  html += '<div data-provider-caps>' + caps.map(rowHtml).join('') + '</div>';

  if (tiers.length) {
    html += '<div class="small faint" style="margin:10px 0 4px">' + esc(tr('档位映射（workflow 节点 modelTier 的落点）')) + '</div>' +
      '<div data-provider-tiers>' + tiers.map((t) => rowHtml({ label: t.tier + ' · ' + t.label, value: t.model })).join('') + '</div>';
  }
  if (mapping.length) {
    html += '<div class="small faint" style="margin:10px 0 4px">' + esc(tr('任务 → 模型映射')) + '</div>' +
      '<div data-provider-mapping>' + mapping.map((m) => rowHtml({ label: m.task, value: m.model })).join('') + '</div>';
  }

  // —— 技能缓存（provider.md 规则 8）：第一次成功调用沉淀，契约一变自动作废（证据留痕）——
  html += '<div class="small faint" style="margin:14px 0 4px">' +
    esc(tr('技能缓存') + '：' + tr('在册 ') + sum.total + ' · ' + tr('可用 ') + sum.fresh + ' · ' + tr('已失效 ') + sum.stale) + '</div>';
  if (!rows.length) {
    html += '<div class="small faint" data-provider-cache-empty>' +
      esc(tr('还没有缓存——这个 Provider 承载的 ConnectorOps 首次调用成功后自动沉淀一条（不在这里手写）。')) + '</div>';
  } else {
    html += '<div data-provider-cache>' + rows.map((r) => {
      const meta = [];
      if (r.sourceOps) meta.push(r.sourceOps);
      if (r.when) meta.push(tr('适用：') + r.when);
      if (r.providerRv) meta.push('r' + r.providerRv);
      if (r.cachedAt) meta.push(r.cachedAt);
      if (r.stale && r.staleReason) meta.push(tr('失效因由：') + r.staleReason);
      return '<div class="mini-row" data-provider-skill="' + esc(r.name) + '">' +
        '<span class="mr-main"><span class="lk" data-go="skills">' + esc(r.name) + '</span> ' +
        chip(r.stale ? tr('已失效') : (r.enabled ? tr('可用') : tr('停用')), r.stale ? 'warn' : (r.enabled ? 'ok' : 'mute')) +
        '<div class="mr-sub small">' + esc(r.description || r.name) + '</div>' +
        (meta.length ? '<div class="mr-sub small faint">' + esc(meta.join(' · ')) + '</div>' : '') +
        '</span></div>';
    }).join('') + '</div>';
  }
  html += '<div class="small faint" style="margin-top:10px">' +
    esc(tr('缓存不是真相：Provider 契约变更/版本升级后名下缓存自动失效（标失效留证据、不再注入 agent 上下文）；重新成功调用一次即刷新。')) +
    '</div>';
  html += '</div>';
  return html;
}
