// A small modal built on the native <dialog> element (no inline styles, so the strict
// CSP holds). Esc and the close button dismiss it.
import { h } from './format.js';
import { icon } from './icons.js';
import { lastInputWasPointer } from './focus.js';

// openModal shows a dialog and returns { el, body, foot, close, setBusy }.
// onClose runs once when the dialog closes for any reason.
export function openModal({ title, wide = false, onClose } = {}) {
  const body = h('div', { class: 'modal-body' });
  const foot = h('div', { class: 'modal-foot' });
  const closeBtn = h('button', { class: 'icon', type: 'button', title: 'Close', 'aria-label': 'Close' }, icon('close'));
  const dlg = h('dialog', { class: wide ? 'modal wide' : 'modal' },
    h('div', { class: 'modal-head' }, h('h2', null, title), closeBtn),
    body, foot);
  let busy = false;
  closeBtn.addEventListener('click', () => { if (!busy) dlg.close(); });
  dlg.addEventListener('cancel', (e) => { if (busy) e.preventDefault(); });
  dlg.addEventListener('close', () => {
    dlg.remove();
    // When a dialog closes, the browser hands focus back to the button that opened it;
    // after a mouse close that would leave a stuck focus ring on it.
    if (lastInputWasPointer()) {
      // Focus is restored to the opener after this event; drop it on the next tick.
      setTimeout(() => {
        const a = document.activeElement;
        if (a && a !== document.body && a.matches('button')) a.blur();
      }, 0);
    }
    if (onClose) onClose();
  });
  document.body.append(dlg);
  dlg.showModal();
  return {
    el: dlg,
    body,
    foot,
    close: () => dlg.close(),
    setBusy(on) {
      busy = on;
      dlg.classList.toggle('busy', on);
      for (const b of dlg.querySelectorAll('button, input')) b.disabled = on;
    },
  };
}
