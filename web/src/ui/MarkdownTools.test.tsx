import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { useRef, useState } from 'react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { Markdown } from '../lib/markdown';
import { useMarkdownTools } from './MarkdownTools';

// LAUN-290 (decisions-T146): the toolbar and the slash menu write plain Markdown into a textarea.

afterEach(() => {
  cleanup();
  vi.restoreAllMocks();
  delete (document as { execCommand?: unknown }).execCommand;
});

function Box({
  start = '',
  submitOnEnter = false,
  onSubmit,
  onEscape,
}: {
  start?: string;
  submitOnEnter?: boolean;
  onSubmit?: () => void;
  onEscape?: () => void;
}) {
  const [v, setV] = useState(start);
  const ref = useRef<HTMLTextAreaElement>(null);
  const md = useMarkdownTools({
    value: v,
    setValue: setV,
    inputRef: ref,
    isSubmit: (e) => submitOnEnter && !e.shiftKey,
  });
  return (
    <div
      onKeyDown={(e) => {
        if (e.key === 'Escape') onEscape?.();
      }}
    >
      {md.toolbar}
      <textarea
        aria-label="box"
        ref={ref}
        value={v}
        onChange={(e) => setV(e.target.value)}
        onSelect={md.onSelect}
        {...md.inputProps}
        onKeyDown={(e) => {
          if (md.onKeyDown(e)) return;
          if (e.key === 'Enter' && submitOnEnter && !e.shiftKey) {
            e.preventDefault();
            onSubmit?.();
          }
        }}
      />
      {md.menu}
    </div>
  );
}

const box = () => screen.getByLabelText('box') as HTMLTextAreaElement;

/** Types `value` with the caret at `caret`: the native setter, so React sees the change, then the select event. */
function typeIn(value: string, caret = value.length) {
  const el = box();
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(el, value);
  el.setSelectionRange(caret, caret);
  fireEvent.input(el);
  fireEvent.select(el);
}

function select(start: number, end: number) {
  const el = box();
  el.focus();
  el.setSelectionRange(start, end);
  fireEvent.select(el);
}

describe('the toolbar', () => {
  it('is a labelled toolbar with named buttons and ONE tab stop', () => {
    render(<Box />);
    const bar = screen.getByRole('toolbar', { name: 'Formatting' });
    const buttons = bar.querySelectorAll('button');
    expect(buttons.length).toBeGreaterThan(8);
    for (const b of buttons) expect(b.getAttribute('aria-label')).toBeTruthy();
    expect([...buttons].filter((b) => b.tabIndex === 0)).toHaveLength(1);
  });

  it('moves along the buttons with the arrow keys', () => {
    render(<Box />);
    const bold = screen.getByRole('button', { name: 'Bold' });
    bold.focus();
    fireEvent.keyDown(bold, { key: 'ArrowRight' });
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Italic' }));
    fireEvent.keyDown(document.activeElement!, { key: 'ArrowLeft' });
    expect(document.activeElement).toBe(bold);
  });

  it('Bold wraps the selection and a second press gives back the exact text', () => {
    render(<Box start="make this bold" />);
    select(5, 9);
    fireEvent.click(screen.getByRole('button', { name: 'Bold' }));
    expect(box().value).toBe('make **this** bold');
    expect(box().value.slice(box().selectionStart, box().selectionEnd)).toBe('this');
    fireEvent.click(screen.getByRole('button', { name: 'Bold' }));
    expect(box().value).toBe('make this bold');
  });

  it('Checklist then Checklist again is a round trip', () => {
    render(<Box start={'a\nb'} />);
    select(0, 3);
    fireEvent.click(screen.getByRole('button', { name: 'Checklist' }));
    expect(box().value).toBe('- [ ] a\n- [ ] b');
    select(0, box().value.length);
    fireEvent.click(screen.getByRole('button', { name: 'Checklist' }));
    expect(box().value).toBe('a\nb');
  });

  it('Ctrl+B and Ctrl+I use the same edits', () => {
    render(<Box start="word" />);
    select(0, 4);
    fireEvent.keyDown(box(), { key: 'b', ctrlKey: true });
    expect(box().value).toBe('**word**');
    select(2, 6);
    fireEvent.keyDown(box(), { key: 'i', metaKey: true });
    expect(box().value).toBe('**_word_**');
  });

  it('plain text typed in the box is never changed by the editor', () => {
    render(<Box />);
    const text =
      'Plain *stars*, `code`, a | pipe, 1. not a list yet, <b>tag</b>\n\n> quote and /slash mid-line';
    typeIn(text);
    expect(box().value).toBe(text);
    expect(screen.queryByRole('listbox')).toBeNull();
  });
});

describe('the slash menu', () => {
  it('opens on a slash at the start of a line, filters, and inserts with Enter', () => {
    render(<Box />);
    typeIn('/');
    expect(screen.getByRole('listbox', { name: 'Insert' })).toBeTruthy();
    typeIn('/chec');
    const options = screen.getAllByRole('option');
    expect(options.map((o) => o.textContent)).toEqual(['Checklist[ ]']);
    fireEvent.keyDown(box(), { key: 'Enter' });
    expect(box().value).toBe('- [ ] ');
    expect(screen.queryByRole('listbox')).toBeNull();
  });

  it('the arrow keys move the choice and a click inserts', () => {
    render(<Box />);
    typeIn('/ta');
    const names = () => screen.getAllByRole('option').map((o) => o.getAttribute('aria-selected'));
    expect(names()).toEqual(['true', 'false']);
    fireEvent.keyDown(box(), { key: 'ArrowDown' });
    expect(names()).toEqual(['false', 'true']);
    fireEvent.click(screen.getByRole('option', { name: /Table/ }));
    expect(box().value).toBe('| Column | Column |\n| --- | --- |\n| Cell | Cell |');
  });

  it('a select event after Escape does not throw and keeps the menu closed', () => {
    render(<Box />);
    typeIn('/he');
    fireEvent.keyDown(box(), { key: 'Escape' });
    expect(() => fireEvent.select(box())).not.toThrow();
    expect(() => fireEvent.keyUp(box(), { key: 'ArrowLeft' })).not.toThrow();
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(box().value).toBe('/he');
  });

  it('Escape closes the menu, keeps the text and does not reach a parent that would cancel', () => {
    const onEscape = vi.fn();
    render(<Box onEscape={onEscape} />);
    typeIn('/he');
    fireEvent.keyDown(box(), { key: 'Escape' });
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(box().value).toBe('/he');
    expect(onEscape).not.toHaveBeenCalled();
    // Without a menu, Escape belongs to the parent as before.
    fireEvent.keyDown(box(), { key: 'Escape' });
    expect(onEscape).toHaveBeenCalledTimes(1);
  });

  it('stays closed inside a code fence and in the middle of a line', () => {
    render(<Box />);
    typeIn('```\n/');
    expect(screen.queryByRole('listbox')).toBeNull();
    typeIn('see /ta');
    expect(screen.queryByRole('listbox')).toBeNull();
  });
});

describe('Enter and the submit-key preference', () => {
  it('continues a list when Enter only makes a new line', () => {
    render(<Box start="- one" />);
    select(5, 5);
    fireEvent.keyDown(box(), { key: 'Enter' });
    expect(box().value).toBe('- one\n- ');
  });

  it('does not continue the list when Enter sends the text', () => {
    const onSubmit = vi.fn();
    render(<Box start="- one" submitOnEnter onSubmit={onSubmit} />);
    select(5, 5);
    fireEvent.keyDown(box(), { key: 'Enter' });
    expect(onSubmit).toHaveBeenCalledTimes(1);
    expect(box().value).toBe('- one');
  });

  it('Shift+Enter still continues the list when Enter sends', () => {
    render(<Box start="1. one" submitOnEnter />);
    select(6, 6);
    fireEvent.keyDown(box(), { key: 'Enter', shiftKey: true });
    expect(box().value).toBe('1. one\n2. ');
  });

  it('leaves Enter alone while an input method composes', () => {
    render(<Box start="- one" />);
    select(5, 5);
    fireEvent.keyDown(box(), { key: 'Enter', keyCode: 229 });
    expect(box().value).toBe('- one');
  });
});

describe('no HTML comes out of the editor', () => {
  it('a link made around markup stays text, and the renderer makes no element from it', () => {
    const evil = '<img src=x onerror=alert(1)><script>alert(2)</script>';
    render(<Box start={evil} />);
    select(0, evil.length);
    fireEvent.click(screen.getByRole('button', { name: 'Link' }));
    expect(box().value).toBe(`[${evil}](https://)`);
    const c = render(<Markdown text={box().value} />).container;
    expect(c.querySelector('script')).toBeNull();
    expect(c.querySelector('img')).toBeNull();
    expect(c.innerHTML).not.toMatch(/onerror/i);
  });
});

describe('LAUN-290 review fixes (hook)', () => {
  it('uses the browser edit command so Ctrl+Z can undo, and the box still sees the input event', () => {
    const onChange = vi.fn();
    const exec = vi.fn((cmd: string, _ui?: boolean, text?: string) => {
      const el = box();
      const a = el.selectionStart;
      const b = el.selectionEnd;
      const next =
        cmd === 'delete'
          ? el.value.slice(0, a) + el.value.slice(b)
          : el.value.slice(0, a) + text + el.value.slice(b);
      Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(el, next);
      fireEvent.input(el);
      onChange();
      return true;
    });
    (document as unknown as { execCommand: unknown }).execCommand = exec;
    render(<Box start="make this bold" />);
    select(5, 9);
    fireEvent.click(screen.getByRole('button', { name: 'Bold' }));
    expect(exec).toHaveBeenCalled();
    expect(exec.mock.calls.every((c) => c[0] === 'insertText' || c[0] === 'delete')).toBe(true);
    expect(box().value).toBe('make **this** bold');
    expect(box().value.slice(box().selectionStart, box().selectionEnd)).toBe('this');
    expect(onChange).toHaveBeenCalled();
  });

  it('falls back to a direct write when the command refuses', () => {
    const exec = vi.fn(() => false);
    (document as unknown as { execCommand: unknown }).execCommand = exec;
    render(<Box start="word" />);
    select(0, 4);
    fireEvent.click(screen.getByRole('button', { name: 'Bold' }));
    expect(exec).toHaveBeenCalled();
    expect(box().value).toBe('**word**');
  });

  it('a fast Enter right after typing picks the command for the LIVE text, with no select event', () => {
    render(<Box />);
    typeIn('/');
    const el = box();
    Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(el, '/chec');
    el.setSelectionRange(5, 5);
    fireEvent.input(el); // no select event
    fireEvent.keyDown(el, { key: 'Enter' });
    expect(box().value).toBe('- [ ] ');
  });

  it('menu keys ignore Ctrl, Meta and Alt; Ctrl+Enter still sends, Shift+Tab is left alone', () => {
    const onSubmit = vi.fn();
    render(<Box submitOnEnter onSubmit={onSubmit} />);
    typeIn('/ta');
    fireEvent.keyDown(box(), { key: 'Enter', ctrlKey: true });
    expect(onSubmit).toHaveBeenCalledTimes(1);
    expect(box().value).toBe('/ta');
    expect(fireEvent.keyDown(box(), { key: 'Tab', shiftKey: true })).toBe(true);
    expect(fireEvent.keyDown(box(), { key: 'ArrowDown', altKey: true })).toBe(true);
    expect(box().value).toBe('/ta');
  });

  it('Tab does not trap focus when the word matches nothing', () => {
    render(<Box />);
    typeIn('/zzz');
    expect(screen.queryByRole('listbox')).toBeNull();
    expect(fireEvent.keyDown(box(), { key: 'Tab' })).toBe(true);
    expect(box().value).toBe('/zzz');
  });

  it('Ctrl+B works with Caps Lock on (key B)', () => {
    render(<Box start="word" />);
    select(0, 4);
    fireEvent.keyDown(box(), { key: 'B', ctrlKey: true });
    expect(box().value).toBe('**word**');
  });

  it('the textarea is a combobox for the open menu, and a plain textarea otherwise', () => {
    render(<Box />);
    expect(screen.queryByRole('combobox')).toBeNull();
    typeIn('/ta');
    const cb = screen.getByRole('combobox');
    const list = screen.getByRole('listbox', { name: 'Insert' });
    expect(cb.getAttribute('aria-expanded')).toBe('true');
    expect(cb.getAttribute('aria-controls')).toBe(list.id);
    const activeId = cb.getAttribute('aria-activedescendant');
    expect(document.getElementById(activeId!)?.getAttribute('aria-selected')).toBe('true');
    fireEvent.keyDown(box(), { key: 'ArrowDown' });
    const next = box().getAttribute('aria-activedescendant');
    expect(next).not.toBe(activeId);
    expect(document.getElementById(next!)?.getAttribute('aria-selected')).toBe('true');
    expect(screen.getByRole('status')).toBeTruthy();
    fireEvent.keyDown(box(), { key: 'Escape' });
    expect(screen.queryByRole('combobox')).toBeNull();
  });

  it('a list Enter with text behind the caret keeps the marker', () => {
    render(<Box start="- foo" />);
    select(2, 2);
    fireEvent.keyDown(box(), { key: 'Enter' });
    expect(box().value).toBe('- foo');
  });
});
