import { useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { useOrgSlug } from '../../api/org';
import type { SavedView } from '../../api/types';
import { IconStack } from '../../ui/Icons';
import { ErrorState, SkeletonRows } from '../../ui/States';
import { usePageTitle } from '../../lib/documentTitle';
import { emptyFilters } from '../issues/filters';
import { defaultColumns } from '../issues/viewPrefs';
import { SaveViewDialog } from './SaveViewDialog';
import { useCreateView, useSavedViews } from './queries';
import { toConfig } from './viewConfig';
import ui from '../../styles/ui.module.css';
import styles from './views.module.css';

function Section({ title, views, org }: { title: string; views: SavedView[]; org: string }) {
  if (!views.length) return null;
  return (
    <section aria-label={title}>
      <h2 className={styles.sectionTitle}>{title}</h2>
      {views.map((v) => (
        <Link key={v.id} to={`/${org}/views/${v.id}`} className={styles.row}>
          <IconStack />
          <span className={styles.rowName}>{v.name}</span>
          {v.description && <span className={styles.rowDesc}>{v.description}</span>}
        </Link>
      ))}
    </section>
  );
}

/** The Views page (LAUN-253): the caller's personal views and the workspace views, and "Create new view". */
export function ViewsPage() {
  usePageTitle('Views');
  const org = useOrgSlug();
  const nav = useNavigate();
  const q = useSavedViews();
  const create = useCreateView();
  const [creating, setCreating] = useState(false);

  const dialog = creating && (
    <SaveViewDialog
      mode="create"
      onSubmit={(v) =>
        create.mutateAsync({
          name: v.name,
          description: v.description,
          scope: v.scope,
          config: toConfig(emptyFilters, defaultColumns, v.scope),
        })
      }
      onClose={(saved) => {
        setCreating(false);
        if (saved) nav(`/${org}/views/${saved.id}`);
      }}
    />
  );

  if (q.isPending) return <SkeletonRows />;
  if (q.isError) return <ErrorState error={q.error} onRetry={() => void q.refetch()} />;
  const items = q.data;
  const mine = items.filter((v) => v.scope === 'personal');
  const shared = items.filter((v) => v.scope === 'workspace');

  if (!items.length) {
    return (
      <div className={styles.empty}>
        <IconStack />
        <h1>Views</h1>
        <p>
          Create custom views using filters to show only the issues you want to see. Save a view for yourself
          or share it with the workspace.
        </p>
        <p>
          You can also save any existing view with the <strong>Save as view</strong> button in the filter bar
          or by pressing <kbd>⌥</kbd> <kbd>V</kbd>.
        </p>
        <div className={styles.emptyActions}>
          <button type="button" className={`${ui.btn} ${ui.primary}`} onClick={() => setCreating(true)}>
            Create new view
          </button>
        </div>
        {dialog}
      </div>
    );
  }
  return (
    <div className={styles.page}>
      <div className={styles.head}>
        <h1 className={styles.crumbName}>Views</h1>
        <span className={styles.grow} />
        <button type="button" className={`${ui.btn} ${ui.primary}`} onClick={() => setCreating(true)}>
          Create new view
        </button>
      </div>
      <div className={styles.listWrap}>
        <Section title="Personal" views={mine} org={org} />
        <Section title="Workspace" views={shared} org={org} />
      </div>
      {dialog}
    </div>
  );
}
