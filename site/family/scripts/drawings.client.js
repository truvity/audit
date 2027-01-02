// A drawing of docs/images/ in a page: the upright form is shown as soon as the wide one would have words under 12 px in the
// box it has, whatever the window's width. A drawing with one form only keeps its letters at 12 px and its box scrolls.
// Without scripts diagrams.css decides by the width of the box alone.
const smallest = 12;

// The size of the smallest words, in the drawing's own units.
const letters = (svg) => Math.min(...[...svg.querySelectorAll('text, tspan')].map((e) => parseFloat(getComputedStyle(e).fontSize)));

function fit(box) {
  const wide = box.querySelector(':scope > svg:not(.dg-upright)');
  const units = wide?.viewBox.baseVal?.width;
  if (!units || !wide.querySelector('text')) return;
  const own = wide.getAttribute('width');
  const shown = Math.min(box.clientWidth, own && !own.endsWith('%') ? parseFloat(own) : Infinity);
  const needed = (units * smallest) / letters(wide);
  const small = shown < needed - 0.5;
  if (box.classList.contains('dg-both')) {
    box.dataset.form = small ? 'upright' : 'wide';
    return;
  }
  wide.style.minWidth = small ? `${Math.ceil(needed)}px` : '';
  // A box that scrolls is reached by keyboard.
  if (small) box.tabIndex = 0;
  else box.removeAttribute('tabindex');
}

const sizes = new ResizeObserver((entries) => entries.forEach((entry) => fit(entry.target)));
for (const box of document.querySelectorAll('.dg')) {
  fit(box);
  sizes.observe(box);
}
