#!/usr/bin/env node
// Lists the addresses of a built site, once, before it is replaced: each page and each id inside its article.
//
//   node family/scripts/list-addresses.mjs <built site> > addresses.json
import { elements, isMain, pageAddress, read, walk } from './lib/dist.mjs';

export function listAddresses(dist) {
  const list = {};
  for (const file of walk(dist)) {
    if (!file.endsWith('.html') || file === '404.html') continue;
    const ids = elements(read(dist, file))
      .filter((e) => e.attrs.id && e.parents.includes('article'))
      .map((e) => e.attrs.id);
    list[pageAddress(file)] = [...new Set(ids)];
  }
  return list;
}

if (isMain(import.meta)) {
  const list = listAddresses(process.argv[2]);
  console.log(JSON.stringify(list, null, 1));
  const ids = Object.values(list).reduce((n, v) => n + v.length, 0);
  console.error(`${Object.keys(list).length} pages, ${ids} ids`);
}
