// Every box that scrolls sideways says so: data-more-start and data-more-end name the sides where more is hidden, and
// scroll-cue.css softens those edges.
import '../styles/scroll-cue.css';

const boxes = 'pre, .fam-scroll, .sl-markdown-content table, .diagram, .dg';
const known = new Set();

const mark = (box) => {
  const more = box.scrollWidth - box.clientWidth;
  box.toggleAttribute('data-more-start', more > 1 && box.scrollLeft > 1);
  box.toggleAttribute('data-more-end', more > 1 && box.scrollLeft < more - 1);
};

const sizes = new ResizeObserver((entries) => entries.forEach((e) => mark(e.target)));
let waiting = false;
const look = () => {
  waiting = false;
  for (const box of document.querySelectorAll(boxes)) {
    if (!known.has(box)) {
      known.add(box);
      sizes.observe(box);
    }
    mark(box);
  }
};
// A diagram is drawn later, and again: look at the boxes after each change of the page.
const later = () => {
  if (waiting) return;
  waiting = true;
  requestAnimationFrame(look);
};
new MutationObserver(later).observe(document.body, { childList: true, subtree: true });
document.addEventListener('scroll', (e) => { if (e.target.matches?.(boxes)) mark(e.target); }, { capture: true, passive: true });
document.fonts.ready.then(later);
look();
