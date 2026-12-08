// "Folders" dialog: scan folders (roots), single extra projects, the Downloads folder,
// and folders found in AI tool history that Shelf is not tracking yet.
import { api } from './api.js';
import { h } from './format.js';
import { icon } from './icons.js';
import { openModal } from './modal.js';
import { TOOLS } from './filters.js';

export async function openFoldersDialog({ toast, onSaved }) {
  let data;
  try {
    data = await api('GET', '/api/folders');
  } catch (e) {
    toast(`Could not load folders: ${e.message}`, true);
    return;
  }
  const draft = { roots: [...data.roots], extraProjects: [...data.extraProjects], downloads: data.downloads };
  const m = openModal({ title: 'Folders', wide: true });
  const error = h('div', { class: 'errors', hidden: true });
  const save = h('button', { class: 'btn primary', type: 'button' }, 'Save');
  const cancel = h('button', { class: 'btn', type: 'button', onclick: () => m.close() }, 'Cancel');

  const rootsList = h('ul', { class: 'paths' });
  const extrasList = h('ul', { class: 'paths' });
  const discovered = h('div');
  const downloads = h('input', { type: 'text', class: 'path-input', spellcheck: 'false', 'aria-label': 'Downloads folder' });
  downloads.value = draft.downloads;

  const pathList = (ul, list, empty) => {
    ul.replaceChildren(...(list.length ? list.map((p, i) => h('li', null,
      h('span', { class: 'mono', title: p }, p),
      h('button', {
        class: 'icon', type: 'button', title: 'Remove', 'aria-label': `Remove ${p}`,
        onclick: () => { list.splice(i, 1); render(); },
      }, icon('close')))) : [h('li', { class: 'dim' }, empty)]));
  };

  const adder = (list, placeholder) => {
    const input = h('input', { type: 'text', class: 'path-input', placeholder, spellcheck: 'false', 'aria-label': placeholder });
    const add = () => {
      const v = input.value.trim().replace(/^"|"$/g, '');
      if (!v) return;
      if (!list.some((x) => x.toLowerCase() === v.toLowerCase())) list.push(v);
      input.value = '';
      render();
    };
    input.addEventListener('keydown', (e) => { if (e.key === 'Enter') { e.preventDefault(); add(); } });
    return h('div', { class: 'adder' }, input,
      h('button', { class: 'btn with-icon', type: 'button', onclick: add }, icon('plus'), 'Add'));
  };

  const renderDiscovered = () => {
    const tracked = new Set([...draft.roots, ...draft.extraProjects].map((x) => x.toLowerCase()));
    const list = data.discovered.filter((c) => !tracked.has(c.path.toLowerCase()));
    if (!data.historyReady) {
      discovered.replaceChildren(h('p', { class: 'dim' }, 'AI history is read during the first scan. Try again in a moment.'));
      return;
    }
    if (!list.length) {
      discovered.replaceChildren(h('p', { class: 'dim' }, 'Nothing new: every folder in your AI history is already on the Shelf.'));
      return;
    }
    discovered.replaceChildren(h('ul', { class: 'paths found' }, list.map((c) => h('li', null,
      h('span', { class: 'found-name' }, c.name),
      h('span', { class: 'mono dim', title: c.path }, c.path),
      h('span', { class: 'found-tools' }, c.tools.map((id) => {
        const t = TOOLS.find((x) => x.id === id);
        return h('span', { class: `badge t-${id}`, title: t ? t.label : id }, t ? t.short : id);
      })),
      h('button', {
        class: 'btn small with-icon', type: 'button', title: `Track ${c.path} as a project`,
        onclick: () => addFound(c),
      }, icon('plus'), 'Add to Shelf')))));
  };

  async function addFound(c) {
    m.setBusy(true);
    try {
      data = await api('POST', `/api/folders/discovered/${encodeURIComponent(c.id)}/add`);
      // Keep any unsaved edits in the dialog, plus the folder just added.
      if (!draft.extraProjects.some((x) => x.toLowerCase() === c.path.toLowerCase())) draft.extraProjects.push(c.path);
      toast(`Added ${c.name}`);
      onSaved();
    } catch (e) {
      toast(`Could not add ${c.name}: ${e.message}`, true);
    }
    m.setBusy(false);
    render();
  }

  function render() {
    pathList(rootsList, draft.roots, 'No scan folders');
    pathList(extrasList, draft.extraProjects, 'No single projects yet');
    renderDiscovered();
  }

  m.body.append(
    h('section', null,
      h('h3', null, 'Scan folders'),
      h('p', { class: 'note' }, 'Every folder directly inside these is listed as a project. Shelf only reads them.'),
      rootsList, adder(draft.roots, 'Add a scan folder, e.g. D:\\Code')),
    h('section', null,
      h('h3', null, 'Single projects'),
      h('p', { class: 'note' }, 'Individual project folders that live elsewhere (Desktop, Documents, ...). Nothing is moved.'),
      extrasList, adder(draft.extraProjects, 'Add a project folder, e.g. C:\\AI')),
    h('section', null,
      h('h3', null, 'Discovered outside your folders'),
      h('p', { class: 'note' }, 'Existing folders that Claude Code, Codex or Antigravity remember, read from their history.'),
      discovered),
    h('section', null,
      h('h3', null, 'Downloads folder'),
      h('p', { class: 'note' }, 'The folder the Downloads tab sorts.'),
      downloads),
    error);
  m.foot.append(cancel, save);
  render();

  save.addEventListener('click', async () => {
    error.hidden = true;
    m.setBusy(true);
    try {
      await api('PUT', '/api/folders', {
        roots: draft.roots, extraProjects: draft.extraProjects, downloads: downloads.value.trim(),
      });
      m.setBusy(false);
      toast('Folders saved; rescanning');
      onSaved();
      m.close();
    } catch (e) {
      m.setBusy(false);
      error.textContent = e.message;
      error.hidden = false;
    }
  });
}
