import type { Team } from '../../api/types';
import {
  TL_GROUP_LABEL,
  TL_GROUPS,
  TL_PROPS,
  ZOOM_LABEL,
  ZOOMS,
  type TlGroup,
  type TlProp,
  type Zoom,
} from './timeline';
import styles from './timeline.module.css';

/** LAUN-301 (decisions-T92 #5 to #9): zoom, grouping, cycle team and the shown properties. Native controls, so the keyboard works. */
export function TimelineControls({
  zoom,
  onZoom,
  group,
  onGroup,
  cycleTeam,
  onCycleTeam,
  teams,
  show,
  onShow,
  hasDependencyData,
  onToday,
}: {
  zoom: Zoom;
  onZoom: (z: Zoom) => void;
  group: TlGroup;
  onGroup: (g: TlGroup) => void;
  cycleTeam: string;
  onCycleTeam: (key: string) => void;
  /** Teams the person sees that have cycles on. */
  teams: Team[];
  show: TlProp[];
  onShow: (p: TlProp[]) => void;
  hasDependencyData: boolean;
  onToday: () => void;
}) {
  return (
    <div className={styles.controls} role="group" aria-label="Timeline options">
      <div className={styles.seg} role="group" aria-label="Zoom">
        {ZOOMS.map((z) => (
          <button
            key={z}
            type="button"
            className={styles.segBtn}
            aria-pressed={zoom === z}
            onClick={() => onZoom(z)}
          >
            {ZOOM_LABEL[z]}
          </button>
        ))}
      </div>
      <button type="button" className={styles.segBtn} onClick={onToday}>
        Today
      </button>
      <label>
        Group by{' '}
        <select className={styles.select} value={group} onChange={(e) => onGroup(e.target.value as TlGroup)}>
          {TL_GROUPS.map((g) => (
            <option key={g} value={g}>
              {TL_GROUP_LABEL[g]}
            </option>
          ))}
        </select>
      </label>
      <label>
        Cycles{' '}
        <select className={styles.select} value={cycleTeam} onChange={(e) => onCycleTeam(e.target.value)}>
          <option value="">None</option>
          {teams.map((t) => (
            <option key={t.key} value={t.key}>
              {t.name}
            </option>
          ))}
        </select>
      </label>
      <details className={styles.show}>
        <summary className={styles.showSummary}>Show</summary>
        <div className={styles.showList}>
          {TL_PROPS.filter(
            (p) => p.id !== 'dependencies' || hasDependencyData || show.includes('dependencies'),
          ).map((p) => {
            return (
              <label key={p.id}>
                <input
                  type="checkbox"
                  checked={show.includes(p.id)}
                  onChange={(e) =>
                    onShow(e.target.checked ? [...show, p.id] : show.filter((x) => x !== p.id))
                  }
                />{' '}
                {p.label}
              </label>
            );
          })}
        </div>
      </details>
    </div>
  );
}
