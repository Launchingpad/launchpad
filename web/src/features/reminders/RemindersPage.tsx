import { Link } from 'react-router-dom';
import { useDocument } from '../../api/documents';
import { useOrgSlug } from '../../api/org';
import { useIssue, useProject } from '../../api/queries';
import { useCancelReminder, useReminders } from '../../api/reminders';
import type { Reminder } from '../../api/types';
import { usePageTitle } from '../../lib/documentTitle';
import { fullDate } from '../../lib/time';
import { IconClock } from '../../ui/Icons';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import ui from '../../styles/ui.module.css';
import styles from '../reviews/reviews.module.css';

const KIND: Record<Reminder['targetType'], string> = {
  issue: 'Issue',
  project: 'Project',
  document: 'Document',
};

interface Target {
  title: string | null;
  to: string | null;
  failed: boolean;
}

// One component per kind, so a row reads only its own item (a hook cannot be skipped).
function IssueRow({ r }: { r: Reminder }) {
  const org = useOrgSlug();
  const q = useIssue(r.targetId);
  const d = q.data;
  const t: Target = {
    title: d ? `${d.identifier} ${d.title}` : null,
    to: d ? `/${org}/issue/${d.identifier}` : null,
    failed: q.isError,
  };
  return <Row r={r} t={t} />;
}

function ProjectRow({ r }: { r: Reminder }) {
  const org = useOrgSlug();
  const q = useProject(r.targetId);
  const d = q.data;
  return (
    <Row r={r} t={{ title: d?.name ?? null, to: d ? `/${org}/projects/${d.id}` : null, failed: q.isError }} />
  );
}

function DocumentRow({ r }: { r: Reminder }) {
  const org = useOrgSlug();
  const q = useDocument(r.targetId, 60_000);
  const d = q.data;
  return (
    <Row
      r={r}
      t={{ title: d?.title ?? null, to: d ? `/${org}/documents/${d.id}` : null, failed: q.isError }}
    />
  );
}

function Row({ r, t }: { r: Reminder; t: Target }) {
  const cancel = useCancelReminder();
  // The title is the item's own text: a plain text node, never HTML or Markdown.
  const title = t.title ?? (t.failed ? 'Not available' : 'Loading…');
  return (
    <li className={styles.row}>
      <span className={styles.icon} aria-hidden="true">
        <IconClock />
      </span>
      <div className={styles.body}>
        {t.to ? (
          <Link className={styles.title} to={t.to}>
            {title}
          </Link>
        ) : (
          <span className={styles.title}>{title}</span>
        )}
        <div className={styles.meta}>
          <span className={styles.chip}>{KIND[r.targetType]}</span>
        </div>
      </div>
      <time className={styles.when} dateTime={r.remindAt} title={r.remindAt}>
        {fullDate(r.remindAt)}
      </time>
      <button
        type="button"
        className={ui.btn}
        aria-label={`Cancel reminder: ${title}`}
        disabled={cancel.isPending}
        onClick={(e) => {
          // After the row is gone, focus moves to the next row, the one before, or the heading.
          const li = e.currentTarget.closest('li');
          const near = li?.nextElementSibling ?? li?.previousElementSibling ?? null;
          cancel.mutate(r.id, {
            onSuccess: () => {
              const target = near?.isConnected ? near.querySelector('button') : null;
              (target ?? document.getElementById('reminders-h'))?.focus();
            },
          });
        }}
      >
        Cancel
      </button>
    </li>
  );
}

/** `/:org/reminders` (LAUN-366, decisions-T138): the person's pending reminders, soonest first. */
export function RemindersPage() {
  usePageTitle('Reminders');
  const q = useReminders();
  const items = [...(q.data?.items ?? [])].sort((a, b) => Date.parse(a.remindAt) - Date.parse(b.remindAt));
  return (
    <section className={styles.page} aria-labelledby="reminders-h">
      <header className={styles.head}>
        <h1 id="reminders-h" tabIndex={-1} className={styles.h1}>
          Reminders
        </h1>
      </header>
      {q.isPending ? (
        <SkeletonRows />
      ) : q.isError ? (
        <ErrorState error={q.error} onRetry={() => void q.refetch()} />
      ) : items.length === 0 ? (
        <EmptyState title="No reminders">
          Use Remind me on an issue, a project or a document. At the time you get one inbox item.
        </EmptyState>
      ) : (
        <ul className={styles.list}>
          {items.map((r) =>
            r.targetType === 'issue' ? (
              <IssueRow key={r.id} r={r} />
            ) : r.targetType === 'project' ? (
              <ProjectRow key={r.id} r={r} />
            ) : (
              <DocumentRow key={r.id} r={r} />
            ),
          )}
        </ul>
      )}
    </section>
  );
}
