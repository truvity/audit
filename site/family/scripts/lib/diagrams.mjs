// Mermaid diagrams are drawn when the site is built, in Chrome, so that no reader waits for a script and sees the source
// first. Each pre.diagram-source (markdown.mjs) becomes drawings (wide, narrow and, for a sequence, one with wide columns), of
// which the width of their box shows one. The drawings are made with stand-in colours, and those are replaced by the page's CSS properties, so they follow
// light and dark; a colour that is left over stops the build. Nothing here knows a project.
import { readFileSync, writeFileSync } from 'node:fs';
import { createRequire } from 'node:module';
import { join } from 'node:path';
import { parse } from 'parse5';
import { chromium } from 'playwright-core';
import { chrome } from '../serve.mjs';
import { read, walk } from './dist.mjs';

// A drawing keeps its letters at this size or more: where its box is narrower, the other form or a scroll bar.
const smallest = 11;
const letters = 14;
// The reader's system font is not known here. The words are measured with about the widest one in use, so that they have room.
const font = "'DejaVu Sans', Verdana, sans-serif";

// Each property of the page has a stand-in: a colour that Mermaid cannot make by itself.
const colours = {
  page: ['#0a0b01', '--ui-color-canvas'],
  text: ['#0a0b02', '--ui-color-text'],
  box: ['#0a0b03', '--ui-color-surface'],
  line: ['#0a0b04', '--ui-color-border-strong'],
  strong: ['#0a0b05', '--ui-color-accent'],
  tint: ['#0a0b06', '--ui-color-tint'],
};

// The columns of a sequence diagram in each form: narrow ones, so that more fits on a phone; wide ones for a very wide
// screen, so that its words take few lines.
const sequences = {
  upright: { width: 76, actorMargin: 8, diagramMarginX: 4, wrapPadding: 4 },
  wide: { width: 110, actorMargin: 24, diagramMarginX: 50, wrapPadding: 10 },
  // A message of a part to itself wraps at the column's width: 210 gives a sentence two lines, and four parts still fit.
  desk: { width: 210, actorMargin: 24, diagramMarginX: 10, wrapPadding: 10 },
};

function settings(form) {
  const c = Object.fromEntries(Object.entries(colours).map(([name, [standIn]]) => [name, standIn]));
  return {
    startOnLoad: false,
    securityLevel: 'strict',
    theme: 'base',
    htmlLabels: false,
    fontFamily: font,
    themeVariables: {
      fontSize: `${letters}px`,
      fontFamily: font,
      useGradient: false,
      dropShadow: 'none',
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
      ...sequences[form],
      messageMargin: 32,
      actorFontFamily: font,
      noteFontFamily: font,
      messageFontFamily: font,
      actorFontSize: letters,
      noteFontSize: letters,
      messageFontSize: letters,
    },
  };
}

// Runs in Chrome: one drawing, cleaned. Returns {svg, width, left: the colours that are no stand-in}.
async function drawInPage({ id, source, config, standIns }) {
  const { mermaid } = window;
  mermaid.initialize(config);
  const { svg } = await mermaid.render(id, source);
  const host = document.createElement('div');
  const probe = document.createElement('span');
  // The page draws the next one too: nothing of this one stays, also when it fails.
  try {
    host.innerHTML = svg;
    document.body.append(host, probe);
    const root = host.querySelector('svg');

    // Only the rules that style something of this drawing are kept: Mermaid writes rules for every kind of diagram.
    const style = root.querySelector('style');
    if (style) {
      const rules = [];
      for (const rule of style.sheet.cssRules) {
        if (!rule.selectorText) continue; // animations
        const plain = rule.selectorText.replace(/::?(hover|focus|before|after)\b/g, '');
        if (!root.matches(plain) && !root.querySelector(plain)) continue;
        for (const property of ['filter', 'box-shadow', 'animation']) rule.style.removeProperty(property);
        if (rule.style.length) rules.push(rule.cssText);
      }
      style.textContent = rules.join('\n');
    }
    for (const e of root.querySelectorAll('[filter]')) e.removeAttribute('filter');
    for (const e of root.querySelectorAll('filter, linearGradient')) e.remove();
    // Arrow heads and pictures that nothing in this drawing points at.
    const text = root.outerHTML;
    for (const e of root.querySelectorAll('marker, symbol')) {
      if (!text.includes(`url(#${e.id})`) && !text.includes(`href="#${e.id}"`)) e.remove();
    }
    for (const e of root.querySelectorAll('defs')) if (!e.childElementCount) e.remove();

    const width = Math.ceil(root.viewBox.baseVal.width);
    for (const name of ['style', 'height', 'aria-roledescription', 'aria-labelledby', 'aria-describedby']) root.removeAttribute(name);
    root.setAttribute('width', '100%');
    root.setAttribute('role', 'img');
    root.setAttribute('aria-label', 'Diagram');

    // Every colour of the drawing, as the browser reads it, is a stand-in or none.
    const resolved = (value) => {
      probe.style.color = '';
      probe.style.color = value;
      return getComputedStyle(probe).color;
    };
    const known = new Set([...standIns, 'transparent'].map(resolved));
    const left = new Set();
    const painted = 'text, tspan, rect, circle, ellipse, path, line, polygon, polyline';
    // A colour written on an element that a rule paints over says nothing: it goes.
    for (const e of root.querySelectorAll('[fill], [stroke]')) {
      for (const property of ['fill', 'stroke']) {
        const value = e.getAttribute(property);
        if (!value || value === 'none' || value.startsWith('url(')) continue;
        const shown = getComputedStyle(e)[property];
        if (shown !== resolved(value) && (shown === 'none' || known.has(shown))) e.removeAttribute(property);
      }
    }
    for (const e of root.querySelectorAll(painted)) {
      if (e.closest('symbol')) continue;
      const computed = getComputedStyle(e);
      for (const property of ['fill', 'stroke']) {
        const value = computed[property];
        if (property === 'stroke' && computed.strokeWidth === '0px') continue;
        if (value === 'none' || value.startsWith('url(') || known.has(value)) continue;
        left.add(`${property} ${value} on ${e.localName}.${e.getAttribute('class') ?? ''}`);
      }
    }
    const sizes = [...root.querySelectorAll('text:not(.sequenceNumber), tspan')].map((e) => parseFloat(getComputedStyle(e).fontSize));
    const smallestDrawn = sizes.length ? Math.min(...sizes) : 16;
    // The words were measured with the wide font; the page writes them in the reader's own.
    for (const e of [root, ...root.querySelectorAll('[style]')]) if (e.style.fontFamily) e.style.fontFamily = 'var(--ui-font-sans)';
    for (const e of root.querySelectorAll('[font-family]')) e.setAttribute('font-family', 'var(--ui-font-sans)');
    for (const e of root.querySelectorAll('style')) e.textContent = e.textContent.replaceAll(/font-family:[^;}]*/g, 'font-family: var(--ui-font-sans)');
    // What is written as a colour must be a stand-in too.
    const out = new XMLSerializer().serializeToString(root);
    for (const value of out.match(/#[0-9a-fA-F]{3,8}(?=[\s;"')!}])|\b(?:rgba?|hsla?)\([^)]*\)/g) ?? []) {
      if (!known.has(resolved(value)) && !/,\s*0\)$/.test(resolved(value))) left.add(`written ${value}`);
    }
    return { svg: out, width, letters: smallestDrawn, left: [...left] };
  } finally {
    host.remove();
    probe.remove();
  }
}

// The stand-ins, as the drawing may write them, become the page's properties.
export function themed(svg) {
  let out = svg;
  for (const [standIn, property] of Object.values(colours)) {
    const [r, g, b] = [1, 3, 5].map((at) => parseInt(standIn.slice(at, at + 2), 16));
    out = out
      .replace(new RegExp(standIn, 'gi'), `var(${property})`)
      .replace(new RegExp(`rgb\\(\\s*${r},\\s*${g},\\s*${b}\\s*\\)`, 'g'), `var(${property})`);
  }
  return out;
}

const escape = (text) => text.replaceAll('&', '&amp;').replaceAll('<', '&lt;').replaceAll('>', '&gt;');

// The box of one diagram: its forms, the rules that pick one by the box's width, and the source for who wants to read it.
// A desk form that is no wider than the wide one, and an upright one that is no narrower, are left out.
export function diagramBox(id, source, wide, narrow, desk = wide) {
  const least = (drawing) => Math.ceil((drawing.width * smallest) / drawing.letters);
  const svg = (drawing, form) =>
    themed(drawing.svg).replace('<svg ', `<svg class="dg-${form}" style="max-width:${drawing.width}px;min-width:${least(drawing)}px" `);
  const both = narrow.width < wide.width;
  const roomy = desk.width > wide.width;
  const rules =
    (both
      ? `#${id}-box .dg-upright{display:none}@container (max-width:${least(wide) - 1}px){#${id}-box .dg-wide{display:none}#${id}-box .dg-upright{display:block}}`
      : '') +
    (roomy
      ? `#${id}-box .dg-desk{display:none}@container (min-width:${desk.width}px){#${id}-box .dg-wide{display:none}#${id}-box .dg-desk{display:block}}`
      : '');
  const forms = svg(wide, 'wide') + (both ? svg(narrow, 'upright') : '') + (roomy ? svg(desk, 'desk') : '');
  return (
    `<div class="diagram not-content" tabindex="0" role="group" aria-label="Diagram">` +
    `<div class="diagram-forms" id="${id}-box">${rules && `<style>${rules}</style>`}${forms}</div></div>` +
    `<details class="diagram-text not-content"><summary>The diagram as text</summary>` +
    `<pre tabindex="0" role="region" aria-label="The diagram as text">${escape(source)}</pre></details>`
  );
}

// The places of a page's diagrams: [start, end, source].
export function sources(html) {
  const found = [];
  const words = (node) => (node.nodeName === '#text' ? node.value : (node.childNodes ?? []).map(words).join(''));
  const visit = (node) => {
    const classes = node.attrs?.find((a) => a.name === 'class')?.value.split(/\s+/) ?? [];
    if (node.tagName === 'pre' && classes.includes('diagram-source')) {
      const { startOffset, endOffset } = node.sourceCodeLocation;
      found.push([startOffset, endOffset, words(node).replace(/^ $/gm, '')]);
      return;
    }
    for (const child of node.childNodes ?? []) visit(child);
  };
  visit(parse(html, { sourceCodeLocationInfo: true }));
  return found;
}

export async function drawDiagrams(dist) {
  const errors = [];
  const pages = walk(dist)
    .filter((f) => f.endsWith('.html'))
    .map((file) => ({ file, html: read(dist, file) }))
    .map((page) => ({ ...page, found: page.html.includes('diagram-source') ? sources(page.html) : [] }))
    .filter((page) => page.found.length);
  let count = 0;
  if (!pages.length) return { errors, count };

  const bundle = readFileSync(createRequire(import.meta.url).resolve('mermaid/dist/mermaid.min.js'), 'utf8');
  const browser = await chromium.launch({ executablePath: chrome });
  try {
    const page = await browser.newPage();
    await page.setContent('<!doctype html><meta charset="utf-8"><body></body>');
    await page.addScriptTag({ content: bundle });
    const standIns = Object.values(colours).map(([standIn]) => standIn);
    for (const { file, html, found } of pages) {
      let out = '';
      let from = 0;
      for (const [index, [start, end, source]] of found.entries()) {
        const id = `diagram-${index + 1}`;
        const draw = (form) =>
          page.evaluate(drawInPage, { id: `${id}-${form}`, source, config: settings(form), standIns });
        try {
          const wide = await draw('wide');
          const narrow = await draw('upright');
          const desk = await draw('desk');
          const left = [...new Set([...wide.left, ...narrow.left, ...desk.left])];
          if (left.length) errors.push(`${file}, diagram ${index + 1}: colours that do not follow the page: ${left.slice(0, 6).join('; ')}`);
          out += html.slice(from, start) + diagramBox(id, source, wide, narrow, desk);
          from = end;
          count++;
        } catch (error) {
          errors.push(`${file}, diagram ${index + 1}: ${error.message.split('\n').slice(0, 3).join(' ')}`);
        }
      }
      writeFileSync(join(dist, file), out + html.slice(from));
    }
  } finally {
    await browser.close();
  }
  return { errors, count };
}
