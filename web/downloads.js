// Downloads tab: preview a sort into type folders, choose files, sort, undo.
import { api } from './api.js';
import { h, fmtBytes, relTime, fmtDate } from './format.js';
import { icon } from './icons.js';

const view = {
  el: null,
  toast: () => {},
  status: null, // { root, error, undo }
  plan: null,
  picked: new Set(),
  includeRecent: false,
  busy: false,
  result: null, // last sort/undo result, shown once
  showSkipped: false,
};

export function initDownloads(el, { toast }) {
  view.el = el;
  view.toast = toast;
}

// showDownloads is called whenever the tab becomes visible.
export async function showDownloads() {
  await loadStatus();
  if (!view.plan && !view.status?.error) await preview();
  else render();
}

async function loadStatus() {
  try {
    view.status = await api('GET', '/api/downloads');
  } catch (e) {
    view.status = { root: '', error: e.message, undo: {} };
  }
}

async function preview() {
  view.busy = true;
  render();
  try {
    view.plan = await api('POST', '/api/downloads/preview', { includeRecent: view.includeRecent });
    view.picked = new Set(view.plan.items.map((i) => i.name));
  } catch (e) {
    view.plan = null;
    view.toast(`Preview failed: ${e.message}`, true);
  }
  view.busy = false;
  render();
}

async function sort() {
  const names = view.plan.items.filter((i) => view.picked.has(i.name)).map((i) => i.name);
  if (!names.length) return;
  view.busy = true;
  render();
  try {
    view.result = { kind: 'sort', ...(await api('POST', '/api/downloads/sort', { planId: view.plan.id, names })) };
    view.toast(`Sorted ${view.result.moved.length} file(s)`);
  } catch (e) {
    view.toast(`Sort failed: ${e.message}`, true);
  }
  view.plan = null;
  view.busy = false;
  await loadStatus();
  await preview();
}

async function undo() {
  view.busy = true;
  render();
  try {
    view.result = { kind: 'undo', ...(await api('POST', '/api/downloads/undo')) };
    view.toast(`Moved ${view.result.moved.length} file(s) back`);
  } catch (e) {
    view.toast(`Undo failed: ${e.message}`, true);
  }
  view.plan = null;
  view.busy = false;
  await loadStatus();
  await preview();
}

// ---------- rendering ----------

function render() {
  const s = view.status || {};
  const p = view.plan;
  const head = h('div', { class: 'dl-head' },
    h('div', { class: 'dl-root' },
      h('span', { class: 'dim' }, 'Sorting'),
      h('span', { class: 'mono', title: s.root }, s.root || '…')),
    h('label', { class: 'toggle', title: 'Files changed in the last 24 hours are left alone unless this is on' },
      checkbox(view.includeRecent, (on) => { view.includeRecent = on; preview(); }),
      'Include files from the last 24 hours'),
    h('button', { class: 'btn', type: 'button', disabled: view.busy, onclick: preview }, 'Refresh preview'),
    s.undo?.canUndo
      ? h('button', {
        class: 'btn with-icon', type: 'button', disabled: view.busy, onclick: undo,
        title: `Move the ${s.undo.files} file(s) sorted ${relTime(s.undo.when)} back to where they were`,
      }, icon('undo'), `Undo last sort (${s.undo.files})`)
      : null);

  const parts = [head];
  if (s.error) parts.push(h('div', { class: 'banner' }, `${s.error}. Pick another folder under Folders.`));
  if (view.result) parts.push(resultBox(view.result));
  if (view.busy && !p) parts.push(h('div', { class: 'empty' }, 'Working…'));
  else if (p) parts.push(planTable(p), skippedBox(p));
  view.el.replaceChildren(...parts.filter(Boolean)); // a bare null would render as text
  renderFooter();
}

function renderFooter() {
  const summary = document.getElementById('summary');
  if (!view.plan) {
    summary.replaceChildren();
    return;
  }
  const chosen = view.plan.items.filter((i) => view.picked.has(i.name));
  const bytes = chosen.reduce((n, i) => n + i.size, 0);
  summary.replaceChildren(
    `${chosen.length} of ${view.plan.items.length} files selected · ${fmtBytes(bytes)} · ${view.plan.skipped.length} left alone`);
}

function planTable(p) {
  if (!p.items.length) {
    return h('div', { class: 'empty' },
      p.skipped.length ? 'Nothing to sort right now. Everything here is new, unfinished or a system file.' : 'Downloads is already tidy.');
  }
  const allOn = p.items.every((i) => view.picked.has(i.name));
  const sortBtn = h('button', {
    class: 'btn primary', type: 'button', disabled: view.busy || !view.picked.size, onclick: sort,
  }, view.busy ? 'Sorting…' : `Sort ${view.picked.size} selected file(s)`);
  const rows = p.items.map((it) => h('tr', {
    class: view.picked.has(it.name) ? null : 'off',
    onclick: (e) => { if (!e.target.matches('input')) toggle(it.name); },
  },
  h('td', { class: 'w-check' }, checkbox(view.picked.has(it.name), () => toggle(it.name), `Select ${it.name}`)),
  h('td', { class: 'file', title: it.name }, it.name),
  h('td', { class: 'arrow' }, icon('right')),
  h('td', { class: 'dest', title: `${p.root}\\${it.dest}` }, h('span', { class: `cat c-${it.category.toLowerCase()}` }, it.category),
    destName(it)),
  h('td', { class: 'num' }, fmtBytes(it.size)),
  h('td', { class: 'age', title: fmtDate(it.modTime) }, relTime(it.modTime))));

  return h('div', { class: 'dl-plan' },
    h('div', { class: 'dl-actions' },
      h('span', { class: 'note' }, 'Preview: nothing moves until you click Sort. Existing files are never overwritten.'),
      sortBtn),
    h('table', { class: 'list dl-table' },
      h('thead', null, h('tr', null,
        h('th', { class: 'w-check' }, checkbox(allOn, (on) => {
          view.picked = on ? new Set(p.items.map((i) => i.name)) : new Set();
          render();
        }, 'Select all')),
        h('th', null, 'File'), h('th', { class: 'arrow' }), h('th', null, 'Destination'),
        h('th', { class: 'num' }, 'Size'), h('th', { class: 'age' }, 'Modified'))),
      h('tbody', null, rows)));
}

function destName(it) {
  const name = it.dest.split('\\').pop();
  return name === it.name
    ? null
    : h('span', { class: 'renamed', title: 'A file with this name is already there, so this one gets a number' }, name);
}

function skippedBox(p) {
  if (!p.skipped.length) return null;
  const btn = h('button', {
    class: 'linkish', type: 'button',
    onclick: () => { view.showSkipped = !view.showSkipped; render(); },
  }, `${view.showSkipped ? 'Hide' : 'Show'} ${p.skipped.length} file(s) left alone`);
  return h('div', { class: 'dl-skipped' }, btn,
    view.showSkipped
      ? h('table', { class: 'list' }, h('tbody', null, p.skipped.map((s) => h('tr', null,
        h('td', { class: 'file', title: s.name }, s.name), h('td', { class: 'dim' }, s.reason)))))
      : null);
}

function resultBox(r) {
  const verb = r.kind === 'undo' ? 'Moved back' : 'Sorted';
  const box = h('div', { class: 'result' },
    h('span', null, icon('check'), ` ${verb} ${r.moved.length} file(s).`),
    r.skipped.length ? h('span', { class: 'warn' }, ` ${r.skipped.length} skipped:`) : null,
    h('button', { class: 'icon', type: 'button', title: 'Dismiss', onclick: () => { view.result = null; render(); } }, icon('close')));
  if (!r.skipped.length) return box;
  return h('div', null, box, h('ul', { class: 'errors' },
    r.skipped.map((s) => h('li', null, h('span', { class: 'mono' }, s.name), `: ${s.reason}`))));
}

function toggle(name) {
  if (view.picked.has(name)) view.picked.delete(name);
  else view.picked.add(name);
  render();
}

function checkbox(on, onChange, label) {
  const box = h('input', { type: 'checkbox', 'aria-label': label || null });
  box.checked = on;
  box.disabled = view.busy;
  box.addEventListener('change', () => onChange(box.checked));
  return box;
}
