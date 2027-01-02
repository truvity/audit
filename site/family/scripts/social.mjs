// The picture of a shared link (og:image, 1200 x 630): the sign and the name on the open side, the sentence on the full
// side. Made from project.mjs with the Chrome of the browser check and written to public/assets/social.png, which is
// committed. Run it again when the name, the sentence, the sign or a colour changes.
//
//   node family/scripts/social.mjs
import { mkdir, readFile } from 'node:fs/promises';
import { createRequire } from 'node:module';
import { dirname } from 'node:path';
import { fileURLToPath } from 'node:url';
import { chromium } from 'playwright-core';
import project from '../../project.mjs';
import { signs } from '../sign.mjs';
import { chrome } from './serve.mjs';

const require = createRequire(import.meta.url);
const font = async (file) => `data:font/woff2;base64,${(await readFile(require.resolve(file))).toString('base64')}`;
const display = await font('@fontsource-variable/bricolage-grotesque/files/bricolage-grotesque-latin-opsz-normal.woff2');
const mono = await font('@fontsource/ibm-plex-mono/files/ibm-plex-mono-latin-700-normal.woff2');
const out = fileURLToPath(new URL('../../public/assets/social.png', import.meta.url));

const text = (s) => s.replace(/[&<>]/g, (c) => ({ '&': '&amp;', '<': '&lt;', '>': '&gt;' })[c]);
const { side, onSide, accent } = project.colours.light;

const page = `<!doctype html><meta charset="utf-8"><style>
@font-face { font-family: d; src: url(${display}) format('woff2'); font-weight: 200 800; }
@font-face { font-family: m; src: url(${mono}) format('woff2'); font-weight: 700; }
* { margin: 0; box-sizing: border-box; }
body { width: 1200px; height: 630px; display: grid; grid-template-columns: 420px 780px; background: #ffffff; color: #17141a; }
.open { display: flex; flex-direction: column; justify-content: center; gap: 36px; padding-left: 72px; color: ${accent}; }
.open svg { width: 168px; height: 168px; }
.name { font: 700 ${project.name.length > 7 ? 52 : 68}px m; color: #17141a; }
.full { display: flex; align-items: center; padding: 0 72px 0 68px; background: ${side}; color: ${onSide}; }
.sentence { font: 750 76px/1.04 d; font-optical-sizing: auto; letter-spacing: -0.02em; text-wrap: balance; }
</style><body>
<div class="open"><svg viewBox="0 0 24 24">${signs[project.sign]}</svg><div class="name">${text(project.name)}</div></div>
<div class="full"><p class="sentence">${text(project.sentence)}</p></div>`;

const browser = await chromium.launch({ executablePath: chrome });
try {
  const tab = await browser.newPage({ viewport: { width: 1200, height: 630 } });
  // Everything the picture needs is in the page itself.
  await tab.route('**/*', (route) => (route.request().url().startsWith('data:') ? route.continue() : route.abort()));
  await tab.setContent(page);
  await tab.evaluate(() => document.fonts.ready);
  const over = await tab.evaluate(() => document.body.scrollHeight > 630 || document.body.scrollWidth > 1200);
  if (over) throw new Error('the name or the sentence does not fit 1200 x 630');
  await mkdir(dirname(out), { recursive: true });
  await tab.screenshot({ path: out });
  console.log(`social: ${out}`);
} finally {
  await browser.close();
}
