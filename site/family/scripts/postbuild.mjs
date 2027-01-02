#!/usr/bin/env node
// What is done to the built site: the Mermaid diagrams are drawn, boxes that a keyboard can scroll, the forward pages of
// project.mjs, and the sitemap under its old name.
import { copyFileSync, existsSync, mkdirSync, writeFileSync } from 'node:fs';
import { join } from 'node:path';
import { drawDiagrams } from './lib/diagrams.mjs';
import { context, isMain, read, report, walk } from './lib/dist.mjs';
import { scrollBoxes } from './lib/scroll.mjs';

const attribute = (text) => text.replaceAll('&', '&amp;').replaceAll('"', '&quot;').replaceAll('<', '&lt;');

// A page at an old address. With scripts it keeps the query and the #fragment; without them it forwards to the page.
export function forwardPage(to, canonical) {
  const script = JSON.stringify(to).replaceAll('<', '\\u003c');
  return `<!doctype html>
<html lang="en">
<head>
<meta charset="utf-8">
<meta name="viewport" content="width=device-width, initial-scale=1">
<title>This page has moved</title>
<meta name="description" content="This page has moved.">
<meta name="robots" content="noindex">
<link rel="canonical" href="${attribute(canonical)}">
<script>location.replace(${script} + location.search + location.hash)</script>
<meta http-equiv="refresh" content="0; url=${attribute(to)}">
</head>
<body>
<p>This page has moved: <a href="${attribute(to)}">go to the new page</a>.</p>
</body>
</html>
`;
}

export function postbuild({ dist, base, origin, forwards = {} }) {
  const errors = [];
  // Wide tables and code blocks get a box that a keyboard can scroll (lib/scroll.mjs).
  for (const file of walk(dist).filter((f) => f.endsWith('.html'))) {
    const html = read(dist, file);
    const boxed = scrollBoxes(html);
    if (boxed !== html) writeFileSync(join(dist, file), boxed);
  }
  for (const [from, to] of Object.entries(forwards)) {
    const path = from.replace(/^\/|\/$/g, '');
    const target = to.replace(/^\/|\/$/g, '');
    const file = join(dist, path, 'index.html');
    // Nothing to forward while the old page is still there.
    if (existsSync(file)) continue;
    if (!existsSync(join(dist, target, 'index.html'))) {
      errors.push(`'${from}' forwards to '${to}', which is not a page`);
      continue;
    }
    const url = `${base}${target ? `${target}/` : ''}`;
    mkdirSync(join(dist, path), { recursive: true });
    writeFileSync(file, forwardPage(url, origin + url));
  }
  const maps = walk(dist).filter((f) => /^sitemap-\d+\.xml$/.test(f));
  if (maps.length === 1) copyFileSync(join(dist, maps[0]), join(dist, 'sitemap.xml'));
  else errors.push(`the build made ${maps.length} sitemaps, and sitemap.xml wants one`);
  return errors;
}

if (isMain(import.meta)) {
  const { project, dist, base, origin } = await context();
  // First the diagrams, which need Chrome (lib/diagrams.mjs): then the boxes of the finished pages.
  const { errors, count } = await drawDiagrams(dist);
  errors.push(...postbuild({ dist, base, origin, forwards: project.forwards }));
  report('postbuild', errors, `${count} diagrams are drawn, forward pages and sitemap.xml are written`);
}
