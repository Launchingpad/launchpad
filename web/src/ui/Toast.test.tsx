import { act, cleanup, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';
import { ToastProvider, useToast } from './Toast';

afterEach(() => {
  cleanup();
  vi.useRealTimers();
});

function Show({ ms }: { ms?: number }) {
  const toast = useToast();
  return <button onClick={() => toast.show('Saved', { ms })}>go</button>;
}

describe('ToastProvider (LAUN-427)', () => {
  it('removes a toast after its time', () => {
    vi.useFakeTimers();
    render(
      <ToastProvider>
        <Show ms={1000} />
      </ToastProvider>,
    );
    act(() => screen.getByText('go').click());
    expect(screen.getByText('Saved')).toBeInTheDocument();
    act(() => void vi.advanceTimersByTime(1000));
    expect(screen.queryByText('Saved')).toBeNull();
  });

  it('clears pending timers on unmount, so no timer fires after teardown', () => {
    vi.useFakeTimers();
    const { unmount } = render(
      <ToastProvider>
        <Show />
      </ToastProvider>,
    );
    act(() => screen.getByText('go').click());
    expect(vi.getTimerCount()).toBe(1);
    unmount();
    expect(vi.getTimerCount()).toBe(0);
  });
});
