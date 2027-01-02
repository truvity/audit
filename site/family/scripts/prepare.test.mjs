// One test for each rule of prepare.mjs, with made-up pages: node --test 'family/scripts/*.test.mjs'
import assert from 'node:assert/strict';
import { spawnSync } from 'node:child_process';
import { existsSync, mkdirSync, mkdtempSync, readFileSync, rmSync, writeFileSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { dirname, join } from 'node:path';
import { after, test } from 'node:test';
import { address, prepare } from './prepare.mjs';

const made = [];
after(() => made.forEach((dir) => rmSync(dir, { recursive: true, force: true })));

const NAV = `# a comment
nav:
  - Start: README.md
  - Install: install.md
  - Changelog: changelog.md
`;

// A made-up repository. files: path -> content; docs: what project.docs holds beside the defaults.
function run(files = {}, docs = {}) {
  const root = mkdtempSync(join(tmpdir(), 'prepare-'));
  made.push(root);
  const all = {
    'CHANGELOG.md': '# Changelog\n\nWhat changed.\n\n## v1.2.3\n\n- A thing.\n',
    'docs/.nav.yaml': NAV,
    'docs/README.md': '# Thing\n\nThe start.\n',
    'docs/install.md': '# Install\n\nHow to install.\n',
    'tool.go': 'package tool\n',
    ...files,
  };
  for (const [path, content] of Object.entries(all)) {
    if (content === null) continue;
    mkdirSync(dirname(join(root, path)), { recursive: true });
    writeFileSync(join(root, path), content);
  }
  const project = { repository: 'https://github.com/acme/thing', base: '/thing/', docs };
  const result = prepare({ project, repoRoot: root, siteDir: join(root, 'site') });
  const page = (name) => readFileSync(join(root, 'site/src/content/docs', name), 'utf8');
  return { root, page, ...result };
}

const nav = (...lines) => ({ 'docs/.nav.yaml': `${NAV}${lines.map((l) => `  - ${l}\n`).join('')}` });
const fails = (pattern, files, docs) => assert.throws(() => run(files, docs), pattern);

test('addresses', () => {
  assert.equal(address('README.md'), '');
  assert.equal(address('how-to/trial.md'), 'how-to/trial/');
  assert.equal(address('decisions/README.md'), 'decisions/');
  assert.equal(address('decisions/0027-a-0.7.0.md'), 'decisions/0027-a-0.7.0/');
});

test('the title is the first heading, taken out of the body', () => {
  const { page } = run({ 'docs/install.md': '```sh\n# not a title\n```\n\n# Install `thing` *now*\n\nWords.\n\n# Second\n' });
  const text = page('install.md');
  assert.match(text, /^---\ntitle: "Install thing now"\n/);
  assert.doesNotMatch(text, /# Install/);
  assert.match(text, /# not a title/);
  assert.match(text, /# Second/);
  assert.match(text, /slug: "install"/);
  assert.match(text, /editUrl: "https:\/\/github.com\/acme\/thing\/edit\/master\/docs\/install.md"/);
});

test('a page without a first heading fails', () => {
  fails(/docs\/install.md has no first heading/, { 'docs/install.md': 'Words.\n' });
});

test('the start page is not written: the site has its own', () => {
  const { root } = run();
  assert.equal(existsSync(join(root, 'site/src/content/docs/index.md')), false);
});

test('a description is by hand, else the first sentences, cut to 160 characters', () => {
  const long = `# Install\n\n> quoted\n\n- a list\n\n${'word '.repeat(60)}\n`;
  assert.match(run({ 'docs/install.md': long }).site.pages[1].description, /^(word )+word\.\.\.$/);
  const short = run({ 'docs/install.md': '# Install\n\nRead [this](README.md) `first`.\n' });
  assert.equal(short.site.pages[1].description, 'Read this first.');
  const byHand = run({}, { descriptions: { 'install.md': 'By hand.' } });
  assert.equal(byHand.site.pages[1].description, 'By hand.');
});

test('a page that ends with no description fails', () => {
  fails(/docs\/install.md has no description/, { 'docs/install.md': '# Install\n\n## Only headings\n\n- and a list\n' });
});

test('a description of a page that is not there fails', () => {
  fails(/describes the page 'gone.md'/, {}, { descriptions: { 'gone.md': 'x' } });
});

test('a link to a page gets its address with base and slash; the anchor stays', () => {
  const { page } = run(
    {
      ...nav('how-to/x.md', 'how-to/y.md'),
      'docs/how-to/x.md': '# X\n\n[a](../install.md#b-c) [b](y.md) [c](../README.md) [d](#here) [e](../../CHANGELOG.md#v123) [f](https://x.example/a.md)\n\n[r]: ../install.md "t"\n',
      'docs/how-to/y.md': '# Y\n\nSee [up](..).\n',
    },
  );
  const text = page('how-to/x.md');
  assert.match(text, /\[a\]\(\/thing\/install\/#b-c\)/);
  assert.match(text, /\[b\]\(\/thing\/how-to\/y\/\)/);
  assert.match(text, /\[c\]\(\/thing\/\)/);
  assert.match(text, /\[d\]\(#here\)/);
  assert.match(text, /\[e\]\(\/thing\/changelog\/#v123\)/);
  assert.match(text, /\[f\]\(https:\/\/x.example\/a.md\)/);
  assert.match(text, /\[r\]: \/thing\/install\/ "t"/);
  assert.match(page('how-to/y.md'), /\[up\]\(\/thing\/\)/);
});

test('a link to a file with no page goes to it on GitHub; links in code stay', () => {
  const { page } = run({ 'docs/install.md': '# Install\n\n[a](../tool.go#L1) `[b](gone.md)`\n\n```md\n[c](gone.md)\n```\n' });
  const text = page('install.md');
  assert.match(text, /\[a\]\(https:\/\/github.com\/acme\/thing\/blob\/master\/tool.go#L1\)/);
  assert.match(text, /`\[b\]\(gone.md\)`/);
  assert.match(text, /\n\[c\]\(gone.md\)\n/);
});

test('a link to a missing file fails', () => {
  fails(/docs\/install.md links to 'gone.md'/, { 'docs/install.md': '# Install\n\nSee [x](gone.md).\n' });
});

test('a picture under docs is copied, and its address has the base', () => {
  const { root, page } = run({
    'docs/pictures/a.svg': '<svg/>',
    'docs/install.md': '# Install\n\nWords.\n\n![a](pictures/a.svg)\n',
  });
  assert.match(page('install.md'), /!\[a\]\(\/thing\/_docs\/pictures\/a.svg\)/);
  assert.equal(readFileSync(join(root, 'site/public/_docs/pictures/a.svg'), 'utf8'), '<svg/>');
});

test('a missing picture fails', () => {
  fails(/links to 'a.png'/, { 'docs/install.md': '# Install\n\nWords.\n\n![a](a.png)\n' });
});

const draw = (id) => `<svg id="${id}" viewBox="0 0 1 1">\n\n<rect/></svg>\n`;
const withImage = (line) => `# Install\n\nWords.\n\n${line}\nMore words.\n`;

test('a drawing of images/ goes into the page, with its upright form', () => {
  const { page } = run({
    'docs/images/flow.svg': draw('flow'),
    'docs/images/flow-upright.svg': draw('flow-up'),
    'docs/images/one.svg': draw('one'),
    'docs/install.md': withImage('![How "it" goes](images/flow.svg)\n\n![One](images/one.svg)'),
  });
  const text = page('install.md');
  assert.match(text, /\n<div class="dg dg-both not-content" role="img" aria-label="How &quot;it&quot; goes"><svg id="flow" [^\n]*class="dg-wide" aria-hidden="true">[^\n]*<svg id="flow-up" [^\n]*class="dg-upright" aria-hidden="true">[^\n]*<\/div>\n\n/);
  assert.match(text, /<div class="dg not-content" role="img" aria-label="One">/);
});

test('a drawing without words fails', () => {
  fails(/has no words/, { 'docs/images/a.svg': draw('a'), 'docs/install.md': withImage('![](images/a.svg)') });
});

test('a drawing inside a sentence fails', () => {
  fails(/must stand alone/, { 'docs/images/a.svg': draw('a'), 'docs/install.md': withImage('See ![a](images/a.svg) here.') });
});

test('ids are unique over the page', () => {
  fails(/the id 'a' of a.svg is also in a.svg/, { 'docs/images/a.svg': draw('a'), 'docs/install.md': withImage('![a](images/a.svg)\n\n![b](images/a.svg)') });
  fails(/the id 'x' of a-upright.svg is also in a.svg/, {
    'docs/images/a.svg': draw('x'),
    'docs/images/a-upright.svg': draw('x'),
    'docs/install.md': withImage('![a](images/a.svg)'),
  });
});

test('left-out folders and files are no pages, and a link to one goes to GitHub', () => {
  const { page, site, sidebar } = run(
    {
      ...nav('Decision records: decisions', 'Old: old-1.md'),
      'docs/decisions/README.md': '# Records\n\n[x](../gone.md)\n',
      'docs/requirements/r.md': 'no title',
      'docs/old-1.md': 'no title',
      'docs/install.md': '# Install\n\n[a](decisions/0001.md) [b](decisions) [c](old-1.md)\n',
      'docs/decisions/0001.md': '# One\n',
    },
    { leftOut: ['decisions/', 'requirements/', 'old-*.md'] },
  );
  assert.deepEqual(site.pages.map((p) => p.path), ['changelog/', 'install/']);
  assert.match(page('install.md'), /\[a\]\(https:\/\/github.com\/acme\/thing\/blob\/master\/docs\/decisions\/0001.md\) \[b\]\(https:\/\/github.com\/acme\/thing\/tree\/master\/docs\/decisions\)/);
  assert.deepEqual(sidebar.slice(3), [
    { label: 'Decision records (GitHub)', link: 'https://github.com/acme/thing/blob/master/docs/decisions/README.md' },
    { label: 'Old (GitHub)', link: 'https://github.com/acme/thing/blob/master/docs/old-1.md' },
  ]);
});

test('a folder that is not left out is a group of its pages, README first', () => {
  const { sidebar, page } = run({
    ...nav('Records: decisions'),
    'docs/decisions/0001.md': '# One\n\nA.\n',
    'docs/decisions/README.md': '# Records\n\nAll.\n',
  });
  assert.deepEqual(sidebar[3].items, [
    { label: 'Records', link: '/decisions/' },
    { label: 'One', link: '/decisions/0001/' },
  ]);
  assert.match(page('decisions/index.md'), /slug: "decisions"/);
});

test('the menu keeps the labels and the order of .nav.yaml; a group inside a group is closed', () => {
  const { sidebar } = run({
    'docs/.nav.yaml': 'nav:\n  - Start: README.md\n  - Guides:\n      - Alerts:\n          - install.md\n  - Changelog: changelog.md\n',
  });
  assert.deepEqual(sidebar, [
    { label: 'Start', link: '/' },
    { label: 'Guides', collapsed: false, items: [{ label: 'Alerts', collapsed: true, items: [{ label: 'Install', link: '/install/' }] }] },
    { label: 'Changelog', link: '/changelog/' },
  ]);
});

test('a page without a line in the menu fails', () => {
  fails(/docs\/lost.md has no line/, { 'docs/lost.md': '# Lost\n\nWords.\n' });
});

test('a line without a page fails', () => {
  fails(/has the line 'gone.md'/, nav('Gone: gone.md'));
});

test('HTML comments do not show, outside code', () => {
  const { page } = run({ 'docs/install.md': '# Install\n<!-- marker -->\nWords <!-- in\nline --> here, `<!-- kept -->`.\n\n```html\n<!-- too -->\n```\n' });
  const text = page('install.md');
  assert.doesNotMatch(text, /marker|in\nline/);
  assert.match(text, /`<!-- kept -->`/);
  assert.match(text, /```html\n<!-- too -->/);
});

test('a mermaid fence becomes a raw block for the diagram script', () => {
  const { page } = run({ 'docs/install.md': '# Install\n\nWords.\n\n```mermaid\nflowchart LR\n\n  A --> B\n```\n' });
  assert.match(page('install.md'), /<pre class="diagram-source not-content" tabindex="0">flowchart LR\n&#32;\n {2}A --&gt; B<\/pre>/);
});

test('the changelog is a page, and its newest release is read', () => {
  const { page, site } = run();
  assert.match(page('changelog.md'), /^---\ntitle: "Changelog"/);
  assert.match(page('changelog.md'), /editUrl: ".*\/edit\/master\/CHANGELOG.md"/);
  assert.deepEqual([site.version, site.date], ['1.2.3', null]);
});

test('a release heading with a date, below "Unreleased", which stays on the page', () => {
  const { page, site } = run({ 'CHANGELOG.md': '# Changelog\n\nWhat changed.\n\n## Unreleased\n\n- Soon.\n\n## v0.36.0 - 2027-01-02\n\n## v0.35.0\n' });
  assert.deepEqual([site.version, site.date], ['0.36.0', '2027-01-02']);
  assert.match(page('changelog.md'), /## Unreleased/);
});

test('a changelog made for the site: links to CHANGELOG.md go to its page, and it has no edit link', () => {
  const root = mkdtempSync(join(tmpdir(), 'prepare-'));
  made.push(root);
  const files = {
    'CHANGELOG.md': '# Changelog\n\n## v1.0.0\n',
    'made/CHANGES.md': '# Changelog\n\nMade.\n\n## v1.0.0\n',
    'docs/.nav.yaml': 'nav:\n  - install.md\n  - changelog.md\n',
    'docs/install.md': '# Install\n\nSee [changes](../CHANGELOG.md#v100).\n',
  };
  for (const [path, content] of Object.entries(files)) {
    mkdirSync(dirname(join(root, path)), { recursive: true });
    writeFileSync(join(root, path), content);
  }
  const git = (...args) => assert.equal(spawnSync('git', ['-C', root, ...args]).status, 0);
  git('init', '-q');
  git('add', 'CHANGELOG.md', 'docs');
  const project = { repository: 'https://github.com/acme/thing', base: '/thing', docs: { changelog: '../made/CHANGES.md' } };
  prepare({ project, repoRoot: root, siteDir: join(root, 'site') });
  const page = (name) => readFileSync(join(root, 'site/src/content/docs', name), 'utf8');
  assert.match(page('install.md'), /\[changes\]\(\/thing\/changelog\/#v100\)/);
  assert.match(page('install.md'), /editUrl: /);
  assert.doesNotMatch(page('changelog.md'), /editUrl/);
});

test('a release heading without a date, and with one', () => {
  const read = (heading) => run({ 'CHANGELOG.md': `# Changelog\n\nWhat changed.\n\n${heading}\n\n- A thing.\n` }).site;
  assert.deepEqual([read('## v0.9.0').version, read('## v0.9.0').date], ['0.9.0', null]);
  assert.deepEqual([read('## v0.9.0 - 2027-01-02').version, read('## v0.9.0 - 2027-01-02').date], ['0.9.0', '2027-01-02']);
});

test('the pattern of a release heading is the project\'s', () => {
  const { site } = run({ 'CHANGELOG.md': '# Changelog\n\nWhat changed.\n\n## [2.0.0]\n' }, { release: /^## \[(\d+\.\d+\.\d+)\]$/m });
  assert.equal(site.version, '2.0.0');
});

test('a changelog with no release fails', () => {
  fails(/no heading of a release/, { 'CHANGELOG.md': '# Changelog\n\nNothing.\n' });
});
