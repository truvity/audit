// The rules for the drawings of docs/images/ (lib/svg.mjs, prepare.mjs), with made-up files.
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { inlineSvg } from './lib/svg.mjs';

const svg = (inside, root = 'id="d"') => `<?xml version="1.0"?>\n<svg xmlns="http://www.w3.org/2000/svg" xmlns:xlink="http://www.w3.org/1999/xlink" ${root} viewBox="0 0 9 9">\n${inside}\n</svg>\n`;
const errors = (inside, root) => inlineSvg(svg(inside, root), 'x.svg', 'dg-wide').errors.join('\n');

test('the file goes in on one line, hidden from readers of the screen, without the colours for GitHub', () => {
  const made = inlineSvg(
    svg('<style data-standalone="">rect { fill: red }</style>\n\n<style>#d rect, #d:hover { fill: var(--dg-a) }\n@media print { #d text { fill: black } }</style>\n<rect id="d-a"/>'),
    'x.svg',
    'dg-wide',
  );
  assert.deepEqual(made.errors, []);
  assert.deepEqual(made.ids, ['d', 'd-a']);
  assert.doesNotMatch(made.svg, /standalone|fill: red|\n|\?xml/);
  assert.match(made.svg, /^<svg [^>]*viewBox="0 0 9 9"[^>]* class="dg-wide" aria-hidden="true">/);
});

test('a selector that does not begin with the id of the root fails', () => {
  assert.match(errors('<style>rect { fill: red }</style>'), /the selector 'rect' does not begin with #d/);
  assert.match(errors('<style>#d rect, text { fill: red }</style>'), /the selector 'text'/);
  assert.match(errors('<style>#dx { fill: red }</style>'), /the selector '#dx'/);
  assert.match(errors('<style>@media print { rect { fill: red } }</style>'), /the selector 'rect'/);
  assert.match(errors('<style>#d { fill: red }</style>', ''), /root has no id/);
});

test('script, foreignObject, event attributes and other hosts fail', () => {
  assert.match(errors('<script>1</script>'), /<script>/);
  assert.match(errors('<foreignObject></foreignObject>'), /<foreignObject>/);
  assert.match(errors('<rect onclick="1"/>'), /event attribute onclick/);
  assert.match(errors('<a href="https://e.example/"><rect/></a>'), /another host/);
  assert.match(errors('<image xlink:href="//e.example/a.png"/>'), /another host/);
  assert.match(errors('<rect fill="url(https://e.example/a.svg#a)"/>'), /another host/);
  assert.match(errors('<style>#d { fill: url(//e.example/a) }</style>'), /another host/);
  assert.match(errors('<style>@import "https://e.example/a.css";</style>'), /@import/);
  assert.equal(errors('<rect fill="url(#a)"/><use href="#a"/>'), '');
});

test('a file that is not well-formed XML fails: GitHub would show nothing', () => {
  assert.match(errors('<style data-standalone>#d { fill: red }</style>'), /not well-formed XML/);
  assert.match(errors('<rect>'), /not well-formed XML/);
  assert.match(errors('<text>a & b</text>'), /not well-formed XML/);
});

test('a file that is not one drawing fails', () => {
  assert.match(inlineSvg('<div></div>', 'x.svg', 'dg-wide').errors[0], /not one <svg>/);
});
