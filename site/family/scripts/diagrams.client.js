// Draws the diagrams (prepare.mjs turns each ```mermaid block into pre.diagram-source). Mermaid is large, so it is fetched only
// when a diagram of the page comes into view (or the page is printed); until then the block shows its source. The colours and
// the font are those of the page (tokens.css), read when a diagram is drawn, and it is drawn again when the reader switches
// between light and dark or the page changes its width. Mermaid is a part of the site: nothing comes from another host.
import '../styles/diagrams.css';

const root = document.documentElement;
const diagrams = [];
let drawn = 0;
let asked = false;
// A scaled diagram keeps its letters at this size or more; else it keeps its own size and scrolls.
const smallestLetters = 11;

// The page's own colours, as the browser resolves them for the scheme that is shown.
function palette() {
  const probe = document.createElement('span');
  document.body.append(probe);
  const colour = (name) => {
    probe.style.color = `var(${name})`;
    return getComputedStyle(probe).color;
  };
  const page = colour('--ui-color-canvas');
  const text = colour('--ui-color-text');
  const box = colour('--ui-color-surface');
  const line = colour('--ui-color-border-strong');
  const strong = colour('--ui-color-accent');
  const tint = colour('--ui-color-tint');
  const font = getComputedStyle(probe).fontFamily;
  probe.remove();
  return { page, text, box, line, strong, tint, font };
}

function settings(narrow) {
  const c = palette();
  const dark = root.dataset.theme === 'dark' || (!root.dataset.theme && matchMedia('(prefers-color-scheme: dark)').matches);
  return {
    startOnLoad: false,
    securityLevel: 'strict',
    theme: 'base',
    fontFamily: c.font,
    themeVariables: {
      darkMode: dark,
      fontSize: '14px',
      fontFamily: c.font,
      background: c.page,
      textColor: c.text,
      lineColor: c.text,
      mainBkg: c.box,
      nodeBorder: c.line,
      nodeTextColor: c.text,
      primaryColor: c.box,
      primaryTextColor: c.text,
      primaryBorderColor: c.line,
      secondaryColor: c.box,
      secondaryTextColor: c.text,
      secondaryBorderColor: c.line,
      tertiaryColor: c.page,
      tertiaryTextColor: c.text,
      tertiaryBorderColor: c.line,
      clusterBkg: c.page,
      clusterBorder: c.line,
      titleColor: c.text,
      edgeLabelBackground: c.page,
      actorBkg: c.box,
      actorBorder: c.strong,
      actorTextColor: c.text,
      actorLineColor: c.line,
      signalColor: c.text,
      signalTextColor: c.text,
      labelBoxBkgColor: c.box,
      labelBoxBorderColor: c.strong,
      labelTextColor: c.text,
      loopTextColor: c.text,
      noteBkgColor: c.box,
      noteBorderColor: c.line,
      noteTextColor: c.text,
      activationBkgColor: c.tint,
      activationBorderColor: c.strong,
      sequenceNumberColor: c.page,
    },
    flowchart: { useMaxWidth: false, nodeSpacing: 24, rankSpacing: 44, padding: 10 },
    sequence: {
      useMaxWidth: false,
      wrap: true,
      // A narrow screen gets narrower columns, so that more of a sequence fits.
      width: narrow ? 76 : 110,
      actorMargin: narrow ? 8 : 24,
      diagramMarginX: narrow ? 4 : 50,
      wrapPadding: narrow ? 4 : 10,
      messageMargin: 32,
      actorFontFamily: c.font,
      noteFontFamily: c.font,
      messageFontFamily: c.font,
      actorFontSize: 14,
      noteFontSize: 14,
      messageFontSize: 14,
    },
  };
}

// A diagram wider than its box shrinks to it while its letters stay large enough.
function fit(box) {
  const svg = box.querySelector('svg');
  const natural = svg?.viewBox.baseVal?.width;
  if (!natural) return;
  const style = getComputedStyle(box);
  const room = box.clientWidth - parseFloat(style.paddingLeft) - parseFloat(style.paddingRight);
  if (natural <= room) return;
  // The words: the small figure in a step's circle is not one.
  const words = svg.querySelectorAll('text:not(.sequenceNumber), tspan, foreignObject *');
  const letters = [...words].map((e) => parseFloat(getComputedStyle(e).fontSize));
  if ((Math.min(14, ...letters) * room) / natural < smallestLetters) return;
  svg.style.setProperty('width', '100%', 'important');
  svg.style.height = 'auto';
}

async function draw(mermaid) {
  mermaid.initialize(settings(root.clientWidth < 700));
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
    fit(diagram.box);
  }
}

async function load() {
  if (asked) return;
  asked = true;
  const { default: mermaid } = await import('mermaid');
  const seen = () => `${root.dataset.theme} ${root.clientWidth}`;
  let last = seen();
  let queue = draw(mermaid);
  let timer;
  const again = () => {
    clearTimeout(timer);
    timer = setTimeout(() => {
      if (seen() === last) return;
      last = seen();
      queue = queue.then(() => draw(mermaid));
    }, 150);
  };
  new MutationObserver(again).observe(root, { attributes: true, attributeFilter: ['data-theme'] });
  window.addEventListener('resize', again);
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
