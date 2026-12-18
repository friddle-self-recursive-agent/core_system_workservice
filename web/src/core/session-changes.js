/** Only revisions travel via EventSource. A notification always reads the
 * authenticated transcript with the current cursor, including after a gap. */
export function watchTranscript(sid, getSeq, refresh, Source = globalThis.EventSource) {
  if (!sid || !Source) return null;
  let source;
  try { source = new Source('/v1/chat/sessions/' + encodeURIComponent(sid) + '/changes'); }
  catch { return null; }
  let closed = false;
  let last = null;
  let checked = 0;
  function close() {
    if (closed) return;
    closed = true;
    source.close();
  }
  source.onerror = () => {
    last = null;
    if (source.readyState === 2) close();
  };
  source.onmessage = event => {
    if (closed || !/^\d+$/.test(event.data)) return;
    const seq = Number(event.data);
    if (!Number.isSafeInteger(seq)) return;
    last = seq;
    checked = Date.now();
    if (getSeq() !== seq) refresh();
  };
  return {
    sid,
    close,
    needsPoll() {
      // Keep a low-frequency consistency read even if a proxy stalls.
      if (closed || last === null || last !== getSeq()) return true;
      if (Date.now() - checked < 21000) return false;
      checked = Date.now();
      return true;
    },
  };
}
