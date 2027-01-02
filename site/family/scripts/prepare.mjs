#!/usr/bin/env node
// Makes the content of the site from the Markdown of the repository, which stays plain GitHub Markdown and is not edited:
//
//   docs/ and CHANGELOG.md  ->  src/content/docs/        the pages, with title, description and working links
//                           ->  src/generated/sidebar.json   the menu, from docs/.nav.yaml
//                           ->  src/generated/site.json      the newest release and the list of pages
//                           ->  public/_docs/            the pictures that pages use
//
// Everything of the project is in ../../project.mjs (family/README.md). Every mistake is collected and the run fails with all of
// them: a link to a file that is not there, a page without a line in the menu or a line without a page, a page without a title or
// a description.
import { spawnSync } from 'node:child_process';
import { cpSync, existsSync, mkdirSync, readdirSync, readFileSync, rmSync, statSync, writeFileSync } from 'node:fs';
import { dirname, join, posix, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { parse as parseYaml } from 'yaml';
import { diagrams, firstSentences, outsideFences, rewriteLinks, stripComments, takeTitle } from './lib/markdown.mjs';
import { drawing, inlineSvg } from './lib/svg.mjs';

export const RELEASE = /^## v(\d+\.\d+\.\d+)(?: - (\d{4}-\d\d-\d\d))?[ \t]*$/m;
const PICTURE = /\.(svg|png|jpe?g|gif|webp|avif)$/i;
const PICTURES = '_docs';

// The address of a page of docs/, below the base: "" for README.md, "how-to/trial/" for how-to/trial.md.
export function address(file) {
  const path = file.replace(/\.md$/, '').replace(/(^|\/)(README|index)$/, '');
  return path ? `${path.replace(/\/$/, '')}/` : '';
}

// A list of folders ("archive/") and files, where "*" stands for any part of one name.
export function leftOut(patterns) {
  const tests = patterns.map((pattern) => {
    const escaped = pattern.replace(/[.+?^${}()|[\]\\]/g, '\\$&').replaceAll('*', '[^/]*');
    return new RegExp(pattern.endsWith('/') ? `^${escaped}` : `^${escaped}$`);
  });
  return (path) => tests.some((test) => test.test(path));
}

// Whether a file is kept in the repository: a made one has no edit link. Where git cannot say (no checkout), it is.
function tracked(repoRoot, path) {
  if (path.startsWith('..')) return false;
  const answer = spawnSync('git', ['-C', repoRoot, 'ls-files', '--error-unmatch', '--', path], { stdio: 'ignore' });
  return answer.status !== 1;
}

function walk(dir, prefix = '') {
  return readdirSync(dir, { withFileTypes: true })
    .sort((a, b) => (a.name < b.name ? -1 : 1))
    .flatMap((entry) => {
      const path = prefix + entry.name;
      return entry.isDirectory() ? walk(join(dir, entry.name), `${path}/`) : [path];
    });
}

export function prepare({ project, repoRoot, siteDir }) {
  const errors = [];
  const repo = project.repository.replace(/\/$/, '');
  const branch = project.branch ?? 'master';
  const base = `/${project.base.replace(/^\/|\/$/g, '')}/`.replace('//', '/');
  const config = project.docs ?? {};
  // The paths of project.mjs start at the site's folder; links and messages use paths from the repository's root.
  const inRepo = (path) => posix.relative(repoRoot, posix.resolve(siteDir, path));
  const source = inRepo(config.source ?? '../docs');
  const changelog = inRepo(config.changelog ?? '../CHANGELOG.md');
  const navFile = resolve(siteDir, config.menu ?? join(config.source ?? '../docs', '.nav.yaml'));
  const changelogPage = config.changelogPage ?? 'changelog.md';
  const front = config.front ?? 'README.md';
  const descriptions = config.descriptions ?? {};
  const isLeftOut = leftOut(config.leftOut ?? []);
  const drawingsFolder = config.drawings ?? 'images';
  const inRepository = (path) => tracked(repoRoot, path);

  const files = walk(join(repoRoot, source));
  const pages = new Set(files.filter((f) => f.endsWith('.md') && !isLeftOut(f)));
  if (existsSync(join(repoRoot, changelog))) {
    if (pages.has(changelogPage)) errors.push(`${source}/${changelogPage} exists, and ${changelog} becomes the page of that name`);
    pages.add(changelogPage);
  } else {
    errors.push(`${changelog} does not exist`);
  }
  if (![...pages].some((page) => page !== changelogPage)) errors.push(`${source} has no page: there is nothing to build`);
  const sourceOf = (page) => (page === changelogPage ? changelog : `${source}/${page}`);
  const pictures = new Set();

  // The page of the site that shows this file of the repository, or null.
  function pageOf(path) {
    // Also when docs.changelog is another file, such as one made from CHANGELOG.md for the site.
    if (path === changelog || path === 'CHANGELOG.md') return changelogPage;
    if (path !== source && !path.startsWith(`${source}/`)) return null;
    let inside = path === source ? '' : path.slice(source.length + 1);
    if (statSync(join(repoRoot, path)).isDirectory()) inside = posix.join(inside, 'README.md');
    return pages.has(inside) ? inside : null;
  }

  const github = (path) => `${repo}/${statSync(join(repoRoot, path)).isDirectory() ? 'tree' : 'blob'}/${branch}/${path}`;

  const fixLink = (from) => (target, anchor) => {
    if (/^[a-z][a-z0-9+.-]*:/i.test(target) || target.startsWith('/')) return undefined;
    const path = posix.normalize(posix.join(posix.dirname(from), target)).replace(/\/$/, '');
    if (path.startsWith('..') || !existsSync(join(repoRoot, path))) {
      errors.push(`${from} links to '${target}', and the repository has no such file`);
      return undefined;
    }
    if (PICTURE.test(path) && path.startsWith(`${source}/`)) {
      const inside = path.slice(source.length + 1);
      pictures.add(inside);
      return `${base}${PICTURES}/${inside}${anchor}`;
    }
    const page = pageOf(path);
    return (page === null ? github(path) : base + address(page)) + anchor;
  };

  const release = (() => {
    if (!existsSync(join(repoRoot, changelog))) return {};
    const found = (config.release ?? RELEASE).exec(readFileSync(join(repoRoot, changelog), 'utf8'));
    if (!found) errors.push(`${changelog} has no heading of a release`);
    return { version: found?.[1] ?? null, date: found?.[2] ?? null };
  })();

  for (const key of Object.keys(descriptions)) {
    if (!pages.has(key) && !(key.endsWith('.md') && existsSync(join(repoRoot, source, key)))) {
      errors.push(`project.mjs describes the page '${key}', which does not exist`);
    }
  }

  const made = [];
  for (const page of [...pages].sort()) {
    const from = sourceOf(page);
    let markdown = stripComments(readFileSync(join(repoRoot, from), 'utf8').replaceAll('\r\n', '\n'));
    const { title, body } = takeTitle(markdown);
    if (!title) errors.push(`${from} has no first heading, which is its title`);
    const description = descriptions[page] ?? firstSentences(body);
    if (!description) errors.push(`${from} has no description: give it one in project.mjs`);
    markdown = inlineDrawings(diagrams(rewriteLinks(body, fixLink(from))), from);
    made.push({ page, source: from, path: address(page), title: title ?? '', description: description ?? '', body: markdown });
  }

  const sidebar = menu();

  // "![alt](images/name.svg)" alone on its line becomes the drawing itself (lib/svg.mjs), with name-upright.svg when it exists.
  function inlineDrawings(markdown, from) {
    const prefix = `${base}${PICTURES}/`;
    const drawings = drawingsFolder.replace(/[.+?^${}()|[\]\\*]/g, '\\$&');
    const link = new RegExp(`!\\[([^\\]]*)\\]\\(${(prefix + drawings).replaceAll('/', '\\/')}\\/([^)\\s#]+)\\.svg(?:#[^)\\s]*)?(?:\\s+"[^"]*")?\\)`, 'g');
    const ids = new Map();
    for (const m of markdown.matchAll(/<a\s+(?:id|name)="([^"]+)"/g)) ids.set(m[1], from);

    function read(file, alt, className) {
      const path = join(repoRoot, source, drawingsFolder, file);
      const { svg, ids: found, errors: wrong } = inlineSvg(readFileSync(path, 'utf8'), `${source}/${drawingsFolder}/${file}`, className);
      errors.push(...wrong);
      for (const id of found) {
        if (ids.has(id)) errors.push(`${from}: the id '${id}' of ${file} is also in ${ids.get(id)}, and must be unique on the page`);
        ids.set(id, file);
      }
      return svg;
    }

    return outsideFences(markdown, (text) =>
      text
        .split('\n')
        .map((line) => {
          const found = [...line.matchAll(link)];
          if (!found.length) return line;
          const [all, alt, name] = found[0];
          if (found.length > 1 || line.trim() !== all) {
            errors.push(`${from}: the drawing ${name}.svg must stand alone on its line`);
            return line;
          }
          if (!alt.trim()) errors.push(`${from}: the drawing ${name}.svg has no words for those who do not see it`);
          // A missing file is already reported as a broken link.
          if (!existsSync(join(repoRoot, source, drawingsFolder, `${name}.svg`))) return line;
          const wide = read(`${name}.svg`, alt, 'dg-wide');
          const narrow = existsSync(join(repoRoot, source, drawingsFolder, `${name}-upright.svg`))
            ? read(`${name}-upright.svg`, alt, 'dg-upright')
            : null;
          const indent = line.slice(0, line.length - line.trimStart().length);
          return `\n${indent}${drawing(alt, wide, narrow)}\n`;
        })
        .join('\n'),
    );
  }

  // The menu of docs/.nav.yaml as a Starlight sidebar.
  function menu() {
    const nav = parseYaml(readFileSync(navFile, 'utf8'))?.nav;
    if (!Array.isArray(nav)) {
      errors.push(`${navFile} has no list "nav"`);
      return [];
    }
    const listed = new Set();
    const titleOf = (page) => made.find((p) => p.page === page)?.title || page;

    function entry(item, depth) {
      let [label, value] = typeof item === 'string' ? [null, item] : Object.entries(item)[0];
      if (Array.isArray(value)) {
        const items = value.flatMap((child) => entry(child, depth + 1));
        return [{ label, collapsed: depth > 0, items }];
      }
      if (/^https?:\/\//.test(value)) return [{ label: label ?? value, link: value }];
      const path = posix.normalize(value).replace(/\/$/, '');
      if (pages.has(path)) {
        if (listed.has(path)) errors.push(`.nav.yaml lists '${path}' twice`);
        listed.add(path);
        const words = label ?? titleOf(path);
        if (path === front) return [{ label: words, link: '/' }];
        return [{ label: words, link: `/${address(path)}` }];
      }
      const full = join(repoRoot, source, path);
      const isDir = existsSync(full) && statSync(full).isDirectory();
      if (isDir) {
        const inside = [...pages].filter((p) => p.startsWith(`${path}/`)).sort((a, b) => (a.endsWith('README.md') ? -1 : b.endsWith('README.md') ? 1 : a < b ? -1 : 1));
        if (inside.length) return [{ label: label ?? path, collapsed: true, items: inside.flatMap((p) => entry(p, depth + 1)) }];
      }
      // A file or a folder that is left out: the menu leads to it on GitHub.
      const out = isDir ? isLeftOut(`${path}/`) : existsSync(full) && isLeftOut(path);
      if (out) {
        const shown = isDir && existsSync(join(full, 'README.md')) ? `${path}/README.md` : path;
        const words = label ?? path;
        return [{ label: /GitHub/.test(words) ? words : `${words} (GitHub)`, link: github(`${source}/${shown}`) }];
      }
      errors.push(`.nav.yaml has the line '${value}', and there is no such page`);
      return [];
    }

    const items = nav.flatMap((item) => entry(item, 0));
    for (const page of pages) {
      if (!listed.has(page)) errors.push(`${sourceOf(page)} has no line in .nav.yaml and is not left out in project.mjs`);
    }
    return items;
  }

  if (errors.length) {
    throw new Error(`the site cannot be made:\n  ${[...new Set(errors)].join('\n  ')}`);
  }

  const content = join(siteDir, 'src/content/docs');
  const generated = join(siteDir, 'src/generated');
  const publicPictures = join(siteDir, 'public', PICTURES);
  for (const dir of [content, generated, publicPictures]) rmSync(dir, { recursive: true, force: true });
  mkdirSync(generated, { recursive: true });

  const written = made.filter((p) => p.page !== front);
  for (const p of written) {
    const out = join(content, p.page.replace(/(^|\/)README\.md$/, '$1index.md'));
    const frontmatter = {
      title: p.title,
      description: p.description,
      // Without it Starlight makes its own address from the file name, which drops dots.
      ...(p.path && { slug: p.path.replace(/\/$/, '') }),
      ...(inRepository(p.source) && { editUrl: `${repo}/edit/${branch}/${p.source}` }),
    };
    const yaml = Object.entries(frontmatter).map(([k, v]) => `${k}: ${JSON.stringify(v)}`);
    mkdirSync(dirname(out), { recursive: true });
    writeFileSync(out, `---\n${yaml.join('\n')}\n---\n\n${p.body.replace(/^\n+/, '')}`);
  }
  for (const picture of pictures) {
    const out = join(publicPictures, picture);
    mkdirSync(dirname(out), { recursive: true });
    cpSync(join(repoRoot, source, picture), out);
  }

  const site = {
    ...release,
    pages: written.map(({ path, title, description, source: from }) => ({ path, title, description, source: from })),
  };
  writeFileSync(join(generated, 'sidebar.json'), `${JSON.stringify(sidebar, null, 2)}\n`);
  writeFileSync(join(generated, 'site.json'), `${JSON.stringify(site, null, 2)}\n`);
  return { sidebar, site };
}

if (process.argv[1] && resolve(process.argv[1]) === fileURLToPath(import.meta.url)) {
  const siteDir = resolve(dirname(fileURLToPath(import.meta.url)), '../..');
  const { default: project } = await import(pathToFileURL(join(siteDir, 'project.mjs')));
  try {
    const { site } = prepare({ project, repoRoot: resolve(siteDir, '..'), siteDir });
    console.log(`prepared ${site.pages.length} pages, newest release ${site.version}`);
  } catch (err) {
    console.error(err.message);
    process.exit(1);
  }
}
