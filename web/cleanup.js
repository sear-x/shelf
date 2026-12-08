// Cleanup tab: folders and caches that look safe to send to the Recycle Bin, grouped by
// how sure Shelf is, each with a plain reason. Nothing moves without a confirmation.
import { api } from './api.js';
import { h, fmtBytes, relTime, fmtDate } from './format.js';
import { icon } from './icons.js';
import { openModal } from './modal.js';

const view = {
  el: null,
  toast: () => {},
  onChanged: () => {},
  report: null,
  error: '',
  busy: false,
  open: { protected: false, kept: false },
};

const GROUPS = [
  { key: 'safe', title: 'Safe to recycle', hint: 'Shelf is confident these are throwaway or rebuildable.' },
  { key: 'review', title: 'Review first', hint: 'Probably not needed any more, but take a look before recycling.' },
  { key: 'protected', title: 'Never suggested', hint: 'These matched a rule, but Shelf protects them. Nothing can be recycled from here.', collapsible: true },
  { key: 'kept', title: 'Kept by you', hint: 'Shelf no longer suggests these.', collapsible: true },
];

export function initCleanup(el, { toast, onChanged }) {
  view.el = el;
  view.toast = toast;
  view.onChanged = onChanged;
}

// showCleanup is called whenever the tab becomes visible.
export async function showCleanup() {
  await load();
}

async function load() {
  view.busy = true;
  render();
  try {
    view.report = await api('GET', '/api/cleanup');
    view.error = '';
  } catch (e) {
    view.error = e.message;
  }
  view.busy = false;
  render();
}

async function keep(s, on) {
  try {
    view.report = await api('PUT', '/api/cleanup/keep', { id: s.id, keep: on });
    view.toast(on ? `Shelf will stop suggesting ${s.name}` : `${s.name} can be suggested again`);
  } catch (e) {
    view.toast(`Could not save: ${e.message}`, true);
  }
  render();
}

// ---------- rendering ----------

function render() {
  const r = view.report;
  const head = h('header', { class: 'cu-head' },
    h('div', { class: 'cu-head-text' },
      h('h2', { class: 'cu-h' }, 'Leftover folders'),
      h('p', { class: 'note' },
        'Folders that look like leftovers from AI runs, tests or old copies. ',
        'Everything goes to the Windows Recycle Bin, so you can restore it. Nothing is ever deleted permanently.')),
    h('button', { class: 'btn', type: 'button', disabled: view.busy, onclick: load }, view.busy ? 'Checking…' : 'Refresh'));
  const parts = [head];
  if (view.error) parts.push(h('div', { class: 'banner' }, `Could not load suggestions: ${view.error}`));
  if (r?.measuring) {
    parts.push(h('p', { class: 'note dim' },
      `${r.measuring} project(s) are still being measured and are not checked yet.`));
  }
  if (!r) {
    parts.push(h('div', { class: 'empty' }, view.busy ? 'Checking your folders…' : ''));
  } else if (!r.safe.length && !r.review.length && !r.protected.length && !r.kept.length) {
    parts.push(h('div', { class: 'empty' }, 'Nothing to clean up. Every tracked folder looks in use.'));
  } else {
    for (const g of GROUPS) parts.push(group(g, r[g.key] || []));
  }
  view.el.replaceChildren(...parts.filter(Boolean));
  renderFooter();
}

function renderFooter() {
  const summary = document.getElementById('summary');
  const r = view.report;
  if (!r) {
    summary.replaceChildren();
    return;
  }
  const sum = (list) => list.reduce((n, s) => n + s.bytes, 0);
  summary.textContent = `${r.safe.length} safe (${fmtBytes(sum(r.safe))}) · ${r.review.length} to review (${fmtBytes(sum(r.review))}) · ${r.protected.length} protected`;
}

function group(g, list) {
  if (!list.length) return null;
  const total = list.reduce((n, s) => n + s.bytes, 0);
  const collapsed = g.collapsible && !view.open[g.key];
  const label = [h('span', { class: `cu-dot cu-dot-${g.key}` }), g.title, h('span', { class: 'cu-count' }, list.length)];
  // The group head shares the item grid, so its total sits in the size column.
  const head = h('div', { class: 'cu-group-head' },
    h('h3', { class: 'cu-title' },
      g.collapsible
        ? h('button', {
          class: 'cu-toggle', type: 'button', 'aria-expanded': String(!collapsed),
          title: collapsed ? 'Show these folders' : 'Hide these folders',
          onclick: () => { view.open[g.key] = !view.open[g.key]; render(); },
        }, icon('caret', { cls: 'cu-caret' }), ...label)
        : label),
    h('span', { class: 'cu-size' }, fmtBytes(total)),
    h('span'));
  if (collapsed) return h('section', { class: 'cu-group collapsed' }, head);
  return h('section', { class: 'cu-group' }, head,
    h('p', { class: 'note cu-hint' }, g.hint),
    h('ul', { class: 'cu-list' }, list.map((s) => item(s, g.key))));
}

function item(s, groupKey) {
  const what = s.kind === 'caches'
    ? h('span', { class: 'kind k-cache', title: s.rels.join('\n') }, `Caches: ${s.rels.length} folder(s)`)
    : h('span', { class: 'kind' }, 'Whole folder');
  const actions = [];
  if (groupKey === 'safe' || groupKey === 'review') {
    actions.push(
      h('button', {
        class: 'btn small', type: 'button', title: 'Stop suggesting this folder',
        onclick: () => keep(s, true),
      }, 'Keep'),
      // Quiet until hovered: a list of red buttons would make every row shout. The
      // confirmation dialog carries the real warning.
      h('button', {
        class: 'btn small with-icon recycle', type: 'button', onclick: () => confirmRecycle(s),
      }, icon('bin'), 'Move to Recycle Bin'));
  } else if (groupKey === 'kept') {
    actions.push(h('button', { class: 'btn small', type: 'button', onclick: () => keep(s, false) }, 'Suggest again'));
  }
  return h('li', { class: `cu-item cu-${groupKey}` },
    h('div', { class: 'cu-main' },
      h('div', { class: 'cu-line' },
        h('span', { class: 'cu-name', title: s.name }, s.name),
        what,
        h('span', { class: 'cu-meta' },
          h('span', { title: 'Git state' }, s.git),
          h('span', { title: fmtDate(s.modified) }, `changed ${relTime(s.modified)}`))),
      h('div', { class: 'mono cu-path', title: s.path }, s.path),
      h('div', { class: 'cu-reason' }, s.reason)),
    h('span', { class: 'cu-size' }, fmtBytes(s.bytes)),
    h('div', { class: 'cu-acts' }, actions));
}

// ---------- confirm and recycle ----------

function confirmRecycle(s) {
  const m = openModal({ title: s.kind === 'caches' ? `Recycle caches in ${s.name}?` : `Recycle ${s.name}?` });
  const targets = s.kind === 'caches' ? s.rels.map((r) => `${s.path}\\${r}`) : [s.path];
  m.body.append(
    h('p', null, s.kind === 'caches'
      ? 'These cache folders will go to the Windows Recycle Bin. Your tools recreate them when needed.'
      : 'This whole folder will go to the Windows Recycle Bin. You can restore it from there.'),
    h('ul', { class: 'paths' }, targets.map((t) => h('li', null, h('span', { class: 'mono', title: t }, t)))),
    h('dl', { class: 'facts' },
      h('dt', null, 'Size'), h('dd', null, fmtBytes(s.bytes)),
      h('dt', null, 'Git'), h('dd', null, s.git),
      h('dt', null, 'Last changed'), h('dd', null, `${relTime(s.modified)} (${fmtDate(s.modified)})`),
      h('dt', null, 'Why'), h('dd', null, s.reason)),
    h('p', { class: 'note' }, 'Shelf checks the folder again (size, changes, git) right before moving it, and stops if anything changed.'));
  const go = h('button', { class: 'btn danger with-icon', type: 'button' }, icon('bin'), 'Move to Recycle Bin');
  m.foot.append(h('button', { class: 'btn', type: 'button', onclick: () => m.close() }, 'Cancel'), go);
  go.addEventListener('click', async () => {
    m.setBusy(true);
    try {
      const res = await api('POST', '/api/cleanup/recycle', { id: s.id });
      view.toast(`Moved ${s.name} (${fmtBytes(res.bytes)}) to the Recycle Bin${res.note ? `. ${res.note}` : ''}`);
      m.close();
      view.onChanged();
      await load();
    } catch (e) {
      m.setBusy(false);
      m.body.querySelector('.errors')?.remove();
      m.body.append(h('div', { class: 'errors' }, e.message));
      go.disabled = true;
      await load();
    }
  });
}
