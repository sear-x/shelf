// "Primary AI" dialog: let the user override which AI tool a project mainly uses.
import { api } from './api.js';
import { h } from './format.js';
import { openModal } from './modal.js';
import { TOOLS } from './filters.js';

// openPrimaryDialog shows the choice for project p. onSaved(updatedProject) runs after a save.
export function openPrimaryDialog(p, { toast, onSaved }) {
  const m = openModal({ title: `Primary AI for ${p.name}` });
  const usage = new Map((p.aiUsage || []).map((u) => [u.tool, u]));
  const current = p.primaryManual ? p.primaryTool : '';
  const detected = detectedPrimary(p);

  const option = (value, label, hint) => {
    const input = h('input', { type: 'radio', name: 'primary', value });
    input.checked = value === current;
    return h('label', { class: 'choice' }, input, h('span', null, label), hint ? h('span', { class: 'dim' }, hint) : null);
  };
  const hintFor = (id) => {
    const u = usage.get(id);
    if (!u) return 'no history here';
    if (u.touchedOnly) return 'only read files here';
    return [u.sessions ? `${u.sessions} session${u.sessions === 1 ? '' : 's'}` : '', u.marker ? 'has its files' : '']
      .filter(Boolean).join(' · ');
  };

  const form = h('form', { class: 'choices' },
    option('', 'Automatic', detected ? `currently ${detected}` : 'no AI detected'),
    TOOLS.map((t) => option(t.id, t.label, hintFor(t.id))));
  form.addEventListener('submit', (e) => e.preventDefault());
  m.body.append(
    h('p', { class: 'note' }, 'Automatic picks the tool with the most sessions in this folder. Your choice is saved in Shelf only.'),
    form);

  const save = h('button', { class: 'btn primary', type: 'button' }, 'Save');
  m.foot.append(h('button', { class: 'btn', type: 'button', onclick: () => m.close() }, 'Cancel'), save);
  save.addEventListener('click', async () => {
    const tool = form.querySelector('input:checked')?.value || '';
    m.setBusy(true);
    try {
      const updated = await api('PUT', `/api/projects/${encodeURIComponent(p.id)}/primary`, { tool });
      onSaved(updated);
      m.close();
    } catch (e) {
      m.setBusy(false);
      toast(`Could not save: ${e.message}`, true);
    }
  });
}

// detectedPrimary is the label of the automatic choice (the server sends it as
// detectedTool while the user's own choice is in effect).
function detectedPrimary(p) {
  const id = p.primaryManual ? p.detectedTool : p.primaryTool;
  return TOOLS.find((t) => t.id === id)?.label || '';
}
