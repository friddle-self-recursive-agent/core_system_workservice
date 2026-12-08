/* workflow-hub.js —— #389 一级 tab「Workflow」：workflow 相关页面的第一级入口（页签聚合屏）。
 *
 * 用户裁决（2026-12-09）：「新增一级 tab『Workflow』——展示有哪些 workflow 页签（workflow
 * 相关页面的第一级入口）」；#376 的清理 tab 归入此处。本屏只做导航聚合，不重造 workflows
 * 屏的清单/新建/清理/run 实现——四张卡全部指向已注册路由（深链零变化、不臆造页面）。
 *
 * 零 DOM、零网络：页签词表 + HTML 投影均为纯函数，node 直测走这里；DOM 绑定只在 render。 */
import { esc } from '../core/format.js';
import { screenHead } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

/** 页签词表（词形闭合；#376 清理 tab 归入此处，落地前显式标注在途而不是伪装成已实现）。 */
export const WORKFLOW_HUB_TABS = Object.freeze([
  Object.freeze({ key: 'registry', label: '在册工作流', route: 'workflows',
    desc: '在册注册表 + 状态/最近 run，行内进详情（清理历史亦在该清单）' }),
  Object.freeze({ key: 'create', label: '新建工作流', route: 'workflows?create=1',
    desc: '从 scheme 骨架新建 Workflow 对象（design-first 闸照旧）' }),
  Object.freeze({ key: 'cleanup', label: '清理 job', route: 'workflows',
    desc: '#376 清理 tab 归入此处——当前清理由在册清单的历史名「清理历史」按钮承担' }),
  Object.freeze({ key: 'runs', label: 'run 视图', route: 'workflows?view=runs',
    desc: '运行记录：按 workflow 页签过滤、下钻 #/wf/<name>/r/<n>' }),
]);

/** 纯函数：页签卡片 HTML（整卡 data-go 下钻；路由全部在册）。 */
export function workflowHubCardsHtml(tabs) {
  const list = Array.isArray(tabs) ? tabs : WORKFLOW_HUB_TABS;
  return list.map((tab) => {
    const key = String((tab && tab.key) || '');
    const label = String((tab && tab.label) || '');
    const route = String((tab && tab.route) || '');
    const desc = String((tab && tab.desc) || '');
    return '<div class="card wf-hub-card click" data-wf-hub="' + esc(key) + '" data-go="' + esc(route) + '"' +
      ' title="' + esc(tr('进入') + ' ' + label) + '" style="cursor:pointer">' +
      '<div class="card-h"><span class="h-title">' + esc(tr(label)) + '</span></div>' +
      '<div class="card-b"><div class="small faint">' + esc(tr(desc)) + '</div>' +
      '<div class="mono tiny faint" style="margin-top:8px">#/' + esc(route) + '</div></div></div>';
  }).join('');
}

export function render(el, ctx) {
  void ctx;
  el.innerHTML = '<div class="view-inner">' +
    screenHead(tr('Workflow'), tr('workflow 相关页面的第一级入口——有哪些页签，进哪一页')) +
    '<div class="wf-hub-grid" style="display:grid;grid-template-columns:repeat(auto-fill,minmax(260px,1fr));gap:12px">' +
    workflowHubCardsHtml(WORKFLOW_HUB_TABS) + '</div>' +
    '<div class="small faint" style="margin-top:12px">' +
    esc(tr('页签清单只做入口聚合；在册注册表/新建/清理/运行记录的实现仍在「在册工作流」屏，深链照旧可达。')) +
    '</div></div>';
}
