import { useEffect } from 'react';
import { Navigate, useSearchParams } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import { parsePrefill } from '../../lib/prefill';
import { useUi } from '../shell/ui-context';

/**
 * LAUN-264: `/:org/new?title=...&team=ORB&priority=2&...` opens the New issue dialog with those values, then
 * replaces itself with the issue list so a reload or a Back does not open it again. The values are data: see
 * `lib/prefill.ts`. The form drops what it cannot match (a hidden team looks like an unknown one).
 */
export function NewIssueRoute() {
  const org = useOrgSlug();
  const { openCreate } = useUi();
  const [params] = useSearchParams();
  useEffect(() => {
    const prefill = parsePrefill(params);
    openCreate({ team: prefill.team, prefill });
    // Once per arrival: the redirect below unmounts this.
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, []);
  return <Navigate to={`/${org}/issues`} replace />;
}
