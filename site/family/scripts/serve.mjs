// A small static server for the built site, on 127.0.0.1 and a free port, under the site's base path. The checks start
// and stop it themselves. SITE_DIST names another built site.
import { createServer } from 'node:http';
import { readFile, readdir, stat } from 'node:fs/promises';
import { extname, join, relative, resolve, sep } from 'node:path';
import { fileURLToPath } from 'node:url';
import project from '../../project.mjs';

export const dist = resolve(process.env.SITE_DIST ?? fileURLToPath(new URL('../../../dist/site', import.meta.url)));
export const chrome = process.env.CHROME_PATH || '/usr/bin/google-chrome';

const types = {
  '.html': 'text/html; charset=utf-8', '.css': 'text/css', '.js': 'text/javascript', '.mjs': 'text/javascript',
  '.json': 'application/json', '.svg': 'image/svg+xml', '.png': 'image/png', '.woff2': 'font/woff2',
  '.xml': 'application/xml', '.wasm': 'application/wasm',
};

export async function serve() {
  const base = project.base.replace(/\/?$/, '/');
  const server = createServer(async (req, res) => {
    try {
      const path = decodeURIComponent(new URL(req.url, 'http://x').pathname);
      if (!path.startsWith(base)) throw new Error('outside the base path');
      let file = join(dist, path.slice(base.length));
      if (file !== dist && !file.startsWith(dist + sep)) throw new Error('outside the site');
      if ((await stat(file)).isDirectory()) file = join(file, 'index.html');
      const body = await readFile(file);
      res.writeHead(200, { 'content-type': types[extname(file)] ?? 'application/octet-stream' });
      res.end(body);
    } catch {
      res.writeHead(404, { 'content-type': 'text/plain' });
      res.end('not found');
    }
  });
  await new Promise((ok) => server.listen(0, '127.0.0.1', ok));
  const origin = `http://127.0.0.1:${server.address().port}`;
  return { origin, url: origin + base, close: () => server.close() };
}

/** Every page of the built site, as a path under the base. Forward pages are left out: they only send on. */
export async function pages() {
  const out = [];
  for (const entry of await readdir(dist, { recursive: true, withFileTypes: true })) {
    if (!entry.isFile() || !entry.name.endsWith('.html')) continue;
    const file = join(entry.parentPath, entry.name);
    if (/http-equiv=["']?refresh/i.test(await readFile(file, 'utf8'))) continue;
    const path = relative(dist, file).split(sep).join('/');
    out.push(path.replace(/(^|\/)index\.html$/, '$1'));
  }
  return out.sort();
}
