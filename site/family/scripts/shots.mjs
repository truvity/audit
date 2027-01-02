// Pictures of pages of the built site: a desk (1920 x 990), wide (1440) and phone (390), light and dark.
//   node family/scripts/shots.mjs [--out DIR] [--fold] [PATH ...]
// PATH is under the base path ('' is the front page). --fold takes only the first screen.
import { mkdir } from 'node:fs/promises';
import { resolve } from 'node:path';
import { chromium } from 'playwright-core';
import { chrome, serve } from './serve.mjs';

const args = process.argv.slice(2);
const take = (flag, hasValue) => {
  const at = args.indexOf(flag);
  if (at < 0) return undefined;
  return hasValue ? args.splice(at, 2)[1] : args.splice(at, 1) && true;
};
const out = resolve(take('--out', true) ?? 'shots');
const fold = Boolean(take('--fold'));
const list = args.length ? args : [''];

await mkdir(out, { recursive: true });
const site = await serve();
const browser = await chromium.launch({ executablePath: chrome });
for (const path of list) {
  const name = path.replace(/\/+$/, '').replace(/[^a-z0-9]+/gi, '-') || 'front';
  for (const [size, width, height] of [['desk', 1920, 990], ['wide', 1440, 900], ['phone', 390, 900]]) {
    for (const scheme of ['light', 'dark']) {
      const context = await browser.newContext({ viewport: { width, height }, colorScheme: scheme, reducedMotion: 'reduce' });
      const page = await context.newPage();
      await page.goto(site.url + path, { waitUntil: 'networkidle' });
      await page.evaluate(() => document.fonts.ready);
      const file = `${out}/${name}-${size}-${scheme}.png`;
      await page.screenshot({ path: file, fullPage: !fold });
      console.log(file);
      await context.close();
    }
  }
}
await browser.close();
site.close();
