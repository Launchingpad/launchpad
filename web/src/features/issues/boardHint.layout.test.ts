import { readFileSync } from 'node:fs';
import { resolve } from 'node:path';
import { describe, expect, it } from 'vitest';

// jsdom has no layout: guard the CSS text of the board hint strip (LAUN-180).
const css = readFileSync(resolve(process.cwd(), 'src/features/issues/issues.module.css'), 'utf8');

describe('Board hint strip layout', () => {
  it('has the same left inset as the board, so its text lines up with the cards', () => {
    const hint = /\.boardHint\s*\{([^}]*)\}/.exec(css)?.[1] ?? '';
    const board = /\n\.board\s*\{([^}]*)\}/.exec(css)?.[1] ?? '';
    const side = (rule: string) => /padding:\s*\S+\s+([^\s;]+)/.exec(rule)?.[1];
    expect(side(board)).toBe('16px');
    expect(side(hint)).toBe(side(board));
  });
});
