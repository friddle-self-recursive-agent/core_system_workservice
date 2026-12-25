import { esc } from '../core/format.js';

// Decorative SVGs inherit the control's colour. The enclosing link or button supplies the label.
const paths = new Map(Object.entries({
  concepts: 'M2 12h4l3-8 5 16 3-8h5M4 5h1m14 14h1',
  'system/pools': 'M2 6l10-4 10 4-10 4zM2 12l10 4 10-4M2 18l10 4 10-4',
  folder: 'M3 6V4h6l3 3h9v13H3zM3 10h18',
  component: 'M7 4h14v16H7v-4m0-6V8M3 7h8v4H3zM3 14h8v4H3z',
  home: 'M3 10 12 3l9 7v10H15v-7H9v7H3z',
  approvals: 'M8 4H5a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2h14a2 2 0 0 0 2-2V6a2 2 0 0 0-2-2h-3M8 3h8v4H8zM8 14l3 3 6-6',
  tasks: 'm3 6 1.5 1.5L8 4m3 2h10M3 13l1.5 1.5L8 11m3 2h10M4 20h1m6 0h10',
  workflows: 'M21 12a9 9 0 1 1-18 0 9 9 0 1 1 18 0ZM10 8l6 4-6 4Z',
  'workflow-design': 'M3 3h7v6H3zM14 15h7v6h-7zM6 9v6q0 3 3 3h5M10 6h5q3 0 3 3v6',
  'agent-design': 'M5 7h14a2 2 0 0 1 2 2v9a2 2 0 0 1-2 2H5a2 2 0 0 1-2-2V9a2 2 0 0 1 2-2ZM12 7V3m-2 0h4M8 12v3m8-3v3',
  chatlist: 'M6 4h12a3 3 0 0 1 3 3v8a3 3 0 0 1-3 3h-8l-6 3v-4a3 3 0 0 1-1-2V7a3 3 0 0 1 3-3ZM8 9h8M8 13h5',
  designdoc: 'M5 3h9l5 5v13H5zM14 3v6h5M9 12h6M9 16h5',
  obj: 'M3 7l9-5 9 5v10l-9 5-9-5zM3 7l9 5 9-5M12 12v10',
  'object-editor': 'M12 4H5a2 2 0 0 0-2 2v13a2 2 0 0 0 2 2h13a2 2 0 0 0 2-2v-7M8 16l1-4 9-9a2.12 2.12 0 0 1 3 3l-9 9-4 1Zm8-11 3 3',
  proposals: 'M9 21h6M9 17c0-3-4-4-4-8a7 7 0 0 1 14 0c0 4-4 5-4 8Z',
  secrets: 'M6 10V8a6 6 0 1 1 12 0v2M4 10h16v11H4zM12 14v3',
  'work-traces': 'M3 12a9 9 0 1 0 2-6L3 9m0-5v5h5m4-2v6l3 2',
  tree: 'M9 3h6v5H9zM3 16h6v5H3zM15 16h6v5h-6zM12 8v4m-6 4v-4h12v4',
  events: 'M2 12h5l3-8 4 16 3-8h5',
  tags: 'M3 3h9l9 9-9 9-9-9ZM8 8h.1',
  book: 'M12 6C9 4 6 4 2 4v14c4 0 7 0 10 2 3-2 6-2 10-2V4c-4 0-7 0-10 2v14',
  code: 'm7 6-5 6 5 6m10-12 5 6-5 6M14 3l-4 18',
  link: 'm10 14 4-4m-6 1-3 3a4 4 0 0 0 6 6l3-3m2-4 3-3a4 4 0 0 0-6-6l-3 3',
  next: 'm9 6 6 6-6 6',
  report: 'M4 3v18h16M9 16v-4m5 4V6m5 10V9',
  plus: 'M5 12h14M12 5v14',
  'system/providers': 'M9 3h6v5H9zM3 16h6v5H3zM15 16h6v5h-6zM12 8v4m-6 4v-4h12v4',
  'system/models': 'M12 2 3 8v8l9 6 9-6V8zM3 8l9 6 9-6M12 14v8M7.5 5l9 6',
  'system/agents': 'M15 7a4 4 0 1 1-8 0 4 4 0 0 1 8 0ZM3 21v-3a4 4 0 0 1 4-4h8a4 4 0 0 1 4 4v3',
  'system/memory': 'M4 6c0-5 16-5 16 0s-16 5-16 0v12c0 5 16 5 16 0V6M4 12c0 5 16 5 16 0',
  'system/concurrency': 'M5 3v18M12 3v18M19 3v18M3 9h4m3 6h4m3-9h4',
  'system/scheme': 'M8 4H4v16h4M16 4h4v16h-4M9 10l-2 2 2 2m6-4 2 2-2 2',
}));

export function icon(name, fallback = '') {
  const d = paths.get(({ 'system/aliases': 'link', aliases: 'link', sessions: 'chatlist', reports: 'report' })[name] || name);
  return d ? '<svg class="ui-icon" width="18" height="18" viewBox="0 0 24 24" fill="none" stroke="currentColor" ' +
    'stroke-width="1.75" stroke-linecap="round" stroke-linejoin="round" aria-hidden="true"><path d="' + d + '"/></svg>'
    : esc(fallback);
}
