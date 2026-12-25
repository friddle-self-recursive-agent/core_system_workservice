import results from '../../styles/chat-results.css';
import ask from '../../styles/chat-ask.css';
import screens from '../../styles/screens.css';
import chat from '../../styles/chat.css';
import stylesheet from '../../styles/console-workspace.css';
import { loadStylesheet } from '../core/stylesheet.js';

// Keep the cascade stable and retry only failed stylesheets.
const pending = new Map();

export function load() {
  return Promise.all([screens, chat, ask, results, stylesheet].map(asset => {
    if (!pending.has(asset)) {
      pending.set(asset, loadStylesheet(new URL(asset, import.meta.url)).catch(error => {
        pending.delete(asset);
        throw error;
      }));
    }
    return pending.get(asset);
  }));
}
