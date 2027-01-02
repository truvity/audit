// Proof that family/ is shared: for each sister project a site is made in a temporary folder inside site/ (so that it finds
// the same node_modules) from family/ alone (its name,
// colours and sign from family.mjs, the pages of family/check/), built, and put through the same browser check. Nothing of
// the site that runs this gets in, and nothing of it is published.
//
//   node family/scripts/check-family.mjs [PROJECT ...]      default: every other project of the family
//   KEEP=1 keeps the folders and says where they are.
import { execFileSync, spawnSync } from 'node:child_process';
import { cp, mkdir, mkdtemp, readFile, rm, writeFile } from 'node:fs/promises';
import { join } from 'node:path';
import { fileURLToPath } from 'node:url';
import project from '../../project.mjs';
import { family } from '../family.mjs';

const here = fileURLToPath(new URL('../../', import.meta.url));
const names = process.argv.length > 2 ? process.argv.slice(2) : Object.keys(family).filter((n) => family[n].colours && n !== project.name);
let failed = 0;
if (!names.length) {
  console.log('check-family: no sister project to build: nothing was checked');
  failed++;
}

for (const name of names) {
  await mkdir(join(here, '.family-check'), { recursive: true });
  const root = await mkdtemp(join(here, '.family-check', `${name}-`));
  const site = join(root, 'site');
  const dist = join(root, 'dist/site');
  await mkdir(join(site, 'src/pages'), { recursive: true });
  await mkdir(join(site, 'src/generated'), { recursive: true });
  await cp(join(here, 'family'), join(site, 'family'), { recursive: true });
  await cp(join(here, 'astro.config.mjs'), join(site, 'astro.config.mjs'));
  await cp(join(here, 'src/content.config.ts'), join(site, 'src/content.config.ts'));
  await cp(join(here, 'family/check/front.astro'), join(site, 'src/pages/index.astro'));
  await cp(join(here, 'family/check/inner.astro'), join(site, 'src/pages/inner.astro'));
  // Astro reads the dependencies here to know which packages it must bundle itself.
  await cp(join(here, 'package.json'), join(site, 'package.json'));
  await writeFile(join(site, 'project.mjs'), `import { family } from './family/family.mjs';
export default { ...family.${name}, repository: 'https://github.com/truvity/${name}', site: 'https://truvity.github.io', base: '/${name}' };
`);
  await writeFile(join(site, 'src/generated/site.json'), '{"version":"1.2.3","date":null,"pages":[]}\n');
  await writeFile(join(site, 'src/generated/sidebar.json'), '[{"label":"Start","link":"/"},{"label":"An inner page","link":"/inner/"}]\n');

  try {
    execFileSync(process.execPath, [join(here, 'node_modules/astro/bin/astro.mjs'), 'build'], {
      cwd: site, env: { ...process.env, ASTRO_TELEMETRY_DISABLED: '1' }, stdio: 'pipe',
    });
    // Outside the family strip the front page says its own name only.
    const front = (await readFile(join(dist, 'index.html'), 'utf8'))
      .replace(/<ul class="fam-family">[\s\S]*?<\/ul>/, '')
      .replace(/<style[\s\S]*?<\/style>|<script[\s\S]*?<\/script>|<[^>]*>/g, ' ');
    const others = Object.keys(family).filter((n) => n !== name && n !== 'atoom' && new RegExp(`\\b${n}\\b`).test(front));
    if (others.length) throw new Error(`the front page names ${others.join(', ')} outside the family strip`);
    if (!front.includes(family[name].sentence) || !front.includes('Version 1.2.3')) throw new Error('the front page lacks its sentence or its version');
    const check = spawnSync(process.execPath, [join(site, 'family/scripts/check-browser.mjs')], {
      env: { ...process.env, SITE_DIST: dist }, encoding: 'utf8',
    });
    console.log(`${name}: ${check.stdout.trim()}`);
    if (check.status !== 0) {
      console.log(check.stderr.trim());
      failed++;
    }
  } catch (error) {
    console.log(`${name}: ${error.stderr?.toString() || error.stdout?.toString() || error.message}`);
    failed++;
  }
  if (process.env.KEEP) console.log(`${name}: kept in ${root}`);
  else await rm(root, { recursive: true, force: true });
}
// The folder is removed when it is empty, so that `node --test` never finds a copy of the tests in it.
if (!process.env.KEEP) await rm(join(here, '.family-check'), { recursive: true, force: true });
process.exitCode = failed ? 1 : 0;
