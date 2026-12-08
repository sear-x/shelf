// Shelf UI: state, rendering and events.
import './focus.js'; // no stuck focus ring on clicked buttons
import { api, startHeartbeat } from './api.js';
import { h, fmtBytes, relTime } from './format.js';
import { FILTERS, applyQuery, sortProjects, tagCounts } from './filters.js';
import { renderRows } from './table.js';
import { icon, fillIcons } from './icons.js';
import { openCleanDialog } from './clean.js';
import { openFoldersDialog } from './folders.js';
import { openPrimaryDialog } from './primary.js';
import { initDownloads, showDownloads } from './downloads.js';
import { initCleanup, showCleanup } from './cleanup.js';

const $ = (id) => document.getElementById(id);
const els = {
  q: $('q'), status: $('status'), rescan: $('rescan'), filters: $('filters'), banner: $('banner'),
  grid: $('grid'), rows: $('rows'), empty: $('empty'), summary: $('summary'), toast: $('toast'),
  folders: $('folders'), downloads: $('downloads'), cleanup: $('cleanup'),
  tabs: { projects: $('tab-projects'), downloads: $('tab-downloads'), cleanup: $('tab-cleanup') },
};

const state = {
  projects: [],
  status: {},
  loaded: false,
  query: '',
  filters: new Set(),
  sort: { key: 'modified', dir: -1 },
  selected: null,
  editing: null,
  visible: [],
  view: 'projects', // or 'downloads' or 'cleanup'
};

const PHASES = { discover: 'Finding projects', details: 'Reading git & AI markers', sizes: 'Measuring sizes' };

// ---------- rendering ----------

function render() {
  if (state.view !== 'projects') return;
  pruneTagFilters();
  state.visible = sortProjects(applyQuery(state.projects, state.query, state.filters), state.sort);
  if (!state.visible.some((p) => p.id === state.selected)) {
    state.selected = state.query && state.visible.length ? state.visible[0].id : null;
  }
  const roots = new Set(state.projects.map((p) => p.root));
  renderRows(els.rows, state.visible, {
    selected: state.selected, editing: state.editing, multiRoot: roots.size > 1, actions,
  });
  renderFilters();
  renderHeader();
  renderStatus();
  renderSummary();
  renderEmpty();
}

function pruneTagFilters() {
  const tags = new Set(tagCounts(state.projects).map((t) => `tag:${t.label.toLowerCase()}`));
  for (const f of state.filters) if (f.startsWith('tag:') && !tags.has(f)) state.filters.delete(f);
}

function renderFilters() {
  const chip = (id, label, count, dot, title) => {
    const on = state.filters.has(id);
    return h('button', {
      type: 'button', class: on ? 'chip on' : 'chip', 'aria-pressed': String(on), title: title || null,
      onclick: () => toggleFilter(id),
    }, dot ? h('span', { class: `dot ${dot}` }) : null, label, h('span', { class: 'n' }, count));
  };
  const items = FILTERS.map((f) => chip(f.id, f.label, state.projects.filter(f.test).length, f.dot, f.title));
  const tags = tagCounts(state.projects);
  if (tags.length) {
    items.push(h('span', { class: 'chip-sep' }));
    for (const t of tags) items.push(chip(`tag:${t.label.toLowerCase()}`, `#${t.label}`, t.n));
  }
  if (state.filters.size) {
    items.push(h('button', {
      type: 'button', class: 'chip clear',
      onclick: () => { state.filters.clear(); render(); },
    }, 'Clear filters'));
  }
  els.filters.replaceChildren(...items);
}

function renderHeader() {
  for (const th of els.grid.querySelectorAll('th[data-sort]')) {
    const on = th.dataset.sort === state.sort.key;
    th.classList.toggle('sorted', on);
    th.classList.toggle('asc', on && state.sort.dir === 1);
    th.setAttribute('aria-sort', on ? (state.sort.dir === 1 ? 'ascending' : 'descending') : 'none');
  }
}

function renderStatus() {
  const s = state.status;
  els.status.classList.toggle('busy', !!s.scanning);
  if (s.scanning) {
    const label = PHASES[s.phase] || 'Scanning';
    els.status.textContent = s.total ? `${label} ${s.done}/${s.total}` : label;
  } else if (s.lastScan) {
    els.status.textContent = `Scanned ${relTime(s.lastScan)}`;
  } else {
    els.status.textContent = state.loaded ? 'Showing cached results' : '';
  }
  els.rescan.disabled = !!s.scanning;
  const errs = s.errors || [];
  els.banner.hidden = !errs.length;
  els.banner.textContent = errs.join(' · ');
}

function renderSummary() {
  const v = state.visible;
  const total = v.reduce((n, p) => n + p.size.total, 0);
  const bloat = v.reduce((n, p) => n + p.size.bloat, 0);
  const count = v.length === state.projects.length
    ? `${v.length} projects`
    : `${v.length} of ${state.projects.length} projects`;
  els.summary.textContent = `${count} · ${fmtBytes(total)} · ${fmtBytes(bloat)} bloat`;
}

function renderEmpty() {
  let msg = '';
  if (!state.loaded) msg = 'Loading…';
  else if (!state.projects.length) {
    msg = state.status.scanning
      ? 'Looking for projects…'
      : 'No projects found. Use Folders (top right) to choose where Shelf looks.';
  } else if (!state.visible.length) msg = 'No projects match the search and filters.';
  els.empty.hidden = !msg;
  els.empty.textContent = msg;
  els.grid.hidden = !!msg && !state.visible.length;
}

function markSelection() {
  for (const tr of els.rows.children) {
    const on = tr.dataset.id === state.selected;
    tr.classList.toggle('sel', on);
    if (on) tr.scrollIntoView({ block: 'nearest' });
  }
}

let toastTimer;
function toast(msg, isError = false) {
  els.toast.textContent = msg;
  els.toast.classList.toggle('err', isError);
  els.toast.hidden = false;
  clearTimeout(toastTimer);
  toastTimer = setTimeout(() => { els.toast.hidden = true; }, isError ? 5000 : 2200);
}

// ---------- actions ----------

function toggleFilter(id) {
  if (state.filters.has(id)) state.filters.delete(id);
  else state.filters.add(id);
  render();
}

async function saveMeta(p, meta) {
  try {
    const saved = await api('PUT', `/api/projects/${encodeURIComponent(p.id)}/meta`, meta);
    const cur = state.projects.find((x) => x.id === p.id);
    if (cur) {
      cur.tags = saved.tags || [];
      cur.pinned = saved.pinned;
    }
  } catch (e) {
    toast(`Could not save: ${e.message}`, true);
  }
  render();
}

const actions = {
  select(id) {
    state.selected = id;
    markSelection();
  },
  async open(p, how) {
    state.selected = p.id;
    markSelection();
    try {
      await api('POST', `/api/projects/${encodeURIComponent(p.id)}/open?with=${how}`);
      toast(`Opened ${p.name} in ${how === 'explorer' ? 'Explorer' : 'Terminal'}`);
    } catch (e) {
      toast(`Could not open ${p.name}: ${e.message}`, true);
    }
  },
  togglePin(p) {
    saveMeta(p, { tags: p.tags, pinned: !p.pinned });
  },
  setTags(p, tags) {
    saveMeta(p, { tags, pinned: p.pinned });
  },
  startEdit(id) {
    state.editing = id;
    state.selected = id;
    render();
  },
  endEdit(p, value) {
    state.editing = null;
    const add = value.split(',').map((s) => s.trim()).filter(Boolean);
    if (add.length) saveMeta(p, { tags: [...p.tags, ...add], pinned: p.pinned });
    else render();
  },
  filterTag(tag) {
    toggleFilter(`tag:${tag.toLowerCase()}`);
  },
  choosePrimary(p) {
    state.selected = p.id;
    markSelection();
    openPrimaryDialog(p, {
      toast,
      onSaved(updated) {
        const i = state.projects.findIndex((x) => x.id === updated.id);
        if (i >= 0) state.projects[i] = updated;
        render();
      },
    });
  },
  clean(p) {
    state.selected = p.id;
    markSelection();
    openCleanDialog(p, {
      toast,
      onDone(updated) {
        if (updated) {
          const i = state.projects.findIndex((x) => x.id === updated.id);
          if (i >= 0) state.projects[i] = updated;
        }
        render();
        refresh();
      },
    });
  },
};

// ---------- views ----------

function setView(name) {
  state.view = name;
  for (const [k, btn] of Object.entries(els.tabs)) {
    btn.classList.toggle('on', k === name);
    btn.setAttribute('aria-pressed', String(k === name));
  }
  for (const el of document.querySelectorAll('[data-view]')) el.hidden = el.dataset.view !== name;
  if (name === 'projects') {
    els.banner.hidden = true; // render() decides
    render();
  } else if (name === 'downloads') {
    els.summary.replaceChildren();
    showDownloads();
  } else {
    els.summary.replaceChildren();
    showCleanup();
  }
}

function moveSelection(delta) {
  const v = state.visible;
  if (!v.length) return;
  const i = v.findIndex((p) => p.id === state.selected);
  const next = i < 0 ? (delta > 0 ? 0 : v.length - 1) : Math.min(v.length - 1, Math.max(0, i + delta));
  actions.select(v[next].id);
}

const selectedProject = () => state.visible.find((p) => p.id === state.selected);

// ---------- data ----------

let pollTimer;
async function refresh() {
  clearTimeout(pollTimer);
  try {
    const data = await api('GET', '/api/projects');
    state.projects = data.projects;
    state.status = data.status;
    state.loaded = true;
    if (!state.editing) render(); // never yank a tag input away mid-typing
  } catch (e) {
    els.status.classList.remove('busy');
    els.status.textContent = 'Disconnected from Shelf';
  }
  pollTimer = setTimeout(refresh, state.status.scanning ? 700 : 30000);
}

// ---------- events ----------

els.q.addEventListener('input', () => {
  state.query = els.q.value;
  render();
});

els.rescan.addEventListener('click', async () => {
  try {
    await api('POST', '/api/rescan');
  } catch (e) {
    toast(`Rescan failed: ${e.message}`, true);
  }
  refresh();
});

for (const th of els.grid.querySelectorAll('th[data-sort]')) {
  th.addEventListener('click', () => {
    const key = th.dataset.sort;
    state.sort = state.sort.key === key
      ? { key, dir: -state.sort.dir }
      : { key, dir: key === 'name' ? 1 : -1 };
    render();
  });
}

els.tabs.projects.addEventListener('click', () => setView('projects'));
els.tabs.downloads.addEventListener('click', () => setView('downloads'));
els.tabs.cleanup.addEventListener('click', () => setView('cleanup'));
els.folders.addEventListener('click', () => openFoldersDialog({ toast, onSaved: () => setTimeout(refresh, 300) }));

document.addEventListener('keydown', (e) => {
  if (e.ctrlKey || e.altKey || e.metaKey) return;
  if (state.view !== 'projects' || document.querySelector('dialog[open]')) return;
  const inSearch = e.target === els.q;
  const typing = !inSearch && e.target.matches('input, textarea');
  if (typing) return;

  if (e.key === '/' && !inSearch) {
    e.preventDefault();
    els.q.focus();
    els.q.select();
  } else if (e.key === 'Escape' && inSearch) {
    els.q.value = '';
    state.query = '';
    els.q.blur();
    render();
  } else if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
    e.preventDefault();
    moveSelection(e.key === 'ArrowDown' ? 1 : -1);
  } else if (e.key === 'Enter') {
    const p = selectedProject();
    if (p) {
      e.preventDefault();
      actions.open(p, e.shiftKey ? 'terminal' : 'explorer');
    }
  } else if (!inSearch && (e.key === 't' || e.key === 'T')) {
    const p = selectedProject();
    if (p) actions.open(p, 'terminal');
  } else if (!inSearch && (e.key === 'p' || e.key === 'P')) {
    const p = selectedProject();
    if (p) actions.togglePin(p);
  }
});

window.addEventListener('focus', () => { if (!state.status.scanning) refresh(); });

// Sort carets are SVG, shown by CSS on the sorted column.
for (const th of els.grid.querySelectorAll('th[data-sort]')) th.append(icon('caret', { cls: 'caret' }));
fillIcons();
initDownloads(els.downloads, { toast });
initCleanup(els.cleanup, { toast, onChanged: () => setTimeout(refresh, 300) });

startHeartbeat();
refresh();
