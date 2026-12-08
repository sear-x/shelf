// "Clean bloat" dialog: pick a project's bloat folders and send them to the Recycle Bin.
import { api } from './api.js';
import { h, fmtBytes } from './format.js';
import { icon } from './icons.js';
import { openModal } from './modal.js';

const KIND = {
  cache: { label: 'Cache', hint: 'Recreated automatically by your tools' },
  build: { label: 'Build output', hint: 'Recreated by your next build; check you do not need these files' },
};

// openCleanDialog shows the dialog for project p. onDone(updatedProject) runs after a clean.
export function openCleanDialog(p, { toast, onDone }) {
  const dirs = (p.size.bloatDirs || []).map((d) => ({ ...d, kind: d.kind || 'cache', on: (d.kind || 'cache') === 'cache' }));
  const m = openModal({ title: `Clean bloat in ${p.name}`, wide: true });

  const total = h('span', { class: 'sum' });
  const go = h('button', { class: 'btn danger with-icon', type: 'button' }, icon('bin'), 'Move to Recycle Bin');
  const cancel = h('button', { class: 'btn', type: 'button', onclick: () => m.close() }, 'Cancel');

  const refresh = () => {
    const picked = dirs.filter((d) => d.on);
    total.textContent = picked.length
      ? `${picked.length} folder(s), ${fmtBytes(picked.reduce((n, d) => n + d.bytes, 0))}`
      : 'Nothing selected';
    go.disabled = !picked.length;
  };

  const rows = dirs.map((d) => {
    const box = h('input', { type: 'checkbox', 'aria-label': `Select ${d.rel}` });
    box.checked = d.on;
    box.addEventListener('change', () => { d.on = box.checked; refresh(); });
    return h('tr', { onclick: (e) => { if (e.target !== box) { box.checked = !box.checked; d.on = box.checked; refresh(); } } },
      h('td', { class: 'w-check' }, box),
      h('td', { class: 'mono', title: `${p.path}\\${d.rel}` }, d.rel),
      h('td', null, h('span', { class: `kind k-${d.kind}`, title: KIND[d.kind].hint }, KIND[d.kind].label)),
      h('td', { class: 'num' }, fmtBytes(d.bytes)));
  });

  m.body.classList.add('stack');
  m.body.append(...[
    h('p', { class: 'note' },
      'Selected folders go to the Windows Recycle Bin, so you can restore them. ',
      'Build output is unticked by default.'),
    dirs.length >= 25 ? h('p', { class: 'note dim' }, 'Showing the 25 largest folders.') : null,
    // The table scrolls in its own box, so the sticky header sits flush at its top edge.
    h('div', { class: 'table-scroll' },
      h('table', { class: 'list' },
        h('thead', null, h('tr', null,
          h('th', { class: 'w-check' }, h('span', { class: 'visually-hidden' }, 'Select')),
          h('th', null, 'Folder'), h('th', { class: 'w-kind' }, 'Kind'), h('th', { class: 'num w-bytes' }, 'Size'))),
        h('tbody', null, rows))),
  ].filter(Boolean)); // DOM append would print a literal "null"
  m.foot.append(total, cancel, go);
  refresh();

  go.addEventListener('click', async () => {
    const rels = dirs.filter((d) => d.on).map((d) => d.rel);
    m.setBusy(true);
    total.textContent = 'Moving to the Recycle Bin…';
    let res;
    try {
      res = await api('POST', `/api/projects/${encodeURIComponent(p.id)}/clean`, { rels });
    } catch (e) {
      res = parseError(e);
    }
    m.setBusy(false);
    if (!res) {
      refresh();
      return;
    }
    const freed = (res.recycled || []).reduce((n, d) => n + d.bytes, 0);
    if (res.recycled?.length) toast(`Moved ${res.recycled.length} folder(s), ${fmtBytes(freed)}, to the Recycle Bin`);
    if (res.failed?.length) {
      m.body.querySelector('.errors')?.remove();
      m.body.append(h('div', { class: 'errors' },
        h('strong', null, 'Not moved:'),
        h('ul', null, res.failed.map((f) => h('li', null, h('span', { class: 'mono' }, f.rel), `: ${f.error}`)))));
      refresh();
      if (res.project) onDone(res.project);
      return;
    }
    onDone(res.project);
    m.close();
  });

  function parseError(e) {
    try {
      return JSON.parse(e.message);
    } catch {
      toast(`Clean failed: ${e.message}`, true);
      return null;
    }
  }
}
