import { Link, useSearchParams } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import { useReviews, useTeams, type ReviewRole, type ReviewState } from '../../api/queries';
import type { ReviewItem } from '../../api/types';
import { usePageTitle } from '../../lib/documentTitle';
import { relativeTime } from '../../lib/time';
import { IconMerge } from '../../ui/Icons';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import { CHECKS_TEXT, providerLabel, requestRef, safeHttpUrl, STATE_TEXT } from '../issues/changeText';
import ui from '../../styles/ui.module.css';
import styles from './reviews.module.css';

const ROLES: { role: ReviewRole; label: string }[] = [
  { role: 'reviewer', label: 'Awaiting my review' },
  { role: 'author', label: 'Mine to act on' },
];
const STATES: { value: ReviewState; label: string }[] = [
  { value: 'opened', label: 'Open' },
  { value: 'merged', label: 'Merged' },
  { value: 'closed', label: 'Closed' },
];

const asRole = (v: string | null): ReviewRole => (v === 'author' ? 'author' : 'reviewer');
const asState = (v: string | null): ReviewState => (v === 'merged' || v === 'closed' ? v : 'opened');

function Row({ it, org }: { it: ReviewItem; org: string }) {
  // title, author and repoPath are host text: plain text nodes, never HTML or Markdown.
  const href = safeHttpUrl(it.url);
  const text = it.title
    ? `${requestRef(it.provider, it.number)} ${it.title}`
    : requestRef(it.provider, it.number);
  return (
    <li className={styles.row}>
      <span className={styles.icon} aria-hidden="true">
        <IconMerge />
      </span>
      <div className={styles.body}>
        {href ? (
          <a className={styles.title} href={href} target="_blank" rel="noreferrer noopener">
            {text}
            <span className="sr-only"> (opens in a new tab)</span>
          </a>
        ) : (
          <span className={styles.title}>{text}</span>
        )}
        <div className={styles.meta}>
          <span className={styles.chip}>{STATE_TEXT[it.state]}</span>
          {it.changesRequested && <span className={`${styles.chip} ${styles.warn}`}>Changes requested</span>}
          {it.checks !== null && (
            <span
              className={`${styles.chip} ${it.checks === 'failure' ? styles.danger : it.checks === 'pending' ? styles.warn : ''}`}
            >
              {CHECKS_TEXT[it.checks]}
            </span>
          )}
          <Link to={`/${org}/issue/${it.issueIdentifier}`} className={styles.issue}>
            {it.issueIdentifier} {it.issueTitle}
          </Link>
          <span className={styles.text}>
            {[it.repoPath, it.author && `by ${it.author}`, providerLabel(it.provider)]
              .filter(Boolean)
              .join(' · ')}
          </span>
        </div>
      </div>
      <time className={styles.when} dateTime={it.updatedAt} title={it.updatedAt}>
        {relativeTime(it.updatedAt)}
      </time>
    </li>
  );
}

/** `/:org/reviews` (LAUN-309). The tab, state and team are in the address, so Back and a reload keep them. */
export function ReviewsPage() {
  usePageTitle('Reviews');
  const org = useOrgSlug();
  const [params, setParams] = useSearchParams();
  const role = asRole(params.get('role'));
  const state = asState(params.get('state'));
  const team = params.get('team') ?? '';
  const teams = useTeams();
  const q = useReviews(role, state, team);
  const set = (next: Record<string, string>) => {
    const p = new URLSearchParams(params);
    for (const [k, v] of Object.entries(next)) {
      if (v) p.set(k, v);
      else p.delete(k);
    }
    setParams(p, { replace: true });
  };
  return (
    <section className={styles.page} aria-labelledby="reviews-h">
      <header className={styles.head}>
        <h1 id="reviews-h" className={styles.h1}>
          Reviews
        </h1>
        <div role="group" aria-label="Which change requests" className={styles.tabs}>
          {ROLES.map((r) => (
            <button
              key={r.role}
              type="button"
              aria-pressed={role === r.role}
              className={`${styles.tab} ${role === r.role ? styles.tabOn : ''}`}
              onClick={() => set({ role: r.role === 'reviewer' ? '' : r.role })}
            >
              {r.label}
            </button>
          ))}
        </div>
        <span className={styles.grow} />
        <label className={styles.filter}>
          <span className="sr-only">State</span>
          <select
            className={ui.input}
            value={state}
            onChange={(e) => set({ state: e.target.value === 'opened' ? '' : e.target.value })}
          >
            {STATES.map((s) => (
              <option key={s.value} value={s.value}>
                {s.label}
              </option>
            ))}
          </select>
        </label>
        <label className={styles.filter}>
          <span className="sr-only">Team</span>
          <select className={ui.input} value={team} onChange={(e) => set({ team: e.target.value })}>
            <option value="">All teams</option>
            {teams.data?.map((t) => (
              <option key={t.id} value={t.key}>
                {t.key}
              </option>
            ))}
          </select>
        </label>
      </header>
      {q.isPending ? (
        <SkeletonRows />
      ) : q.isError ? (
        <ErrorState error={q.error} onRetry={() => void q.refetch()} />
      ) : !q.data.hasLinkedAccount ? (
        <EmptyState title="Link your git account">
          Launchpad finds your change requests by your handle on each git host.{' '}
          <Link to={`/${org}/settings/connected-accounts`}>Link it in Connected accounts</Link>.
        </EmptyState>
      ) : q.data.items.length === 0 ? (
        <EmptyState
          title={role === 'reviewer' ? 'Nothing waits for your review' : 'Nothing needs your action'}
        />
      ) : (
        <>
          <ul className={styles.list}>
            {q.data.items.map((it) => (
              <Row key={it.id} it={it} org={org} />
            ))}
          </ul>
          {q.data.truncated && <p className={styles.hint}>Showing the newest 200.</p>}
        </>
      )}
    </section>
  );
}
