import type { ReactNode } from 'react';
import { NavLink } from 'react-router-dom';
import { useCommentDrafts, useIssueDrafts } from '../../api/queries';
import { IconDraft } from '../../ui/Icons';
import inboxStyles from '../inbox/inbox.module.css';

/** The sidebar entry (LAUN-266, LAUN-351): Drafts, with the number of saved drafts (issues and comments) when there are some. */
export function DraftsNavLink({
  org,
  link,
}: {
  org: string;
  link: (s: { isActive: boolean }) => string;
}): ReactNode {
  const q = useIssueDrafts();
  const cq = useCommentDrafts();
  const n = (q.data?.length ?? 0) + (cq.data?.length ?? 0);
  return (
    <NavLink to={`/${org}/drafts`} className={link}>
      <IconDraft /> Drafts
      {n > 0 && (
        <span className={`${inboxStyles.badge} ${inboxStyles.navBadge}`} data-testid="drafts-badge">
          <span aria-hidden="true">{n > 99 ? '99+' : n}</span>
          <span className="sr-only">{n} saved</span>
        </span>
      )}
    </NavLink>
  );
}
