import { describe, expect, it } from 'vitest';
import { checklistLines, lineMessage, parseBulk } from './bulkList';

const titles = (t: string) => parseBulk(t).items.map((i) => i.title);

describe('parseBulk', () => {
  it('makes one item per non-blank line and drops markers (- * + 1. 1)) and unchecked boxes', () => {
    expect(titles('one\n\n- two\n* three\n+ plus\n1. four\n2) five\n- [ ] six\n')).toEqual([
      'one',
      'two',
      'three',
      'plus',
      'four',
      'five',
      'six',
    ]);
  });
  it('records the source line of each item', () => {
    expect(parseBulk('a\n\n- b\n  c').items.map((i) => i.line)).toEqual([1, 3, 4]);
  });
  it('nests by indentation and counts the nested items', () => {
    const r = parseBulk('a\n  b\n    c\n  d\ne\n\tf');
    expect(r.items.map((i) => i.parentIndex)).toEqual([undefined, 0, 1, 0, undefined, 4]);
    expect(r.nested).toBe(4);
  });
  it('skips checked lines and counts them', () => {
    const r = parseBulk('- [ ] open\n- [x] done\n- [X] done too');
    expect(r.items.map((i) => i.title)).toEqual(['open']);
    expect(r.checked).toBe(2);
  });
  it('skips headings and code fences with their content', () => {
    const r = parseBulk('# Plan\n## Steps\na\n```js\nnot an issue\n```\n~~~\nx\n~~~\nb\n#nospace');
    expect(r.items.map((i) => i.title)).toEqual(['a', 'b', '#nospace']);
    expect(r.ignored).toBe(8);
  });
  it('treats mixed tab and space indents, NBSP indents and an over-indented first line', () => {
    expect(parseBulk('a\n\tb\n    c').items.map((i) => i.parentIndex)).toEqual([undefined, 0, 0]);
    expect(parseBulk('a\n  b').items.map((i) => i.parentIndex)).toEqual([undefined, 0]);
    expect(parseBulk('      first\nsecond').items.map((i) => i.parentIndex)).toEqual([undefined, undefined]);
  });
  it('skips a line that is only a marker and handles CRLF', () => {
    expect(titles('- \r\n-\r\nx\r\n')).toEqual(['x']);
  });
});

describe('checklistLines', () => {
  it('returns the unchecked lines only, flattened', () => {
    expect(checklistLines('Intro\n- [ ] first\n- [x] done\n  * [ ] second  \n- plain')).toEqual([
      'first',
      'second',
    ]);
  });
});

describe('lineMessage', () => {
  it('replaces the item index with the pasted line', () => {
    const items = parseBulk('a\n\nb').items;
    expect(lineMessage('issues[1] (item 2): title must be 1-500 characters', items)).toBe(
      'line 3: title must be 1-500 characters',
    );
    expect(lineMessage('something else', items)).toBe('something else');
  });
});
