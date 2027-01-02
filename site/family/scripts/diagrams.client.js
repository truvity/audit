// Draws the diagrams (prepare.mjs turns each ```mermaid block into pre.diagram-source). Mermaid is large, so it is fetched only
// when a diagram of the page comes into view (or the page is printed); until then the block shows its source. A diagram is drawn
// again when the reader switches between light and dark. Mermaid is a part of the site: nothing comes from another host.
import '../styles/diagrams.css';

const root = document.documentElement;
const theme = () => (root.dataset.theme === 'dark' ? 'dark' : 'default');
const diagrams = [];
let drawn = 0;
let asked = false;

async function draw(mermaid) {
  const themeVariables = { fontSize: '14px' };
  // The dark theme's own label on an arrow is below a contrast of 4.5 to 1.
  if (theme() === 'dark') themeVariables.edgeLabelBackground = '#3a3a3a';
  mermaid.initialize({
    startOnLoad: false,
    securityLevel: 'strict',
    theme: theme(),
    themeVariables,
    flowchart: { useMaxWidth: false, nodeSpacing: 24, rankSpacing: 44, padding: 10 },
    sequence: { useMaxWidth: false, wrap: true, width: 110, actorMargin: 24, messageMargin: 32 },
  });
  // One after the other: Mermaid measures in the page while it draws.
  for (const diagram of diagrams) {
    try {
      const { svg } = await mermaid.render(`diagram-${drawn++}`, diagram.source);
      diagram.box.classList.remove('diagram-failed');
      diagram.box.innerHTML = svg;
    } catch (err) {
      diagram.box.classList.add('diagram-failed');
      diagram.box.textContent = diagram.source;
      console.error('diagram', err);
    }
    if (diagram.pre.isConnected) diagram.pre.replaceWith(diagram.box);
  }
}

async function load() {
  if (asked) return;
  asked = true;
  const { default: mermaid } = await import('mermaid');
  let last = theme();
  let queue = draw(mermaid);
  new MutationObserver(() => {
    if (theme() === last) return;
    last = theme();
    queue = queue.then(() => draw(mermaid));
  }).observe(root, { attributes: true, attributeFilter: ['data-theme'] });
}

for (const pre of document.querySelectorAll('pre.diagram-source')) {
  const box = document.createElement('div');
  box.className = 'diagram not-content';
  box.tabIndex = 0;
  box.setAttribute('role', 'group');
  box.setAttribute('aria-label', 'Diagram');
  diagrams.push({ pre, box, source: pre.textContent.replace(/^ $/gm, '') });
}

if (diagrams.length) {
  const seen = new IntersectionObserver((entries) => {
    if (entries.some((entry) => entry.isIntersecting)) {
      seen.disconnect();
      load();
    }
  });
  for (const diagram of diagrams) seen.observe(diagram.pre);
  window.addEventListener('beforeprint', load);
}
