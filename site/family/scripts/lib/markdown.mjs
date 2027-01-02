// Small readers of GitHub Markdown, shared by prepare.mjs and its tests. Nothing here knows a project.

const FENCE = /^\s*(```+|~~~+)(.*)$/;

// Splits Markdown into parts: {fence: false, text} and {fence: true, info, text, body}. Joined with "\n", the texts are the input.
export function split(markdown) {
  const parts = [];
  let lines = [];
  let open = null;
  const flush = () => {
    if (lines.length) parts.push({ fence: false, text: lines.join('\n') });
    lines = [];
  };
  for (const line of markdown.split('\n')) {
    const mark = FENCE.exec(line);
    if (open) {
      open.lines.push(line);
      if (mark && mark[1].startsWith(open.mark) && !mark[2].trim()) {
        parts.push(fencePart(open, true));
        open = null;
      }
    } else if (mark) {
      flush();
      open = { mark: mark[1], info: mark[2].trim(), lines: [line] };
    } else {
      lines.push(line);
    }
  }
  if (open) parts.push(fencePart(open, false));
  flush();
  return parts;
}

function fencePart({ info, lines }, closed) {
  return { fence: true, info, text: lines.join('\n'), body: lines.slice(1, closed ? -1 : undefined).join('\n') };
}

// Applies fn to everything outside fences.
export function outsideFences(markdown, fn) {
  return split(markdown)
    .map((part) => (part.fence ? part.text : fn(part.text)))
    .join('\n');
}

// A code span (group 1) does not go over an empty line.
const SPAN = String.raw`(\x60+)(?!\x60)(?:(?!\n[ \t]*\n)[\s\S])*?(?<!\x60)\1(?!\x60)`;

// HTML comments do not show. One that stands alone on its lines leaves an empty line, so that what is around it stays apart.
export function stripComments(markdown) {
  const alone = /^[ \t]*<!--(?:(?!-->)[\s\S])*-->[ \t]*$/gm;
  const either = new RegExp(`${SPAN}|<!--[\\s\\S]*?-->`, 'g');
  return outsideFences(markdown, (text) => text.replace(alone, '').replace(either, (m, tick) => (tick ? m : '')));
}

// Replaces the target of every inline link and of every reference definition outside code. fix(target, anchor) gives the new
// target with its anchor, or undefined to leave the link as it is.
export function rewriteLinks(markdown, fix) {
  const inline = new RegExp(`${SPAN}|\\]\\(([^)\\s#]+)(#[^)\\s]*)?((?:\\s+"[^"]*")?)\\)`, 'g');
  const definition = /^( {0,3}\[[^\]^]+\]:[ \t]+)([^\s#]+)(#\S*)?/gm;
  return outsideFences(markdown, (text) =>
    text
      .replace(inline, (m, tick, target, anchor, title) => {
        if (tick) return m;
        const to = fix(target, anchor ?? '');
        return to === undefined ? m : `](${to}${title})`;
      })
      .replace(definition, (m, start, target, anchor) => {
        const to = fix(target, anchor ?? '');
        return to === undefined ? m : start + to;
      }),
  );
}

// The words of a piece of Markdown, without its marks.
export function plain(text) {
  return text
    .replace(/<!--[\s\S]*?-->/g, '')
    .replace(/!?\[([^\]]*)\]\([^)]*\)/g, '$1')
    .replace(/[`*]/g, '')
    .split(/\s+/)
    .filter(Boolean)
    .join(' ');
}

// Takes the first "# " heading out of the page: {title, body}. The title is null if the page has none.
export function takeTitle(markdown) {
  let title = null;
  const body = outsideFences(markdown, (text) => {
    if (title !== null) return text;
    return text.replace(/^# +(.+?)[ \t]*$\n?/m, (m, words) => {
      title = plain(words);
      return '';
    });
  });
  return { title, body };
}

// The first sentences of the page: its first block of prose, cut to 160 characters. Empty if the page has none.
export function firstSentences(markdown) {
  const prose = split(markdown)
    .filter((part) => !part.fence)
    .map((part) => part.text)
    .join('\n\n');
  for (const block of prose.split(/\n[ \t]*\n/)) {
    if (!/^\s*[A-Za-z`*[]/.test(block)) continue;
    const text = plain(block);
    if (!text) continue;
    if (text.length <= 160) return text;
    const cut = text.slice(0, 157);
    return `${cut.slice(0, cut.lastIndexOf(' '))}...`;
  }
  return '';
}

const ESCAPES = { '&': '&amp;', '<': '&lt;', '>': '&gt;' };

// A ```mermaid fence becomes a raw block that the diagram script draws (diagrams.client.js); until then it shows its source.
export function diagrams(markdown) {
  return split(markdown)
    .map((part) => {
      if (!part.fence || part.info !== 'mermaid') return part.text;
      // A line that is empty would end the raw block in some readers of Markdown, so it is written as an entity.
      const source = part.body.replace(/[&<>]/g, (c) => ESCAPES[c]).replace(/^$/gm, '&#32;');
      // The source scrolls sideways when it is long, so the keyboard must be able to reach it.
      return `<pre class="diagram-source not-content" tabindex="0">${source}</pre>`;
    })
    .join('\n');
}
