// Order systems as a parent/child tree for selectors and pickers. The input
// may be an object (name -> parent or facet with .parent) or an array of
// {name, parent} rows. Unknown parents are treated as roots; cycles stop.
export function systemTreeOrder(input, { includeDeleted = false } = {}) {
  const hidden = (value) => !includeDeleted && typeof value === 'object' && value !== null &&
    (value.state === 'delete' || value.state === 'predelete' || value.aggregateState === 'delete');
  const entries = Array.isArray(input)
    ? input.filter((item) => !hidden(item)).map((item) => typeof item === 'string'
      ? { name: item, parent: '' }
      : { name: item.name, parent: item.parent || '' })
    : Object.entries(input || {}).filter(([, value]) => !hidden(value)).map(([name, value]) => ({
      name,
      parent: typeof value === 'string' ? value : (value?.parent || ''),
    }));
  const byName = new Map(entries.filter((e) => e && e.name).map((e) => [e.name, e]));
  const children = new Map();
  const roots = [];
  for (const entry of byName.values()) {
    if (entry.parent && entry.parent !== entry.name && byName.has(entry.parent)) {
      if (!children.has(entry.parent)) children.set(entry.parent, []);
      children.get(entry.parent).push(entry);
    } else {
      roots.push(entry);
    }
  }
  const order = (a, b) => a.name.localeCompare(b.name);
  const out = [];
  const seen = new Set();
  const walk = (entry, depth) => {
    if (seen.has(entry.name)) return;
    seen.add(entry.name);
    out.push({ name: entry.name, parent: entry.parent || '', depth });
    for (const child of (children.get(entry.name) || []).sort(order)) walk(child, depth + 1);
  };
  for (const root of roots.sort(order)) walk(root, 0);
  for (const entry of [...byName.values()].sort(order)) walk(entry, 0);
  return out;
}

export function systemTreeLabel(entry) {
  return '　'.repeat(Math.max(0, entry.depth || 0)) + entry.name;
}
