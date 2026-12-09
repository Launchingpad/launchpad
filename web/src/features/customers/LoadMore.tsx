import ui from '../../styles/ui.module.css';

/** The "Load more" button of a paged list (LAUN-394). The status line tells a screen reader that rows were requested. */
export function LoadMore({ busy, onMore }: { busy: boolean; onMore: () => void }) {
  return (
    <div>
      <button
        type="button"
        className={`${ui.btn} ${ui.ghost}`}
        disabled={busy}
        aria-busy={busy}
        onClick={onMore}
      >
        Load more
      </button>
      <span role="status" aria-live="polite" className="sr-only">
        {busy ? 'Loading more' : ''}
      </span>
    </div>
  );
}
