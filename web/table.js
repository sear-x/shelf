// Builds the project table rows.
import { h, svg, fmtBytes, relTime, fmtDate } from './format.js';
import { TOOLS, BIG_BLOAT } from './filters.js';

const ICON_FOLDER = ['M3 7.5A2.5 2.5 0 0 1 5.5 5H9l2 2h7.5A2.5 2.5 0 0 1 21 9.5v7a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 16.5z'];
const ICON_TERMINAL = ['M4 5.5h16v13H4z', 'M8 10l3 2.25L8 14.5', 'M13 15h3.5'];

const stop = (fn) => (e) => {
  e.stopPropagation();
  fn(e);
};

// ctx: { selected, editing, multiRoot, actions }
export function renderRows(tbody, list, ctx) {
  const frag = document.createDocumentFragment();
  for (const p of list) frag.append(row(p, ctx));
  tbody.replaceChildren(frag);
}

function row(p, ctx) {
  const a = ctx.actions;
  return h(
    'tr',
    {
      dataset: { id: p.id },
      class: p.id === ctx.selected ? 'sel' : null,
      onclick: () => a.select(p.id),
      ondblclick: (e) => {
        if (!e.target.closest('button, input, .tag')) a.open(p, 'explorer');
      },
    },
    h('td', null, h('button', {
      class: p.pinned ? 'pin on' : 'pin', type: 'button',
      title: p.pinned ? 'Unpin (P)' : 'Pin to top (P)', 'aria-pressed': String(p.pinned),
      onclick: stop(() => a.togglePin(p)),
    }, p.pinned ? '★' : '☆')),
    h('td', { title: p.path },
      h('span', { class: 'name' }, p.name),
      ctx.multiRoot ? h('span', { class: 'root' }, p.root) : null),
    h('td', null, toolsCell(p)),
    h('td', null, gitCell(p.git)),
    sizeCell(p.size),
    bloatCell(p.size),
    h('td', { title: fmtDate(p.modified) }, relTime(p.modified)),
    h('td', null, tagsCell(p, ctx)),
    h('td', null, h('div', { class: 'acts' },
      h('button', {
        class: 'icon', type: 'button', title: 'Open in Explorer (Enter)',
        'aria-label': `Open ${p.name} in Explorer`, onclick: stop(() => a.open(p, 'explorer')),
      }, svg(...ICON_FOLDER)),
      h('button', {
        class: 'icon', type: 'button', title: 'Open in Terminal (T)',
        'aria-label': `Open ${p.name} in Terminal`, onclick: stop(() => a.open(p, 'terminal')),
      }, svg(...ICON_TERMINAL)))),
  );
}

function toolsCell(p) {
  const used = TOOLS.filter((t) => p.tools.includes(t.id));
  if (!used.length) return h('span', { class: 'dim' }, '—');
  return used.map((t) => h('span', { class: `badge t-${t.id}`, title: t.label }, t.short));
}

function gitCell(g) {
  if (!g.repo) return h('span', { class: 'dim', title: 'Not a git repository' }, '—');
  if (g.error) return h('span', { class: 'g-err', title: g.error }, 'git error');
  const dirty = g.changed + g.untracked;
  const branchTitle = g.upstream ? `${g.branch} → ${g.upstream}` : `${g.branch} (no upstream: local only)`;
  const dirtyTitle = `${g.changed} changed, ${g.untracked} untracked` + (g.conflicts ? `, ${g.conflicts} conflicts` : '');
  return h('div', { class: 'git' },
    h('span', { class: 'branch', title: branchTitle }, g.detached ? `@${g.branch}` : g.branch || '(no commits)'),
    dirty
      ? h('span', { class: 'g-dirty', title: dirtyTitle }, `●${dirty}`)
      : h('span', { class: 'g-clean', title: 'Working tree clean' }, '✓'),
    g.ahead ? h('span', { class: 'g-ahead', title: `${g.ahead} commit(s) to push` }, `↑${g.ahead}`) : null,
    g.behind ? h('span', { class: 'g-behind', title: `${g.behind} commit(s) to pull` }, `↓${g.behind}`) : null);
}

const measuring = () => h('td', { class: 'num dim', title: 'Measuring…' }, '…');

function sizeCell(s) {
  if (!s.done && !s.stale) return measuring();
  const title = [
    `${fmtBytes(s.total)} · ${s.files.toLocaleString()} files`,
    s.errors ? `${s.errors} unreadable folder(s) skipped` : '',
    s.stale ? 'cached value, refreshing' : '',
  ].filter(Boolean).join(' · ');
  return h('td', { class: s.stale ? 'num stale' : 'num', title }, fmtBytes(s.total));
}

function bloatCell(s) {
  if (!s.done && !s.stale) return measuring();
  if (!s.bloat) return h('td', { class: 'num dim', title: 'No build caches found' }, '—');
  const pct = s.total ? Math.round((100 * s.bloat) / s.total) : 0;
  const title = [
    `${fmtBytes(s.bloat)} rebuildable (${pct}% of project)`,
    ...(s.bloatDirs || []).map((d) => `${fmtBytes(d.bytes).padStart(9)}   ${d.rel}`),
  ].join('\n');
  const fill = h('i');
  fill.style.width = `${pct}%`; // CSSOM, allowed by the strict CSP (inline style attributes are not)
  return h('td', { class: s.stale ? 'num stale' : 'num', title },
    h('div', { class: 'bloat' },
      h('span', { class: s.bloat > BIG_BLOAT ? 'big' : null }, fmtBytes(s.bloat)),
      h('span', { class: 'meter' }, fill)));
}

function tagsCell(p, ctx) {
  const a = ctx.actions;
  if (ctx.editing === p.id) return tagInput(p, a);
  return h('div', { class: 'tags' },
    p.tags.map((t) => h('span', { class: 'tag', title: `Filter by “${t}”`, onclick: stop(() => a.filterTag(t)) },
      t,
      h('button', {
        class: 'x', type: 'button', title: `Remove “${t}”`, 'aria-label': `Remove tag ${t}`,
        onclick: stop(() => a.setTags(p, p.tags.filter((x) => x !== t))),
      }, '×'))),
    h('button', { class: 'add', type: 'button', title: 'Add tags', onclick: stop(() => a.startEdit(p.id)) }, '+ tag'));
}

function tagInput(p, a) {
  const input = h('input', {
    class: 'tag-input', type: 'text', maxlength: '200',
    placeholder: 'tags, comma separated', 'aria-label': `Add tags to ${p.name}`,
  });
  let finished = false;
  const finish = (commit) => {
    if (finished) return;
    finished = true;
    a.endEdit(p, commit ? input.value : '');
  };
  input.addEventListener('keydown', (e) => {
    e.stopPropagation();
    if (e.key === 'Enter') finish(true);
    else if (e.key === 'Escape') finish(false);
  });
  input.addEventListener('blur', () => finish(true));
  input.addEventListener('click', (e) => e.stopPropagation());
  queueMicrotask(() => input.focus());
  return input;
}
