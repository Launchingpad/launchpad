import { afterEach, describe, expect, it, vi } from 'vitest';
import { act, render, screen } from '@testing-library/react';
import { applyDateFormats } from './prefs';
import { DEFAULT_FORMATS, FORMATS_KEY, fullDate, mediumDate, shortDate, useDisplayFormats } from './time';

// LAUN-354 (decisions-T115 #6): the date and time formats and the time zone.

const iso = '2026-11-20T23:05:00Z';
afterEach(() => {
  applyDateFormats({ dateFormat: 'iso', timeFormat: 'auto', timeZone: 'auto' });
  localStorage.clear();
});

describe('date and time formats', () => {
  it('the defaults are the browser output, as before', () => {
    expect(DEFAULT_FORMATS).toEqual({ dateFormat: 'iso', timeFormat: 'auto', timeZone: 'auto' });
    expect(fullDate(iso)).toBe(new Date(iso).toLocaleString());
    expect(mediumDate(iso)).toBe(
      new Date(iso).toLocaleString(undefined, { dateStyle: 'medium', timeStyle: 'short' }),
    );
    expect(shortDate(iso)).toBe(
      new Date(iso).toLocaleDateString('en-GB', { day: 'numeric', month: 'short', year: 'numeric' }),
    );
  });
  it('applies the zone: the same instant is another day in Tokyo', () => {
    applyDateFormats({ dateFormat: 'dmy', timeFormat: '24h', timeZone: 'Asia/Tokyo' });
    expect(fullDate(iso)).toBe('21/11/2026 08:05');
    applyDateFormats({ dateFormat: 'dmy', timeFormat: '24h', timeZone: 'America/New_York' });
    expect(fullDate(iso)).toBe('20/11/2026 18:05');
  });
  it('dmy and mdy change the date part, iso keeps the browser date; the time reads two ways', () => {
    applyDateFormats({ dateFormat: 'dmy', timeFormat: '12h', timeZone: 'UTC' });
    expect(fullDate(iso)).toMatch(/^20\/11\/2026 11:05\s?PM$/);
    applyDateFormats({ dateFormat: 'mdy', timeFormat: '24h', timeZone: 'UTC' });
    expect(fullDate(iso)).toBe('11/20/2026 23:05');
    expect(shortDate(iso)).toBe('11/20/2026');
    expect(mediumDate(iso)).toBe('11/20/2026 23:05');
  });
  it('a zone alone keeps the card date style', () => {
    applyDateFormats({ dateFormat: 'iso', timeFormat: 'auto', timeZone: 'Asia/Tokyo' });
    expect(shortDate(iso)).toBe('21 Nov 2026');
  });
  it('an unknown zone falls back to the browser zone, never throws', () => {
    applyDateFormats({ dateFormat: 'dmy', timeFormat: 'auto', timeZone: 'Mars/Olympus' });
    expect(fullDate(iso)).toMatch(/^2[01]\/11\/2026 /);
  });
  it('remembers the choice for the next load and forgets it when all are the defaults', () => {
    applyDateFormats({ dateFormat: 'dmy', timeFormat: 'auto', timeZone: 'auto' });
    expect(JSON.parse(localStorage.getItem(FORMATS_KEY)!)).toMatchObject({ dateFormat: 'dmy' });
    applyDateFormats({ dateFormat: 'iso', timeFormat: 'auto', timeZone: 'auto' });
    expect(localStorage.getItem(FORMATS_KEY)).toBeNull();
  });
  it('empty or bad dates give an empty string', () => {
    expect(fullDate(null)).toBe('');
    expect(fullDate('nope')).toBe('');
    expect(shortDate('nope')).toBe('');
    expect(mediumDate(undefined)).toBe('');
  });
});

describe('a mounted view draws again when the formats arrive or change', () => {
  function Stamp() {
    useDisplayFormats();
    return <p data-testid="d">{fullDate(iso)}</p>;
  }
  it('re-renders on a change and not on the same value', () => {
    let renders = 0;
    function Counted() {
      useDisplayFormats();
      renders++;
      return <p data-testid="d">{fullDate(iso)}</p>;
    }
    render(<Counted />);
    const first = screen.getByTestId('d').textContent;
    act(() => applyDateFormats({ dateFormat: 'dmy', timeFormat: '24h', timeZone: 'Asia/Tokyo' }));
    expect(screen.getByTestId('d').textContent).toBe('21/11/2026 08:05');
    expect(screen.getByTestId('d').textContent).not.toBe(first);
    const n = renders;
    act(() => applyDateFormats({ dateFormat: 'dmy', timeFormat: '24h', timeZone: 'Asia/Tokyo' }));
    expect(renders).toBe(n);
  });
  it('a plain component using the hook shows the new text', () => {
    render(<Stamp />);
    act(() => applyDateFormats({ dateFormat: 'mdy', timeFormat: '24h', timeZone: 'UTC' }));
    expect(screen.getByTestId('d').textContent).toBe('11/20/2026 23:05');
  });
});

describe('the remembered formats are checked', () => {
  it('a bad value falls back field by field', async () => {
    localStorage.setItem(FORMATS_KEY, JSON.stringify({ dateFormat: 'xx', timeFormat: '24h', timeZone: 42 }));
    vi.resetModules();
    const t = await import('./time');
    expect(t.fullDate(iso)).not.toBe('');
    const b = await import('./time');
    expect(b.DEFAULT_FORMATS.dateFormat).toBe('iso');
    localStorage.setItem(FORMATS_KEY, '{not json');
    vi.resetModules();
    const c = await import('./time');
    expect(c.fullDate(iso)).toBe(new Date(iso).toLocaleString());
  });
});
