import styles from '../styles/ui.module.css';

function hue(s: string): number {
  let h = 0;
  for (let i = 0; i < s.length; i++) h = (h * 31 + s.charCodeAt(i)) % 360;
  return h;
}

/**
 * `handle` (LAUN-356): the Terminal theme draws "@username" in place of the initials. Only a place with room for it
 * (an issue row, a board card) sets it. The avatar is decoration (aria-hidden); the person's name stays in the
 * text next to it, so no accessible name changes.
 */
export function Avatar({ name, username, handle }: { name: string; username?: string; handle?: boolean }) {
  const initials = name
    .split(/\s+/)
    .filter(Boolean)
    .slice(0, 2)
    .map((p) => p[0]!.toUpperCase())
    .join('');
  return (
    <span
      className={handle && username ? `${styles.avatar} ${styles.handle}` : styles.avatar}
      data-handle={handle && username ? username : undefined}
      style={{ background: `hsl(${hue(username ?? name)} 70% 82%)` }}
      aria-hidden="true"
    >
      {initials || '?'}
    </span>
  );
}
