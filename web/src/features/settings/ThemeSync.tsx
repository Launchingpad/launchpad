import { useEffect } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { adoptOtherTabTheme, useMyPreferences } from '../../api/queries';
import { applyDateFormats, applyDisplayPrefs, DEFAULT_PREFS } from '../../lib/prefs';
import { applyLook, isLook, onOtherTabLook } from '../../lib/theme';

/**
 * LAUN-235 (decisions-T42-themes.md): shows the theme the server holds for the person. theme-init.js already
 * painted the look this browser remembered; when the server answers with another (chosen on another device),
 * the page switches once and the browser remembers the new one. The Appearance page changes the same cached
 * value, so a choice there and a revert after a refused save both pass through here.
 */
export function ThemeSync() {
  const qc = useQueryClient();
  const data = useMyPreferences().data;
  const theme = data?.theme;
  // LAUN-242: another tab's choice also updates the cached value, so a failed save here goes back to it.
  useEffect(() => onOtherTabLook((l) => adoptOtherTabTheme(qc, l)), [qc]);
  useEffect(() => {
    if (isLook(theme)) applyLook(theme);
  }, [theme]);
  // LAUN-297: font size, underlined links and pointer cursor (decisions-T65 #8); only once the server has answered,
  // so the browser's remembered values stay while the GET is pending or refused.
  const font = data?.fontSize ?? DEFAULT_PREFS.fontSize;
  const underline = data?.underlineLinks ?? DEFAULT_PREFS.underlineLinks;
  const pointer = data?.pointerCursor ?? DEFAULT_PREFS.pointerCursor;
  const loaded = data !== undefined;
  // LAUN-354 (decisions-T115): compact rows, and the date and time formats lib/time.ts reads.
  const density = data?.density ?? DEFAULT_PREFS.density;
  const dateFormat = data?.dateFormat ?? DEFAULT_PREFS.dateFormat;
  const timeFormat = data?.timeFormat ?? DEFAULT_PREFS.timeFormat;
  const timeZone = data?.timeZone ?? DEFAULT_PREFS.timeZone;
  useEffect(() => {
    if (loaded)
      applyDisplayPrefs({ fontSize: font, underlineLinks: underline, pointerCursor: pointer, density });
  }, [loaded, font, underline, pointer, density]);
  useEffect(() => {
    if (loaded) applyDateFormats({ dateFormat, timeFormat, timeZone });
  }, [loaded, dateFormat, timeFormat, timeZone]);
  return null;
}
