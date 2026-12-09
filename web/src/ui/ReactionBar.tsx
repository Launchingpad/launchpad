import { useEffect, useId, useRef, useState } from 'react';
import type { ReactionGroup } from '../api/types';
import { useToggleReaction, type ReactionTarget } from '../api/reactions';
import { errorMessage } from '../api/errors';
import { useMyPrefs } from '../api/queries';
import { personName } from '../lib/prefs';
import type { NameDisplay } from '../api/types';
import { useAuthedSession } from '../features/auth/session';
import { looksLikeOneEmoji } from '../features/projects/ProjectEmojiField';
import styles from './reactionBar.module.css';

/** The quick set of the picker. Each is one emoji of at most 32 bytes; the name is the button's label. */
export const QUICK_REACTIONS: readonly { emoji: string; name: string }[] = [
  { emoji: '👍', name: 'Thumbs up' },
  { emoji: '👎', name: 'Thumbs down' },
  { emoji: '❤️', name: 'Heart' },
  { emoji: '🎉', name: 'Party popper' },
  { emoji: '😄', name: 'Grinning face' },
  { emoji: '😕', name: 'Confused face' },
  { emoji: '🚀', name: 'Rocket' },
  { emoji: '👀', name: 'Eyes' },
];

function who(g: ReactionGroup, mode: NameDisplay): string {
  return g.users.map((u) => personName(u, mode)).join(', ');
}

/** The stored form (decisions-T48 #4): no variation selector, so "❤", "❤️" and "❤︎" are one reaction. */
export const canon = (e: string): string => e.replace(/[\uFE0E\uFE0F]/g, '');

/** The form to draw: U+FE0F after a pictograph that is a text symbol by default, so "❤" shows as an emoji. */
export const shown = (e: string): string =>
  canon(e)
    .replace(/\p{Extended_Pictographic}/gu, (c) => (/\p{Emoji_Presentation}/u.test(c) ? c : `${c}\uFE0F`))
    .replace(/([0-9#*])\u20E3/g, '$1\uFE0F\u20E3');

/**
 * The emoji reactions of one issue, comment or project update (LAUN-260): a pill per emoji with its count (pressed
 * when you reacted; a click toggles your own reaction), the names of those who reacted on hover and for a screen
 * reader, and an "Add reaction" picker. `groups` come from the read of the target. Humans and agents both react.
 * Focus: the picker takes focus when it opens; Escape or a pick returns it to "Add reaction"; focus that leaves the
 * picker closes it.
 */
export function ReactionBar({
  target,
  groups,
  label = 'Reactions',
  disabled,
}: {
  target: ReactionTarget;
  groups: ReactionGroup[] | undefined;
  label?: string;
  disabled?: boolean;
}) {
  const { user } = useAuthedSession();
  const toggle = useToggleReaction(target);
  const { nameDisplay } = useMyPrefs();
  const [open, setOpen] = useState(false);
  const [other, setOther] = useState('');
  const [error, setError] = useState<string | null>(null);
  const root = useRef<HTMLDivElement>(null);
  const addBtn = useRef<HTMLButtonElement>(null);
  const picker = useRef<HTMLDivElement>(null);
  const otherId = useId();
  const list = groups ?? [];
  const mine = (emoji: string) =>
    list.some((g) => canon(g.emoji) === canon(emoji) && g.users.some((u) => u.id === user.id));

  // A click outside closes the picker.
  useEffect(() => {
    if (!open) return;
    const onDown = (e: MouseEvent) => {
      if (root.current && !root.current.contains(e.target as Node)) setOpen(false);
    };
    document.addEventListener('mousedown', onDown);
    return () => document.removeEventListener('mousedown', onDown);
  }, [open]);

  // The picker takes focus when it opens.
  useEffect(() => {
    if (open) picker.current?.querySelector<HTMLElement>('button')?.focus();
  }, [open]);

  function close(returnFocus: boolean) {
    setOpen(false);
    if (returnFocus) addBtn.current?.focus();
  }

  function react(emoji: string, add: boolean) {
    setError(null);
    toggle.mutate(
      { emoji: canon(emoji), add },
      { onError: (e) => setError(errorMessage(e) || 'Could not save the reaction.') },
    );
  }

  if (list.length === 0 && disabled) return null;
  return (
    <div
      ref={root}
      className={styles.bar}
      role="group"
      aria-label={label}
      onKeyDown={(e) => {
        if (e.key === 'Escape' && open) {
          e.stopPropagation();
          close(true);
        }
      }}
    >
      {list.map((g) => {
        const own = mine(g.emoji);
        return (
          <button
            key={g.emoji}
            type="button"
            className={`${styles.pill} ${own ? styles.mine : ''}`}
            aria-pressed={own}
            aria-label={`${shown(g.emoji)} ${g.count}: ${who(g, nameDisplay)}. ${own ? 'Remove your reaction' : 'Add your reaction'}`}
            title={who(g, nameDisplay)}
            disabled={disabled}
            onClick={() => react(g.emoji, !own)}
          >
            <span aria-hidden="true">{shown(g.emoji)}</span>
            <span className={styles.count} aria-hidden="true">
              {g.count}
            </span>
          </button>
        );
      })}
      {!disabled && (
        <button
          ref={addBtn}
          type="button"
          className={`${styles.pill} ${styles.add}`}
          aria-label="Add reaction"
          aria-expanded={open}
          onClick={() => setOpen((v) => !v)}
        >
          <span aria-hidden="true">☺+</span>
        </button>
      )}
      {open && (
        <div
          ref={picker}
          className={styles.picker}
          role="group"
          aria-label="Pick an emoji"
          onBlur={(e) => {
            const next = e.relatedTarget as Node | null;
            // Focus that moves to "Add reaction" is its own click (a toggle); anywhere else outside closes.
            if (next && (picker.current?.contains(next) || next === addBtn.current)) return;
            setOpen(false);
          }}
        >
          {QUICK_REACTIONS.map(({ emoji, name }) => (
            <button
              key={emoji}
              type="button"
              className={styles.pick}
              aria-label={name}
              aria-pressed={mine(emoji)}
              onClick={() => {
                react(emoji, !mine(emoji));
                close(true);
              }}
            >
              <span aria-hidden="true">{emoji}</span>
            </button>
          ))}
          <form
            className={styles.other}
            onSubmit={(e) => {
              e.preventDefault();
              const v = other.trim();
              if (!looksLikeOneEmoji(v)) {
                setError('Use one emoji.');
                return;
              }
              react(v, !mine(v)); // the same toggle as the pill: an emoji you used is taken off
              setOther('');
              close(true);
            }}
          >
            <label className="sr-only" htmlFor={otherId}>
              Other emoji
            </label>
            <input
              id={otherId}
              className={styles.otherInput}
              value={other}
              placeholder="Other…"
              maxLength={32}
              autoComplete="off"
              onChange={(e) => setOther(e.target.value)}
            />
          </form>
        </div>
      )}
      {error && (
        <p role="alert" className={styles.error}>
          {error}
        </p>
      )}
    </div>
  );
}
