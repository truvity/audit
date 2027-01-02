// The whole Astro configuration of a site of the family, made from its project.mjs.
import { existsSync, readFileSync } from 'node:fs';
import { writeFile } from 'node:fs/promises';
import { fileURLToPath } from 'node:url';
import { passthroughImageService } from 'astro/config';
import starlight from '@astrojs/starlight';
import { family } from './family.mjs';
import { licences } from './licences.mjs';
import { signSvg } from './sign.mjs';

// src/generated/ is written by scripts/prepare.mjs before the build.
const generated = (root, name, without) => {
  const file = new URL(`./src/generated/${name}`, root);
  return existsSync(file) ? JSON.parse(readFileSync(file, 'utf8')) : without;
};

const kebab = (name) => name.replace(/[A-Z]/g, (c) => '-' + c.toLowerCase());

// Every colour of the project and of its sisters, each written once for both schemes.
function colourSheet(project) {
  const lines = [];
  const pair = (token, colours, key) =>
    lines.push(`  ${token}: light-dark(${colours.light[key]}, ${colours.dark[key]});`);
  for (const key of Object.keys(project.colours.light)) {
    pair(key === 'tint' || key === 'accent' ? `--ui-color-${key}` : `--ui-color-${kebab(key)}`, project.colours, key);
  }
  for (const [id, sister] of Object.entries(family)) {
    const colours = id === project.name ? project.colours : sister.colours;
    if (colours) pair(`--fam-${id}`, colours, id === 'quota' ? 'side' : 'accent');
  }
  // The fill of a neighbouring project in a drawing (tokens.css, --dg-neighbour): quota's, unless project.mjs names another.
  const neighbour = family[project.neighbour ?? 'quota'].colours;
  pair('--fam-neighbour', neighbour, 'side');
  pair('--fam-neighbour-text', neighbour, 'onSide');
  return `:root {\n${lines.join('\n')}\n}\n`;
}

// virtual:family/colours.css and virtual:family/site (project, version, date).
function familyModules(project, site) {
  const modules = {
    'virtual:family/colours.css': () => colourSheet(project),
    'virtual:family/site': () => `export default ${JSON.stringify(site)};`,
  };
  return {
    name: 'family-modules',
    resolveId: (id) => (id in modules ? '\0' + id : undefined),
    load: (id) => (id.startsWith('\0') && id.slice(1) in modules ? modules[id.slice(1)]() : undefined),
  };
}

// The tab's picture is the project's sign. The picture of a shared link is public/assets/social.png (scripts/social.mjs).
const pictures = (project) => ({
  name: 'family-pictures',
  hooks: {
    'astro:build:done': async ({ dir }) => {
      const { light, dark } = project.colours;
      await writeFile(fileURLToPath(new URL('favicon.svg', dir)), signSvg(project.sign, light.accent, dark.accent));
    },
  },
});

// What Starlight does not say about a shared link.
const socialHead = (project) => {
  const picture = `${project.site}${project.base}/assets/social.png`;
  const meta = (key, name, content) => ({ tag: 'meta', attrs: { [key]: name, content } });
  return [
    meta('property', 'og:image', picture),
    meta('property', 'og:image:width', '1200'),
    meta('property', 'og:image:height', '630'),
    meta('name', 'twitter:image', picture),
  ];
};

export function familyConfig(project, root) {
  const site = generated(root, 'site.json', { version: null, date: null, pages: [] });
  const sidebar = generated(root, 'sidebar.json', [{ label: 'Start', link: '/' }]);
  return {
    site: project.site,
    base: project.base,
    outDir: '../dist/site', // at the root of the repository
    trailingSlash: 'always',
    image: { service: passthroughImageService() },
    devToolbar: { enabled: false },
    integrations: [
      starlight({
        title: project.name,
        description: project.sentence,
        sidebar,
        head: socialHead(project),
        routeMiddleware: './family/route.mjs',
        social: [{ icon: 'github', label: 'Source on GitHub', href: project.repository }],
        components: {
          Footer: './family/components/Footer.astro',
          Header: './family/components/Header.astro',
          Hero: './family/components/Hero.astro',
          MarkdownContent: './family/components/MarkdownContent.astro',
          MobileMenuToggle: './family/components/MobileMenuToggle.astro',
          PageTitle: './family/components/PageTitle.astro',
          SiteTitle: './family/components/SiteTitle.astro',
        },
        customCss: [
          '@fontsource-variable/bricolage-grotesque/opsz.css',
          '@fontsource/ibm-plex-mono/latin-400.css',
          '@fontsource/ibm-plex-mono/latin-700.css',
          './family/styles/tokens.css',
          'virtual:family/colours.css',
          './family/styles/docs.css',
          './family/styles/front.css',
        ],
      }),
      pictures(project),
      licences(root),
    ],
    vite: {
      plugins: [familyModules(project, { ...site, project })],
      resolve: { alias: { 'elkjs/lib/elk.bundled.js': fileURLToPath(new URL('./family/elk-absent.mjs', root)) } },
    },
  };
}
