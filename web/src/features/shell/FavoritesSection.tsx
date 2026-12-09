import { useState } from 'react';
import { NavLink } from 'react-router-dom';
import { moveId, useFavorites, useOrderFavorites, useRemoveFavorite } from '../../api/favorites';
import { useOrgSlug } from '../../api/org';
import type { Favorite } from '../../api/types';
import { Logo } from '../../ui/Logo';
import { IconClose } from '../../ui/Icons';
import styles from './shell.module.css';

export const favoritePath = (org: string, f: Pick<Favorite, 'kind' | 'targetId' | 'key'>): string =>
  f.kind === 'team' ? `/${org}/team/${f.key ?? ''}` : `/${org}/projects/${f.targetId}`;

/**
 * LAUN-252: the Favorites section above the teams. Hidden while there is none. Drag a row to reorder it (the
 * keyboard: Alt+Shift+Up and Alt+Shift+Down on the row's link); the X removes it on hover or focus.
 */
export function FavoritesSection({ link }: { link: (s: { isActive: boolean }) => string }) {
  const org = useOrgSlug();
  const q = useFavorites();
  const order = useOrderFavorites();
  const remove = useRemoveFavorite();
  const [dragging, setDragging] = useState<string | null>(null);
  const [said, setSaid] = useState('');
  const items = q.data ?? [];
  if (items.length === 0) return null;
  const ids = items.map((f) => f.id);
  const move = (id: string, to: number, announce = false) => {
    const next = moveId(ids, ids.indexOf(id), to);
    if (next === ids) return;
    order.mutate(next);
    if (announce) {
      const f = items.find((x) => x.id === id);
      setSaid(`Moved ${f?.name ?? 'favorite'} to position ${to + 1} of ${ids.length}`);
    }
  };
  return (
    <section aria-label="Favorites">
      <div className={styles.section}>Favorites</div>
      <div role="status" aria-live="polite" className="sr-only">
        {said}
      </div>
      {items.map((f, i) => (
        <div
          key={f.id}
          className={`${styles.teamRow} ${styles.teamRowMenu} ${dragging === f.id ? styles.dragging : ''}`}
          draggable
          onDragStart={(e) => {
            setDragging(f.id);
            e.dataTransfer.effectAllowed = 'move';
            e.dataTransfer.setData('text/plain', f.id); // Firefox starts no drag without data
          }}
          onDragOver={(e) => {
            if (dragging) e.preventDefault();
          }}
          onDrop={(e) => {
            e.preventDefault();
            if (dragging) move(dragging, i);
            setDragging(null);
          }}
          onDragEnd={() => setDragging(null)}
        >
          <NavLink
            to={favoritePath(org, f)}
            end
            className={link}
            onKeyDown={(e) => {
              if (e.altKey && e.shiftKey && (e.key === 'ArrowUp' || e.key === 'ArrowDown')) {
                e.preventDefault();
                move(f.id, i + (e.key === 'ArrowUp' ? -1 : 1), true);
              }
            }}
          >
            {f.kind === 'team' ? (
              <>
                <span className={styles.key}>{f.key}</span> <span className={styles.teamName}>{f.name}</span>
              </>
            ) : (
              <>
                <Logo name={f.name} emoji={f.emoji} size={16} decorative />
                <span className={styles.teamName}>{f.name}</span>
              </>
            )}
          </NavLink>
          <div className={styles.teamMore}>
            <button
              type="button"
              className={styles.teamMoreBtn}
              aria-label={`Remove ${f.name} from favorites`}
              onClick={() => remove.mutate(f.id)}
            >
              <IconClose />
            </button>
          </div>
        </div>
      ))}
    </section>
  );
}
