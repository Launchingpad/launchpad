import { readFileSync } from 'node:fs';
import { describe, expect, it } from 'vitest';

// LAUN-238 (decisions-T42-themes.md #25): the Paper and Terminal flourishes live between "LAUN-238 start" and
// "LAUN-238 end" markers in these CSS modules. Every rule there must be gated on :root[data-look=...] (so the
// Linear theme, which sets no attribute, cannot change), and every generated mark must carry empty alternative
// text (`content: 'x' / ''`) so a screen reader reads only the real name.
const FILES = [
  'src/ui/labelPill.module.css',
  'src/styles/ui.module.css',
  'src/features/issues/issues.module.css',
  'src/features/issues/detail.module.css',
  'src/features/shell/shell.module.css',
];

function region(file: string): string {
  const css = readFileSync(file, 'utf8');
  const a = css.lastIndexOf('/*', css.indexOf('LAUN-238 start'));
  const b = css.indexOf('*/', css.indexOf('LAUN-238 end')) + 2;
  expect(a, `${file} has a start marker`).toBeGreaterThan(-1);
  expect(b, `${file} has an end marker`).toBeGreaterThan(a);
  return css.slice(a, b);
}

describe('theme flourishes (LAUN-238)', () => {
  for (const file of FILES) {
    const css = region(file).replace(/\/\*[\s\S]*?\*\//g, '');
    const blocks = [...css.matchAll(/([^{}]+)\{([^{}]*)\}/g)];
    it(`${file}: has rules`, () => expect(blocks.length).toBeGreaterThan(0));
    it(`${file}: every selector is gated on data-look`, () => {
      for (const [, sel] of blocks) {
        for (const one of sel!
          .split(',')
          .map((s) => s.trim())
          .filter(Boolean)) {
          expect(one, one).toMatch(/^:global\(:root\[data-look(='(paper|terminal)')?\]\)/);
        }
      }
    });
    it(`${file}: every generated mark has empty alt text`, () => {
      for (const [, , body] of blocks) {
        const marks = [...body!.matchAll(/content:\s*([^;]+);/g)].map((m) => m[1]!.trim());
        // the plain declaration is the fallback for old browsers; the next one has the alt text
        for (const m of marks) {
          if (m === "''") continue;
          if (/ \/ ''$/.test(m)) continue;
          expect(
            marks.some((x) => x === `${m} / ''`),
            `${m} has an alt-text twin`,
          ).toBe(true);
        }
      }
    });
  }
});

// ---- whole-file checks (the review of LAUN-238) ----
function strip(css: string): string {
  return css.replace(/\/\*[\s\S]*?\*\//g, '');
}
function selectorsOf(css: string): string[] {
  return [...strip(css).matchAll(/([^{}]+)\{/g)]
    .map((m) => m[1]!.trim())
    .filter((s) => !s.startsWith('@'))
    .flatMap((s) => s.split(/,(?![^(]*\))/).map((x) => x.trim()));
}
/** A rough (ids, classes, elements) weight; a pseudo-element counts as an element. Enough to compare two rules. */
function weight(sel: string): number {
  const s = sel.replace(/:global\(/g, '(');
  const classes = (s.match(/\.[\w-]+|\[[^\]]*\]|(?<!:):(?!:|not\b|is\b)[\w-]+/g) ?? []).length;
  return classes;
}

describe('theme flourishes: whole files (LAUN-238)', () => {
  for (const file of FILES) {
    const css = readFileSync(file, 'utf8');
    it(`${file}: any selector that names data-look starts with the gate`, () => {
      for (const sel of selectorsOf(css)) {
        if (!sel.includes('data-look')) continue;
        expect(sel, sel).toMatch(/^:global\(:root\[data-look(='(paper|terminal)')?\]\)/);
        expect(sel.indexOf('data-look'), sel).toBe(sel.indexOf(':root[data-look') + 6);
      }
    });
    it(`${file}: lower-casing is never put on .btn itself (it may hold user content)`, () => {
      for (const m of strip(css).matchAll(/([^{}]+)\{([^{}]*)\}/g)) {
        if (!/text-transform:\s*lowercase/.test(m[2]!)) continue;
        if (!m[1]!.includes('data-look')) continue;
        for (const one of m[1]!.split(',')) expect(one.trim(), one).not.toMatch(/\.btn\b/);
      }
    });
  }

  it('the active view toggle rules out-weigh the generic Terminal button background rules', () => {
    const uis = selectorsOf(readFileSync('src/styles/ui.module.css', 'utf8')).filter((s) =>
      /\.btn:not\(\.primary\):not\(\.ghost\):not\(\.dangerSolid\)(:hover:not\(:disabled\))?$/.test(s),
    );
    expect(uis.length).toBe(2);
    const mine = selectorsOf(readFileSync('src/features/issues/issues.module.css', 'utf8')).filter(
      (s) => s.includes("[aria-pressed='true']") && s.includes("data-look='terminal'"),
    );
    expect(mine.length).toBe(2);
    for (const m of mine) {
      // `.btn` here would be this module's own hashed class, which no button carries
      expect(m, m).not.toMatch(/\.btn\b/);
      const hover = m.includes(':hover');
      const rival = uis.find((u) => u.includes(':hover') === hover)!;
      expect(weight(m), m).toBeGreaterThan(weight(rival));
    }
  });

  it('the Terminal select arrow is a "v": the "\\" layer sits left of the "/" layer', () => {
    const css = strip(readFileSync('src/styles/ui.module.css', 'utf8'));
    const rule = /data-look='terminal'\]\) \.select \{([^}]*)\}/.exec(css)![1]!;
    // layer 1 is "to bottom right" (draws "/"), layer 2 is "to bottom left" (draws "\")
    expect(rule).toMatch(/to bottom right[\s\S]*to bottom left/);
    expect(rule).toMatch(/right 9px center,\s*right 15px center/);
    expect(css).toMatch(/forced-colors: active\)[\s\S]*appearance: auto/);
  });
});
