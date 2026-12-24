import { esc } from '../core/format.js';
import { parseRunSeq } from './run-identity.js';

// The workflow name belongs to the recorded stage. A current system binding
// may already point at a different workflow.
export function planRunLink(stage, label) {
  const no = parseRunSeq(stage?.run);
  if (!no) return '';
  const ref = String(stage.workflow || '');
  const name = /^Workflow\/[^/]+\/([^/]+)$/.exec(ref)?.[1] || (!ref.includes('/') && ref);
  const route = name ? 'wf/' + encodeURIComponent(name) + '/r/' + no : 'run/' + no;
  return '<a class="lk" href="#/' + esc(route) + '">' + esc(label || '#' + no) + '</a>';
}

export function planReason(reason, stages = []) {
  const parts = String(reason || '').split(/(#[0-9]+)(?![A-Za-z0-9_])/);
  const known = token => stages?.find(s => parseRunSeq(s.run) && '#' + s.run === token);
  // A single failure message is a generous click target, including the status.
  if (parts.length === 3 && known(parts[1])) return planRunLink(known(parts[1]), reason);
  return parts.map((part,i) => (i%2 && known(part)) ? planRunLink(known(part)) : esc(part)).join('');
}
