import { useCallback, useRef } from 'react';
import { flushSync } from 'react-dom';
import type { ChangeEvent, KeyboardEvent } from 'react';

// LAUN-354 (docs/internal/decisions-T115-preferences-density-time.md #1 to #4): turn a typed text emoticon into an
// emoji. A fixed table, whole words only, run when the person types a space or a line break after the emoticon.

export const EMOTICONS: Readonly<Record<string, string>> = {
  ':)': '\u{1F642}',
  ':-)': '\u{1F642}',
  '(:': '\u{1F642}',
  ':(': '\u{1F641}',
  ':-(': '\u{1F641}',
  ":'(": '\u{1F622}',
  ':D': '\u{1F600}',
  ':-D': '\u{1F600}',
  ';)': '\u{1F609}',
  ';-)': '\u{1F609}',
  ':P': '\u{1F61B}',
  ':-P': '\u{1F61B}',
  ':p': '\u{1F61B}',
  ':O': '\u{1F62E}',
  ':o': '\u{1F62E}',
  ':*': '\u{1F618}',
  ':|': '\u{1F610}',
};

const MAX_LEN = Math.max(...Object.keys(EMOTICONS).map((k) => k.length));

export type Conversion = {
  value: string;
  caret: number;
  /** What Backspace right after the conversion puts back. */
  undo: { start: number; emoji: string; text: string };
};

/** Is `pos` inside a fenced code block or an inline code span of `text`? */
export function inCode(text: string, pos: number): boolean {
  const before = text.slice(0, pos);
  const fences = before.match(/^ {0,3}(```|~~~)/gm);
  if (fences && fences.length % 2 === 1) return true;
  const lineStart = before.lastIndexOf('\n') + 1;
  const ticks = before.slice(lineStart).match(/`/g);
  return !!ticks && ticks.length % 2 === 1;
}

/**
 * `value` is the text after the person typed; `caret` is where the cursor is. When the character just typed is a
 * space or a line break and the word before it is an emoticon (and not in code), returns the text with the emoji
 * in its place. Otherwise null.
 */
export function convertEmoticon(value: string, caret: number): Conversion | null {
  if (caret < 2 || caret > value.length) return null;
  const typed = value[caret - 1]!;
  if (typed !== ' ' && typed !== '\n') return null;
  const end = caret - 1;
  const from = Math.max(0, end - MAX_LEN);
  let start = end;
  while (start > from && !/\s/.test(value[start - 1]!)) start--;
  if (start > 0 && !/\s/.test(value[start - 1]!)) return null; // a longer word: not an emoticon
  const word = value.slice(start, end);
  const emoji = EMOTICONS[word];
  if (!emoji || inCode(value, start)) return null;
  return {
    value: value.slice(0, start) + emoji + value.slice(end),
    caret: start + emoji.length + 1,
    undo: { start, emoji, text: word },
  };
}

/**
 * Only a typed space or line break converts: not Backspace, Delete, cut, undo or redo, a paste or a drop, and not an
 * input method that is composing (an IME sends insertCompositionText and isComposing). `data` is the space; a line
 * break has no data, its inputType says so.
 */
export function isPlainSpaceInput(ev: Event): boolean {
  const e = ev as Partial<InputEvent>;
  if (e.isComposing) return false;
  if (e.inputType === 'insertText') return e.data === ' ';
  return e.inputType === 'insertLineBreak' || e.inputType === 'insertParagraph';
}

type Field = HTMLTextAreaElement | HTMLInputElement;

/**
 * Wraps a field's change and key handlers. With `enabled` off both do nothing special. Backspace right after a
 * conversion puts the typed emoticon back (the browser's own undo cannot, the value is set by React).
 */
export function useEmoticons(enabled: boolean, setValue: (v: string) => void) {
  const last = useRef<Conversion | null>(null);
  const onChange = useCallback(
    (e: ChangeEvent<Field>) => {
      const el = e.target;
      const next = el.value;
      const done =
        enabled && isPlainSpaceInput(e.nativeEvent)
          ? convertEmoticon(next, el.selectionStart ?? next.length)
          : null;
      if (!done) {
        last.current = null;
        setValue(next);
        return;
      }
      last.current = done;
      // Render now, so the caret goes back to where the person was typing (a new value would put it at the end).
      flushSync(() => setValue(done.value));
      if (el.value === done.value) el.setSelectionRange(done.caret, done.caret);
    },
    [enabled, setValue],
  );
  /** Call from the key handler first; returns true when it handled the key (then do nothing else). */
  const onKeyDown = useCallback(
    (e: KeyboardEvent<Field>): boolean => {
      const c = last.current;
      if (!c) return false;
      const el = e.currentTarget;
      if (
        e.key === 'Backspace' &&
        el.selectionStart === c.caret &&
        el.selectionEnd === c.caret &&
        el.value === c.value
      ) {
        const { start, emoji, text } = c.undo;
        const sep = el.value.slice(start + emoji.length, start + emoji.length + 1);
        e.preventDefault();
        last.current = null;
        const v = el.value.slice(0, start) + text + sep + el.value.slice(start + emoji.length + 1);
        flushSync(() => setValue(v));
        const pos = start + text.length + 1;
        if (el.value === v) el.setSelectionRange(pos, pos);
        return true;
      }
      if (!['Shift', 'Control', 'Meta', 'Alt'].includes(e.key)) last.current = null;
      return false;
    },
    [setValue],
  );
  return { onChange, onKeyDown };
}
