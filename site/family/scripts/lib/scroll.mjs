// A table or a code block that is wider than the page scrolls in a box of its own. Without a script, a keyboard reaches such a
// box only when it can have the focus: it gets tabindex, role="region" and a name, from the heading above it. A table is put
// into a box, so that it stays a table for a screen reader; the code block is its own box. The page is not written anew: only
// these places change. Nothing here knows a project.
import { parse } from 'parse5';

const attribute = (text) => text.replaceAll('&', '&amp;').replaceAll('"', '&quot;').replaceAll('<', '&lt;');
const attr = (node, name) => node.attrs?.find((a) => a.name === name)?.value;
const hasClass = (node, name) => (attr(node, 'class') ?? '').split(/\s+/).includes(name);
const words = (node) => (node.nodeName === '#text' ? node.value : (node.childNodes ?? []).map(words).join(''));

export function scrollBoxes(html) {
  const edits = []; // [offset, text]
  const used = new Map();
  let heading = '';

  function name(kind) {
    const wanted = heading ? `${kind}: ${heading}` : kind;
    const count = (used.get(wanted) ?? 0) + 1;
    used.set(wanted, count);
    return count === 1 ? wanted : `${wanted} (${count})`;
  }
  const box = (kind) => ` tabindex="0" role="region" aria-label="${attribute(name(kind))}"`;

  function visit(node, inMain) {
    const tag = node.tagName;
    const at = node.sourceCodeLocation;
    if (/^h[1-6]$/.test(tag ?? '')) heading = words(node).replace(/\s+/g, ' ').trim();
    if (tag === 'table' && inMain && at?.endTag) {
      edits.push([at.startOffset, `<div class="fam-scroll"${box('Table')}>`], [at.endOffset, '</div>']);
      return;
    }
    // A diagram's source is replaced by its drawing, which has a box of its own.
    if (tag === 'pre' && at?.startTag && attr(node, 'tabindex') === undefined && !hasClass(node, 'diagram-source')) {
      edits.push([at.startTag.startOffset + '<pre'.length, box('Code')]);
    }
    // Inside .not-content stand the site's own parts, which see to themselves.
    const inside = (inMain || tag === 'main') && !(node.attrs && hasClass(node, 'not-content'));
    for (const child of node.childNodes ?? []) visit(child, inside);
  }
  visit(parse(html, { sourceCodeLocationInfo: true }), false);

  let out = '';
  let from = 0;
  for (const [offset, text] of edits.sort((a, b) => a[0] - b[0])) {
    out += html.slice(from, offset) + text;
    from = offset;
  }
  return out + html.slice(from);
}
