import type { Initiative, InitiativeUpdateHealth } from '../../api/initiatives';
import styles from './initiatives.module.css';

export const INITIATIVE_HEALTH_LABEL: Record<InitiativeUpdateHealth, string> = {
  on_track: 'On track',
  at_risk: 'At risk',
  off_track: 'Off track',
};
export const INITIATIVE_HEALTHS: InitiativeUpdateHealth[] = ['on_track', 'at_risk', 'off_track'];

/** The health of the latest update as a pill (words, not only colour). No update: "No update" (gray). */
export function InitiativeHealth({ health }: { health: InitiativeUpdateHealth | null }) {
  return (
    <span className={`${styles.health} ${styles[`health_${health ?? 'none'}`] ?? ''}`}>
      {health ? INITIATIVE_HEALTH_LABEL[health] : 'No update'}
    </span>
  );
}

/** "1 on track, 1 at risk, 2 no update": the active projects by the health of their latest update. */
export function projectHealthSummary(rollup: Initiative['rollup']): string {
  const h = rollup.projectHealth;
  const parts: [number, string][] = [
    [h.onTrack, 'on track'],
    [h.atRisk, 'at risk'],
    [h.offTrack, 'off track'],
    [h.none, 'no update'],
  ];
  const text = parts.filter(([n]) => n > 0).map(([n, w]) => `${n} ${w}`);
  return text.length ? text.join(', ') : 'No active projects';
}
