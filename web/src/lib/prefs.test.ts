import { afterEach, describe, expect, it } from 'vitest';
import {
  applyDisplayPrefs,
  DEFAULT_PREFS,
  homePath,
  isSubmitKey,
  personHint,
  personName,
  weekdayOrder,
  withPrefs,
} from './prefs';

// LAUN-297 (decisions-T65-account-preferences.md): the pure helpers of the account preferences.

const key = (o: Partial<Parameters<typeof isSubmitKey>[0]> = {}) => ({
  key: 'Enter',
  metaKey: false,
  ctrlKey: false,
  shiftKey: false,
  ...o,
});

describe('personName', () => {
  const p = { name: 'Chen Li', username: 'chen' };
  it('shows the full name or the username, and falls back to the other', () => {
    expect(personName(p, 'full')).toBe('Chen Li');
    expect(personName(p, 'username')).toBe('chen');
    expect(personName({ name: '', username: 'chen' }, 'full')).toBe('chen');
    expect(personName({ name: 'Chen Li' }, 'username')).toBe('Chen Li');
    expect(personName(null, 'full')).toBe('');
  });
  it('hints with the other form', () => {
    expect(personHint(p, 'full')).toBe('chen');
    expect(personHint(p, 'username')).toBe('Chen Li');
  });
});

describe('homePath', () => {
  it('maps each view, and a team key the org lacks falls back to the default', () => {
    expect(homePath('issues', [])).toBe('issues');
    expect(homePath('my-issues', [])).toBe('my-issues');
    expect(homePath('inbox', [])).toBe('inbox');
    expect(homePath('projects', [])).toBe('projects');
    expect(homePath('team:ORB', ['ORB'])).toBe('team/ORB');
    expect(homePath('team:XYZ', ['ORB'])).toBe('issues');
  });
});

describe('weekdayOrder', () => {
  it('starts on the chosen day', () => {
    expect(weekdayOrder(0)).toEqual([0, 1, 2, 3, 4, 5, 6]);
    expect(weekdayOrder(1)).toEqual([1, 2, 3, 4, 5, 6, 0]);
    expect(weekdayOrder(6)).toEqual([6, 0, 1, 2, 3, 4, 5]);
  });
});

describe('isSubmitKey', () => {
  it('mod-enter: only Cmd or Ctrl plus Enter sends', () => {
    expect(isSubmitKey(key(), 'mod-enter')).toBe(false);
    expect(isSubmitKey(key({ metaKey: true }), 'mod-enter')).toBe(true);
    expect(isSubmitKey(key({ ctrlKey: true }), 'mod-enter')).toBe(true);
    expect(isSubmitKey(key({ key: 'a', ctrlKey: true }), 'mod-enter')).toBe(false);
  });
  it('enter: Enter sends, Shift plus Enter does not, Cmd or Ctrl plus Enter still does', () => {
    expect(isSubmitKey(key(), 'enter')).toBe(true);
    expect(isSubmitKey(key({ shiftKey: true }), 'enter')).toBe(false);
    expect(isSubmitKey(key({ metaKey: true }), 'enter')).toBe(true);
  });
  it('never while an input method composes', () => {
    expect(isSubmitKey(key({ isComposing: true }), 'enter')).toBe(false);
    expect(isSubmitKey(key({ keyCode: 229, metaKey: true }), 'mod-enter')).toBe(false);
  });
});

describe('withPrefs', () => {
  it('fills the defaults and keeps what is stored', () => {
    expect(withPrefs(undefined)).toEqual(DEFAULT_PREFS);
    const p = withPrefs({ ...DEFAULT_PREFS, theme: 'paper', whatsNewSeen: 'e1' }, { homeView: 'inbox' });
    expect(p).toMatchObject({ theme: 'paper', whatsNewSeen: 'e1', homeView: 'inbox' });
  });
});

describe('applyDisplayPrefs', () => {
  const el = document.documentElement;
  afterEach(() => {
    applyDisplayPrefs({ fontSize: 'default', underlineLinks: false, pointerCursor: false });
  });
  it('sets the attributes and the first-paint mirror; the default sets none', () => {
    applyDisplayPrefs({ fontSize: 'large', underlineLinks: true, pointerCursor: true });
    expect(el.getAttribute('data-font-size')).toBe('large');
    expect(el.hasAttribute('data-underline-links')).toBe(true);
    expect(el.hasAttribute('data-pointer')).toBe(true);
    expect(localStorage.getItem('launchpad-font-size')).toBe('large');
    applyDisplayPrefs({ fontSize: 'default', underlineLinks: false, pointerCursor: false });
    expect(el.hasAttribute('data-font-size')).toBe(false);
    expect(el.hasAttribute('data-underline-links')).toBe(false);
    expect(el.hasAttribute('data-pointer')).toBe(false);
    expect(localStorage.getItem('launchpad-font-size')).toBeNull();
  });
});
