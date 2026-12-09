import { render } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import { Avatar } from './Avatar';

describe('Avatar handle (LAUN-356)', () => {
  it('keeps the initials and stays hidden from screen readers, with or without a handle', () => {
    const a = render(<Avatar name="Ada Lovelace" username="ada" handle />);
    const el = a.container.firstElementChild!;
    expect(el).toHaveAttribute('aria-hidden', 'true');
    expect(el).toHaveTextContent('AL');
    expect(el).toHaveAttribute('data-handle', 'ada');
    const b = render(<Avatar name="Ada Lovelace" username="ada" />);
    expect(b.container.firstElementChild).not.toHaveAttribute('data-handle');
  });
  it('sets no handle without a username', () => {
    const { container } = render(<Avatar name="Ada" handle />);
    expect(container.firstElementChild).not.toHaveAttribute('data-handle');
  });
});
