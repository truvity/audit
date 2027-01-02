// A drawing of docs/images/ is put into the page itself, so that the theme's colours reach it (the properties --dg-*). On GitHub
// the same file is shown as a picture, with the colours of its own <style data-standalone="">, which is removed here. Nothing
// here knows a project.
import { parseFragment, serialize } from 'parse5';
import { SaxesParser } from 'saxes';

const ELSEWHERE = /^\s*(https?:)?\/\//i;
const attribute = (text) => text.replaceAll('&', '&amp;').replaceAll('"', '&quot;').replaceAll('<', '&lt;');

// What is wrong with the file as XML, or null.
function notWellFormed(source) {
  const parser = new SaxesParser({ xmlns: true });
  let wrong = null;
  parser.on('error', (err) => {
    wrong ??= err.message;
  });
  parser.write(source).close();
  return wrong;
}

// The selectors of a rule: a comma inside brackets is no separator.
function selectors(list) {
  const found = [''];
  let depth = 0;
  for (const c of list) {
    if (c === '(' || c === '[') depth++;
    if (c === ')' || c === ']') depth--;
    if (c === ',' && depth === 0) found.push('');
    else found[found.length - 1] += c;
  }
  return found.map((s) => s.trim());
}

// Every selector of a stylesheet that does not begin with "#id", also inside @media and @supports.
function strays(css, id) {
  const bad = [];
  let rest = css.replace(/\/\*[\s\S]*?\*\//g, '');
  while (rest.trim()) {
    const open = rest.indexOf('{');
    if (open < 0) return [...bad, rest.trim()];
    let depth = 1;
    let end = open + 1;
    while (end < rest.length && depth) {
      if (rest[end] === '{') depth++;
      else if (rest[end] === '}') depth--;
      end++;
    }
    const head = rest.slice(0, open).trim();
    if (/^@(media|supports)\b/.test(head)) bad.push(...strays(rest.slice(open + 1, end - 1), id));
    else if (!/^@keyframes\b/.test(head)) {
      bad.push(...selectors(head).filter((s) => !(s === `#${id}` || (s.startsWith(`#${id}`) && !/[\w-]/.test(s[id.length + 1] ?? '')))));
    }
    rest = rest.slice(end);
  }
  return bad;
}

// The file as it goes into a page: {svg, ids, errors}. The svg is on one line and has the class and aria-hidden.
export function inlineSvg(source, name, className) {
  const errors = [];
  const ids = [];
  const fail = (what) => errors.push(`${name}: ${what}`);
  // A file that is not well-formed XML shows nothing as a picture on GitHub, although a browser would take it inside a page.
  const broken = notWellFormed(source);
  if (broken) {
    fail(`is not well-formed XML: ${broken}`);
    return { svg: '', ids, errors };
  }
  const fragment = parseFragment(source.replace(/<\?xml[\s\S]*?\?>|<!DOCTYPE[^>]*>/gi, ''));
  const roots = fragment.childNodes.filter((n) => n.tagName);
  if (roots.length !== 1 || roots[0].tagName !== 'svg') {
    fail('is not one <svg> element');
    return { svg: '', ids, errors };
  }
  const root = roots[0];
  const rootId = root.attrs.find((a) => a.name === 'id')?.value;

  const urls = (text) => {
    if (/@import/i.test(text)) fail('has @import');
    for (const m of text.matchAll(/url\(\s*["']?([^"')]*)/gi)) {
      if (ELSEWHERE.test(m[1])) fail(`loads from another host: ${m[1]}`);
    }
  };

  function visit(node) {
    node.childNodes = (node.childNodes ?? []).filter(
      (child) => child.nodeName !== '#comment' && !(child.tagName === 'style' && child.attrs.some((a) => a.name === 'data-standalone')),
    );
    if (node.tagName) {
      const tag = node.tagName.toLowerCase();
      if (tag === 'script' || tag === 'foreignobject') fail(`has a <${node.tagName}>`);
      for (const { name: key, value, prefix } of node.attrs) {
        const full = prefix ? `${prefix}:${key}` : key;
        if (/^on/i.test(key)) fail(`has the event attribute ${full}`);
        if (key === 'href' && (ELSEWHERE.test(value) || /^\s*javascript:/i.test(value))) fail(`${full} leads to another host: ${value}`);
        if (key === 'id') ids.push(value);
        urls(value);
      }
      if (tag === 'style') {
        const css = node.childNodes.map((c) => c.value ?? '').join('');
        urls(css);
        if (!rootId) fail('has a <style> and its root has no id');
        else for (const selector of strays(css, rootId)) fail(`the selector '${selector}' does not begin with #${rootId}`);
      }
    }
    node.childNodes.forEach(visit);
  }
  visit(root);

  const given = root.attrs.find((a) => a.name === 'class')?.value;
  root.attrs = root.attrs.filter((a) => !['class', 'aria-hidden', 'role'].includes(a.name));
  root.attrs.push({ name: 'class', value: given ? `${given} ${className}` : className }, { name: 'aria-hidden', value: 'true' });
  // On one line, so that no reader of Markdown ends the raw block inside it.
  const svg = serialize(fragment).trim().replace(/\s*\n\s*/g, ' ');
  return { svg, ids, errors };
}

// The wrapper of a drawing and, when there is one, of its upright form for a narrow screen.
export function drawing(alt, wide, upright) {
  const both = upright ? ' dg-both' : '';
  return `<div class="dg${both} not-content" role="img" aria-label="${attribute(alt)}">${wide}${upright ?? ''}</div>`;
}
