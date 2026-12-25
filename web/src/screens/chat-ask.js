import { btn } from '../ui/kit.js';
import { esc } from '../core/format.js';
import { t as tr } from '../core/i18n.js';
import { pendingQuestionsFromTranscript, readAnswerPicks, answerPayloadOf, submitQuestionAnswer } from './agent-questions.js';

// Workflow agent tool calls belong to the collaboration inbox. Only questions
// explicitly issued by interactive chat can block this composer.
export function chatQuestion(events) {
  return pendingQuestionsFromTranscript(events.filter(e => e.type !== 'tool/call' || e.data?.channel === 'chat'))[0];
}

function fields(q, i, questions) {
  return '<fieldset><legend><span>' + esc(q.question) + '</span>' +
    (questions.length > 1 ? btn('忽略此题', { variant: 'ghost', attrs: 'data-ask-skip aria-pressed="false"' }) : '') +
    '</legend><div data-ask-inputs>' +
    (q.detail ? '<p>' + esc(q.detail) + '</p>' : '') +
    (q.multiSelect ? '<small>' + esc(tr('可多选')) + '</small>' : '') +
    q.options.map(o => '<label><input type="' + (q.multiSelect ? 'checkbox' : 'radio') +
      '" name="ask-' + i + '" value="' + esc(o.label) + '" data-aq-q="' + esc(q.id) + '">' +
      '<span>' + esc(o.label) + (o.description ? '<small>' + esc(o.description) + '</small>' : '') + '</span></label>').join('') +
    '<input class="inp" data-aq-custom="' + esc(q.id) + '" aria-label="' + esc(q.question) + '" placeholder="' +
    esc(q.options.length ? tr('也可填写自己的回答或补充说明') : tr('填写回答')) + '"></div></fieldset>';
}

const mounted = new WeakMap();
export const waiting = el => mounted.has(el);

export function syncQuestion(el, faces, events, sessionId, refresh) {
  const row = chatQuestion(events);
  const current = mounted.get(el);
  if (current && current.id === sessionId && current.call === row?.callId) return;
  if (current) {
    current.dialog.close();
    current.wrap.remove();
    mounted.delete(el);
  }
  const composer = el.querySelector('[data-cc-composer]');
  if (!row || !composer || !el.isConnected) return;
  const wrap = el.ownerDocument.createElement('div');
  wrap.className = 'chat-ask';
  const skipAll = () => btn(row.questions.length > 1 ? '全部忽略' : '忽略', { variant: 'ghost', attrs: 'data-ask-skip-all' });
  wrap.innerHTML = btn('等待回答 · 查看问题') + skipAll() +
    '<dialog aria-labelledby="chat-ask-title"><form><h2 id="chat-ask-title" tabindex="-1" autofocus>' + esc(tr('补充信息')) +
    '</h2><div class="chat-ask-fields">' + row.questions.map(fields).join('') +
    '</div><p role="alert"></p><footer>' + btn('稍后回答', { attrs: 'data-ask-later' }) + skipAll() +
    btn('继续', { variant: 'primary', type: 'submit' }) + '</footer></form></dialog>';
  composer.before(wrap);
  const dialog = wrap.querySelector('dialog');
  const form = dialog.querySelector('form');
  const alert = form.querySelector('[role=alert]');
  const submit = form.querySelector('[type=submit]');
  const open = wrap.querySelector('button');
  const entry = { id: sessionId, call: row.callId, wrap, dialog };
  mounted.set(el, entry);
  open.onclick = () => { if (!dialog.open) dialog.showModal(); };
  form.querySelector('[data-ask-later]').onclick = () => dialog.close();
  const skipped = new Set();
  for (const [i, button] of [...form.querySelectorAll('[data-ask-skip]')].entries()) {
    button.onclick = () => {
      const id = row.questions[i].id;
      const skip = !skipped.has(id);
      if (skip) skipped.add(id);
      else skipped.delete(id);
      button.setAttribute('aria-pressed', String(skip));
      button.textContent = tr(skip ? '已忽略 · 撤销' : '忽略此题');
      button.closest('fieldset').querySelector('[data-ask-inputs]').hidden = skip;
      alert.textContent = '';
      if (skipped.size === row.questions.length) return send(true);
    };
  }
  async function send(all) {
    if (submit.disabled || !wrap.isConnected) return;
    const omit = q => all || skipped.has(q.id);
    const batch = answerPayloadOf({ questions: row.questions.filter(q => !omit(q)) }, readAnswerPicks(form, row));
    if (!batch.ok) { alert.textContent = batch.error; return; }
    const answers = row.questions.map(q => omit(q) ? { id: q.id, skipped: true } : batch.answers.find(a => a.id === q.id));
    const controls = wrap.querySelectorAll('button,input');
    controls.forEach(control => { control.disabled = true; });
    alert.textContent = '';
    const label = submit.textContent;
    submit.textContent = tr('正在继续…');
    const result = await submitQuestionAnswer(faces, { ...row, sessionId }, answers);
    if (!el.isConnected || mounted.get(el) !== entry) return;
    if (!result.ok) {
      controls.forEach(control => { control.disabled = false; });
      submit.textContent = label;
      alert.textContent = result.error;
      if (!dialog.open) dialog.showModal();
    } else {
      dialog.close();
      const note = el.querySelector('[data-cc-note]');
      if (note) note.textContent = result.resumed
        ? tr(answers.every(a => a.skipped) ? '已忽略' : '已提交')
        : tr('已记录，未能继续。') + result.error;
    }
    if (mounted.get(el) === entry) refresh();
  }
  form.onsubmit = ev => { ev.preventDefault(); return send(false); };
  for (const button of wrap.querySelectorAll('[data-ask-skip-all]')) button.onclick = () => send(true);
  open.click();
}
