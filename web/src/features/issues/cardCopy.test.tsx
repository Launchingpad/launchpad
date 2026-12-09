import { fireEvent, screen, within } from '@testing-library/react';
import userEvent from '@testing-library/user-event';
import { beforeEach, describe, expect, it, vi } from 'vitest';
import { baseRoutes, makeIssue, mockApi } from '../../test/mockApi';
import { currentLocation, renderApp } from '../../test/render';

// LAUN-326: the Copy menu on a board card.
function setup() {
  const issue = makeIssue(1, { title: 'Open me' });
  mockApi({
    ...baseRoutes(),
    'GET /api/v1/orgs/:org/issues': () => ({ json: { items: [issue], nextCursor: null } }),
  });
}
const card = () => document.querySelector('[data-issue-id]') as HTMLElement;

beforeEach(() => {
  document.cookie = 'odt_csrf=csrf-test; path=/';
});

describe('board card Copy menu', () => {
  it('is a labelled menu button inside the card, reachable by keyboard', async () => {
    setup();
    const user = userEvent.setup();
    renderApp('/orbit/issues?view=board');
    await screen.findByText('Open me');
    const btn = within(card()).getByRole('button', { name: 'Copy ORB-1' });
    expect(btn).toHaveAttribute('aria-haspopup', 'menu');
    await user.click(screen.getByRole('checkbox', { name: 'Select ORB-1' }));
    await user.tab(); // from the checkbox to the Copy button
    expect(btn).toHaveFocus();
  });

  it('copies the link and the id, and does not open the card', async () => {
    setup();
    const user = userEvent.setup();
    renderApp('/orbit/issues?view=board');
    await screen.findByText('Open me');
    await user.click(within(card()).getByRole('button', { name: 'Copy ORB-1' }));
    await user.click(screen.getByRole('menuitem', { name: 'Copy link' }));
    expect(await navigator.clipboard.readText()).toBe(`${window.location.origin}/orbit/issue/ORB-1`);
    expect(await screen.findByText('Link copied')).toBeInTheDocument();
    await user.click(within(card()).getByRole('button', { name: 'Copy ORB-1' }));
    await user.click(screen.getByRole('menuitem', { name: 'Copy ID' }));
    expect(await navigator.clipboard.readText()).toBe('ORB-1');
    expect(await screen.findByText('ID copied')).toBeInTheDocument();
    expect(currentLocation.pathname).toBe('/orbit/issues');
    expect(screen.getByRole('group', { name: 'Board' })).toBeInTheDocument();
  });

  it('Escape closes the menu and returns focus to the button', async () => {
    setup();
    const user = userEvent.setup();
    renderApp('/orbit/issues?view=board');
    await screen.findByText('Open me');
    const btn = within(card()).getByRole('button', { name: 'Copy ORB-1' });
    await user.click(btn);
    expect(screen.getByRole('menu')).toBeInTheDocument();
    await user.keyboard('{Escape}');
    expect(screen.queryByRole('menu')).not.toBeInTheDocument();
    expect(btn).toHaveFocus();
  });

  it('a click on it is not forwarded to the title link and starts no drag', async () => {
    setup();
    renderApp('/orbit/issues?view=board');
    await screen.findByText('Open me');
    const btn = within(card()).getByRole('button', { name: 'Copy ORB-1' });
    fireEvent.pointerDown(btn, { button: 0, clientX: 5, clientY: 5, pointerId: 1 });
    fireEvent.pointerMove(btn, { clientX: 80, clientY: 80, pointerId: 1 });
    expect(document.querySelector('[data-drag-source]')).toBeNull();
    fireEvent.pointerUp(btn, { pointerId: 1 });
    fireEvent.click(btn);
    expect(currentLocation.pathname).toBe('/orbit/issues');
    expect(screen.getByRole('group', { name: 'Board' })).toBeInTheDocument();
  });

  it('copies with the textarea fallback when the async clipboard is missing', async () => {
    const { copyText } = await import('../../lib/copyText');
    const orig = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    Object.defineProperty(navigator, 'clipboard', { value: undefined, configurable: true });
    const exec = vi.fn(() => true);
    (document as unknown as { execCommand: unknown }).execCommand = exec;
    try {
      expect(await copyText('ORB-1')).toBe(true);
      expect(exec).toHaveBeenCalledWith('copy');
      expect(document.querySelector('textarea')).toBeNull();
    } finally {
      if (orig) Object.defineProperty(navigator, 'clipboard', orig);
    }
  });

  it('a press and move on the menu panel (not a button) starts no drag', async () => {
    setup();
    const user = userEvent.setup();
    renderApp('/orbit/issues?view=board');
    await screen.findByText('Open me');
    await user.click(within(card()).getByRole('button', { name: 'Copy ORB-1' }));
    const menu = screen.getByRole('menu');
    fireEvent.pointerDown(menu, { button: 0, clientX: 5, clientY: 5, pointerId: 1 });
    fireEvent.pointerMove(menu, { clientX: 90, clientY: 90, pointerId: 1 });
    expect(document.querySelector('[data-drag-source]')).toBeNull();
    fireEvent.pointerUp(menu, { pointerId: 1 });
  });

  it('says "Could not copy" when copying fails', async () => {
    setup();
    const user = userEvent.setup();
    const orig = Object.getOwnPropertyDescriptor(navigator, 'clipboard');
    Object.defineProperty(navigator, 'clipboard', {
      value: { writeText: () => Promise.reject(new Error('no')) },
      configurable: true,
    });
    (document as unknown as { execCommand: unknown }).execCommand = () => false;
    try {
      renderApp('/orbit/issues?view=board');
      await screen.findByText('Open me');
      await user.click(within(card()).getByRole('button', { name: 'Copy ORB-1' }));
      await user.click(screen.getByRole('menuitem', { name: 'Copy ID' }));
      expect(await screen.findByText('Could not copy')).toBeInTheDocument();
    } finally {
      if (orig) Object.defineProperty(navigator, 'clipboard', orig);
    }
  });
});
