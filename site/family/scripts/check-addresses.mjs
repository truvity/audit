#!/usr/bin/env node
// Every address of addresses.json still answers: the page is there and has the id. An address that now forwards is looked for on
// the page it forwards to. An exception has to be named in project.mjs: addressExceptions, "page#old-id" -> "page#new-id".
import { existsSync, readFileSync } from 'node:fs';
import { join } from 'node:path';
import { context, elements, isMain, read, report } from './lib/dist.mjs';

export function checkAddresses({ dist, list, forwards = {}, exceptions = {} }) {
  const errors = [];
  const ids = new Map();
  const idsOf = (page) => {
    if (!ids.has(page)) {
      const file = `${page}index.html`;
      const found = existsSync(join(dist, file)) ? elements(read(dist, file)).flatMap((e) => e.attrs.id ?? (e.tag === 'a' ? e.attrs.name ?? [] : [])) : null;
      ids.set(page, found && new Set(found));
    }
    return ids.get(page);
  };
  const bare = (path) => path.replace(/^\//, '');
  const moved = new Map(Object.entries(forwards).map(([from, to]) => [bare(from), bare(to)]));

  for (const [page, wanted] of Object.entries(list)) {
    if (!idsOf(page)) {
      errors.push(`the page '${page}' is gone`);
      continue;
    }
    // While the old page is still there, it is not a forward.
    const target = moved.has(page) && isForwardPage(page) ? moved.get(page) : page;
    if (!idsOf(target)) {
      errors.push(`'${page}' forwards to '${target}', which is not a page`);
      continue;
    }
    for (const id of wanted) {
      if (idsOf(target).has(id)) continue;
      const exception = exceptions[`${page}#${id}`];
      if (exception) {
        const [, other] = exception.split('#');
        if (idsOf(target).has(other)) continue;
      }
      errors.push(`'${page}#${id}' is gone${target === page ? '' : ` (looked for on '${target}')`}`);
    }
  }
  for (const key of Object.keys(exceptions)) {
    const [page, id] = key.split('#');
    if (!list[page]?.includes(id)) errors.push(`project.mjs: the address exception '${key}' names no address of the list`);
  }
  return errors;

  function isForwardPage(page) {
    return elements(read(dist, `${page}index.html`)).some((e) => e.tag === 'meta' && e.attrs['http-equiv'] === 'refresh');
  }
}

// The check of one site: project.addresses names its list, from the site's folder. A site that replaces no older one names none;
// a list that is named and not there is a failure.
export function checkSite({ siteDir, project, dist }) {
  if (!project.addresses) return { errors: [], summary: 'project.mjs names no list of old addresses, nothing to check' };
  const file = join(siteDir, project.addresses);
  if (!existsSync(file)) return { errors: [`project.mjs names ${project.addresses}, which does not exist`], summary: '' };
  const list = JSON.parse(readFileSync(file, 'utf8'));
  if (!Object.keys(list).length) return { errors: [`${project.addresses} names no address: make it again or take it out of project.mjs`], summary: '' };
  const errors = checkAddresses({ dist, list, forwards: project.forwards, exceptions: project.addressExceptions });
  const ids = Object.values(list).reduce((n, v) => n + v.length, 0);
  return { errors, summary: `${Object.keys(list).length} pages and ${ids} ids are all there` };
}

if (isMain(import.meta)) {
  const { errors, summary } = checkSite(await context());
  report('addresses', errors, summary);
}
