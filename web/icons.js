// Inline SVG icons (24x24, stroked). Used instead of Unicode arrows, stars and checks,
// which render inconsistently across fonts.
import { svg } from './format.js';

const PATHS = {
  star: ['M12 3.6l2.55 5.2 5.75.84-4.15 4.05.98 5.71L12 16.7l-5.13 2.7.98-5.71L3.7 9.64l5.75-.84z'],
  check: ['M5 12.5l4.5 4.5L19 7.5'],
  up: ['M12 19V5', 'M6.5 10.5L12 5l5.5 5.5'],
  down: ['M12 5v14', 'M6.5 13.5L12 19l5.5-5.5'],
  right: ['M5 12h14', 'M13.5 6.5L19 12l-5.5 5.5'],
  dot: ['M12 8.6a3.4 3.4 0 1 0 0 6.8 3.4 3.4 0 1 0 0-6.8z'],
  close: ['M7 7l10 10', 'M17 7L7 17'],
  dash: ['M8 12h8'],
  caret: ['M7.5 10l4.5 4.5 4.5-4.5'],
  folder: ['M3 7.5A2.5 2.5 0 0 1 5.5 5H9l2 2h7.5A2.5 2.5 0 0 1 21 9.5v7a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 16.5z'],
  terminal: ['M4 5.5h16v13H4z', 'M8 10l3 2.25L8 14.5', 'M13 15h3.5'],
  bin: ['M4.5 7h15', 'M9.5 7V4.8h5V7', 'M6.5 7l.9 12.2h9.2l.9-12.2', 'M10.2 10.5v5.5', 'M13.8 10.5v5.5'],
  folders: ['M3 7.5A2.5 2.5 0 0 1 5.5 5H9l2 2h7.5A2.5 2.5 0 0 1 21 9.5v7a2.5 2.5 0 0 1-2.5 2.5h-13A2.5 2.5 0 0 1 3 16.5z', 'M12 10.5v5', 'M9.5 13h5'],
  undo: ['M9 14.5L4.5 10 9 5.5', 'M4.5 10h10a5 5 0 0 1 0 10H11'],
  plus: ['M12 5.5v13', 'M5.5 12h13'],
};

const FILLED = new Set(['dot']);

// icon returns an SVG element. filled draws the shape solid (used for the "on" star).
export function icon(name, { filled = false, cls = '' } = {}) {
  const el = svg(...(PATHS[name] || []));
  el.classList.add('ico');
  if (cls) el.classList.add(...cls.split(' '));
  if (filled || FILLED.has(name)) el.setAttribute('fill', 'currentColor');
  return el;
}

// fillIcons replaces <span data-icon="name"> placeholders in static HTML.
export function fillIcons(root = document) {
  for (const el of root.querySelectorAll('[data-icon]')) {
    el.replaceChildren(icon(el.dataset.icon));
  }
}
