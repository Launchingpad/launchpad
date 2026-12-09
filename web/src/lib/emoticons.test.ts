import { describe, expect, it } from 'vitest';
import { convertEmoticon, EMOTICONS, inCode } from './emoticons';

// LAUN-354 (decisions-T115 #1 to #4): the emoticon rule.

describe('convertEmoticon', () => {
  const type = (before: string, ch: string) => convertEmoticon(before + ch, before.length + 1);
  it('turns a whole-word emoticon into its emoji when a space follows', () => {
    const r = type('Good work :)', ' ');
    expect(r?.value).toBe('Good work \u{1F642} ');
    expect(r?.caret).toBe(r!.value.length);
    expect(r?.undo).toEqual({ start: 10, emoji: '\u{1F642}', text: ':)' });
  });
  it('works at the start, after a line break, and on a line break', () => {
    expect(type(':D', ' ')?.value).toBe('\u{1F600} ');
    expect(type('a\n:(', '\n')?.value).toBe('a\n\u{1F641}\n');
  });
  it('does nothing without a trailing space or line break', () => {
    expect(type('Good :)', 'x')).toBeNull();
    expect(convertEmoticon('Good :)', 7)).toBeNull();
  });
  it('does not touch a longer word, a link or a time', () => {
    expect(type('see http://x.test:)', ' ')).toBeNull();
    expect(type('a:)', ' ')).toBeNull();
    expect(type('at 10:30', ' ')).toBeNull();
    expect(type('foo(:', ' ')).toBeNull();
    expect(type('why not', ' ')).toBeNull();
    // Prose that only looks like an emoticon (LAUN-354 review): not in the table.
    expect(type('see option B)', ' ')).toBeNull();
    expect(type('x <3', ' ')).toBeNull();
  });
  it('does not touch code', () => {
    expect(type('`x :)', ' ')).toBeNull();
    expect(type('```\nlet a = :)', ' ')).toBeNull();
    expect(type('```\ncode\n```\n:)', ' ')?.value).toContain('\u{1F642}');
    expect(type('`x` :)', ' ')?.value).toContain('\u{1F642}');
  });
  it('every table entry converts', () => {
    for (const [k, v] of Object.entries(EMOTICONS)) expect(type(`x ${k}`, ' ')?.value).toBe(`x ${v} `);
  });
});

describe('inCode', () => {
  it('knows fences and spans', () => {
    expect(inCode('~~~\nx', 5)).toBe(true);
    expect(inCode('`a` b', 5)).toBe(false);
    expect(inCode('`a b', 4)).toBe(true);
  });
});
