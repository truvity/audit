// Wide tables and code blocks can be scrolled by keyboard (lib/scroll.mjs).
import assert from 'node:assert/strict';
import { test } from 'node:test';
import { scrollBoxes } from './lib/scroll.mjs';

const page = (body) => `<!doctype html><html><head></head><body><main>${body}</main></body></html>`;

test('a table stands in a named region that can have the focus, and stays a table', () => {
  const made = scrollBoxes(page('<table><tr><td>a</td></tr></table><h2>The <code>"x"</code> keys</h2><table></table><table></table>'));
  assert.match(made, /<div class="fam-scroll" tabindex="0" role="region" aria-label="Table"><table><tr><td>a<\/td><\/tr><\/table><\/div>/);
  assert.match(made, /aria-label="Table: The &quot;x&quot; keys"><table><\/table><\/div>/);
  assert.match(made, /aria-label="Table: The &quot;x&quot; keys \(2\)">/);
});

test('a code block is its own box', () => {
  const made = scrollBoxes(page('<h3>Run</h3><pre data-language="sh"><code>x</code></pre>'));
  assert.match(made, /<pre tabindex="0" role="region" aria-label="Code: Run" data-language="sh"><code>x<\/code><\/pre>/);
});

test('diagram sources, the site\'s own parts and a second run change nothing', () => {
  const same = page('<pre class="diagram-source not-content">x</pre><div class="not-content"><table></table></div><p>a &amp; b</p>');
  assert.equal(scrollBoxes(same), same);
  const once = scrollBoxes(page('<pre>x</pre>'));
  assert.equal(scrollBoxes(once), once);
});
