// The object list contains references only. Limit detail reads on large instances.
export async function readSettingsObjects(rows, signal, read) {
  const out = new Array(rows.length);
  let cursor = 0;
  async function next() {
    while (!signal?.aborted && cursor < rows.length) {
      const i = cursor++;
      try { out[i] = { value: await read(rows[i]) }; }
      catch { out[i] = { failed: true }; }
    }
  }
  await Promise.all(Array.from({ length: Math.min(6, rows.length) }, next));
  return out;
}
