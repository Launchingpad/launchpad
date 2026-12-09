import { useState } from 'react';
import { fireEvent, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { describe, expect, it } from 'vitest';
import { keys } from '../api/keys';
import { renderAt, testClient } from '../test/render';
import { DateField, DateGrid, DateTimeField } from './DatePicker';
import { Dialog } from './Dialog';

const TODAY = '2026-11-19'; // a Thursday

function prefsClient(firstDayOfWeek: 0 | 1 | 6, dateFormat: 'iso' | 'dmy' | 'mdy' = 'iso') {
  const client = testClient();
  client.setQueryData(keys.myPreferences, { firstDayOfWeek, dateFormat });
  return client;
}

function Harness({ initial = '', min, popover }: { initial?: string; min?: string; popover?: boolean }) {
  const [v, setV] = useState(initial);
  return (
    <>
      <label htmlFor="d">Due date</label>
      <DateField id="d" name="Due date" value={v} onChange={setV} today={TODAY} min={min} popover={popover} />
      <output data-testid="v">{v}</output>
    </>
  );
}

const value = () => screen.getByTestId('v').textContent;

describe('DateField (LAUN-353)', () => {
  it('types a day: only a real day or empty reaches onChange; a half-typed day reverts on blur', async () => {
    const user = userEvent.setup();
    renderAt(<Harness initial="2026-11-01" />, { client: prefsClient(0) });
    const input = screen.getByLabelText('Due date');
    await user.clear(input);
    expect(value()).toBe('');
    await user.type(input, '2026-02-30');
    expect(value()).toBe(''); // not a real day
    expect(input).toHaveAttribute('aria-invalid', 'true');
    await user.clear(input);
    await user.type(input, '2028-02-29');
    expect(value()).toBe('2028-02-29'); // the leap day
    expect(input).not.toHaveAttribute('aria-invalid');
    await user.type(input, '{Backspace}{Backspace}');
    expect(value()).toBe('2028-02-29'); // half-typed ("2028-02-"): the value stays
    await user.tab();
    expect(input).toHaveValue('2028-02-29'); // and the text goes back to it
  });

  it('starts the week on the first day of the preference', async () => {
    for (const [first, expected] of [
      [0, ['Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat']],
      [1, ['Mon', 'Tue', 'Wed', 'Thu', 'Fri', 'Sat', 'Sun']],
      [6, ['Sat', 'Sun', 'Mon', 'Tue', 'Wed', 'Thu', 'Fri']],
    ] as const) {
      const user = userEvent.setup();
      const { unmount } = renderAt(<Harness initial={TODAY} />, { client: prefsClient(first) });
      await user.click(screen.getByRole('button', { name: 'Calendar for Due date' }));
      const heads = screen.getAllByRole('columnheader').map((h) => h.textContent);
      expect(heads).toEqual(expected);
      // the first cell is the first day of the week that holds 1 Nov 2026 (a Sunday)
      const cells = screen.getAllByRole('gridcell');
      expect(cells).toHaveLength(42);
      expect(cells[0]!.getAttribute('data-day')).toBe(
        first === 0 ? '2026-11-01' : first === 1 ? '2026-10-26' : '2026-10-31',
      );
      unmount();
    }
  });

  it('shows a Month year title, the selected day, and today', async () => {
    const user = userEvent.setup();
    renderAt(<Harness initial="2026-11-05" />, { client: prefsClient(1) });
    await user.click(screen.getByRole('button', { name: 'Calendar for Due date' }));
    expect(screen.getByRole('grid', { name: 'November 2026' })).toBeInTheDocument();
    expect(screen.getByRole('gridcell', { name: 'Thursday, 5 November 2026' })).toHaveAttribute(
      'aria-selected',
      'true',
    );
    expect(screen.getByRole('gridcell', { name: 'Thursday, 19 November 2026' })).toHaveAttribute(
      'aria-current',
      'date',
    );
  });

  it('keyboard: arrows, Home/End, PageUp/PageDown, Enter picks, Escape closes and returns focus', async () => {
    const user = userEvent.setup();
    renderAt(<Harness initial="2026-11-19" />, { client: prefsClient(1) });
    const toggle = screen.getByRole('button', { name: 'Calendar for Due date' });
    await user.click(toggle);
    const focusDay = () => (document.activeElement as HTMLElement).getAttribute('data-day');
    expect(focusDay()).toBe('2026-11-19');
    await user.keyboard('{ArrowRight}');
    expect(focusDay()).toBe('2026-11-20');
    await user.keyboard('{ArrowDown}');
    expect(focusDay()).toBe('2026-11-27');
    await user.keyboard('{ArrowUp}{ArrowLeft}');
    expect(focusDay()).toBe('2026-11-19');
    await user.keyboard('{Home}');
    expect(focusDay()).toBe('2026-11-16'); // Monday first
    await user.keyboard('{End}');
    expect(focusDay()).toBe('2026-11-22');
    await user.keyboard('{PageDown}');
    expect(focusDay()).toBe('2026-12-22');
    expect(screen.getByRole('grid', { name: 'December 2026' })).toBeInTheDocument();
    await user.keyboard('{Shift>}{PageUp}{/Shift}');
    expect(focusDay()).toBe('2025-12-22');
    await user.keyboard('{Enter}');
    expect(value()).toBe('2025-12-22');
    expect(screen.queryByRole('grid')).not.toBeInTheDocument();
    expect(toggle).toHaveFocus();
    await user.click(toggle);
    expect(screen.getByRole('grid')).toBeInTheDocument();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('grid')).not.toBeInTheDocument();
    expect(toggle).toHaveFocus();
  });

  it('month moves clamp at the end of a short month (31 Jan, PageDown, leap year and not)', async () => {
    const user = userEvent.setup();
    renderAt(<Harness initial="2028-01-31" />, { client: prefsClient(0) });
    await user.click(screen.getByRole('button', { name: 'Calendar for Due date' }));
    await user.keyboard('{PageDown}');
    expect((document.activeElement as HTMLElement).getAttribute('data-day')).toBe('2028-02-29');
  });

  it('ArrowDown in the text field opens the calendar; Space on a day picks it; a click picks it', async () => {
    const user = userEvent.setup();
    renderAt(<Harness />, { client: prefsClient(0) });
    await user.click(screen.getByLabelText('Due date'));
    await user.keyboard('{ArrowDown}');
    const grid = screen.getByRole('grid');
    // no value: the grid opens on today
    expect((document.activeElement as HTMLElement).getAttribute('data-day')).toBe(TODAY);
    await user.keyboard(' ');
    expect(value()).toBe(TODAY);
    await user.click(screen.getByRole('button', { name: 'Calendar for Due date' }));
    await user.click(
      within(screen.getByRole('grid')).getByRole('gridcell', { name: 'Monday, 23 November 2026' }),
    );
    expect(value()).toBe('2026-11-23');
    expect(grid).not.toBeInTheDocument();
  });

  it('a day before min is marked and cannot be picked', async () => {
    const user = userEvent.setup();
    renderAt(<Harness initial="2026-11-19" min="2026-11-10" />, { client: prefsClient(0) });
    await user.click(screen.getByRole('button', { name: 'Calendar for Due date' }));
    const early = screen.getByRole('gridcell', { name: 'Sunday, 8 November 2026' });
    expect(early).toHaveAttribute('aria-disabled', 'true');
    await user.click(early);
    expect(value()).toBe('2026-11-19');
  });

  it('Today picks today; Previous and Next month move the grid', async () => {
    const user = userEvent.setup();
    renderAt(<Harness initial="2026-01-15" />, { client: prefsClient(0) });
    await user.click(screen.getByRole('button', { name: 'Calendar for Due date' }));
    await user.click(screen.getByRole('button', { name: 'Next month' }));
    expect(screen.getByRole('grid', { name: 'February 2026' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Previous month' }));
    await user.click(screen.getByRole('button', { name: 'Previous month' }));
    expect(screen.getByRole('grid', { name: 'December 2025' })).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'Today' }));
    expect(value()).toBe(TODAY);
  });

  it('opens as a floating panel with popover', async () => {
    const user = userEvent.setup();
    renderAt(<Harness initial="2026-11-19" popover />, { client: prefsClient(0) });
    await user.click(screen.getByRole('button', { name: 'Calendar for Due date' }));
    expect(document.querySelector('[data-floating="Due date"]')).not.toBeNull();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('grid')).not.toBeInTheDocument();
  });
});

describe('DateField rules (LAUN-353 review)', () => {
  it('opens and navigates without a crash at 9999-12-31 and 0001-01-01', async () => {
    for (const [day, first, title] of [
      ['9999-12-31', 0, 'December 2100'],
      ['0001-01-01', 1, 'January 1900'],
      ['9999-12-31', 6, 'December 2100'],
    ] as const) {
      const user = userEvent.setup();
      const { unmount } = renderAt(<Harness initial={day} />, { client: prefsClient(first) });
      await user.click(screen.getByRole('button', { name: 'Calendar for Due date' }));
      expect(screen.getByRole('grid', { name: title })).toBeInTheDocument();
      await user.keyboard('{PageUp}{PageDown}{PageDown}{Home}{End}');
      expect(screen.getByRole('grid')).toBeInTheDocument();
      unmount();
    }
  });

  it('commits the other typed forms on blur and normalises the text', async () => {
    const user = userEvent.setup();
    renderAt(<Harness />, { client: prefsClient(0) });
    const input = screen.getByLabelText('Due date');
    await user.type(input, '2026/1/5');
    expect(value()).toBe('');
    await user.tab();
    expect(value()).toBe('2026-01-05');
    expect(input).toHaveValue('2026-01-05');
    await user.clear(input);
    await user.type(input, '20261105');
    expect(value()).toBe('2026-11-05');
    await user.clear(input);
    await user.type(input, '2026.2.30');
    await user.tab();
    expect(value()).toBe(''); // impossible day: refused, the text goes back to the value
    expect(input).toHaveValue('');
    expect(input).toHaveAttribute('inputmode', 'text');
  });

  it('commits a lenient day on Enter before the form reads it', async () => {
    const user = userEvent.setup();
    renderAt(<Harness />, { client: prefsClient(0) });
    await user.type(screen.getByLabelText('Due date'), '2026-3-4{Enter}');
    expect(value()).toBe('2026-03-04');
  });

  it('Escape in the text field closes only the calendar, not the dialog under it', async () => {
    const user = userEvent.setup();
    let closed = false;
    renderAt(
      <Dialog title="Dates" onClose={() => (closed = true)}>
        <Harness initial="2026-11-19" />
      </Dialog>,
      { client: prefsClient(0) },
    );
    await user.click(screen.getByLabelText('Due date'));
    await user.keyboard('{ArrowDown}');
    expect(screen.getByRole('grid')).toBeInTheDocument();
    await user.click(screen.getByLabelText('Due date')); // focus back in the text field
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('grid')).not.toBeInTheDocument();
    expect(closed).toBe(false);
    expect(screen.getByRole('dialog', { name: 'Dates' })).toBeInTheDocument();
  });

  it('a press outside closes the inline calendar; a press inside does not', async () => {
    const user = userEvent.setup();
    renderAt(
      <>
        <button type="button">elsewhere</button>
        <Harness initial="2026-11-19" />
      </>,
      { client: prefsClient(0) },
    );
    await user.click(screen.getByRole('button', { name: 'Calendar for Due date' }));
    await user.click(screen.getByRole('button', { name: 'Next month' }));
    expect(screen.getByRole('grid')).toBeInTheDocument();
    await user.click(screen.getByRole('button', { name: 'elsewhere' }));
    expect(screen.queryByRole('grid')).not.toBeInTheDocument();
  });

  it('a read-only field cannot open the calendar', async () => {
    const user = userEvent.setup();
    renderAt(<DateField id="d" name="Due date" value="2026-11-19" onChange={() => {}} readOnly />, {
      client: prefsClient(0),
    });
    expect(screen.getByRole('button', { name: 'Calendar for Due date' })).toBeDisabled();
    await user.click(screen.getByRole('textbox'));
    await user.keyboard('{ArrowDown}');
    expect(screen.queryByRole('grid')).not.toBeInTheDocument();
  });
});

describe('DateGrid', () => {
  it('has one cell in the tab order', () => {
    renderAt(<DateGrid value="2026-11-19" first={0} today={TODAY} onPick={() => {}} name="x" />, {
      client: prefsClient(0),
    });
    expect(document.querySelectorAll('[role="gridcell"][tabindex="0"]')).toHaveLength(1);
  });
});

describe('date format and marks (LAUN-376)', () => {
  it("shows and reads the person's format; the value stays YYYY-MM-DD", async () => {
    const user = userEvent.setup();
    renderAt(<Harness initial="2026-11-05" />, { client: prefsClient(1, 'dmy') });
    const input = screen.getByLabelText('Due date');
    expect(input).toHaveValue('05/11/2026');
    expect(input).toHaveAttribute('placeholder', 'DD/MM/YYYY');
    await user.clear(input);
    await user.type(input, '19/12/2026');
    expect(value()).toBe('2026-12-19');
    await user.clear(input);
    await user.type(input, '7/1/2027');
    expect(value()).toBe(''); // not exact yet: commits on leaving
    await user.tab();
    expect(value()).toBe('2027-01-07');
    expect(input).toHaveValue('07/01/2027');
    await user.clear(input);
    await user.type(input, '2027-02-03'); // ISO is read in every format
    expect(value()).toBe('2027-02-03');
  });

  it('a picked day shows in the month-first format', async () => {
    const user = userEvent.setup();
    renderAt(<Harness initial="2026-11-05" />, { client: prefsClient(0, 'mdy') });
    expect(screen.getByLabelText('Due date')).toHaveValue('11/05/2026');
    await user.click(screen.getByRole('button', { name: 'Calendar for Due date' }));
    await user.click(screen.getByRole('gridcell', { name: /Monday, 9 November 2026/ }));
    expect(value()).toBe('2026-11-09');
    expect(screen.getByLabelText('Due date')).toHaveValue('11/09/2026');
  });

  it('a marked and selected day keeps its mark in the name and attribute', () => {
    renderAt(
      <DateGrid
        value="2026-11-15"
        onPick={() => {}}
        first={1}
        today={TODAY}
        name="Last day"
        marks={{ '2026-11-15': 'Cycle 4 ends' }}
      />,
      { client: prefsClient(1) },
    );
    const cell = screen.getByRole('gridcell', { name: 'Sunday, 15 November 2026, Cycle 4 ends' });
    expect(cell).toHaveAttribute('aria-selected', 'true');
    expect(cell).toHaveAttribute('data-mark');
  });

  it('names a marked day in the grid', () => {
    renderAt(
      <DateGrid
        value="2026-11-19"
        onPick={() => {}}
        first={1}
        today={TODAY}
        name="Last day"
        marks={{ '2026-11-15': 'Cycle 4 ends' }}
      />,
      { client: prefsClient(1) },
    );
    const cell = screen.getByRole('gridcell', { name: 'Sunday, 15 November 2026, Cycle 4 ends' });
    expect(cell).toHaveAttribute('data-mark');
    expect(screen.getByRole('gridcell', { name: 'Monday, 16 November 2026' })).not.toHaveAttribute(
      'data-mark',
    );
  });
});

describe('DateTimeField (LAUN-376)', () => {
  function TimeHarness({ initial = '' }: { initial?: string }) {
    const [v, setV] = useState(initial);
    return (
      <>
        <label htmlFor="dt">Snooze until</label>
        <DateTimeField id="dt" name="Snooze until" value={v} onChange={setV} today={TODAY} />
        <output data-testid="v">{v}</output>
      </>
    );
  }

  it('gives the default time to a new day, keeps a changed time, and clears with the day', async () => {
    const user = userEvent.setup();
    renderAt(<TimeHarness />, { client: prefsClient(0, 'dmy') });
    const time = screen.getByLabelText('Snooze until time');
    expect(time).toBeDisabled();
    await user.type(screen.getByLabelText('Snooze until'), '19/11/2026');
    expect(value()).toBe('2026-11-19T09:00');
    fireEvent.change(screen.getByLabelText('Snooze until time'), { target: { value: '14:30' } });
    expect(value()).toBe('2026-11-19T14:30');
    await user.clear(screen.getByLabelText('Snooze until'));
    expect(value()).toBe('');
  });

  it('a cleared time input keeps the last time and sends nothing', () => {
    renderAt(<TimeHarness initial="2026-11-19T08:15" />, { client: prefsClient(0) });
    fireEvent.change(screen.getByLabelText('Snooze until time'), { target: { value: '' } });
    expect(value()).toBe('2026-11-19T08:15');
  });

  it('reads an existing value into both fields', () => {
    renderAt(<TimeHarness initial="2026-11-19T08:15" />, { client: prefsClient(0, 'mdy') });
    expect(screen.getByLabelText('Snooze until')).toHaveValue('11/19/2026');
    expect(screen.getByLabelText('Snooze until time')).toHaveValue('08:15');
  });
});
