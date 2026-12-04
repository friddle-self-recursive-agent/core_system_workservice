/* proposal-fields.js —— Proposal 正文轻解析与「缺 N 项」判定（2026-12-04 用户令
 * 「审批卡必须写清审什么」的展示侧单一源）。
 *
 * 放 core：审批屏（approvals.js）与提案屏（misc.js）共用同一解析/缺项口径——
 * 列表/事件投影是瘦身/事件词形，字段不全；正文才是权威。谁展示谁回填，缺项词形零双写。
 * 纯函数零 DOM：Node 单测直接 import。 */
import { esc } from './format.js';
import { t as tr } from './i18n.js';

/** 审批卡必须肉眼可见的 Proposal 字段（用户令 §三；标题/摘要/验收/影响面/主体）。 */
export const PROPOSAL_CARD_FIELDS = ['title', 'summary', 'acceptance', 'impact', 'proposer'];
/** 提交审批最小字段集（proposal.md §3；正文真缺时按这七项点「缺 N 项」）。 */
export const PROPOSAL_SUBMISSION_FIELDS = ['title', 'summary', 'acceptance', 'impact', 'proposer', 'afterApproval', 'rollback'];

export const PROPOSAL_FIELD_LABELS = {
  title: '标题', summary: '摘要', acceptance: '验收', impact: '影响面',
  proposer: '提出人', afterApproval: '批准后', rollback: '回退方式',
};

/** 字段是否「实质为空」（数组=无任何非空白条目）。 */
export function proposalFieldEmpty(v) {
  if (Array.isArray(v)) return !v.some((x) => String(x == null ? '' : x).trim());
  return String(v == null ? '' : v).trim() === '';
}

/** Proposal 缺哪些字段（默认提交七项；传 PROPOSAL_CARD_FIELDS=只看卡片五项）。 */
export function proposalMissingFields(p, fields = PROPOSAL_SUBMISSION_FIELDS) {
  const x = (p && typeof p === 'object') ? p : {};
  return fields.filter((k) => proposalFieldEmpty(x[k]));
}

/** 「缺 N 项 + 数据来源」行（正文真缺字段时不编造摘要；来源按回读状态标）。 */
export function proposalMissingHtml(p, bodyLoaded, bodyFailed) {
  const miss = proposalMissingFields(p);
  if (!miss.length) {
    return bodyLoaded ? '<div class="small faint" data-ap-prop-source style="margin-top:4px">' + esc(tr('数据来源：列表投影 + Proposal 正文回读')) + '</div>' : '';
  }
  const src = bodyLoaded
    ? tr('数据来源：Proposal 正文回读（正文仍缺）')
    : bodyFailed ? tr('数据来源：列表投影（正文回读失败）') : tr('数据来源：列表投影；正在回读 Proposal 正文…');
  return '<div class="small" data-ap-prop-missing="' + esc(String(miss.length)) + '" style="margin-top:4px">' +
    '<span class="warn">' + esc(tr('缺 ') + miss.length + tr(' 项：') + miss.map((k) => PROPOSAL_FIELD_LABELS[k] || k).join('、')) + '</span> ' +
    '<span class="faint">' + esc('（' + src + '）') + '</span></div>';
}

/** frontmatter 轻解析（spec 段顶格缩进键；acceptance 支持列表/行内数组）。
 * Proposal 正文=对象 frontmatter 或 markdown-frontmatter 两态同源。 */
export function proposalFieldsOf(content) {
  const out = {};
  const text = String(content || '');
  const m = /^---\r?\n([\s\S]*?)\r?\n---/.exec(text);
  const head = m ? m[1] : text.slice(0, 6000);
  for (const line of head.split(/\r?\n/)) {
    const kv = /^\s{2}(title|summary|impact|proposer|priority|status|afterApproval|rollback):\s*(.*)$/.exec(line);
    if (kv && !out[kv[1]]) out[kv[1]] = String(kv[2]).trim().replace(/^["']|["']$/g, '');
  }
  // acceptance：行内数组（acceptance: ["a","b"]）优先，其次多行列表（- xxx）。
  const acc = [];
  for (const line of head.split(/\r?\n/)) {
    const inline = /^\s{2}acceptance:\s*\[(.*)\]\s*$/.exec(line);
    if (inline) {
      for (const part of inline[1].split(',')) {
        const v = String(part).trim().replace(/^["']|["']$/g, '');
        if (v) acc.push(v);
      }
      break;
    }
  }
  if (!acc.length) {
    let inAcc = false;
    for (const line of head.split(/\r?\n/)) {
      if (/^\s{2}acceptance:/.test(line)) { inAcc = true; continue; }
      if (inAcc) {
        const it = /^\s+-\s*(.+)$/.exec(line);
        if (it) {
          const v = String(it[1]).trim().replace(/^["']|["']$/g, '');
          if (v) acc.push(v);
        } else if (/^\s{2}\S/.test(line)) inAcc = false;
      }
    }
  }
  if (acc.length) out.acceptance = acc;
  return out;
}

/** 正文里是否还有审批卡/提交最小字段集需要的字段没拿到（决定是否发起回读）。 */
export function proposalNeedsBody(p) {
  return PROPOSAL_SUBMISSION_FIELDS.some((k) => proposalFieldEmpty(p && p[k]));
}

/** Proposal 锚事件（ApprovalNeeded involved=Proposal/<scope>/<name>）→ {scope,name}。
 * 事件投影本身只有 involved；审批卡必须按锚回读正文（不得以投影缺字段显示空）。 */
export function proposalAnchorOfEvent(e) {
  const involved = String((e && e.involved) || '');
  for (const part of involved.split(',')) {
    const m = /^Proposal\/([^/\s]+)\/([^/\s]+)$/.exec(String(part).trim());
    if (m) return { scope: m[1], name: m[2] };
  }
  return null;
}
