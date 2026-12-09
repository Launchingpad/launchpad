import { FORMATS_KEY, setDisplayFormats } from './time';
import type {
  DateFormat,
  Density,
  FirstDayOfWeek,
  FontSize,
  HomeView,
  NameDisplay,
  SubmitKey,
  TimeFormat,
  UserPreferences,
} from '../api/types';

// LAUN-297 (docs/internal/decisions-T65-account-preferences.md): the account preferences of the person and the
// pure helpers that apply them. The server holds the values (GET/PUT /me/preferences); the defaults here are the
// server's defaults and today's behaviour, so a failed or pending GET changes nothing.

export const DEFAULT_PREFS: Omit<UserPreferences, 'whatsNewSeen'> = {
  theme: 'linear',
  homeView: 'issues',
  firstDayOfWeek: 0,
  nameDisplay: 'full',
  submitKey: 'mod-enter',
  autoAssignNew: false,
  autoAssignStart: false,
  fontSize: 'default',
  underlineLinks: false,
  pointerCursor: false,
  dateFormat: 'iso',
  convertEmoticons: false,
  density: 'default',
  timeFormat: 'auto',
  timeZone: 'auto',
};

/** The stored preferences with every missing field at its default, then `patch` on top. */
export function withPrefs(
  old: UserPreferences | undefined,
  patch: Partial<UserPreferences> = {},
): UserPreferences {
  return { ...DEFAULT_PREFS, ...old, ...patch } as UserPreferences;
}

/** A person shown by name or by username (decisions-T65 #5). Falls back to the other when one is empty. */
export function personName(
  p: { name?: string; username?: string } | null | undefined,
  mode: NameDisplay,
): string {
  if (!p) return '';
  const full = p.name?.trim() ?? '';
  const user = p.username?.trim() ?? '';
  return mode === 'username' ? user || full : full || user;
}

/** The hint under a name in a picker: the other form, so both stay searchable and visible. */
export function personHint(p: { name?: string; username?: string }, mode: NameDisplay): string {
  return mode === 'username' ? (p.name ?? '') : (p.username ?? '');
}

/**
 * Where the app opens, as a path inside the org. `teams` are the org's team keys; a `team:KEY` the org does not
 * have falls back to the default list (the preference is per person, the keys are per org).
 */
export function homePath(home: HomeView, teams: readonly string[]): string {
  switch (home) {
    case 'my-issues':
      return 'my-issues';
    case 'inbox':
      return 'inbox';
    case 'projects':
      return 'projects';
    case 'issues':
      return 'issues';
    default: {
      const key = home.slice('team:'.length);
      return teams.includes(key) ? `team/${key}` : 'issues';
    }
  }
}

/** The weekdays in the person's order, as indexes 0 (Sunday) to 6 (Saturday). */
export function weekdayOrder(first: FirstDayOfWeek): number[] {
  return Array.from({ length: 7 }, (_, i) => (first + i) % 7);
}

/**
 * Does this key press send the form? `mod-enter`: Cmd or Ctrl plus Enter. `enter`: Enter alone, and Shift plus
 * Enter stays a new line; Cmd or Ctrl plus Enter still sends, so a habit does not lose text (decisions-T65 #6).
 * Never while an input method is composing.
 */
export function isSubmitKey(
  e: {
    key: string;
    metaKey: boolean;
    ctrlKey: boolean;
    altKey?: boolean;
    shiftKey: boolean;
    isComposing?: boolean;
    keyCode?: number;
  },
  mode: SubmitKey,
): boolean {
  if (e.key !== 'Enter' || e.isComposing || e.keyCode === 229) return false;
  if (e.metaKey || e.ctrlKey) return true;
  return mode === 'enter' && !e.shiftKey && !e.altKey;
}

// ---------- the display preferences that live on <html> (like the look of decisions-T42 #6) ----------
// public/theme-init.js reads the same keys before the first paint, so a saved choice does not flash.

export const FONT_KEY = 'launchpad-font-size';
export const UNDERLINE_KEY = 'launchpad-underline-links';
export const POINTER_KEY = 'launchpad-pointer-cursor';

export const DENSITY_KEY = 'launchpad-density';

export function applyDisplayPrefs(p: {
  fontSize: FontSize;
  underlineLinks: boolean;
  pointerCursor: boolean;
  density?: Density;
}): void {
  const el = document.documentElement;
  const set = (attr: string, key: string, on: boolean, value = '') => {
    if (on) el.setAttribute(attr, value);
    else el.removeAttribute(attr);
    try {
      if (on) localStorage.setItem(key, value || '1');
      else localStorage.removeItem(key);
    } catch {
      /* storage blocked: the next load starts plain until the server answers */
    }
  };
  set('data-font-size', FONT_KEY, p.fontSize !== 'default', p.fontSize);
  set('data-underline-links', UNDERLINE_KEY, p.underlineLinks);
  set('data-pointer', POINTER_KEY, p.pointerCursor);
  // LAUN-354 (decisions-T115 #5): compact rows.
  set('data-density', DENSITY_KEY, p.density === 'compact', 'compact');
}

// ---------- date and time (decisions-T115 #6): the formats are mirrored in localStorage and read by lib/time.ts ----------

/** Tells lib/time.ts the person's date format, time format and zone, and remembers them for the next load. */
export function applyDateFormats(p: {
  dateFormat: DateFormat;
  timeFormat: TimeFormat;
  timeZone: string;
}): void {
  setDisplayFormats(p);
  try {
    if (p.dateFormat === 'iso' && p.timeFormat === 'auto' && p.timeZone === 'auto')
      localStorage.removeItem(FORMATS_KEY);
    else localStorage.setItem(FORMATS_KEY, JSON.stringify(p));
  } catch {
    /* storage blocked: the next load shows the browser's formats until the server answers */
  }
}

/** The zone names the browser knows, for the Preferences select; a short fallback list on an old browser. */
export function zoneNames(): string[] {
  const f = (Intl as unknown as { supportedValuesOf?: (k: string) => string[] }).supportedValuesOf;
  try {
    const all = f?.('timeZone');
    if (all?.length) return all.includes('UTC') ? all : ['UTC', ...all];
  } catch {
    /* fall through */
  }
  return [
    'UTC',
    'Europe/London',
    'Europe/Paris',
    'America/New_York',
    'America/Los_Angeles',
    'Asia/Tokyo',
    'Australia/Sydney',
  ];
}
