// Builds the project table rows.
import { h, fmtBytes, relTime, fmtDate } from './format.js';
import { icon } from './icons.js';
import { TOOLS, BIG_BLOAT } from './filters.js';

const stop = (fn) => (e) => {
  e.stopPropagation();
  fn(e);
};

const none = (title) => h('span', { class: 'dim none', title }, icon('dash'));

// ctx: { selected, editing, multiRoot, actions }
export function renderRows(tbody, list, ctx) {
  const frag = document.createDocumentFragment();
  for (const p of list) frag.append(row(p, ctx));
  tbody.replaceChildren(frag);
}

function row(p, ctx) {
  const a = ctx.actions;
  const hasBloat = p.size.bloat > 0 && (p.size.done || p.size.stale);
  return h(
    'tr',
    {
      dataset: { id: p.id },
      class: p.id === ctx.selected ? 'sel' : null,
      onclick: () => a.select(p.id),
      ondblclick: (e) => {
        if (!e.target.closest('button, input, .tag, .bloat-btn, .ai-btn')) a.open(p, 'explorer');
      },
    },
    h('td', null, h('button', {
      class: p.pinned ? 'pin on' : 'pin', type: 'button',
      title: p.pinned ? 'Unpin (P)' : 'Pin to top (P)', 'aria-pressed': String(p.pinned),
      'aria-label': p.pinned ? `Unpin ${p.name}` : `Pin ${p.name}`,
      onclick: stop(() => a.togglePin(p)),
    }, icon('star', { filled: p.pinned }))),
    h('td', { title: p.path },
      h('span', { class: 'name' }, p.name),
      p.extra ? h('span', { class: 'root', title: 'Tracked on its own (outside your scan folders)' }, p.root)
        : ctx.multiRoot ? h('span', { class: 'root' }, p.root) : null),
    h('td', null, toolsCell(p, a)),
    h('td', null, gitCell(p.git)),
    sizeCell(p.size),
    bloatCell(p, a),
    h('td', { title: fmtDate(p.modified) }, relTime(p.modified)),
    h('td', null, tagsCell(p, ctx)),
    h('td', null, h('div', { class: 'acts' },
      hasBloat ? h('button', {
        class: 'icon', type: 'button', title: 'Clean bloat (to the Recycle Bin)',
        'aria-label': `Clean bloat in ${p.name}`, onclick: stop(() => a.clean(p)),
      }, icon('bin')) : null,
      h('button', {
        class: 'icon', type: 'button', title: 'Open in Explorer (Enter)',
        'aria-label': `Open ${p.name} in Explorer`, onclick: stop(() => a.open(p, 'explorer')),
      }, icon('folder')),
      h('button', {
        class: 'icon', type: 'button', title: 'Open in Terminal (T)',
        'aria-label': `Open ${p.name} in Terminal`, onclick: stop(() => a.open(p, 'terminal')),
      }, icon('terminal')))),
  );
}

const plural = (n, word) => `${n} ${word}${n === 1 ? '' : 's'}`;

// usageText describes one tool's footprint, e.g. "Codex · 12 sessions · project has its files".
function usageText(t, u) {
  const parts = [t.label];
  if (u?.sessions) parts.push(plural(u.sessions, 'session'));
  if (u?.marker) parts.push('project has its files');
  return parts.join(' · ');
}

function toolsCell(p, a) {
  const usage = new Map((p.aiUsage || []).map((u) => [u.tool, u]));
  const others = TOOLS.filter((t) => (p.otherTools || []).includes(t.id));
  const primary = TOOLS.find((t) => t.id === p.primaryTool);
  const touched = TOOLS.filter((t) => usage.get(t.id)?.touchedOnly);
  const lines = [];
  if (primary) lines.push(`Primary: ${usageText(primary, usage.get(primary.id))}${p.primaryManual ? ' (chosen by you)' : ''}`);
  for (const t of others) lines.push(`Also used: ${usageText(t, usage.get(t.id))}`);
  for (const t of touched) {
    lines.push(`${t.label} only read files here from another workspace (${plural(usage.get(t.id).sessions || 0, 'record')})`);
  }
  lines.push('', 'Click to choose the primary AI');

  const kids = [];
  if (primary) {
    kids.push(h('span', { class: `badge primary t-${primary.id}${p.primaryManual ? ' manual' : ''}` }, primary.short));
  }
  for (const t of others) kids.push(h('span', { class: `badge minor t-${t.id}` }, t.short));
  if (!kids.length) {
    if (!touched.length) lines.unshift('No AI tool markers or history found');
    kids.push(icon('dash'));
  }
  return h('button', {
    class: 'ai-btn', type: 'button', title: lines.join('\n'),
    'aria-label': primary ? `Primary AI ${primary.label}; change` : 'Choose primary AI',
    onclick: stop(() => a.choosePrimary(p)),
  }, kids);
}

function gitCell(g) {
  if (!g.repo) return none('Not a git repository');
  if (g.error) return h('span', { class: 'g-err', title: g.error }, 'git error');
  const dirty = g.changed + g.untracked;
  const branchTitle = g.upstream ? `${g.branch}, tracking ${g.upstream}` : `${g.branch} (no upstream: local only)`;
  const dirtyTitle = `${g.changed} changed, ${g.untracked} untracked` + (g.conflicts ? `, ${g.conflicts} conflicts` : '');
  return h('div', { class: 'git' },
    h('span', { class: 'branch', title: branchTitle }, g.detached ? `@${g.branch}` : g.branch || '(no commits)'),
    !g.upstream ? h('span', { class: 'g-local', title: 'No upstream remote: this branch has never been pushed' }, 'local') : null,
    dirty
      ? h('span', { class: 'g-dirty', title: dirtyTitle }, icon('dot'), String(dirty))
      : h('span', { class: 'g-clean', title: 'Working tree clean' }, icon('check')),
    g.ahead ? h('span', { class: 'g-ahead', title: `${g.ahead} commit(s) to push` }, icon('up'), String(g.ahead)) : null,
    g.behind ? h('span', { class: 'g-behind', title: `${g.behind} commit(s) to pull` }, icon('down'), String(g.behind)) : null);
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

const KIND_LABEL = { cache: 'Caches', build: 'Build output' };

function bloatTitle(s) {
  const pct = s.total ? Math.round((100 * s.bloat) / s.total) : 0;
  const lines = [`${fmtBytes(s.bloat)} rebuildable (${pct}% of project)`];
  for (const kind of ['cache', 'build']) {
    const dirs = (s.bloatDirs || []).filter((d) => (d.kind || 'cache') === kind);
    if (!dirs.length) continue;
    lines.push('', `${KIND_LABEL[kind]}: ${fmtBytes(kind === 'cache' ? s.cache : s.build)}`);
    for (const d of dirs) lines.push(`${fmtBytes(d.bytes).padStart(9)}   ${d.rel}`);
  }
  lines.push('', 'Click to clean (sends to the Recycle Bin)');
  return lines.join('\n');
}

function bloatCell(p, a) {
  const s = p.size;
  if (!s.done && !s.stale) return measuring();
  if (!s.bloat) return h('td', { class: 'num' }, none('No caches or build output found'));
  const pct = s.total ? Math.round((100 * s.bloat) / s.total) : 0;
  const fill = h('i');
  fill.style.width = `${pct}%`; // CSSOM, allowed by the strict CSP (inline style attributes are not)
  return h('td', { class: s.stale ? 'num stale' : 'num' },
    h('button', {
      class: 'bloat-btn', type: 'button', title: bloatTitle(s),
      'aria-label': `Clean ${fmtBytes(s.bloat)} of bloat in ${p.name}`, onclick: stop(() => a.clean(p)),
    },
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
      }, icon('close')))),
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
