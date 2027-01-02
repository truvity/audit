// The checks of a built site, against made-up builds: node --test 'family/scripts/*.test.mjs'
import assert from 'node:assert/strict';
import { mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { after, test } from 'node:test';
import { checkAddresses, checkSite } from './check-addresses.mjs';
import { checkDist } from './check-dist.mjs';
import { listAddresses } from './list-addresses.mjs';
import { postbuild } from './postbuild.mjs';

const made = [];
after(() => made.forEach((dir) => rmSync(dir, { recursive: true, force: true })));

const where = { base: '/thing/', origin: 'https://acme.example' };
const social = ['og:title', 'og:description', 'og:url', 'twitter:card'].map((p) => `<meta property="${p}" content="x">`).join('');
const page = (body, head = '') =>
  `<!doctype html><html><head><title>T</title><meta name="description" content="d">${social}<meta property="og:image" content="https://acme.example/thing/a.png">${head}</head><body><article>${body}</article></body></html>`;

function build(files = {}) {
  const dist = mkdtempSync(join(tmpdir(), 'dist-'));
  made.push(dist);
  const all = {
    'index.html': page('<h1 id="top-of">x</h1><a href="install/#how">x</a><a href="https://elsewhere.example/">x</a>'),
    'install/index.html': page('<h2 id="how">x</h2><a href="/thing/#top-of">x</a>'),
    '404.html': '<!doctype html><title>404</title>',
    'a.png': 'x',
    'sitemap-0.xml': '<urlset><url><loc>https://acme.example/thing/</loc></url><url><loc>https://acme.example/thing/install/</loc></url></urlset>',
    ...files,
  };
  for (const [path, content] of Object.entries(all)) {
    mkdirSync(dirname(join(dist, path)), { recursive: true });
    writeFileSync(join(dist, path), content);
  }
  return dist;
}

const errorsOf = (files, forwards) => {
  const dist = build(files);
  assert.deepEqual(postbuild({ dist, ...where, forwards }), []);
  return checkDist({ dist, ...where }).errors.join('\n');
};

test('a right site passes', () => {
  assert.equal(errorsOf(), '');
});

test('a check with nothing to check fails: an empty site, an empty list of old addresses', () => {
  const empty = mkdtempSync(join(tmpdir(), 'dist-'));
  made.push(empty);
  assert.match(checkDist({ dist: empty, ...where }).errors.join('\n'), /nothing was built/);
  writeFileSync(join(empty, 'old.json'), '{}');
  assert.match(checkSite({ siteDir: empty, project: { addresses: 'old.json' }, dist: empty }).errors[0], /names no address/);
});

test('a diagram that was not drawn fails, and so does a script of Mermaid', () => {
  const errors = errorsOf({
    'install/index.html': page('<h2 id="how">x</h2><pre class="diagram-source not-content">sequenceDiagram</pre>'),
    '_astro/x.js': 'const kinds = ["sequenceDiagram"];',
  });
  assert.match(errors, /install\/index.html shows the source of a diagram/);
  assert.match(errors, /_astro\/x.js: a script of Mermaid is shipped/);
});

test('a mermaid fence that stayed a code block fails', () => {
  for (const fence of ['<pre><code class="language-mermaid">x</code></pre>', '<pre data-language="mermaid">x</pre>']) {
    assert.match(errorsOf({ 'install/index.html': page(`<h2 id="how">x</h2>${fence}`) }), /install\/index.html has a mermaid fence that was not drawn/);
  }
});

test('a drawn diagram with a colour variable in an SVG attribute fails; in a style it passes', () => {
  const drawn = (rect) =>
    errorsOf({ 'install/index.html': page(`<h2 id="how">x</h2><div class="diagram-forms" id="d"><svg>${rect}</svg></div></div><details class="diagram-text"></details>`) });
  assert.equal(drawn('<rect style="fill: var(--a)"/>'), '');
  for (const name of ['fill', 'stroke']) assert.match(drawn(`<rect ${name}="var(--a)"/>`), /colour variable in an SVG attribute/);
});

test('broken links and fragments fail', () => {
  const errors = errorsOf({ 'install/index.html': page('<h2 id="how">x</h2><a href="gone/">x</a><a href="/other/">x</a><a href="../#gone">x</a>') });
  assert.match(errors, /'gone\/' leads to nothing/);
  assert.match(errors, /'\/other\/' leads to nothing/);
  assert.match(errors, /'..\/#gone' has no such #fragment/);
});

test('a link is our own only when origin and base match: a sister site of the same host is another site', () => {
  const link = (href) => errorsOf({ 'install/index.html': page(`<h2 id="how">x</h2><a href="${href}">x</a>`) });
  assert.equal(link('https://acme.example/sister/'), '');
  assert.equal(link('https://acme.example/thing-two/#x'), '');
  assert.match(link('https://acme.example/thing/gone/'), /leads to nothing/);
  assert.match(link('/sister/'), /leads to nothing/);
});

test('loading from another host fails', () => {
  const body = '<img src="https://e.example/a.png"><div style="background:url(//e.example/b.png)"></div><h2 id="how">x</h2>';
  const errors = errorsOf({
    'install/index.html': page(body, '<link rel="stylesheet" href="https://e.example/c.css">'),
    'x.css': '@import "https://e.example/d.css";',
  });
  for (const name of ['a.png', 'b.png', 'c.css', 'd.css']) assert.match(errors, new RegExp(`another host: .*${name}`));
});

test('a page without title, description or social tags fails', () => {
  const errors = errorsOf({ 'install/index.html': '<!doctype html><title></title><h2 id="how">x</h2>' });
  for (const what of ['title', 'description', 'og:image', 'twitter:card']) assert.match(errors, new RegExp(`install/index.html has no ${what}`));
});

test('the sitemap has all pages', () => {
  const errors = errorsOf({ 'sitemap-0.xml': '<urlset><url><loc>https://acme.example/thing/</loc></url></urlset>' });
  assert.match(errors, /lacks https:\/\/acme.example\/thing\/install\//);
});

test('a forward keeps the fragment, works without script and passes', () => {
  const dist = build();
  postbuild({ dist, ...where, forwards: { '/old/': '/install/' } });
  const html = readFileSync(join(dist, 'old/index.html'), 'utf8');
  assert.match(html, /location.replace\("\/thing\/install\/" \+ location.search \+ location.hash\)/);
  assert.match(html, /http-equiv="refresh" content="0; url=\/thing\/install\/"/);
  assert.deepEqual(checkDist({ dist, ...where }).errors, []);
  const forwards = { '/old/': '/install/' };
  assert.deepEqual(checkAddresses({ dist, list: { 'old/': ['how'] }, forwards }), []);
  assert.match(checkAddresses({ dist, list: { 'old/': ['why'] }, forwards })[0], /'old\/#why' is gone/);
});

test('a site with no list of old addresses has nothing to check; a named list that is missing fails', () => {
  const dist = build();
  const none = checkSite({ siteDir: dist, project: {}, dist });
  assert.deepEqual(none.errors, []);
  assert.match(none.summary, /nothing to check/);
  assert.match(checkSite({ siteDir: dist, project: { addresses: 'old.json' }, dist }).errors[0], /old.json, which does not exist/);
  writeFileSync(join(dist, 'old.json'), '{"install/":["how"]}');
  assert.deepEqual(checkSite({ siteDir: dist, project: { addresses: 'old.json' }, dist }).errors, []);
});

test('a lost page or id fails, unless it is a named exception', () => {
  const dist = build();
  assert.deepEqual(listAddresses(dist), { '': ['top-of'], 'install/': ['how'] });
  assert.deepEqual(checkAddresses({ dist, list: listAddresses(dist) }), []);
  assert.equal(checkAddresses({ dist, list: { 'gone/': [], 'install/': ['how_1'] } }).length, 2);
  assert.deepEqual(checkAddresses({ dist, list: { 'install/': ['how_1'] }, exceptions: { 'install/#how_1': 'install/#how' } }), []);
  assert.match(checkAddresses({ dist, list: {}, exceptions: { 'a/#b': 'a/#c' } })[0], /names no address/);
});
