// Reading a built site: its files, and the elements of a page. Nothing here knows a project.
import { readdirSync, readFileSync } from 'node:fs';
import { dirname, join, resolve } from 'node:path';
import { fileURLToPath, pathToFileURL } from 'node:url';
import { parse } from 'parse5';

// Every file below dir, as paths with "/", sorted.
export function walk(dir, prefix = '') {
  return readdirSync(dir, { withFileTypes: true })
    .flatMap((entry) => {
      const path = prefix + entry.name;
      return entry.isDirectory() ? walk(join(dir, entry.name), `${path}/`) : [path];
    })
    .sort();
}

// Every element of a page: {tag, attrs, text, parents}. text is what stands directly in it.
export function elements(html) {
  const found = [];
  const visit = (node, parents) => {
    let mine = parents;
    if (node.tagName) {
      const attrs = Object.fromEntries((node.attrs ?? []).map((a) => [a.prefix ? `${a.prefix}:${a.name}` : a.name, a.value]));
      const text = (node.childNodes ?? []).filter((c) => c.nodeName === '#text').map((c) => c.value).join('');
      found.push({ tag: node.tagName, attrs, text, parents });
      mine = [...parents, node.tagName];
    }
    for (const child of node.childNodes ?? []) visit(child, mine);
    if (node.content) visit(node.content, mine);
  };
  visit(parse(html), []);
  return found;
}

export const read = (dir, path) => readFileSync(join(dir, path), 'utf8');

// The address of a file of the site, below the base: "a/b/" for a/b/index.html.
export const pageAddress = (file) => file.replace(/(^|\/)index\.html$/, '$1');

// A forward page (postbuild.mjs) only leads elsewhere.
export const isForward = (all) => all.some((e) => e.tag === 'meta' && e.attrs['http-equiv']?.toLowerCase() === 'refresh');

// The site's folder, its project.mjs and the built site: dist/site at the root of the repository, or the first argument.
export async function context(argument = process.argv[2]) {
  const siteDir = resolve(dirname(fileURLToPath(import.meta.url)), '../../..');
  const { default: project } = await import(pathToFileURL(join(siteDir, 'project.mjs')));
  const dist = resolve(argument ?? join(siteDir, '../dist/site'));
  const base = `/${project.base.replace(/^\/|\/$/g, '')}/`.replace('//', '/');
  return { siteDir, project, dist, base, origin: new URL(project.site).origin };
}

export const isMain = (meta) => process.argv[1] && resolve(process.argv[1]) === fileURLToPath(meta.url);

export function report(name, errors, summary) {
  if (errors.length) {
    console.error(`${name}: ${errors.length} failures\n  ${errors.join('\n  ')}`);
    process.exit(1);
  }
  console.log(`${name}: ${summary}`);
}
