/**
 * LAUN-290 (decisions-T146): pure text edits for the Markdown toolbar and the slash menu.
 * Every function takes the textarea value and selection and returns the new value and selection.
 * Nothing here reads the DOM or the network, and nothing makes HTML: the text stays Markdown, so
 * the API, the MCP tools and the move bundle are unchanged.
 */

export interface EditState {
  value: string;
  start: number;
  end: number;
}

export type BlockKind = 'bullet' | 'ordered' | 'task' | 'quote' | 'h1' | 'h2' | 'h3';

const BLOCK_PREFIX: Record<BlockKind, string> = {
  bullet: '- ',
  ordered: '1. ',
  task: '- [ ] ',
  quote: '> ',
  h1: '# ',
  h2: '## ',
  h3: '### ',
};

/**
 * A line prefix that one of the block kinds writes (after the indent): task before bullet, so `- [ ] ` wins.
 * A number needs the usual marker rules: one to three digits, then `.` or `)`, then a space, so a year at the
 * start of a sentence (`2024. Great year`) is text.
 */
const ANY_PREFIX = /^(?:- \[[ xX]\] |[-*+] |\d{1,3}[.)] |> |#{1,6} )/;

function lineStart(value: string, pos: number): number {
  return pos <= 0 ? 0 : value.lastIndexOf('\n', pos - 1) + 1;
}

function lineEnd(value: string, pos: number): number {
  const i = value.indexOf('\n', pos);
  return i === -1 ? value.length : i;
}

/** The whole lines a selection touches; a selection that ends right after a line break stops before it. */
function lineRange(value: string, start: number, end: number): { from: number; to: number } {
  return {
    from: lineStart(value, start),
    to: lineEnd(value, end > start && value[end - 1] === '\n' ? end - 1 : end),
  };
}

/** True when `pos` sits inside an open ``` fence (an odd number of fence lines before it). */
export function inFence(value: string, pos: number): boolean {
  let open = false;
  let at = 0;
  // A caret past the end (stale state against a shorter value) must not loop: stop at the last line.
  while (at < pos && at <= value.length) {
    const end = lineEnd(value, at);
    if (/^\s{0,3}(```|~~~)/.test(value.slice(at, end))) open = !open;
    at = end + 1;
  }
  return open;
}

/**
 * Wrap the selection in `before`/`after`; the same call on an already wrapped selection removes them. The
 * markers must truly pair: `**a** and **b**` selected whole is NOT one bold span, so it gets wrapped again.
 */
export function wrapSelection(s: EditState, before: string, after: string, placeholder: string): EditState {
  const { value, start, end } = s;
  const sel = value.slice(start, end);
  const pairs = (inner: string) => !inner.includes(before) && !inner.includes(after);
  // Already wrapped inside the selection: unwrap it.
  if (sel.length >= before.length + after.length && sel.startsWith(before) && sel.endsWith(after)) {
    const inner = sel.slice(before.length, sel.length - after.length);
    if (pairs(inner)) {
      return { value: value.slice(0, start) + inner + value.slice(end), start, end: start + inner.length };
    }
  }
  // The markers sit just outside the selection: unwrap those.
  if (
    pairs(sel) &&
    start >= before.length &&
    value.slice(start - before.length, start) === before &&
    value.slice(end, end + after.length) === after
  ) {
    return {
      value: value.slice(0, start - before.length) + sel + value.slice(end + after.length),
      start: start - before.length,
      end: end - before.length,
    };
  }
  const text = sel || placeholder;
  const next = value.slice(0, start) + before + text + after + value.slice(end);
  return { value: next, start: start + before.length, end: start + before.length + text.length };
}

/**
 * Add the block prefix to every line of the selection, or remove it when every non-empty line has it. The
 * indent of a line stays in front of the prefix. A collapsed caret stays collapsed (it moves with the prefix);
 * a real selection stays a selection over the same text.
 */
export function toggleBlock(s: EditState, kind: BlockKind): EditState {
  const { value, start, end } = s;
  const { from, to } = lineRange(value, start, end);
  const lines = value.slice(from, to).split('\n');
  const prefix = BLOCK_PREFIX[kind];
  // The marker this kind writes, as a pattern: a checked box still counts as a task line.
  const own =
    kind === 'ordered'
      ? /^\d{1,3}[.)] /
      : kind === 'task'
        ? /^- \[[ xX]\] /
        : kind === 'bullet'
          ? /^[-*+] (?!\[[ xX]\] )/
          : new RegExp(`^${prefix.replace(/[-*+#>]/g, '\\$&')}`);
  const split = lines.map((l) => {
    const indent = /^\s*/.exec(l)![0];
    return { indent, rest: l.slice(indent.length) };
  });
  // A caret on a lone empty line still gets a prefix; blank lines inside a block are left alone.
  const skipBlank = lines.length > 1;
  const filled = split.filter((l) => l.rest.trim() !== '' || !skipBlank);
  const remove = filled.length > 0 && filled.every((l) => own.test(l.rest) && l.rest.trim() !== '');
  // One record per line: where its prefix sits, how long it was and how long it is now.
  const edits: { at: number; oldLen: number; newLen: number }[] = [];
  let n = 0;
  let offset = from;
  const out = split.map((l, i) => {
    const lineLen = (lines[i] ?? '').length;
    const at = offset + l.indent.length;
    offset += lineLen + 1;
    if (l.rest.trim() === '' && skipBlank) {
      edits.push({ at, oldLen: 0, newLen: 0 });
      return l.indent + l.rest;
    }
    const old = remove ? own.exec(l.rest)![0] : (ANY_PREFIX.exec(l.rest)?.[0] ?? '');
    const bare = l.rest.slice(old.length);
    let added = '';
    if (!remove) {
      n += 1;
      added = kind === 'ordered' ? `${n}. ` : prefix;
    }
    edits.push({ at, oldLen: old.length, newLen: added.length });
    return l.indent + added + bare;
  });
  const text = out.join('\n');
  const next = value.slice(0, from) + text + value.slice(to);
  const map = (p: number): number => {
    let shift = 0;
    for (const e of edits) {
      if (p >= e.at + e.oldLen) shift += e.newLen - e.oldLen;
      else if (p > e.at) return e.at + shift + e.newLen;
      else break;
    }
    return p + shift;
  };
  return { value: next, start: map(start), end: map(end) };
}

/** The fence line that opens the block holding `start`, and the one that closes it (null when not inside one). */
function enclosingFence(
  value: string,
  start: number,
  end: number,
): { openFrom: number; openTo: number; closeFrom: number; closeTo: number } | null {
  const isFence = (a: number, b: number) => /^\s{0,3}(```|~~~)/.test(value.slice(a, b));
  let open: { from: number; to: number } | null = null;
  let at = 0;
  while (at < start) {
    const e = lineEnd(value, at);
    if (isFence(at, e)) open = open ? null : { from: at, to: e };
    at = e + 1;
  }
  if (!open) return null;
  while (at <= value.length) {
    const e = lineEnd(value, at);
    if (isFence(at, e)) {
      return at >= end ? { openFrom: open.from, openTo: open.to, closeFrom: at, closeTo: e } : null;
    }
    if (e >= value.length) break;
    at = e + 1;
  }
  return null;
}

/**
 * A fenced code block around the selection, or the fence removed again. A selection that starts or ends in
 * the middle of a line fences the WHOLE lines, so the fence lines are the only text added and removing them
 * gives back the exact original. The returned selection is the body: toggling again with it (or with the
 * caret anywhere in the body, or with a selection that includes both fence lines) removes the fence.
 */
export function toggleCodeBlock(s: EditState): EditState {
  const { value, start, end } = s;
  const sel = value.slice(start, end);
  const m = /^```[^\n]*\n([\s\S]*?)\n?```$/.exec(sel);
  if (m) {
    const inner = m[1] ?? '';
    return { value: value.slice(0, start) + inner + value.slice(end), start, end: start + inner.length };
  }
  const fence = enclosingFence(value, start, end);
  if (fence) {
    const openLen = fence.openTo + 1 - fence.openFrom;
    const [cutFrom, cutTo] =
      fence.closeTo < value.length
        ? [fence.closeFrom, fence.closeTo + 1]
        : [fence.closeFrom - 1, fence.closeTo];
    const next = value.slice(0, fence.openFrom) + value.slice(fence.openTo + 1, cutFrom) + value.slice(cutTo);
    const max = cutFrom - openLen;
    return {
      value: next,
      start: Math.min(Math.max(start - openLen, fence.openFrom), max),
      end: Math.min(Math.max(end - openLen, fence.openFrom), max),
    };
  }
  const { from, to } = lineRange(value, start, end);
  const expand = value.slice(from, to).trim() !== '';
  const a = expand ? from : start;
  const b = expand ? to : end;
  const lead = a > 0 && value[a - 1] !== '\n' ? '\n' : '';
  const trail = b < value.length && value[b] !== '\n' ? '\n' : '';
  const body = value.slice(a, b);
  const block = `${lead}\`\`\`\n${body}\n\`\`\`${trail}`;
  const next = value.slice(0, a) + block + value.slice(b);
  const caret = a + lead.length + 4;
  return { value: next, start: caret, end: caret + body.length };
}

/**
 * `[text](url)`: the selection becomes the text and the url placeholder is selected. A selected URL becomes
 * the target instead, with the placeholder text selected.
 */
export function insertLink(s: EditState): EditState {
  const { value, start, end } = s;
  const sel = value.slice(start, end);
  if (/^https?:\/\/\S+$/i.test(sel)) {
    const next = `${value.slice(0, start)}[text](${sel})${value.slice(end)}`;
    return { value: next, start: start + 1, end: start + 1 + 'text'.length };
  }
  const text = sel || 'text';
  const url = 'https://';
  const next = `${value.slice(0, start)}[${text}](${url})${value.slice(end)}`;
  const urlStart = start + text.length + 3;
  return { value: next, start: urlStart, end: urlStart + url.length };
}

const TABLE = '| Column | Column |\n| --- | --- |\n| Cell | Cell |';

/** Where a block goes: on the (blank) line itself, or after the line the selection ends on. Never over text. */
function blockSpot(value: string, start: number, end: number): { pos: number; blank: boolean } {
  const { from, to } = lineRange(value, start, end);
  if (value.slice(from, to).trim() === '') return { pos: start, blank: true };
  return { pos: to, blank: false };
}

/** A two-column table template after the selected line; the first header cell is selected. The text stays. */
export function insertTable(s: EditState): EditState {
  const { value, start, end } = s;
  const { pos, blank } = blockSpot(value, start, end);
  const lead = blank ? '' : '\n';
  const next = value.slice(0, pos) + lead + TABLE + value.slice(pos);
  const at = pos + lead.length + 2;
  return { value: next, start: at, end: at + 'Column'.length };
}

/**
 * A divider after the selected line. A blank line goes before it when a text line sits right above, because
 * `text` then `---` is a heading in Markdown. The text stays.
 */
export function insertRule(s: EditState): EditState {
  const { value, start, end } = s;
  const { pos, blank } = blockSpot(value, start, end);
  const from = lineStart(value, pos);
  const prevText = from > 0 && value.slice(lineStart(value, from - 1), from - 1).trim() !== '';
  const lead = blank ? (prevText ? '\n' : '') : '\n\n';
  const block = `${lead}---\n`;
  const next = value.slice(0, pos) + block + value.slice(pos);
  return { value: next, start: pos + block.length, end: pos + block.length };
}

/**
 * Enter on a list line: the next line starts the same list (an ordered list counts on, a task starts
 * unchecked). Enter on an EMPTY item ends the list. Null when the caret is not in a list item, in a code
 * fence or the selection is not empty: the textarea then does its own Enter.
 */
export function continueList(s: EditState): EditState | null {
  const { value, start, end } = s;
  if (start !== end || inFence(value, start)) return null;
  const from = lineStart(value, start);
  const line = value.slice(from, start);
  const m = /^(\s*)(?:(- \[[ xX]\] )|([-*+] )|(\d{1,3})([.)]) )/.exec(line);
  if (!m) return null;
  const indent = m[1] ?? '';
  const marker = m[0].slice(indent.length);
  const rest = line.slice(m[0].length);
  const tail = value.slice(start, lineEnd(value, start));
  // Text right after the marker (the caret sits just behind it): a plain new line, the marker stays.
  if (rest.trim() === '' && tail.trim() !== '') return null;
  if (rest.trim() === '') {
    // An empty item: remove the marker and leave a blank line.
    const next = value.slice(0, from) + value.slice(start);
    return { value: next, start: from, end: from };
  }
  let nextMarker = marker;
  if (m[2]) nextMarker = '- [ ] ';
  else if (m[4]) nextMarker = `${Number(m[4]) + 1}${m[5]} `;
  const insert = `\n${indent}${nextMarker}`;
  const next = value.slice(0, start) + insert + value.slice(end);
  const caret = start + insert.length;
  return { value: next, start: caret, end: caret };
}

export interface SlashCommand {
  id: string;
  label: string;
  hint: string;
  words: string;
}

export const SLASH_COMMANDS: readonly SlashCommand[] = [
  { id: 'h1', label: 'Heading 1', hint: '#', words: 'heading title h1' },
  { id: 'h2', label: 'Heading 2', hint: '##', words: 'heading h2' },
  { id: 'h3', label: 'Heading 3', hint: '###', words: 'heading h3' },
  { id: 'bullet', label: 'Bulleted list', hint: '-', words: 'bullet list unordered' },
  { id: 'ordered', label: 'Numbered list', hint: '1.', words: 'numbered ordered list' },
  { id: 'task', label: 'Checklist', hint: '[ ]', words: 'task todo check checklist' },
  { id: 'quote', label: 'Quote', hint: '>', words: 'quote blockquote' },
  { id: 'code', label: 'Code block', hint: '```', words: 'code fence snippet' },
  { id: 'table', label: 'Table', hint: '|', words: 'table grid' },
  { id: 'rule', label: 'Divider', hint: '---', words: 'divider rule line hr' },
];

export interface SlashQuery {
  query: string;
  /** Start of the `/word` text on the current line, and the caret. */
  from: number;
  to: number;
}

/** The slash word at the caret: `/` as the first thing on a line, outside a code fence. */
export function slashQuery(value: string, caret: number): SlashQuery | null {
  if (inFence(value, caret)) return null;
  const from = lineStart(value, caret);
  const m = /^(\s{0,3})\/([a-z0-9]{0,20})$/i.exec(value.slice(from, caret));
  if (!m) return null;
  return { query: (m[2] ?? '').toLowerCase(), from: from + (m[1] ?? '').length, to: caret };
}

export function filterSlash(query: string): SlashCommand[] {
  const q = query.trim().toLowerCase();
  if (!q) return [...SLASH_COMMANDS];
  return SLASH_COMMANDS.filter((c) => c.id.startsWith(q) || c.words.split(' ').some((w) => w.startsWith(q)));
}

/** Remove the `/word` and run the command at that spot. */
export function applySlash(value: string, range: SlashQuery, id: string): EditState {
  const cleared: EditState = {
    value: value.slice(0, range.from) + value.slice(range.to),
    start: range.from,
    end: range.from,
  };
  switch (id) {
    case 'h1':
    case 'h2':
    case 'h3':
    case 'bullet':
    case 'ordered':
    case 'task':
    case 'quote':
      return withPrefixOnEmptyLine(cleared, id);
    case 'code':
      return toggleCodeBlock(cleared);
    case 'table':
      return insertTable(cleared);
    case 'rule':
      return insertRule(cleared);
    default:
      return cleared;
  }
}

function withPrefixOnEmptyLine(s: EditState, kind: BlockKind): EditState {
  const prefix = BLOCK_PREFIX[kind];
  const next = s.value.slice(0, s.start) + prefix + s.value.slice(s.start);
  return { value: next, start: s.start + prefix.length, end: s.start + prefix.length };
}
