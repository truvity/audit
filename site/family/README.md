# The shared part of the sites

This folder is the same in every site of the family. A change is made in the repository that holds the model (session) and then
copied; nothing here is the text of one project.

| Here | What |
|---|---|
| `family.mjs` | The projects: name, sentence, sign, colours, address. The only place a project's colour stands. |
| `config.mjs` | The whole Astro configuration, made from `project.mjs`. |
| `styles/tokens.css` | The neutral colours (light and dark, each written once), type, spacing. |
| `styles/docs.css`, `styles/front.css` | The documentation pages and the front page. |
| `components/` | Header, sign, state mark, and the parts of the front page. |
| `check/` | A front and an inner page with made-up words, for `check-family.mjs`. |
| `scripts/` | Docs to pages, the checks, pictures. |

## Take it over

1. Copy `site/family/` into your repository, and `site/go.mod`, `site/.gitignore`, `site/package.json`, `site/package-lock.json`,
   `site/astro.config.mjs` and `site/src/content.config.ts`. Add `nodejs@24.11.1` to `devbox.json`.
2. Write `site/project.mjs` (below). Start from your entry in `family.mjs`:
   `export default { ...family.audit, repository: '…', site: '…', base: '/audit', docs: { … } }`.
3. Write your front page, `site/src/pages/index.astro`. Start from `family/check/front.astro`, which uses every part (its
   import paths, `../../family/`, are the same from `src/pages/`). Your drawing is your own component inside `Split`.
4. Keep `docs/` plain GitHub Markdown, with a menu in `docs/.nav.yaml`: every page has a line there or stands in `docs.leftOut`.
   `CHANGELOG.md` becomes a page too, and the build fails without its line: `- Changelog: changelog.md` (no such file stands in
   `docs/`).
5. If you replace an old site, build it once, keep its addresses with
   `node family/scripts/list-addresses.mjs <old built site> > addresses.json`, and name the file in `project.mjs`.
6. `cd site && npm ci --ignore-scripts`, then `node family/scripts/social.mjs` once: it writes `public/assets/social.png`, the
   picture of a shared link, from your name, sentence, sign and colour. Commit it, and run it again when one of them changes.
7. `npm test && npm run build`, then `node family/scripts/check-browser.mjs`.

## project.mjs

| Key | What |
|---|---|
| `name`, `sentence`, `sign`, `colours` | Your entry of `family.mjs`, spread into the file. The sentence is the front page's heading and the site's description. |
| `repository`, `branch` | The repository on GitHub; links to files with no page lead there. `branch` defaults to `master`. |
| `site`, `base` | Where the site is: `https://example.github.io`, `/name`. |
| `docs.source`, `docs.changelog`, `docs.menu` | Paths from `site/`: `../docs`, `../CHANGELOG.md`, `../docs/.nav.yaml`. A changelog that the repository does not keep (one that is made before the build) has no edit link; a link to `CHANGELOG.md` still goes to the changelog page. |
| `docs.changelogPage` | The name of the changelog's page and of its menu line. Defaults to `changelog.md`. |
| `docs.front` | The page of `docs/` that the front page replaces (`README.md`). |
| `docs.leftOut` | Folders (`decisions/`) and files (`spike-*.md`) that are no pages. A link or a menu line to one goes to GitHub. |
| `docs.descriptions` | Page path to the words a search engine shows. A page that is not here gets its first sentences; one with none fails. |
| `docs.release` | The pattern of a release's heading, if yours differs from `## v1.2.3` or `## v1.2.3 - 2027-01-02`. |
| `docs.drawings` | The folder of `docs/` whose SVG files go into the page itself. Defaults to `images`. |
| `forwards` | Old address to new address. The old one keeps working, with its `#fragment`. |
| `addresses` | The list of the old site's addresses, from `site/`. Not named: nothing is checked. |
| `addressExceptions` | `"page#old-id": "page#new-id"`, each one by name. |
| `neighbour` | Below. |

## The front page

`FrontPage` is the frame (the header, search, theme switch and menu of every page). Inside it, in this order:
`FrontHero` (sentence, what it does, state, and in its slot `drawing` the main drawing; the version comes from the changelog,
`note` is the sentence after it), where `Split` (two headings and the drawing) or a drawing of your own stands in that slot,
`Proofs` (three claims with what tests each, after the word "Tested:"; `label` changes it), `Fit` (yes, when; no, when), `Example` (what goes in and comes out, then
install), `Where` (the family, one line each) and `FrontFooter`. `ids` and `id` props keep the anchors of an old start page.

The state words are `released`, `in test` and `planned`, each with a line of its own form, so that colour is not needed.

A drawing in `Split` is 1152 wide, with the project's colour as its field from x=392 to x=900, and has an upright form 342 wide
for a phone. The classes of `front.css` (`f-side`, `o-on`, `t-ink` and so on) colour it in both schemes. The browser check
fails on text in it that crosses a box, is under 12 px or under 4.5:1.

## Drawings in pages

`![what it shows](images/name.svg)`, alone on its line, puts the file into the page, and `name-upright.svg`, when it exists, takes
its place on a narrow screen. The words in `[]` are required: they are what a reader who does not see the drawing gets.

- The colours for GitHub stand in `<style data-standalone="">`, which the build removes. Write the attribute with `=""`: a bare
  `data-standalone` is not well-formed XML, and the file then shows nothing as a picture on GitHub.
- The build fails on a file that is not well-formed XML, on a selector in another `<style>` that does not begin with the id of the
  root, on `script`, `foreignObject`, an event attribute or an address on another host, and on an id that a page has twice.
- The colours in the page are the properties `--dg-*` of `styles/tokens.css`. `neighbour: 'audit'` in `project.mjs` names the
  project whose colour fills a neighbour's part (quota's without it).

## Diagrams in pages

A ```` ```mermaid ```` block is drawn when the site is built (`scripts/lib/diagrams.mjs`, in Chrome), in a wide and a narrow form
(a sequence diagram also in one with wide columns, shown where its box has the room), in the page's colours; the reader gets no script of Mermaid. The source stays in "The diagram as text". A colour that does not
follow the page (one written in the diagram, say) stops the build.

## Changes

For a site that takes this folder over again:

- `FrontHero` has a slot `drawing`: move your `Split` (with `slot="drawing"`), or your own drawing, inside `FrontHero`. Outside
  it the page still builds, without the two columns of a very wide screen.
- `FrontHero` has a prop `note`: the sentence after the version; its default is the sentence that stood there before.
- `Proofs`: the word before each `proof` is "Tested:" (before: "Proof:"), and the prop `label` changes it.
- `Example`: the prop `more` is now `links`, a list of `{ label, href }`.
- `FrontPage` loads the script of the drawings itself: remove your own `<script>` that imports `drawings.client.js`.
- `npm run build` needs Chrome now (`CHROME_PATH`, else `/usr/bin/google-chrome`), to draw the diagrams.
- Gone: `scripts/diagrams.client.js` and `elk-absent.mjs`. New: `scripts/lib/diagrams.mjs` and `styles/wide.css` (the layouts
  from 1600 px on). `mermaid` stays in `package.json`.
- `family.mjs` has the addresses of audit and quota.

## The build and the checks

`npm ci --ignore-scripts`, then `npm run build` (it needs Chrome): `prepare.mjs` (docs to pages, menu, newest release), `astro build`, `postbuild.mjs`
(diagrams, forward pages, `sitemap.xml`), `check-dist.mjs` (links, fragments, other hosts, titles, descriptions, social tags, sitemap) and
`check-addresses.mjs` (nothing of `addresses.json` is gone). `npm test` runs the tests of these scripts
(by hand: `node --test 'family/scripts/*.test.mjs'`).

- `node family/scripts/check-browser.mjs`: every built page at 390 and 1440 px (some at 1920), light and dark, in Chrome (`CHROME_PATH`, else
  `/usr/bin/google-chrome`). It says what it checks at its top.
- `node family/scripts/check-family.mjs`: the sister projects' name, colours and sign build from this folder alone and pass the
  same browser check.
- `node family/scripts/social.mjs`: the picture of a shared link. `check-dist.mjs` fails when it is missing.
- `node family/scripts/shots.mjs [--out DIR] [PATH ...]`: pictures, wide and phone, light and dark.

The packages that this folder needs are those of `package.json`. Its `overrides` give svgo `css-select` 7.0.0 and `css-what`
8.1.0, because svgo's own pins bring known faults (css-what: GHSA-2xp8-p559-r942, GHSA-4x64-245j-54h4, GHSA-9j36-46c5-8qff;
domutils under css-select: GHSA-42h4-gpjh-8xhf, GHSA-5pwf-qwq7-cwxj, GHSA-67qx-9g9r-35qr, GHSA-f3vc-4w2g-4762,
GHSA-pvqx-4ghw-x6gp, GHSA-qx47-vpjg-465w; osv-scanner, January 2027). Drop them when `osv-scanner` is clean without them.

The build writes `assets/third-party.txt`, the licences of what the site sends to a browser (`licences.mjs`), and the footer
links it. A package with no licence file stops the build.
