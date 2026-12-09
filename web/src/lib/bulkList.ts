// LAUN-267 (decisions-T72): turn pasted text into the items of POST /issues/bulk-create.

/** The server's cap (MaxBulkCreateIssues). */
export const BULK_MAX = 50;
export const TITLE_MAX = 500;

export interface BulkLine {
  title: string;
  /** Index of the earlier item this one is a sub-issue of. */
  parentIndex?: number;
  /** The 1-based line of the pasted text this item came from. */
  line: number;
}

export interface BulkParse {
  items: BulkLine[];
  /** Checked checklist lines (`- [x]`): done work, left out. */
  checked: number;
  /** Heading lines and code-fence blocks, left out. */
  ignored: number;
  /** Items that have a parent. */
  nested: number;
}

// A list marker: "- ", "* ", "+ ", "1. ", "1) ", with an optional checkbox "[ ]" / "[x]" (a marker alone too).
const MARKER = /^(?:[-*+]|\d+[.)])(?:\s+(?:\[([ xX])\](?:\s+|$))?|$)/;
const FENCE = /^(?:`{3,}|~{3,})/;
const HEADING = /^#{1,6}(?:\s|$)/;

function indentOf(raw: string): number {
  let n = 0;
  for (const ch of raw) {
    if (ch === ' ' || ch === ' ') n += 1;
    else if (ch === '\t') n += 4;
    else break;
  }
  return n;
}

/**
 * One issue per non-blank line. A leading list marker or checkbox is dropped. A line indented deeper than the
 * line above it is a sub-issue of the nearest line with less indent. Checked checklist lines, headings and code
 * fences (with what is inside them) are left out and counted.
 */
export function parseBulk(text: string): BulkParse {
  const out: BulkParse = { items: [], checked: 0, ignored: 0, nested: 0 };
  const stack: { indent: number; index: number }[] = [];
  let fence = false;
  text.split(/\r?\n/).forEach((raw, n) => {
    const trimmed = raw.trim();
    if (!trimmed) return;
    if (FENCE.test(trimmed)) {
      fence = !fence;
      out.ignored++;
      return;
    }
    if (fence || HEADING.test(trimmed)) {
      out.ignored++;
      return;
    }
    const m = MARKER.exec(trimmed);
    if (m?.[1] && m[1] !== ' ') {
      out.checked++;
      return;
    }
    const title = (m ? trimmed.slice(m[0].length) : trimmed).trim();
    if (!title) return;
    const indent = indentOf(raw);
    while (stack.length && stack[stack.length - 1]!.indent >= indent) stack.pop();
    const parent = stack[stack.length - 1];
    if (parent) out.nested++;
    out.items.push(parent ? { title, parentIndex: parent.index, line: n + 1 } : { title, line: n + 1 });
    stack.push({ indent, index: out.items.length - 1 });
  });
  return out;
}

/**
 * The unchecked checklist lines ("- [ ] text") of a Markdown description, in order, as pasteable text. The
 * indentation is not kept: every line comes out at the top level (decisions-T72 #13).
 */
export function checklistLines(markdown: string): string[] {
  const out: string[] = [];
  for (const raw of markdown.split(/\r?\n/)) {
    const m = /^\s*[-*+]\s+\[ \]\s+(.+?)\s*$/.exec(raw);
    if (m) out.push(m[1]!);
  }
  return out;
}

/** "issues[3]" in a server message names an item; say which pasted line it came from. */
export function lineMessage(message: string, items: BulkLine[]): string {
  return message.replace(/issues\[(\d+)\](?: \(item \d+\))?/, (whole, i: string) => {
    const it = items[Number(i)];
    return it ? `line ${it.line}` : whole;
  });
}
