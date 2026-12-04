/* devops-tabs.js —— #262 devops 工作台内的页面 tab（SRE 服务监控 / LLM 指标）。
 *
 * 归属单一真源：devops 工作台 = 「装 / 跑 / 看运行时」的面；sys 工作台只留 core 的
 * 对象/文档/工作流/治理。tab 只做工作台内导航（data-go 走全仓路由委托），不复制页面
 * 内容；每个页面自己的 screenHead 仍是唯一标题（R-UX-11：页头身份与 sys 一致）。 */

import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';

/** devops 工作台的页面 tab 词表（route 即 #/<route>，label 走 locale 现译）。 */
export const DEVOPS_TABS = Object.freeze([
  Object.freeze({ route: 'devops-home', label: '首页' }),
  Object.freeze({ route: 'devops-sre', label: 'SRE 服务监控' }),
  Object.freeze({ route: 'magpie-metric', label: 'LLM 指标' }),
]);

/** tab 条（active=当前路由词）。纯字符串工厂，node 单测可直测。 */
export function devopsTabsHtml(active) {
  const tabs = DEVOPS_TABS.map((tab) => {
    const on = tab.route === active;
    return '<button type="button" role="tab" class="ap-tab' + (on ? ' active' : '') +
      '" aria-selected="' + (on ? 'true' : 'false') + '" data-devops-tab="' + esc(tab.route) +
      '" data-go="' + esc(tab.route) + '">' + esc(tr(tab.label)) + '</button>';
  }).join('');
  return '<div class="ap-tabs devops-tabs" data-devops-tabs role="tablist">' + tabs + '</div>';
}
