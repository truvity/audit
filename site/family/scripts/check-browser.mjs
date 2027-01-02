// The browser check of the built site: every page at 390 and 1440 px, light and dark; the front page and the pages with a
// drawing or a diagram at 700 and 1000 px too; the front page and three other pages at 1920 px, where the layout changes; the
// front page once more with a wide system font, as another machine may have.
//   - axe finds no violation of WCAG 2 A and AA
//   - nothing scrolls sideways but code and tables in their own box
//   - no copy button stands over the text of its code block
//   - no request goes to another host, and the console has no error
//   - the text of a drawing stays inside its box, is readable (4.5:1) and is 12 px or more
//   - the first Tab is the skip link and every stop shows a ring of 2 px or more
//   - the menu button (390 px) and the search work by keyboard
// Chrome: CHROME_PATH, else /usr/bin/google-chrome. SITE_DIST names another built site. JOBS sets the pages at a time.
import { readFile } from 'node:fs/promises';
import { availableParallelism } from 'node:os';
import { join } from 'node:path';
import { chromium } from 'playwright-core';
import AxeBuilder from '@axe-core/playwright';
import project from '../../project.mjs';
import { chrome, dist, pages, serve } from './serve.mjs';

const widths = [390, 1440];
const schemes = ['light', 'dark'];
// The system fonts of the drawings differ between machines: these are about the widest in use, and a little air between the
// letters stands for a wider one still.
const wideFont = ':root { --ui-font-sans: "DejaVu Sans", Verdana, sans-serif !important; } figure svg[role="img"] { letter-spacing: 0.02em; }';
const jobs = Number(process.env.JOBS) || Math.min(8, Math.max(2, Math.floor(availableParallelism() / 2)));
const tabStops = 40; // on each page; long pages have hundreds of links

const site = await serve();
const browser = await chromium.launch({ executablePath: chrome });
const failures = [];
const started = Date.now();
const all = await pages();
if (!all.includes('')) failures.push('the site has no front page');
if (all.filter((p) => p !== '404.html').length < 2) failures.push('the site has no page but its front page: nothing was built to check');

// The text of the drawings: axe does not judge it.
const drawingText = () => {
  const rgb = (c) => (c.match(/[\d.]+/g) || []).slice(0, 3).map(Number);
  const lum = (c) => rgb(c).map((v) => { v /= 255; return v <= 0.04045 ? v / 12.92 : ((v + 0.055) / 1.055) ** 2.4; })
    .reduce((sum, v, i) => sum + v * [0.2126, 0.7152, 0.0722][i], 0);
  const ratio = (a, b) => { const [x, y] = [lum(a), lum(b)].sort((m, n) => n - m); return (x + 0.05) / (y + 0.05); };
  const bad = [];
  const page = getComputedStyle(document.body).backgroundColor;
  // The front page's drawing, and the drawings of docs/images/ inside a page (the form that is shown).
  for (const svg of document.querySelectorAll('figure svg[role="img"], .dg[role="img"] > svg')) {
    const frame = svg.getBoundingClientRect();
    if (!frame.width || !svg.viewBox.baseVal) continue;
    const scale = frame.width / svg.viewBox.baseVal.width;
    // in the order they are painted; a circle is what stands behind the number of a step
    const shapes = [...svg.querySelectorAll('rect, circle, ellipse')].map((r) => ({
      box: r.getBoundingClientRect(), fill: getComputedStyle(r).fill, rect: r.tagName === 'rect',
    }));
    for (const text of svg.querySelectorAll('text')) {
      const a = text.getBoundingClientRect();
      // the glyph box has air above and below: judge the sides, and the middle part for the height
      const top = a.top + a.height * 0.2, bottom = a.bottom - a.height * 0.2;
      const name = `"${text.textContent}"`;
      if (a.left < frame.left - 0.5 || a.right > frame.right + 0.5) bad.push(`${name} leaves the drawing`);
      let behind = page;
      let crosses = false;
      for (const { box, fill, rect } of shapes) {
        const touches = a.left < box.right && a.right > box.left && top < box.bottom && bottom > box.top;
        const inside = a.left >= box.left + 1 && a.right <= box.right - 1 && top >= box.top && bottom <= box.bottom;
        if (rect && touches && !inside) crosses = true;
        if (inside && fill !== 'none') {
          behind = fill;
          crosses = false; // a filled shape above the edge covers it
        }
      }
      if (crosses && !text.getAttribute('transform')) bad.push(`${name} crosses the edge of a box`);
      const contrast = ratio(getComputedStyle(text).fill, behind);
      if (contrast < 4.5) bad.push(`${name} contrast ${contrast.toFixed(2)}:1`);
      const size = parseFloat(getComputedStyle(text).fontSize) * scale;
      if (size < 12) bad.push(`${name} is ${size.toFixed(1)}px`);
    }
  }
  return bad;
};

const sideways = () => {
  const width = document.documentElement.clientWidth;
  const out = [];
  if (document.documentElement.scrollWidth > width) out.push(`the page is ${document.documentElement.scrollWidth}px wide`);
  const boxed = (e) => {
    for (let p = e; p && p !== document.body; p = p.parentElement) {
      if (p.matches('pre, table, .sr-only, dialog, [popover]')) return true;
      if (['auto', 'scroll', 'hidden', 'clip'].includes(getComputedStyle(p).overflowX)) return true;
    }
    return false;
  };
  for (const e of document.querySelectorAll('main *')) {
    const box = e.getBoundingClientRect();
    if (box.width && box.right > width + 1 && !boxed(e)) out.push(`${e.tagName.toLowerCase()}.${e.getAttribute('class') ?? ''} ends at ${Math.round(box.right)}px`);
  }
  // a scroll box other than code, a table or a diagram
  for (const e of document.querySelectorAll('main *')) {
    if (e.scrollWidth > e.clientWidth + 1 && ['auto', 'scroll'].includes(getComputedStyle(e).overflowX)
      && !e.matches('pre, table, .dg, [class*="diagram"], [class*="mermaid"]') && !e.querySelector(':scope > table, :scope > pre')) {
      out.push(`${e.tagName.toLowerCase()}.${e.getAttribute('class') ?? ''} scrolls sideways`);
    }
  }
  return out.slice(0, 4);
};

// The copy button stands beside the text of a code block, not over it: the block's scrolling part ends before the button.
const covered = () => {
  const out = [];
  for (const figure of document.querySelectorAll('.expressive-code figure')) {
    const pre = figure.querySelector('pre');
    const button = figure.querySelector('.copy button');
    if (!pre || !button) continue;
    const a = pre.getBoundingClientRect(), b = button.getBoundingClientRect();
    const textEnd = a.left + pre.clientLeft + pre.clientWidth;
    if (b.width && b.left < textEnd - 1 && b.bottom > a.top && b.top < a.bottom) {
      out.push(`the copy button covers ${Math.round(textEnd - b.left)}px of "${pre.textContent.trim().slice(0, 40)}"`);
    }
  }
  return out.slice(0, 3);
};

async function tab(page, fail) {
  const seen = [];
  for (let i = 0; i < tabStops; i++) {
    await page.keyboard.press('Tab');
    const stop = await page.evaluate(() => {
      const e = document.activeElement;
      if (!e || e === document.body) return null;
      if (e.dataset.tabbed) return null;
      e.dataset.tabbed = '1';
      const s = getComputedStyle(e), box = e.getBoundingClientRect();
      return {
        name: (e.getAttribute('aria-label') || e.textContent || e.tagName).trim().slice(0, 30),
        ring: s.outlineStyle !== 'none' && parseFloat(s.outlineWidth) >= 2,
        shown: box.width > 0 && box.height > 0 && box.bottom > 0 && box.top < innerHeight,
      };
    });
    if (!stop) break;
    seen.push(stop);
  }
  if (!/^skip to content/i.test(seen[0]?.name ?? '')) fail(`the first Tab is "${seen[0]?.name}", not the skip link`);
  const hidden = seen.filter((s) => !s.ring || !s.shown).map((s) => `${s.name}${s.ring ? ' (off screen)' : ' (no ring)'}`);
  if (hidden.length) fail(`focus is not visible on: ${hidden.slice(0, 4).join('; ')}`);
}

async function keyboard(page, width, fail) {
  if (width < 800) {
    const button = page.getByRole('button', { name: 'Menu', exact: true });
    if (!(await button.count())) return fail('no "Menu" button');
    await button.focus();
    await page.keyboard.press('Enter');
    const open = () => page.evaluate(() => document.querySelector('#starlight__sidebar')?.matches(':popover-open'));
    if (!(await open())) return fail('Enter on "Menu" does not open the menu');
    await page.keyboard.press('Tab');
    if (!(await page.evaluate(() => Boolean(document.activeElement?.closest('#starlight__sidebar'))))) fail('Tab after "Menu" does not go into the menu');
    await page.keyboard.press('Escape');
    if (await open()) fail('Escape does not close the menu');
  }
  const search = page.locator('site-search button[data-open-modal]');
  if (!(await search.count())) return fail('no search button');
  await search.focus();
  await page.keyboard.press('Enter');
  const field = page.locator('site-search dialog[open] input');
  await field.waitFor({ timeout: 10000 }).catch(() => {});
  if (!(await field.count())) return fail('Enter on the search button opens no search field');
  await field.focus();
  await page.keyboard.type(project.name);
  const result = page.locator('site-search dialog[open] a[href]').first();
  await result.waitFor({ timeout: 10000 }).catch(() => fail(`the search finds nothing for "${project.name}"`));
  await page.keyboard.press('Escape');
  await page.keyboard.press('Escape');
  if (await page.locator('site-search dialog[open]').count()) fail('Escape does not close the search');
}

// the search and the menu are the same parts on every page: two pages stand for all
const behaviour = new Set(['', all.find((p) => p && p !== '404.html')]);

async function check(path, width, scheme, wide = false) {
  const where = `/${path} ${width}px ${scheme}${wide ? ' wide font' : ''}`;
  const fail = (message) => failures.push(`${where}: ${message}`);
  const context = await browser.newContext({ viewport: { width, height: 900 }, colorScheme: scheme, reducedMotion: 'reduce' });
  const page = await context.newPage();
  page.on('request', (r) => { if (!r.url().startsWith(site.origin + '/') && !/^(data|blob):/.test(r.url())) fail(`a request to ${r.url()}`); });
  page.on('console', (m) => { if (m.type() === 'error') fail(`console: ${m.text()}`); });
  page.on('pageerror', (e) => fail(`error: ${e.message}`));
  try {
    await page.goto(site.url + path, { waitUntil: 'networkidle' });
    if (wide) await page.addStyleTag({ content: wideFont });
    await page.evaluate(() => document.fonts.ready);
    // A code block gets its keyboard stop from a script that waits a moment after the layout: judge it after that.
    await page.waitForFunction(() => [...document.querySelectorAll('.expressive-code pre')]
      .every((pre) => pre.scrollWidth <= pre.clientWidth || pre.hasAttribute('tabindex')), null, { timeout: 5000 }).catch(() => {});
    const axe = await new AxeBuilder({ page }).withTags(['wcag2a', 'wcag2aa', 'wcag21a', 'wcag21aa']).analyze();
    for (const v of axe.violations) fail(`axe ${v.id}: ${v.nodes.slice(0, 3).map((n) => n.target.join(' ')).join(' | ')} ${v.nodes[0].any[0]?.message ?? ''}`);
    for (const m of await page.evaluate(sideways)) fail(`sideways: ${m}`);
    for (const m of await page.evaluate(covered)) fail(m);
    for (const m of (await page.evaluate(drawingText)).slice(0, 8)) fail(`drawing: ${m}`);
    await tab(page, fail);
    if (behaviour.has(path)) {
      await page.goto(site.url + path, { waitUntil: 'networkidle' });
      await keyboard(page, width, fail);
    }
  } catch (e) {
    fail(e.message.split('\n')[0]);
  }
  await context.close();
}

// The front page and every page with a drawing or a diagram are seen at the widths between a phone and a desk too.
const between = [700, 1000];
const drawn = new Set(['']);
for (const path of all) {
  const file = path === '' || path.endsWith('/') ? `${path}index.html` : path;
  if (/class="(dg|diagram)[" ]/.test(await readFile(join(dist, file), 'utf8'))) drawn.add(path);
}
// A very wide screen, where the layout changes: the front page and three other pages, those with a drawing first.
const desk = new Set([...drawn, ...all.filter((p) => p !== '404.html')].slice(0, 4));
const queue = all.flatMap((path) =>
  [...widths, ...(drawn.has(path) ? between : []), ...(desk.has(path) ? [1920] : [])]
    .flatMap((width) => schemes.map((scheme) => [path, width, scheme])),
);
queue.push(...widths.map((width) => ['', width, 'light', true]));
const total = queue.length;
await Promise.all(Array.from({ length: jobs }, async () => {
  while (queue.length) await check(...queue.shift());
}));
await browser.close();
site.close();

for (const failure of failures) console.log('FAIL', failure);
console.log(`${all.length} pages, ${total} views, ${failures.length} failures, ${Math.round((Date.now() - started) / 1000)} s with ${jobs} at a time`);
process.exitCode = failures.length ? 1 : 0;
