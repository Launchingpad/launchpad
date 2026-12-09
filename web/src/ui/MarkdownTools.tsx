import {
  useCallback,
  useId,
  useMemo,
  useRef,
  useState,
  type KeyboardEvent,
  type ReactNode,
  type TextareaHTMLAttributes,
  type RefObject,
  type SyntheticEvent,
} from 'react';
import { flushSync } from 'react-dom';
import {
  applySlash,
  continueList,
  filterSlash,
  insertLink,
  insertTable,
  slashQuery,
  toggleBlock,
  toggleCodeBlock,
  wrapSelection,
  type EditState,
} from '../lib/markdownEdit';
import styles from './markdownTools.module.css';

/**
 * LAUN-290 (decisions-T146): a Markdown toolbar and a `/` slash menu for a plain textarea.
 *
 * The box stays a textarea and the value stays Markdown, so the API, the MCP tools and the move bundle are
 * unchanged and a person who never touches the toolbar sees no difference. Nothing here makes HTML; the
 * render side (lib/markdown.tsx) keeps the one sanitising path.
 */

type Tool = {
  id: string;
  label: string;
  glyph: string;
  cls?: string;
  title?: string;
  run: (s: EditState) => EditState;
};

const TOOLS: readonly (Tool | 'sep')[] = [
  {
    id: 'bold',
    label: 'Bold',
    glyph: 'B',
    cls: styles.bold,
    title: 'Bold (Ctrl+B)',
    run: (s) => wrapSelection(s, '**', '**', 'bold'),
  },
  {
    id: 'italic',
    label: 'Italic',
    glyph: 'I',
    cls: styles.italic,
    title: 'Italic (Ctrl+I)',
    run: (s) => wrapSelection(s, '_', '_', 'italic'),
  },
  {
    id: 'strike',
    label: 'Strikethrough',
    glyph: 'S',
    cls: styles.strike,
    run: (s) => wrapSelection(s, '~~', '~~', 'text'),
  },
  {
    id: 'code',
    label: 'Inline code',
    glyph: '<>',
    cls: styles.mono,
    run: (s) => wrapSelection(s, '`', '`', 'code'),
  },
  { id: 'link', label: 'Link', glyph: 'Link', run: insertLink },
  'sep',
  { id: 'bullet', label: 'Bulleted list', glyph: '•', run: (s) => toggleBlock(s, 'bullet') },
  { id: 'ordered', label: 'Numbered list', glyph: '1.', run: (s) => toggleBlock(s, 'ordered') },
  { id: 'task', label: 'Checklist', glyph: '[ ]', cls: styles.mono, run: (s) => toggleBlock(s, 'task') },
  { id: 'quote', label: 'Quote', glyph: '>', cls: styles.mono, run: (s) => toggleBlock(s, 'quote') },
  { id: 'codeblock', label: 'Code block', glyph: '{ }', cls: styles.mono, run: toggleCodeBlock },
  { id: 'table', label: 'Table', glyph: 'Table', run: insertTable },
];

export interface MarkdownToolsOptions {
  value: string;
  /** The same setter the box already uses, so a draft, an idempotency key or an emoticon rule still sees the change. */
  setValue: (v: string) => void;
  inputRef: RefObject<HTMLTextAreaElement | null>;
  /** True when this Enter would send the text (the submit-key preference): the list is then not continued. */
  isSubmit?: (e: KeyboardEvent<HTMLTextAreaElement>) => boolean;
  disabled?: boolean;
}

export interface MarkdownTools {
  /** Put above the textarea. */
  toolbar: ReactNode;
  /** Put right below the textarea: the slash menu, or nothing. */
  menu: ReactNode;
  /** Call first in the textarea's onKeyDown; true means the key was handled and nothing else should run. */
  onKeyDown: (e: KeyboardEvent<HTMLTextAreaElement>) => boolean;
  /** Spread on the textarea so the menu follows the caret. */
  onSelect: (e: SyntheticEvent<HTMLTextAreaElement>) => void;
  /** Spread on the textarea: the combobox attributes while the menu is open, nothing otherwise. */
  inputProps: TextareaHTMLAttributes<HTMLTextAreaElement>;
}

/**
 * Put `next` in the box. First choice: the browser's own edit command, so Ctrl+Z undoes the change (a direct
 * value write clears the undo stack). It fires the input event, so the box's own onChange and setter see the
 * text. Returns false (and changes nothing) when the command is missing or refuses, e.g. in jsdom.
 */
function editNatively(el: HTMLTextAreaElement, next: EditState): boolean {
  if (typeof document === 'undefined' || typeof document.execCommand !== 'function') return false;
  const old = el.value;
  let a = 0;
  const max = Math.min(old.length, next.value.length);
  while (a < max && old[a] === next.value[a]) a += 1;
  let b = 0;
  while (b < max - a && old[old.length - 1 - b] === next.value[next.value.length - 1 - b]) b += 1;
  const text = next.value.slice(a, next.value.length - b);
  try {
    el.focus();
    el.setSelectionRange(a, old.length - b);
    const ok = text === '' ? document.execCommand('delete') : document.execCommand('insertText', false, text);
    if (ok && el.value === next.value) return true;
  } catch {
    // fall through to the direct write
  }
  return false; // the caller writes the whole value, whatever the command left behind
}

export function useMarkdownTools({
  value,
  setValue,
  inputRef,
  isSubmit,
  disabled,
}: MarkdownToolsOptions): MarkdownTools {
  const menuId = useId();
  const [caret, setCaret] = useState(0);
  const [index, setIndex] = useState(0);
  // The line start of a slash word that the person closed with Escape; it stays closed until they leave that word.
  const [closedAt, setClosedAt] = useState<number | null>(null);
  const [active, setActive] = useState(0);
  const barRef = useRef<HTMLDivElement>(null);

  const slash = useMemo(() => {
    const q = slashQuery(value, caret);
    if (!q || q.from === closedAt) return null;
    const items = filterSlash(q.query);
    return items.length ? { q, items } : null;
  }, [value, caret, closedAt]);

  const apply = useCallback(
    (next: EditState) => {
      const el = inputRef.current;
      if (!el) {
        setValue(next.value);
        return;
      }
      if (!editNatively(el, next)) flushSync(() => setValue(next.value));
      el.focus();
      el.setSelectionRange(next.start, next.end);
      setCaret(next.end);
    },
    [setValue, inputRef],
  );

  const run = useCallback(
    (fn: (s: EditState) => EditState) => {
      const el = inputRef.current;
      if (!el) return;
      apply(fn({ value: el.value, start: el.selectionStart, end: el.selectionEnd }));
    },
    [apply, inputRef],
  );

  /** The slash word at the LIVE caret of the box (a fast key can arrive before the select event). */
  const liveSlash = useCallback(() => {
    const el = inputRef.current;
    if (!el) return slash;
    const q = slashQuery(el.value, el.selectionStart);
    if (!q || q.from === closedAt) return null;
    const items = filterSlash(q.query);
    return items.length ? { q, items } : null;
  }, [inputRef, slash, closedAt]);

  const choose = useCallback(
    (id: string) => {
      const live = liveSlash();
      const el = inputRef.current;
      if (!live || !el) return;
      apply(applySlash(el.value, live.q, id));
    },
    [apply, inputRef, liveSlash],
  );

  const onKeyDown = useCallback(
    (e: KeyboardEvent<HTMLTextAreaElement>): boolean => {
      if (disabled || e.nativeEvent.isComposing || e.keyCode === 229) return false;
      const live = liveSlash();
      const plain = !e.ctrlKey && !e.metaKey && !e.altKey;
      if (live && plain) {
        const n = live.items.length;
        const at = Math.min(index, n - 1);
        if (e.key === 'ArrowDown' || e.key === 'ArrowUp') {
          e.preventDefault();
          setIndex((at + (e.key === 'ArrowDown' ? 1 : n - 1)) % n);
          return true;
        }
        if (e.key === 'Enter' || (e.key === 'Tab' && !e.shiftKey)) {
          e.preventDefault();
          choose(live.items[at]!.id);
          return true;
        }
        if (e.key === 'Escape') {
          e.preventDefault();
          e.stopPropagation();
          setClosedAt(live.q.from);
          return true;
        }
      }
      const k = e.key.toLowerCase();
      if ((e.metaKey || e.ctrlKey) && !e.shiftKey && !e.altKey && (k === 'b' || k === 'i')) {
        e.preventDefault();
        run((s) => (k === 'b' ? wrapSelection(s, '**', '**', 'bold') : wrapSelection(s, '_', '_', 'italic')));
        return true;
      }
      if (e.key === 'Enter' && !e.metaKey && !e.ctrlKey && !e.altKey) {
        if (isSubmit?.(e)) return false; // the box sends: not a new list line
        const el = e.currentTarget;
        const next = continueList({ value: el.value, start: el.selectionStart, end: el.selectionEnd });
        if (next) {
          e.preventDefault();
          apply(next);
          return true;
        }
      }
      return false;
    },
    [apply, choose, disabled, index, isSubmit, liveSlash, run],
  );

  const onSelect = useCallback((e: SyntheticEvent<HTMLTextAreaElement>) => {
    // Read the element now: React clears currentTarget when the handler returns,
    // and the updater below runs later, during render.
    const { selectionStart: pos, value } = e.currentTarget;
    setCaret(pos);
    setIndex(0);
    setClosedAt((c) => (c !== null && slashQuery(value, pos)?.from === c ? c : null));
  }, []);

  const tools = TOOLS.filter((t): t is Tool => t !== 'sep');
  const onBarKey = (e: KeyboardEvent<HTMLDivElement>) => {
    const n = tools.length;
    let next = active;
    if (e.key === 'ArrowRight') next = (active + 1) % n;
    else if (e.key === 'ArrowLeft') next = (active + n - 1) % n;
    else if (e.key === 'Home') next = 0;
    else if (e.key === 'End') next = n - 1;
    else return;
    e.preventDefault();
    setActive(next);
    barRef.current?.querySelectorAll<HTMLButtonElement>('button')[next]?.focus();
  };

  let seen = -1;
  const toolbar = (
    <div ref={barRef} className={styles.toolbar} role="toolbar" aria-label="Formatting" onKeyDown={onBarKey}>
      {TOOLS.map((t, i) => {
        if (t === 'sep') return <span key={`sep${i}`} className={styles.sep} aria-hidden="true" />;
        seen += 1;
        const n = seen;
        return (
          <button
            key={t.id}
            type="button"
            className={`${styles.btn} ${t.cls ?? ''}`}
            aria-label={t.label}
            title={t.title ?? t.label}
            tabIndex={n === active ? 0 : -1}
            disabled={disabled}
            onMouseDown={(e) => e.preventDefault()}
            onFocus={() => setActive(n)}
            onClick={() => run(t.run)}
          >
            {t.glyph}
          </button>
        );
      })}
    </div>
  );

  const at = slash ? Math.min(index, slash.items.length - 1) : 0;
  const menu = slash ? (
    <>
      <p className="sr-only" role="status">
        {slash.items.length} insert commands. Arrow keys choose, Enter inserts, Escape closes.
      </p>
      <ul id={menuId} className={styles.menu} role="listbox" aria-label="Insert">
        {slash.items.map((c, i) => (
          <li
            key={c.id}
            id={`${menuId}-${c.id}`}
            role="option"
            aria-selected={i === at}
            ref={(node) => {
              // Keep the active option visible in the scrolling list (jsdom has no scrollIntoView).
              if (node && i === at && typeof node.scrollIntoView === 'function')
                node.scrollIntoView({ block: 'nearest' });
            }}
            className={styles.option}
            onMouseDown={(e) => e.preventDefault()}
            onClick={() => choose(c.id)}
          >
            <span>{c.label}</span>
            <span className={styles.optionHint} aria-hidden="true">
              {c.hint}
            </span>
          </li>
        ))}
      </ul>
    </>
  ) : null;

  const inputProps: TextareaHTMLAttributes<HTMLTextAreaElement> = slash
    ? {
        role: 'combobox',
        'aria-expanded': true,
        'aria-haspopup': 'listbox',
        'aria-controls': menuId,
        'aria-activedescendant': `${menuId}-${slash.items[at]!.id}`,
      }
    : {};

  return { toolbar, menu, onKeyDown, onSelect, inputProps };
}
