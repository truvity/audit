#!/usr/bin/env node
// Checks the built site: every internal link and #fragment resolves, nothing is loaded from another host, every page has a title,
// a description and the tags of a shared link, and the sitemap has all pages. No diagram shows its source, and no script of
// Mermaid is shipped; scripts are not looked at otherwise.
import { existsSync, statSync } from 'node:fs';
import { join } from 'node:path';
import { context, elements, isForward, isMain, pageAddress, read, report, walk } from './lib/dist.mjs';

const LOADING_RELS = ['stylesheet', 'icon', 'preload', 'modulepreload', 'prefetch', 'preconnect', 'dns-prefetch', 'manifest'];
const ELSEWHERE = /^\s*(https?:)?\/\//i;
const CSS_URL = /(?:@import\s*(?=["'])|url\(\s*)(["']?)([^"')]*)\1/gi;
const SOCIAL = ['og:title', 'og:description', 'og:url', 'og:image', 'twitter:card'];

export function checkDist({ dist, base, origin }) {
  const errors = [];
  const files = walk(dist);
  const pages = new Map(files.filter((f) => f.endsWith('.html')).map((f) => [f, elements(read(dist, f))]));
  const ids = new Map();
  const idsOf = (file) => {
    if (!ids.has(file)) ids.set(file, new Set(pages.get(file).flatMap((e) => e.attrs.id ?? (e.tag === 'a' ? e.attrs.name ?? [] : []))));
    return ids.get(file);
  };

  // The file of the site that answers at this path, or null.
  function target(path) {
    if (!path.startsWith(base) && `${path}/` !== base) return null;
    let file = path.slice(base.length);
    try {
      file = decodeURIComponent(file);
    } catch {
      return null;
    }
    if (file === '' || file.endsWith('/')) file += 'index.html';
    else if (existsSync(join(dist, file)) && statSync(join(dist, file)).isDirectory()) file += '/index.html';
    return existsSync(join(dist, file)) ? file : null;
  }

  // A link or a loaded address as a page or a stylesheet writes it.
  function follow(from, url, at) {
    const value = url.trim();
    if (!value || /^(mailto|tel|data|javascript):/i.test(value)) return;
    const resolved = new URL(value, at);
    if (resolved.origin !== origin) return;
    // Another site of the same host (a sister project's): an address written in full whose path is not below our base. A path
    // from the root or a relative one that leaves the base is a mistake.
    if (ELSEWHERE.test(value) && !`${resolved.pathname}/`.startsWith(base)) return;
    const file = target(resolved.pathname);
    if (!file) {
      errors.push(`${from}: '${value}' leads to nothing`);
      return;
    }
    const fragment = resolved.hash.slice(1);
    if (fragment && pages.has(file) && !idsOf(file).has(decodeURIComponent(fragment)) && fragment !== 'top') {
      errors.push(`${from}: '${value}' has no such #fragment on its page`);
    }
  }

  function load(from, url, at) {
    if (ELSEWHERE.test(url)) errors.push(`${from} loads from another host: ${url.trim()}`);
    else follow(from, url, at);
  }

  function css(from, text, at) {
    for (const m of text.matchAll(CSS_URL)) {
      if (m[2] && !m[2].startsWith('#')) load(from, m[2], at);
    }
  }

  const indexed = [];
  for (const [file, all] of pages) {
    const at = new URL(base + pageAddress(file), origin);
    const meta = new Map(all.filter((e) => e.tag === 'meta').map((e) => [e.attrs.property ?? e.attrs.name, e.attrs.content]));
    const forward = isForward(all);
    const notFound = file === '404.html';
    for (const { tag, attrs, text } of all) {
      const svg = tag === 'image' || tag === 'use' || tag === 'feimage';
      if (attrs.src) load(file, attrs.src, at);
      if (attrs.poster) load(file, attrs.poster, at);
      // A comma inside data: is no separator.
      for (const part of (attrs.srcset ?? '').split(/,(?=\s)|,(?!\S*,)/)) {
        if (part.trim()) load(file, part.trim().split(/\s+/)[0], at);
      }
      if (tag === 'object' && attrs.data) load(file, attrs.data, at);
      const href = attrs.href ?? attrs['xlink:href'];
      if (href !== undefined) {
        const rels = (attrs.rel ?? '').toLowerCase().split(/\s+/);
        if (svg || (tag === 'link' && rels.some((r) => LOADING_RELS.includes(r)))) load(file, href, at);
        // The 404 page answers at any address, and its canonical address is nobody's.
        else if (!(tag === 'link' && notFound)) follow(file, href, at);
      }
      if (attrs.style) css(file, attrs.style, at);
      if (tag === 'style') css(file, text, at);
    }
    if (!all.some((e) => e.tag === 'title' && e.parents.includes('head') && e.text.trim())) errors.push(`${file} has no title`);
    if (!notFound && !meta.get('description')?.trim()) errors.push(`${file} has no description`);
    // A diagram is drawn at build time: its source is read only inside "The diagram as text".
    if (all.some((e) => /(^|\s)diagram-source(\s|$)/.test(e.attrs.class ?? ''))) errors.push(`${file} shows the source of a diagram: it was not drawn`);
    if (all.some((e) => /(^|\s)language-mermaid(\s|$)/.test(e.attrs.class ?? '') || e.attrs['data-language'] === 'mermaid')) {
      errors.push(`${file} has a mermaid fence that was not drawn`);
    }
    // A CSS variable is read in a style, not in an SVG attribute. Only what diagramBox wrote is looked at.
    const drawn = read(dist, file).match(/<div class="diagram-forms"[\s\S]*?<details class="diagram-text/g) ?? [];
    if (drawn.some((box) => /<[^<>]*\s(fill|stroke)="var\(/.test(box))) errors.push(`${file} has a diagram with a colour variable in an SVG attribute`);
    const twice =all.map((e) => e.attrs.id).filter((id, i, list) => id && list.indexOf(id) !== i && id.startsWith('diagram-'));
    if (twice.length) errors.push(`${file} has the id '${twice[0]}' twice`);
    if (notFound || forward) continue;
    indexed.push(at.href);
    for (const name of SOCIAL) {
      if (!meta.get(name)) errors.push(`${file} has no ${name}`);
    }
    const picture = meta.get('og:image');
    if (picture?.endsWith('/assets/social.png') && !files.includes('assets/social.png')) {
      errors.push('assets/social.png is missing: run family/scripts/social.mjs and commit public/assets/social.png');
    } else if (picture) follow(file, picture, at);
  }

  for (const file of files.filter((f) => f.endsWith('.css'))) css(file, read(dist, file), new URL(base + file, origin));
  // Nothing of Mermaid goes to a browser (postbuild.mjs draws with it).
  for (const file of files.filter((f) => /\.m?js$/.test(f))) {
    if (/mermaid/i.test(file) || read(dist, file).includes('sequenceDiagram')) errors.push(`${file}: a script of Mermaid is shipped`);
  }

  // A check with nothing to check is not a pass.
  if (!indexed.length) errors.push('the site has no page that a search engine may show: nothing was built');
  if (!files.includes('404.html')) errors.push('there is no 404.html');
  if (!files.includes('sitemap.xml')) {
    errors.push('there is no sitemap.xml');
  } else {
    const listed = [...read(dist, 'sitemap.xml').matchAll(/<loc>([^<]*)<\/loc>/g)].map((m) => m[1]);
    for (const url of indexed) if (!listed.includes(url)) errors.push(`sitemap.xml lacks ${url}`);
    for (const url of listed) if (!indexed.includes(url)) errors.push(`sitemap.xml has ${url}, which is no page`);
  }
  return { errors: [...new Set(errors)], pages: indexed.length };
}

if (isMain(import.meta)) {
  const { dist, base, origin } = await context();
  const { errors, pages } = checkDist({ dist, base, origin });
  report('dist', errors, `${pages} pages: links, fragments, hosts, titles, descriptions, social tags and sitemap are right`);
}
