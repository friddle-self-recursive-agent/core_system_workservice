import { authGeneration } from '../core/auth-navigation.js';

// Only live tab memory. Do not serialize prompts, File objects or credentials.
// The home slot is separate from the bounded set of established sessions.
let generation, home;
const drafts = new Map();
export function chatDraft(sid) {
  if (generation !== authGeneration()) {
    drafts.clear();
    home = {};
    generation = authGeneration();
  }
  if (!sid) return home;
  const draft = drafts.get(sid) || {};
  drafts.delete(sid);
  drafts.set(sid, draft);
  if (drafts.size > 12) drafts.delete(drafts.keys().next().value);
  return draft;
}
