/* agent-permission.js —— #456 agent 权限模式四态展示面（permission.md 规则 6，surface=ui）。
 * 单一真相：值取自对象 spec.permission（mode 四态 / authLevel 1..5，缺省 auto/1）；
 * 非法值 fail-closed 回落缺省并标注，不放大不误报。纯函数 + HTML，零副作用。 */
import { esc } from '../core/format.js';
import { loadYaml } from '../render/md.js';
import { t as tr } from '../core/i18n.js';

const MODES = ['auto', 'pass', 'deny', 'ask'];
const MODE_LABEL = {
  auto: tr('自评（auto）——按敏感度自判，高敏且档≥3 升级问人'),
  pass: tr('放行（pass）——不判断，所有操作直接放行'),
  deny: tr('拒绝（deny）——所有操作都拒绝'),
  ask: tr('问人（ask）——按敏感档阈值升级审批'),
};

/** 从 Agent 对象正文解析权限视图。 */
export function permissionViewOf(content) {
  const doc = loadYaml(content) || {};
  const spec = (doc && typeof doc.spec === 'object' && doc.spec) || {};
  const p = (spec.permission && typeof spec.permission === 'object') ? spec.permission : {};
  const rawMode = p.mode;
  const mode = typeof rawMode === 'string' ? rawMode.trim().toLowerCase() : '';
  const rawLevel = p.authLevel;
  const authLevel = Number(rawLevel);
  const modeValid = MODES.includes(mode);
  const levelValid = Number.isInteger(authLevel) && authLevel >= 1 && authLevel <= 5;
  return {
    mode: modeValid ? mode : 'auto',
    authLevel: levelValid ? authLevel : 1,
    declared: rawMode != null || rawLevel != null,
    invalid: (rawMode != null && !modeValid) || (rawLevel != null && !levelValid),
  };
}

/** 详情页权限配置卡（展示 + 编辑指引；真实编辑走对话 Apply，改的是对象 spec.permission）。 */
export function permissionCardHtml(content) {
  const v = permissionViewOf(content);
  const badge = v.invalid
    ? '<span class="small" data-agent-permission-invalid>' + esc(tr('（声明非法，已回落缺省 auto/1）')) + '</span>'
    : '';
  const source = v.declared ? esc(tr('对象声明')) : esc(tr('缺省（对象未声明）'));
  return '<div class="ob-card" data-agent-permission>' +
    '<div class="ob-card-h">' + esc(tr('权限模式')) + '</div>' +
    '<div class="ob-card-b">' +
      '<div class="kv"><span>' + esc(tr('模式')) + '</span><b data-agent-mode="' + esc(v.mode) + '">' + esc(v.mode) + '</b></div>' +
      '<div class="kv"><span>' + esc(tr('敏感档')) + '</span><b data-agent-authlevel="' + v.authLevel + '">' + v.authLevel + ' / 5</b></div>' +
      '<div class="small faint">' + esc(MODE_LABEL[v.mode]) + '</div>' +
      '<div class="small faint">' + source + ' ' + badge + '</div>' +
      '<div class="small faint">' + esc(tr('修改：在对话中说「把该 Agent 的 permission.mode 改为 pass/authLevel 改为 3」即可 Apply。')) + '</div>' +
    '</div></div>';
}
