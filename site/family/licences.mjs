// The licences of what the site sends to a browser: assets/third-party.txt, made from the packages' own licence files. The
// packages are those whose modules, style sheets or files the build takes from node_modules, and those that add their files
// themselves (ALWAYS). A package with no licence text stops the build.
import { existsSync, readdirSync, readFileSync } from 'node:fs';
import { mkdir, writeFile } from 'node:fs/promises';
import { dirname, join } from 'node:path';
import { fileURLToPath } from 'node:url';

export const FILE = 'assets/third-party.txt';
// Their files reach the site outside the bundler: the search (pagefind), the code blocks.
const ALWAYS = ['pagefind', '@pagefind/default-ui', 'astro-expressive-code', '@expressive-code/core', '@expressive-code/plugin-frames'];
// A package that carries no licence file of its own and stands under the licence file of the one named: one project, one text.
const SAME_AS = { '@pagefind/default-ui': 'pagefind' };
const LICENCE = /^(licen[cs]e|copying|notice)([-.].*)?$/i;

const packageOf = (id) => /^\0?(.*\/node_modules\/(?:@[^/]+\/)?[^/?]+)/.exec(id)?.[1];

// Where a package is, looked for as Node looks: in node_modules here and above.
function find(name, from) {
  for (let at = from; ; at = dirname(at)) {
    const found = join(at, 'node_modules', name);
    if (existsSync(found)) return found;
    if (at === dirname(at)) return undefined;
  }
}

export function licenceText(dirs) {
  const parts = new Map();
  const missing = [];
  for (const dir of dirs) {
    const about = JSON.parse(readFileSync(join(dir, 'package.json'), 'utf8'));
    // A licence is a file, or a folder of files (pagefind's).
    const filesOf = (d) =>
      readdirSync(d, { withFileTypes: true })
        .filter((f) => LICENCE.test(f.name))
        .flatMap((f) => (f.isDirectory() ? readdirSync(join(d, f.name)).map((n) => join(d, f.name, n)) : [join(d, f.name)]));
    let files = filesOf(dir);
    const other = SAME_AS[about.name] && find(SAME_AS[about.name], dir);
    if (!files.length && other) files = filesOf(other);
    if (!files.length) {
      missing.push(`${about.name} ${about.version} (${about.license ?? 'no licence named'})`);
      continue;
    }
    const title = `${about.name} ${about.version} (${about.license ?? 'see below'})`;
    parts.set(title, files.sort().map((f) => readFileSync(f, 'utf8').trim()).join('\n\n'));
  }
  if (missing.length) throw new Error(`no licence file in: ${missing.sort().join(', ')}`);
  const line = '-'.repeat(100);
  return (
    'Software and fonts of other people that this website sends to your browser, each with its licence.\n\n' +
    [...parts.keys()].sort().map((title) => `${line}\n${title}\n${line}\n\n${parts.get(title)}\n`).join('\n')
  );
}

export function licences(root) {
  const rootDir = fileURLToPath(root).replace(/\/$/, '');
  const dirs = new Set();
  const add = (id) => {
    const dir = id && packageOf(id);
    if (dir && existsSync(join(dir, 'package.json'))) dirs.add(dir);
  };
  const collect = {
    name: 'family-licences',
    // Style sheets and what they name are read while pages are rendered, whichever bundle writes them.
    transform(code, id) {
      if (/\.css($|\?)/.test(id)) add(id);
    },
    generateBundle(_, bundle) {
      for (const output of Object.values(bundle)) {
        if (output.type === 'asset') for (const from of output.originalFileNames ?? []) add(from.startsWith('/') ? from : join(rootDir, from));
        else if (this.environment?.name === 'client') Object.keys(output.modules ?? {}).forEach(add);
      }
    },
  };
  return {
    name: 'family-licences',
    hooks: {
      'astro:config:setup': ({ updateConfig }) => updateConfig({ vite: { plugins: [collect] } }),
      'astro:build:done': async ({ dir }) => {
        for (const name of ALWAYS) {
          const at = find(name, rootDir);
          if (at) dirs.add(at);
        }
        await mkdir(new URL('assets/', dir), { recursive: true });
        await writeFile(new URL(FILE, dir), licenceText(dirs));
      },
    },
  };
}
