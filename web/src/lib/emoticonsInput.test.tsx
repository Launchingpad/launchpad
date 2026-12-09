import { fireEvent, render, screen } from '@testing-library/react';
import { useState } from 'react';
import { describe, expect, it } from 'vitest';
import { useEmoticons } from './emoticons';

// LAUN-354 review: only a typed space or line break converts, never while an input method composes, and the caret
// stays where the person was typing.

function Box({ on = true }: { on?: boolean }) {
  const [v, setV] = useState('');
  const emo = useEmoticons(on, setV);
  return (
    <textarea aria-label="box" value={v} onChange={emo.onChange} onKeyDown={(e) => void emo.onKeyDown(e)} />
  );
}

/** Puts `value` in the field with the caret at `caret`, then fires the input event the browser would. */
function input(el: HTMLTextAreaElement, value: string, init: InputEventInit, caret = value.length) {
  // The native setter: React's own value tracking would otherwise see no change and send no onChange.
  Object.getOwnPropertyDescriptor(HTMLTextAreaElement.prototype, 'value')!.set!.call(el, value);
  el.setSelectionRange(caret, caret);
  fireEvent.input(el, init);
}
const box = () => screen.getByLabelText('box') as HTMLTextAreaElement;
const SMILE = '\u{1F642}';

describe('what makes an emoticon convert', () => {
  it('a typed space converts and the caret stays after it', () => {
    render(<Box />);
    input(box(), 'a :) ', { inputType: 'insertText', data: ' ' });
    expect(box().value).toBe(`a ${SMILE} `);
    expect(box().selectionStart).toBe(`a ${SMILE} `.length);
  });
  it('a space typed in the middle keeps the caret in the middle', () => {
    render(<Box />);
    const before = 'a :) ';
    input(box(), `${before}tail`, { inputType: 'insertText', data: ' ' }, before.length);
    expect(box().value).toBe(`a ${SMILE} tail`);
    expect(box().selectionStart).toBe(`a ${SMILE} `.length);
  });
  it('a line break converts', () => {
    render(<Box />);
    input(box(), 'a :)\n', { inputType: 'insertLineBreak' });
    expect(box().value).toBe(`a ${SMILE}\n`);
  });
  for (const [name, init] of [
    ['Backspace', { inputType: 'deleteContentBackward' }],
    ['Delete', { inputType: 'deleteContentForward' }],
    ['cut', { inputType: 'deleteByCut' }],
    ['undo', { inputType: 'historyUndo' }],
    ['redo', { inputType: 'historyRedo' }],
    ['paste', { inputType: 'insertFromPaste', data: ' ' }],
    ['drop', { inputType: 'insertFromDrop', data: ' ' }],
    ['a typed letter', { inputType: 'insertText', data: 'x' }],
    ['an IME step', { inputType: 'insertCompositionText', data: ' ' }],
    ['a composing space', { inputType: 'insertText', data: ' ', isComposing: true }],
  ] as [string, InputEventInit][]) {
    it(`${name} leaves an emoticon-like text alone`, () => {
      render(<Box />);
      input(box(), 'a :) ', init);
      expect(box().value).toBe('a :) ');
    });
  }
  it('does nothing when the preference is off', () => {
    render(<Box on={false} />);
    input(box(), 'a :) ', { inputType: 'insertText', data: ' ' });
    expect(box().value).toBe('a :) ');
  });
  it('Backspace right after a conversion puts the emoticon back, with the caret after the space', () => {
    render(<Box />);
    input(box(), 'a :) ', { inputType: 'insertText', data: ' ' });
    fireEvent.keyDown(box(), { key: 'Backspace' });
    expect(box().value).toBe('a :) ');
    expect(box().selectionStart).toBe(5);
  });
});
