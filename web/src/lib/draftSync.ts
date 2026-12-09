import type { IssueDraftInput } from '../api/types';

// LAUN-266 (decisions-T62 #7): sends a draft to the server in order. One chain, so a delete never lands before a
// save that is still on its way (Create presses while a debounced save is in flight), and a delete that fails is
// tried once more, then handed to `onDeleteFailed` (a marker the next open acts on). A failed save is reported
// to `onResult` and kept silent otherwise: the local copy stays. The server copy is last write wins across
// devices; there is no conflict screen.

// LAUN-351: also used for comment drafts (the id is the issue identifier, the body `{ body }`).
export interface DraftApi<B = IssueDraftInput> {
  save: (id: string, body: B, opts?: { keepalive?: boolean }) => Promise<{ updatedAt: string }>;
  remove: (id: string) => Promise<void>;
}

/** The body size (UTF-8 bytes) under which `fetch` may use `keepalive` (the browser's 64 KiB limit, with room for headers). */
export const KEEPALIVE_MAX_BYTES = 60 * 1024;

// One chain for the whole page: a new dialog opened a moment after another closed must see what the closed one
// sent (the check of a local draft against the server list waits for `draftSyncSettled`).
let chain: Promise<unknown> = Promise.resolve();
export const draftSyncSettled = (): Promise<unknown> => chain;
/** The same, but gives up after `ms` (a hung request must not hold the dialog): resolves either way. */
export const draftSyncSettledWithin = (ms: number): Promise<void> =>
  new Promise((resolve) => {
    const t = setTimeout(resolve, ms);
    void chain.then(() => {
      clearTimeout(t);
      resolve();
    });
  });

export class DraftSync<B = IssueDraftInput> {
  private timer: ReturnType<typeof setTimeout> | undefined;
  private pending: { id: string; body: B; json: string } | null = null;
  /** The body last stored (or known to be stored): only a different body is sent. */
  lastSent: string | undefined;

  constructor(
    private api: DraftApi<B>,
    private onResult: (ok: boolean, serverAt?: string, id?: string, json?: string) => void,
    private onDeleteFailed: (id: string) => void,
    private delayMs = 1500,
  ) {}

  /** Plan a save of this body. Nothing is sent when it equals what is stored. */
  schedule(id: string, body: B): void {
    const json = JSON.stringify(body);
    clearTimeout(this.timer);
    if (json === this.lastSent) {
      this.pending = null;
      return;
    }
    this.pending = { id, body, json };
    this.timer = setTimeout(() => this.flush(), this.delayMs);
  }

  hasPending(): boolean {
    return this.pending !== null;
  }

  /** Send the planned save now (the dialog closed, the tab is hiding). `keepalive` lets it outlive the page. */
  flush(keepalive = false): void {
    clearTimeout(this.timer);
    const p = this.pending;
    if (!p) return;
    this.pending = null;
    const alive = keepalive && new TextEncoder().encode(p.json).length < KEEPALIVE_MAX_BYTES;
    this.enqueue(async () => {
      try {
        const saved = await this.api.save(p.id, p.body, alive ? { keepalive: true } : undefined);
        this.lastSent = p.json;
        this.onResult(true, saved.updatedAt, p.id, p.json);
      } catch {
        this.onResult(false);
      }
    });
  }

  /** Delete the saved copy after everything sent so far. Cancels a planned save. */
  remove(id: string): void {
    clearTimeout(this.timer);
    this.pending = null;
    this.lastSent = undefined;
    this.removeOther(id);
  }

  /** Delete another draft (a marker of an earlier failed delete); a planned save stays. One retry, then the marker. */
  removeOther(id: string): void {
    this.enqueue(async () => {
      for (let i = 0; i < 2; i++) {
        try {
          await this.api.remove(id);
          return;
        } catch (e) {
          // 404: it is gone already.
          if ((e as { status?: number }).status === 404) return;
        }
      }
      this.onDeleteFailed(id);
    });
  }

  /** Save another draft once (a never-synced local draft that an opened draft replaces). Failure is silent. */
  saveOther(id: string, body: B): void {
    this.enqueue(async () => {
      await this.api.save(id, body).catch(() => undefined);
    });
  }

  private enqueue(job: () => Promise<void>): void {
    chain = chain.then(job, job);
  }
}
