// Focus rings are for keyboard users. A mouse click leaves the clicked button focused,
// and Chromium starts drawing its ring as soon as any key is pressed afterwards (Shelf's
// arrow, T and P shortcuts), so the ring looks stuck on a tab the user only clicked.
// This module remembers whether the last input was a pointer and, when a key arrives
// while a pointer-focused button still has focus, drops that focus first.

let lastInputPointer = false;
let pointerFocused = null;

// Keys that only move focus or modify another key: a keyboard user pressing Tab after a
// click should get the ring on the next element, so focus is left alone for these.
const KEEP_FOCUS = new Set(['Tab', 'Shift', 'Control', 'Alt', 'Meta']);

document.addEventListener('pointerdown', () => { lastInputPointer = true; }, true);
document.addEventListener('focusin', (e) => { pointerFocused = lastInputPointer ? e.target : null; }, true);
document.addEventListener('keydown', (e) => {
  lastInputPointer = false;
  const a = document.activeElement;
  if (a && a === pointerFocused && !KEEP_FOCUS.has(e.key) && a.matches('button') && !a.closest('dialog')) {
    a.blur();
  }
  pointerFocused = null;
}, true);

// lastInputWasPointer reports whether the most recent input was a mouse, pen or touch.
export const lastInputWasPointer = () => lastInputPointer;
