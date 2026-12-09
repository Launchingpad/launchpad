/** A line diff for the description history (LAUN-262). No dependency; plain LCS on lines. */
export type DiffLine = { kind: 'same' | 'add' | 'del'; text: string };

/** The line table is at most this many cells; a bigger pair falls back to "all removed, all added". */
const MAX_CELLS = 4_000_000;

/**
 * Lines of `from` that are gone (del), lines of `to` that are new (add) and the lines both have (same), in
 * reading order. Used to show what a restore would change: from = the live text, to = the version.
 */
export function lineDiff(from: string, to: string): DiffLine[] {
  const a = from === '' ? [] : from.split('\n');
  const b = to === '' ? [] : to.split('\n');
  // Trim the common head and tail first: most edits touch a few lines.
  let head = 0;
  while (head < a.length && head < b.length && a[head] === b[head]) head++;
  let tail = 0;
  while (
    tail < a.length - head &&
    tail < b.length - head &&
    a[a.length - 1 - tail] === b[b.length - 1 - tail]
  ) {
    tail++;
  }
  const ma = a.slice(head, a.length - tail);
  const mb = b.slice(head, b.length - tail);
  const out: DiffLine[] = a.slice(0, head).map((text) => ({ kind: 'same', text }));
  if ((ma.length + 1) * (mb.length + 1) > MAX_CELLS) {
    ma.forEach((text) => out.push({ kind: 'del', text }));
    mb.forEach((text) => out.push({ kind: 'add', text }));
  } else {
    // lcs[i][j]: length of the common run of ma[i..] and mb[j..].
    const w = mb.length + 1;
    const lcs = new Uint32Array((ma.length + 1) * w);
    for (let i = ma.length - 1; i >= 0; i--) {
      for (let j = mb.length - 1; j >= 0; j--) {
        lcs[i * w + j] =
          ma[i] === mb[j]
            ? lcs[(i + 1) * w + j + 1]! + 1
            : Math.max(lcs[(i + 1) * w + j]!, lcs[i * w + j + 1]!);
      }
    }
    let i = 0;
    let j = 0;
    while (i < ma.length && j < mb.length) {
      if (ma[i] === mb[j]) {
        out.push({ kind: 'same', text: ma[i]! });
        i++;
        j++;
      } else if (lcs[(i + 1) * w + j]! >= lcs[i * w + j + 1]!) {
        out.push({ kind: 'del', text: ma[i++]! });
      } else {
        out.push({ kind: 'add', text: mb[j++]! });
      }
    }
    while (i < ma.length) out.push({ kind: 'del', text: ma[i++]! });
    while (j < mb.length) out.push({ kind: 'add', text: mb[j++]! });
  }
  for (const text of a.slice(a.length - tail)) out.push({ kind: 'same', text });
  return out;
}
