import { useEffect } from 'react';
import { useAddFavorite, useFavoriteOf, useRemoveFavorite } from '../../api/favorites';
import type { FavoriteKind } from '../../api/types';
import { isTypingTarget, modalOpen } from '../../lib/hotkeys';
import { IconStar } from '../../ui/Icons';
import ui from '../../styles/ui.module.css';

/**
 * LAUN-252: the star in a project or team header. It adds or removes the caller's favorite; Alt+F does the same
 * while the star is on the page. The shortcut is matched on the physical key, because Option+F types another
 * character on a Mac.
 */
export function FavoriteStar({
  kind,
  targetId,
  name,
}: {
  kind: FavoriteKind;
  targetId: string;
  name: string;
}) {
  const fav = useFavoriteOf(kind, targetId);
  const add = useAddFavorite();
  const remove = useRemoveFavorite();
  const pending = add.isPending || remove.isPending;
  const toggle = () => (fav ? remove.mutate(fav.id) : add.mutate({ kind, targetId }));
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (e.defaultPrevented || !e.altKey || e.ctrlKey || e.metaKey || e.code !== 'KeyF') return;
      // Not while typing, in a panel that owns its keys, on a held key, or with Shift; and not while a change is
      // in flight (a second toggle would send the same change twice).
      if (e.repeat || e.shiftKey || pending || modalOpen() || isTypingTarget(e.target)) return;
      if (e.target instanceof HTMLElement && e.target.closest('[data-no-hotkeys]')) return;
      e.preventDefault();
      toggle();
    };
    document.addEventListener('keydown', onKey);
    return () => document.removeEventListener('keydown', onKey);
    // toggle reads the latest favorite on every render; re-binding per render is cheap.
  });
  return (
    <button
      type="button"
      className={`${ui.btn} ${ui.ghost} ${ui.icon}`}
      aria-label={`Favorite ${name}`}
      aria-pressed={fav !== undefined}
      title={`${fav ? 'Remove from favorites' : 'Add to favorites'} (Alt+F)`}
      disabled={pending}
      onClick={toggle}
    >
      <IconStar filled={fav !== undefined} />
    </button>
  );
}
