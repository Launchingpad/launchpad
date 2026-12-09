import { describe, expect, it, vi } from 'vitest';
import type { IssueDraftInput } from '../api/types';
import { DraftSync, type DraftApi, KEEPALIVE_MAX_BYTES, draftSyncSettled } from './draftSync';

const body = (title: string): IssueDraftInput => ({ title, description: '', priority: 0 });
const saved = { updatedAt: '2026-11-19T00:00:00Z' } as never;

function make(over: Partial<{ save: ReturnType<typeof vi.fn>; remove: ReturnType<typeof vi.fn> }> = {}) {
  const api = {
    save: vi.fn().mockResolvedValue(saved),
    remove: vi.fn().mockResolvedValue(undefined),
    ...over,
  };
  const results: boolean[] = [];
  const failed: string[] = [];
  const sync = new DraftSync(
    api as unknown as DraftApi,
    (ok) => results.push(ok),
    (id) => failed.push(id),
    10_000,
  );
  return { api, sync, results, failed };
}

describe('DraftSync', () => {
  it('sends only a changed body, and keepalive only under the size limit', async () => {
    const { api, sync } = make();
    sync.schedule('a', body('one'));
    sync.flush(true);
    await draftSyncSettled();
    expect(api.save).toHaveBeenCalledWith('a', body('one'), { keepalive: true });
    sync.schedule('a', body('one')); // the same body: nothing
    expect(sync.hasPending()).toBe(false);
    sync.schedule('a', body('x'.repeat(KEEPALIVE_MAX_BYTES)));
    sync.flush(true);
    await draftSyncSettled();
    expect(api.save).toHaveBeenLastCalledWith('a', body('x'.repeat(KEEPALIVE_MAX_BYTES)), undefined);
  });

  it('a delete cancels a waiting save and runs after one in flight', async () => {
    let release: () => void = () => undefined;
    const slow = new Promise<void>((r) => (release = r));
    const order: string[] = [];
    const { sync } = make({
      save: vi.fn(async () => {
        await slow;
        order.push('save');
        return saved;
      }),
      remove: vi.fn(async () => {
        order.push('delete');
      }),
    });
    sync.schedule('a', body('one'));
    sync.flush();
    sync.schedule('a', body('two'));
    sync.remove('a');
    expect(sync.hasPending()).toBe(false);
    release();
    await draftSyncSettled();
    expect(order).toEqual(['save', 'delete']);
  });

  it('retries a failed delete once, then reports it; a 404 counts as gone', async () => {
    const remove = vi.fn().mockRejectedValue(new Error('boom'));
    const { sync, failed } = make({ remove });
    sync.remove('a');
    await draftSyncSettled();
    expect(remove).toHaveBeenCalledTimes(2);
    expect(failed).toEqual(['a']);
    const gone = vi.fn().mockRejectedValue({ status: 404 });
    const m = make({ remove: gone });
    m.sync.remove('b');
    await draftSyncSettled();
    expect(gone).toHaveBeenCalledTimes(1);
    expect(m.failed).toEqual([]);
  });

  it('counts the keepalive limit in UTF-8 bytes, not characters', async () => {
    const { api, sync } = make();
    // 25k characters of 3 bytes: about 75 KB, under the limit as characters, over it as bytes.
    const text = '\u20ac'.repeat(25_000);
    sync.schedule('a', body(text));
    sync.flush(true);
    await draftSyncSettled();
    expect(api.save).toHaveBeenLastCalledWith('a', body(text), undefined);
  });

  it('works for another body type (comment drafts: the id is the issue, the body is text)', async () => {
    const save = vi.fn().mockResolvedValue(saved);
    const sync = new DraftSync<{ body: string }>(
      { save, remove: vi.fn().mockResolvedValue(undefined) },
      () => undefined,
      () => undefined,
      10_000,
    );
    sync.schedule('ORB-1', { body: 'hello' });
    sync.flush();
    await draftSyncSettled();
    expect(save).toHaveBeenCalledWith('ORB-1', { body: 'hello' }, undefined);
    sync.schedule('ORB-1', { body: 'hello' }); // unchanged: nothing planned
    expect(sync.hasPending()).toBe(false);
  });
});
