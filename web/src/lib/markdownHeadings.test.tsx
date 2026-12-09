import { fireEvent, render } from '@testing-library/react';
import { StrictMode } from 'react';
import { describe, expect, it, vi } from 'vitest';
import { Markdown, headingAnchors, headingSlug } from './markdown';

// LAUN-383: a heading of a document has an anchor and a "Copy link to heading" button.

describe('headingSlug', () => {
  it('lower-cases, joins words and drops punctuation', () => {
    expect(headingSlug('Getting Started: Step 1!')).toBe('getting-started-step-1');
    expect(headingSlug('  Über uns  ')).toBe('uber-uns');
  });
  it('gives "section" for empty text and cuts at 60 characters', () => {
    expect(headingSlug('!!!')).toBe('section');
    expect(headingSlug('a'.repeat(100))).toHaveLength(60);
  });
});

describe('headingAnchors', () => {
  it('numbers a repeated heading in document order', () => {
    const text = '# Goals\n\n## Goals\n\n> ### Goals\n\ntext\n';
    expect([...headingAnchors(text).values()]).toEqual(['goals', 'goals-2', 'goals-3']);
  });
  it('reads the text of emphasis and code in a heading', () => {
    expect([...headingAnchors('## The `API` is **fast**\n').values()]).toEqual(['the-api-is-fast']);
  });
});

describe('Markdown with onCopyHeading', () => {
  const text = '# Goals\n\nBody\n\n## Goals\n';

  it('gives each heading an id and a copy button that passes the anchor', () => {
    const copy = vi.fn();
    const { container, getAllByRole } = render(<Markdown text={text} onCopyHeading={copy} />);
    expect([...container.querySelectorAll('h1, h2')].map((h) => h.id)).toEqual(['goals', 'goals-2']);
    const buttons = getAllByRole('button', { name: /Copy link to heading/ });
    expect(buttons).toHaveLength(2);
    fireEvent.click(buttons[1]!);
    expect(copy).toHaveBeenCalledWith('goals-2');
  });

  it('keeps the same anchors when React renders twice (strict mode)', () => {
    const { container } = render(
      <StrictMode>
        <Markdown text={text} onCopyHeading={() => {}} />
      </StrictMode>,
    );
    expect([...container.querySelectorAll('h1, h2')].map((h) => h.id)).toEqual(['goals', 'goals-2']);
  });

  it('adds no id and no button without the callback', () => {
    const { container, queryAllByRole } = render(<Markdown text={text} />);
    expect(container.querySelector('h1')!.id).toBe('');
    expect(queryAllByRole('button')).toHaveLength(0);
  });
});
