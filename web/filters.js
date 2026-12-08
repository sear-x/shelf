// Filtering, searching and sorting. Pure functions over the project list.

export const TOOLS = [
  { id: 'claude', label: 'Claude Code', short: 'CC' },
  { id: 'codex', label: 'Codex', short: 'CX' },
  { id: 'antigravity', label: 'Antigravity', short: 'AG' },
  { id: 'cursor', label: 'Cursor', short: 'CU' },
];

export const BIG_BLOAT = 100 * 1024 * 1024;

const isDirty = (p) => p.git.repo && p.git.changed + p.git.untracked > 0;

// All selected filters must match (AND). AI tool chips match the primary AI only.
export const FILTERS = [
  ...TOOLS.map((t) => ({
    id: `tool:${t.id}`, label: t.label, dot: `t-${t.id}`, title: `Projects where ${t.label} is the primary AI`,
    test: (p) => p.primaryTool === t.id,
  })),
  { id: 'noai', label: 'No AI', test: (p) => p.tools.length === 0 },
  { id: 'dirty', label: 'Uncommitted', test: isDirty },
  {
    id: 'unpushed', label: 'Unpushed',
    test: (p) => p.git.repo && !p.git.error && (p.git.ahead > 0 || !p.git.upstream),
  },
  { id: 'nogit', label: 'No git', test: (p) => !p.git.repo },
  { id: 'bloat', label: 'Bloat > 100 MB', test: (p) => p.size.bloat > BIG_BLOAT },
  { id: 'pinned', label: 'Pinned', test: (p) => p.pinned },
];

export function filterTest(id) {
  if (id.startsWith('tag:')) {
    const tag = id.slice(4);
    return (p) => p.tags.some((t) => t.toLowerCase() === tag);
  }
  const f = FILTERS.find((x) => x.id === id);
  return f ? f.test : () => true;
}

const toolLabel = (id) => TOOLS.find((t) => t.id === id)?.label || id;

function matchesTerms(p, terms) {
  if (!terms.length) return true;
  const hay = [p.name, p.path, p.git.branch || '', ...p.tags, ...p.tools.map(toolLabel)]
    .join('\n')
    .toLowerCase();
  return terms.every((t) => hay.includes(t));
}

export function applyQuery(projects, query, filters) {
  const terms = query.toLowerCase().split(/\s+/).filter(Boolean);
  const tests = [...filters].map(filterTest);
  return projects.filter((p) => tests.every((t) => t(p)) && matchesTerms(p, terms));
}

const SORT_KEYS = {
  name: (p) => p.name.toLowerCase(),
  // Grouped by primary AI (in tool order), busiest first within a group when descending.
  tools: (p) => {
    const i = TOOLS.findIndex((t) => t.id === p.primaryTool);
    const use = (p.aiUsage || []).find((u) => u.tool === p.primaryTool);
    return i < 0 ? -1 : (TOOLS.length - i) * 1e6 + Math.min(use?.sessions || 0, 999999);
  },
  git: (p) => (p.git.repo ? p.git.changed + p.git.untracked + p.git.ahead : -1),
  size: (p) => p.size.total,
  bloat: (p) => p.size.bloat,
  modified: (p) => Date.parse(p.modified) || 0,
  pinned: (p) => (p.pinned ? 1 : 0),
};

const cmp = (a, b) => (a < b ? -1 : a > b ? 1 : 0);

// Pinned projects always come first; then the chosen column; then name.
export function sortProjects(list, { key, dir }) {
  const k = SORT_KEYS[key] || SORT_KEYS.name;
  return [...list].sort(
    (a, b) => b.pinned - a.pinned || cmp(k(a), k(b)) * dir || a.name.localeCompare(b.name),
  );
}

// tagCounts returns [{label, n}] for every tag in use, most used first.
export function tagCounts(projects) {
  const m = new Map();
  for (const p of projects) {
    for (const t of p.tags) {
      const k = t.toLowerCase();
      const e = m.get(k) || { label: t, n: 0 };
      e.n++;
      m.set(k, e);
    }
  }
  return [...m.values()].sort((a, b) => b.n - a.n || a.label.localeCompare(b.label));
}
