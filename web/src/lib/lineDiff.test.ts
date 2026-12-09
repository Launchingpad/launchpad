import { describe, expect, it } from 'vitest';
import { lineDiff } from './lineDiff';

describe('lineDiff', () => {
  it('marks equal text as all same', () => {
    expect(lineDiff('a\nb', 'a\nb')).toEqual([
      { kind: 'same', text: 'a' },
      { kind: 'same', text: 'b' },
    ]);
  });
  it('finds a changed middle line', () => {
    expect(lineDiff('a\nb\nc', 'a\nx\nc')).toEqual([
      { kind: 'same', text: 'a' },
      { kind: 'del', text: 'b' },
      { kind: 'add', text: 'x' },
      { kind: 'same', text: 'c' },
    ]);
  });
  it('handles an empty side', () => {
    expect(lineDiff('', 'a')).toEqual([{ kind: 'add', text: 'a' }]);
    expect(lineDiff('a', '')).toEqual([{ kind: 'del', text: 'a' }]);
    expect(lineDiff('', '')).toEqual([]);
  });
  it('keeps order with inserts and deletes', () => {
    const d = lineDiff('1\n2\n3\n4', '2\n3\n5\n4');
    expect(d.map((l) => `${l.kind[0]}${l.text}`)).toEqual(['d1', 's2', 's3', 'a5', 's4']);
  });
  it('falls back for a huge pair', () => {
    const big = Array.from({ length: 3000 }, (_, i) => `a${i}`).join('\n');
    const other = Array.from({ length: 3000 }, (_, i) => `b${i}`).join('\n');
    const d = lineDiff(big, other);
    expect(d.filter((l) => l.kind === 'del')).toHaveLength(3000);
    expect(d.filter((l) => l.kind === 'add')).toHaveLength(3000);
  });
});
