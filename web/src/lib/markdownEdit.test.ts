import { describe, expect, it } from 'vitest';
import {
  applySlash,
  continueList,
  filterSlash,
  inFence,
  insertLink,
  insertRule,
  insertTable,
  slashQuery,
  toggleBlock,
  toggleCodeBlock,
  wrapSelection,
  type EditState,
} from './markdownEdit';

const at = (value: string, start = value.length, end = start): EditState => ({ value, start, end });

describe('wrapSelection (LAUN-290)', () => {
  it('wraps a selection and unwraps it again: Markdown in, Markdown out', () => {
    const base = at('make this bold now', 5, 9);
    const on = wrapSelection(base, '**', '**', 'bold');
    expect(on.value).toBe('make **this** bold now');
    expect(on.value.slice(on.start, on.end)).toBe('this');
    const off = wrapSelection(on, '**', '**', 'bold');
    expect(off.value).toBe(base.value);
  });

  it('inserts a placeholder and selects it when nothing is selected', () => {
    const r = wrapSelection(at('a ', 2), '_', '_', 'italic');
    expect(r.value).toBe('a _italic_');
    expect(r.value.slice(r.start, r.end)).toBe('italic');
  });

  it('unwraps a selection that includes its own markers', () => {
    const r = wrapSelection(at('x **y** z', 2, 7), '**', '**', 'bold');
    expect(r.value).toBe('x y z');
  });
});

describe('toggleBlock', () => {
  it('adds and removes a bullet on every selected line, keeping blank lines', () => {
    const base = at('one\n\ntwo', 0, 8);
    const on = toggleBlock(base, 'bullet');
    expect(on.value).toBe('- one\n\n- two');
    expect(toggleBlock({ ...on, start: 0, end: on.value.length }, 'bullet').value).toBe(base.value);
  });

  it('numbers an ordered list from 1 and removes it again', () => {
    const on = toggleBlock(at('a\nb\nc', 0, 5), 'ordered');
    expect(on.value).toBe('1. a\n2. b\n3. c');
    expect(toggleBlock({ ...on, start: 0, end: on.value.length }, 'ordered').value).toBe('a\nb\nc');
  });

  it('makes a checklist, and a checked line still counts as a task line', () => {
    const on = toggleBlock(at('a\nb', 0, 3), 'task');
    expect(on.value).toBe('- [ ] a\n- [ ] b');
    const mixed = at('- [x] a\n- [ ] b', 0, 15);
    expect(toggleBlock(mixed, 'task').value).toBe('a\nb');
  });

  it('switches one block kind for another instead of stacking markers', () => {
    expect(toggleBlock(at('- item', 0, 6), 'quote').value).toBe('> item');
    expect(toggleBlock(at('# Title', 0, 7), 'h2').value).toBe('## Title');
  });

  it('a bullet toggle does not eat the box of a task line', () => {
    expect(toggleBlock(at('- [ ] a', 0, 7), 'bullet').value).toBe('- a');
  });

  it('works on the line of the caret when nothing is selected', () => {
    expect(toggleBlock(at('x\ny\nz', 3), 'quote').value).toBe('x\n> y\nz');
  });
});

describe('code, link and table', () => {
  it('fences a selection and unfences it again', () => {
    const base = at('before\ncode()\nafter', 7, 13);
    const on = toggleCodeBlock(base);
    expect(on.value).toBe('before\n```\ncode()\n```\nafter');
    const sel = { value: on.value, start: 7, end: on.value.indexOf('\nafter') };
    expect(toggleCodeBlock(sel).value).toBe(base.value);
  });

  it('puts the caret inside an empty fence', () => {
    const r = toggleCodeBlock(at('', 0));
    expect(r.value).toBe('```\n\n```');
    expect(r.start).toBe(4);
  });

  it('makes a link with the url selected, and a text placeholder when empty', () => {
    const r = insertLink(at('see docs', 4, 8));
    expect(r.value).toBe('see [docs](https://)');
    expect(r.value.slice(r.start, r.end)).toBe('https://');
    expect(insertLink(at('', 0)).value).toBe('[text](https://)');
  });

  it('inserts a table on its own lines', () => {
    const r = insertTable(at('intro', 5));
    expect(r.value).toBe('intro\n| Column | Column |\n| --- | --- |\n| Cell | Cell |');
  });
});

describe('continueList (Enter)', () => {
  it('continues a bullet, a numbered list and a checklist', () => {
    expect(continueList(at('- one'))?.value).toBe('- one\n- ');
    expect(continueList(at('2. two'))?.value).toBe('2. two\n3. ');
    expect(continueList(at('- [x] done'))?.value).toBe('- [x] done\n- [ ] ');
  });

  it('keeps the indent of a nested item', () => {
    expect(continueList(at('  - nested'))?.value).toBe('  - nested\n  - ');
  });

  it('ends the list on an empty item', () => {
    const r = continueList(at('- one\n- '));
    expect(r?.value).toBe('- one\n');
    expect(r?.start).toBe(6);
  });

  it('leaves Enter alone on plain text, with a selection and inside a code fence', () => {
    expect(continueList(at('plain text'))).toBeNull();
    expect(continueList(at('- one', 0, 3))).toBeNull();
    expect(continueList(at('```\n- not a list'))).toBeNull();
  });

  it('splits a line at the caret: the tail moves to the new item', () => {
    const r = continueList(at('- ab cd', 4));
    expect(r?.value).toBe('- ab\n-  cd');
  });
});

describe('slash menu', () => {
  it('finds a slash word at the start of a line only', () => {
    expect(slashQuery('/', 1)).toEqual({ query: '', from: 0, to: 1 });
    expect(slashQuery('text\n/he', 8)).toEqual({ query: 'he', from: 5, to: 8 });
    expect(slashQuery('a /b', 4)).toBeNull();
    expect(slashQuery('http://x', 8)).toBeNull();
  });

  it('stays quiet inside a code fence', () => {
    expect(inFence('```\n/', 5)).toBe(true);
    // A stale caret past the end of a shorter value must return, not loop.
    expect(inFence('', 14)).toBe(false);
    expect(inFence('ab\n```\nx', 99)).toBe(true);
    expect(slashQuery('```\n/', 5)).toBeNull();
    expect(slashQuery('```\ncode\n```\n/', 14)).not.toBeNull();
  });

  it('filters by id and by keyword', () => {
    expect(filterSlash('').length).toBeGreaterThan(5);
    expect(filterSlash('chec').map((c) => c.id)).toEqual(['task']);
    expect(filterSlash('head').map((c) => c.id)).toEqual(['h1', 'h2', 'h3']);
    expect(filterSlash('zzz')).toEqual([]);
  });

  it('removes the slash word and runs the command', () => {
    const q = slashQuery('intro\n/task', 11)!;
    expect(applySlash('intro\n/task', q, 'task').value).toBe('intro\n- [ ] ');
    const c = slashQuery('/code', 5)!;
    expect(applySlash('/code', c, 'code').value).toBe('```\n\n```');
    const t = slashQuery('/h2', 3)!;
    expect(applySlash('/h2', t, 'h2').value).toBe('## ');
  });
});

describe('LAUN-290 review fixes: selections', () => {
  it('a collapsed caret stays collapsed and moves with the prefix', () => {
    const on = toggleBlock(at('x\nabc\nz', 4), 'bullet');
    expect(on.value).toBe('x\n- abc\nz');
    expect([on.start, on.end]).toEqual([6, 6]);
    const off = toggleBlock(on, 'bullet');
    expect(off.value).toBe('x\nabc\nz');
    expect([off.start, off.end]).toEqual([4, 4]);
  });

  it('a real selection stays a selection over the same text', () => {
    const on = toggleBlock(at('one\ntwo', 0, 7), 'quote');
    expect(on.value).toBe('> one\n> two');
    expect(on.value.slice(on.start, on.end)).toBe('one\n> two');
    const mid = toggleBlock(at('one\ntwo', 5, 7), 'quote');
    expect(mid.value.slice(mid.start, mid.end)).toBe('wo');
  });

  it('a caret on an empty line gets the prefix', () => {
    const r = toggleBlock(at('a\n\nb', 2), 'bullet');
    expect(r.value).toBe('a\n- \nb');
    expect([r.start, r.end]).toEqual([4, 4]);
  });

  it('round trips with the RETURNED selection: quote, checklist, bold, link, code block', () => {
    const q = toggleBlock(at('a\nb', 0, 3), 'quote');
    expect(toggleBlock(q, 'quote').value).toBe('a\nb');
    const t = toggleBlock(at('a\nb', 1), 'task');
    expect(toggleBlock(t, 'task').value).toBe('a\nb');
    const b = wrapSelection(at('say hi now', 4, 6), '**', '**', 'bold');
    expect(wrapSelection(b, '**', '**', 'bold').value).toBe('say hi now');
    const l = insertLink(at('see docs', 4, 8));
    expect(l.value).toBe('see [docs](https://)');
    const w = wrapSelection(at('a b', 0, 1), '`', '`', 'code');
    expect(wrapSelection(w, '`', '`', 'code').value).toBe('a b');
  });

  it('a code block unwraps with the returned selection, mid-line selections give back the exact text', () => {
    for (const [v, a, b] of [
      ['before\ncode()\nafter', 7, 13],
      ['a foo b', 2, 5],
      ['one\ntwo', 1, 6],
      ['only', 0, 4],
      ['', 0, 0],
      ['x\n', 2, 2],
    ] as const) {
      const on = toggleCodeBlock(at(v, a, b));
      expect(on.value).not.toBe(v);
      const off = toggleCodeBlock(on);
      expect(off.value).toBe(v);
    }
  });

  it('a caret anywhere in the body unwraps the fence', () => {
    const r = toggleCodeBlock(at('```\nab\ncd\n```', 6));
    expect(r.value).toBe('ab\ncd');
    expect([r.start, r.end]).toEqual([2, 2]);
  });

  it('insertLink on a selected URL makes the URL the target, with the text selected', () => {
    const r = insertLink(at('go https://example.com/x now', 3, 24));
    expect(r.value).toBe('go [text](https://example.com/x) now');
    expect(r.value.slice(r.start, r.end)).toBe('text');
  });
});

describe('LAUN-290 review fixes: text is never deleted', () => {
  it('table and rule insert after the selected line and keep the text', () => {
    const t = insertTable(at('keep me\nnext', 0, 7));
    expect(t.value).toBe('keep me\n| Column | Column |\n| --- | --- |\n| Cell | Cell |\nnext');
    const r = insertRule(at('keep me\nnext', 2, 5));
    expect(r.value).toBe('keep me\n\n---\n\nnext');
    expect(r.value.startsWith('keep me\n\n---')).toBe(true);
  });

  it('a rule under a text line is never a setext heading', () => {
    expect(insertRule(at('intro\n', 6)).value).toBe('intro\n\n---\n');
    expect(insertRule(at('', 0)).value).toBe('---\n');
  });

  it('Enter with text right after the marker is a plain newline: the marker stays', () => {
    expect(continueList(at('- foo', 2))).toBeNull();
    expect(continueList(at('1. foo', 3))).toBeNull();
  });
});

describe('LAUN-290 review fixes: wrap pairing and prefixes', () => {
  it('two spans are not one: the selection is wrapped again', () => {
    const a = wrapSelection(at('**a** and **b**', 0, 15), '**', '**', 'bold');
    expect(a.value).toBe('****a** and **b****');
    const i = wrapSelection(at('_a_ and _b_', 0, 11), '_', '_', 'italic');
    expect(i.value).toBe('__a_ and _b__');
  });

  it('an indented line keeps its indent and does not double the prefix', () => {
    expect(toggleBlock(at('  - a', 0, 5), 'bullet').value).toBe('  a');
    expect(toggleBlock(at('  a', 0, 3), 'bullet').value).toBe('  - a');
    expect(toggleBlock(at('  - a', 0, 5), 'quote').value).toBe('  > a');
  });

  it('a year at the start of a sentence is not a list prefix', () => {
    expect(toggleBlock(at('2024. Great year', 0, 16), 'bullet').value).toBe('- 2024. Great year');
    expect(toggleBlock(at('2024. Great year', 0, 16), 'ordered').value).toBe('1. 2024. Great year');
  });

  it('a value that starts with a newline keeps its first line apart', () => {
    expect(toggleBlock(at('\nabc', 0), 'bullet').value).toBe('- \nabc');
    expect(toggleBlock(at('\nabc', 2), 'bullet').value).toBe('\n- abc');
  });
});
