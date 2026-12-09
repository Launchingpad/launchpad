import { useEffect } from 'react';
import { Link, useSearchParams } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import { PULSE_TABS, usePulse, usePulseWrites, type PulseTab } from '../../api/pulse';
import type { PulseItem } from '../../api/types';
import { usePageTitle } from '../../lib/documentTitle';
import { relativeTime } from '../../lib/time';
import { ReactionBar } from '../../ui/ReactionBar';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import { HEALTH_LABEL } from '../projects/ProjectUpdates';
import ui from '../../styles/ui.module.css';
import styles from './pulse.module.css';

const asTab = (v: string | null): PulseTab => (v === 'popular' || v === 'recent' ? v : 'for_me');

const EMPTY: Record<PulseTab, { title: string; text: string }> = {
  for_me: {
    title: 'Nothing from your projects yet',
    text: 'Updates of projects you lead, follow or are a member of, and of initiatives you own, show here.',
  },
  popular: { title: 'No popular updates', text: 'Updates with reactions from the last 30 days show here.' },
  recent: { title: 'No updates yet', text: 'Every project and initiative update you can see shows here.' },
};

function Row({ it, org }: { it: PulseItem; org: string }) {
  // The body is plain text: no Markdown, no links (decisions-T30 #7).
  return (
    <li className={styles.row}>
      <div className={styles.head}>
        {it.kind === 'initiative' && it.initiative ? (
          <Link to={`/${org}/initiatives/${it.initiative.id}`} className={styles.project}>
            {it.initiative.name}
          </Link>
        ) : (
          it.project && (
            <Link to={`/${org}/projects/${it.project.id}`} className={styles.project}>
              {it.project.name}
            </Link>
          )
        )}
        <span className={`${styles.health} ${styles[`health_${it.health}`] ?? ''}`}>
          {HEALTH_LABEL[it.health]}
        </span>
        <span className={styles.meta}>
          {it.author ? it.author.name : 'Someone'} ·{' '}
          <time dateTime={it.createdAt} title={it.createdAt}>
            {relativeTime(it.createdAt)}
          </time>
        </span>
      </div>
      {it.body && <p className={styles.body}>{it.body}</p>}
      {it.kind === 'project' && it.projectId && (
        <ReactionBar
          target={{ kind: 'update', projectId: it.projectId, id: it.id }}
          groups={it.reactions}
          label="Update reactions"
        />
      )}
    </li>
  );
}

/** `/:org/pulse` (LAUN-296): project and initiative updates in three tabs. Opening it marks Pulse as seen (the sidebar badge). */
export function PulsePage() {
  usePageTitle('Pulse');
  const org = useOrgSlug();
  const [params, setParams] = useSearchParams();
  const tab = asTab(params.get('tab'));
  const q = usePulse(tab);
  const { markSeen } = usePulseWrites();
  // Mark on open and again each time the feed is read again (an update that arrives while the page is open is
  // seen on the page, so it must not leave the sidebar badge on).
  const readAt = q.dataUpdatedAt;
  useEffect(() => {
    void markSeen().catch(() => undefined); // a failed mark only leaves the badge as it was
    // eslint-disable-next-line react-hooks/exhaustive-deps -- markSeen is a new function each render
  }, [readAt]);
  const items = q.data?.pages.flatMap((p) => p.items) ?? [];
  return (
    <section className={styles.page} aria-labelledby="pulse-h">
      <header className={styles.top}>
        <h1 id="pulse-h" className={styles.h1}>
          Pulse
        </h1>
        <div role="group" aria-label="Which updates" className={styles.tabs}>
          {PULSE_TABS.map((t) => (
            <button
              key={t.tab}
              type="button"
              aria-pressed={tab === t.tab}
              className={`${styles.tab} ${tab === t.tab ? styles.tabOn : ''}`}
              onClick={() => setParams(t.tab === 'for_me' ? {} : { tab: t.tab }, { replace: true })}
            >
              {t.label}
            </button>
          ))}
        </div>
        <span className={styles.grow} />
        <Link to={`/${org}/settings/notifications`} className={styles.settings}>
          Summary settings
        </Link>
      </header>
      {q.isPending ? (
        <SkeletonRows />
      ) : q.isError ? (
        <ErrorState error={q.error} onRetry={() => void q.refetch()} />
      ) : items.length === 0 ? (
        <EmptyState title={EMPTY[tab].title}>
          {EMPTY[tab].text}
          {tab === 'for_me' && (
            <>
              {' '}
              <Link to={`/${org}/pulse?tab=recent`} replace>
                See recent updates
              </Link>
              .
            </>
          )}
        </EmptyState>
      ) : (
        <>
          <ul className={styles.list}>
            {items.map((it) => (
              <Row key={it.id} it={it} org={org} />
            ))}
          </ul>
          {q.hasNextPage && (
            <div className={styles.more}>
              <button
                type="button"
                className={ui.btn}
                disabled={q.isFetchingNextPage}
                onClick={() => void q.fetchNextPage()}
              >
                {q.isFetchingNextPage ? 'Loading' : 'Load more'}
              </button>
            </div>
          )}
        </>
      )}
    </section>
  );
}
