import { useMyPrefs } from '../api/queries';
import { formatDay } from '../features/projects/projects';

/** `formatDay` in the person's date format (LAUN-376, decisions-T128 #1). */
export function useFormatDay(): (day: string | null | undefined) => string {
  const fmt = useMyPrefs().dateFormat;
  return (day) => formatDay(day, fmt);
}
