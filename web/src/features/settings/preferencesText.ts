// LAUN-297 (decisions-T65-account-preferences.md): the words of Settings > Preferences and of the display
// controls on Settings > Appearance.

export const PREFERENCES_LEAD =
  'How Launchpad behaves for you. These choices follow you to every device and organisation.';

export const HOME_BASE: { value: string; label: string }[] = [
  { value: 'issues', label: 'All issues' },
  { value: 'my-issues', label: 'My issues' },
  { value: 'inbox', label: 'Inbox' },
  { value: 'projects', label: 'Projects' },
];

export const WEEK_OPTIONS: { value: number; label: string }[] = [
  { value: 0, label: 'Sunday' },
  { value: 1, label: 'Monday' },
  { value: 6, label: 'Saturday' },
];

export const DATE_FORMAT_OPTIONS: { value: string; label: string }[] = [
  { value: 'iso', label: 'YYYY-MM-DD (2026-11-19)' },
  { value: 'dmy', label: 'DD/MM/YYYY (19/11/2026)' },
  { value: 'mdy', label: 'MM/DD/YYYY (11/19/2026)' },
];

export const NAME_OPTIONS: { value: string; label: string }[] = [
  { value: 'full', label: 'Full names' },
  { value: 'username', label: 'Usernames' },
];

export const SUBMIT_OPTIONS: { value: string; label: string }[] = [
  { value: 'mod-enter', label: 'Cmd or Ctrl plus Enter' },
  { value: 'enter', label: 'Enter (Shift plus Enter is a new line)' },
];

export const FONT_OPTIONS: { value: string; label: string }[] = [
  { value: 'small', label: 'Small' },
  { value: 'default', label: 'Default' },
  { value: 'large', label: 'Large' },
];

export const SUBMIT_HINT_PHONE =
  'On a phone keyboard there is no Shift key, so with "Enter" you cannot start a new line. Keep "Cmd or Ctrl plus Enter" there.';

export const SAVE_FAILED = 'Could not save the preference. The old value is shown again.';

// LAUN-354 (decisions-T115-preferences-density-time.md)
export const DENSITY_OPTIONS: { value: string; label: string }[] = [
  { value: 'default', label: 'Default' },
  { value: 'compact', label: 'Compact (shorter rows)' },
];

export const TIME_OPTIONS: { value: string; label: string }[] = [
  { value: 'auto', label: 'Follow my browser' },
  { value: '12h', label: '12 hours (2:05 PM)' },
  { value: '24h', label: '24 hours (14:05)' },
];

export const ZONE_AUTO = 'auto';
export const ZONE_HINT =
  'Dates in the web app use this zone. Emails and other messages from the server do not use it yet.';
export const EMOTICON_HINT =
  'Typing :) or <3 and a space in a comment or description turns it into an emoji. Backspace right after puts the text back. Code is never changed.';
