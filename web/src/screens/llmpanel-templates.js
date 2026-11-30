/* llmpanel-templates.js —— workflow 模板区渲染件（V-20/V-19 退役静态假卡后的单点；
 * 自 workflow-parts.js 拆出——R-ENG-7 行数守护 ≤800。零 DOM 依赖，语义原样搬移：
 * 模板区只展示 snapshot 中 Template kind 真实对象；零在册=诚实空态（含设计稿深链）；
 * 若在册 Workflow 含 bug-lifecycle 同步附真运行入口。 */

import { esc, } from '../core/format.js';
import { chip, chipGo, objRoute, docRoute } from '../render/chips.js';
import { t as tr } from '../core/i18n.js';

/** Template 真对象卡（零在册=诚实空态）。 */
function realTplCardHtml(o) {
  const scope = o.scope || 'global';
  return '<div class="card"><div class="card-h"><span class="h-title mono">' + esc(o.name) + '</span>' +
    '<span class="h-right">' + chip('Template', 'acc') + ' ' + chip('r' + String(o.rv || 0), 'mute') + '</span></div>' +
    '<div class="card-b"><div class="small mono faint">scope: ' + esc(scope) + '</div>' +
    '<div class="dh-actions" style="margin-top:8px">' +
    chipGo(tr('对象工作台'), objRoute('Template', scope, o.name), 'acc', true, tr('查看 Template 声明')) + ' ' +
    chipGo(tr('编辑器'), docRoute('Template', scope, o.name), 'mute', true, tr('查看正文')) +
    '</div></div></div>';
}

/** 模板区三态：bug-lifecycle 真运行入口块 + Template 对象卡列/诚实空态。 */
export function templatesSectionHtmlOf(ctx, helpers) {
  const wfDesignRoute = helpers && helpers.wfDesignRoute ? helpers.wfDesignRoute : wfDesignRouteOf;
  const tpls = ctx.store.refs('Template');
  const bugWf = ctx.store.refs('Workflow').find((w) => w && w.name === 'bug-lifecycle');
  const bugRuns = ctx.store.runs().filter((r) => r && String(r.workflow || r.name || '') === 'bug-lifecycle');
  const bugBlock = (bugWf || bugRuns.length)
    ? '<div class="card" style="margin-bottom:10px"><div class="card-h"><span class="h-title mono">bug-lifecycle</span>' +
      '<span class="h-right">' + chip('Workflow', 'acc') + ' ' +
      chip(bugRuns.length + tr(' 次运行'), bugRuns.length ? 'acc' : 'mute') + '</span></div>' +
      '<div class="card-b"><div class="dh-actions">' + chipGo(tr('工作流详情'), 'wf/bug-lifecycle', 'acc', true) + ' ' +
      chipGo(tr('文档库 BugDoc'), 'docs', 'mute', true) + '</div></div></div>'
    : '';
  const tplBlock = tpls.length
    ? '<div class="grid cols-2">' + tpls.map(realTplCardHtml).join('') + '</div>'
    : '<div class="card"><div class="card-b"><div class="small faint">' +
      esc(tr('暂无流程模板（Template 对象在册后此处显示）。')) + ' ' +
      chipGo(tr('设计见 workflow.md §9b'), wfDesignRoute(), 'mute', true, tr('设计文档工作台')) +
      '</div></div></div>';
  return bugBlock + tplBlock;
}

function wfDesignRouteOf() {
  return 'designdoc/' + encodeURIComponent('core_design') + '/' + encodeURIComponent('concepts/workflow.md');
}
