import { useState } from 'react';
import { Link, useNavigate, useParams } from 'react-router-dom';
import { ApiError, errorMessage } from '../../api/errors';
import {
  customerRequestsExportPath,
  useCustomer,
  LIST_PAGE,
  useCustomerRequests,
  useCustomers,
  useDeleteCustomer,
  useMergeCustomers,
} from '../../api/customers';
import { useOrgSlug } from '../../api/org';
import { apiBase } from '../../env';
import { usePageTitle } from '../../lib/documentTitle';
import ui from '../../styles/ui.module.css';
import { Dialog } from '../../ui/Dialog';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import { useIsOrgAdmin } from '../settings/access';
import { CustomerFormDialog } from './CustomerForm';
import { formatNumber } from './format';
import { RequestFormDialog } from './RequestForm';
import { RequestList } from './RequestList';
import { LoadMore } from './LoadMore';
import styles from './customers.module.css';

function MergeDialog({ id, name, onClose }: { id: string; name: string; onClose: () => void }) {
  const all = useCustomers();
  const merge = useMergeCustomers();
  const [source, setSource] = useState('');
  const [error, setError] = useState<string | null>(null);
  async function go() {
    setError(null);
    try {
      await merge.mutateAsync({ id, sourceId: source });
      onClose();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Could not merge the customers.');
    }
  }
  return (
    <Dialog title={`Merge a duplicate into ${name}`} width={460} onClose={onClose}>
      <p>The duplicate is deleted. Its requests and domains move to {name}. This cannot be undone.</p>
      <div className={ui.field}>
        <label htmlFor="merge-source">Duplicate customer</label>
        <select
          id="merge-source"
          className={ui.select}
          value={source}
          onChange={(e) => setSource(e.target.value)}
        >
          <option value="">Choose the duplicate</option>
          {(all.data ?? [])
            .filter((c) => c.id !== id)
            .map((c) => (
              <option key={c.id} value={c.id}>
                {c.name}
              </option>
            ))}
        </select>
      </div>
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      <div className={styles.footer}>
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={onClose}>
          Cancel
        </button>
        <button
          type="button"
          className={`${ui.btn} ${ui.danger}`}
          disabled={!source || merge.isPending}
          onClick={() => void go()}
        >
          Merge and delete the duplicate
        </button>
      </div>
    </Dialog>
  );
}

/** One customer (LAUN-287): its facts, its requests with the linked issue and its state, merge and delete for admins. */
export function CustomerPage() {
  const { customer: id } = useParams();
  const org = useOrgSlug();
  const nav = useNavigate();
  const isAdmin = useIsOrgAdmin();
  const c = useCustomer(id);
  const reqs = useCustomerRequests({ kind: 'customer', id: id ?? '' }, LIST_PAGE);
  const del = useDeleteCustomer();
  const [open, setOpen] = useState<'edit' | 'request' | 'merge' | 'delete' | null>(null);
  usePageTitle(c.data?.name ?? 'Customer');

  if (c.isPending) return <SkeletonRows />;
  if (c.isError) return <ErrorState error={c.error} onRetry={() => void c.refetch()} />;
  const cust = c.data;
  return (
    <div className={styles.page}>
      <div className={styles.head}>
        <Link to={`/${org}/customers`} className={styles.meta}>
          Customers
        </Link>
        <h1 className={styles.title}>{cust.name}</h1>
        <span className={styles.grow} />
        <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => setOpen('edit')}>
          Edit
        </button>
        {isAdmin && (
          <>
            <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => setOpen('merge')}>
              Merge a duplicate
            </button>
            <button type="button" className={`${ui.btn} ${ui.danger}`} onClick={() => setOpen('delete')}>
              Delete
            </button>
          </>
        )}
      </div>
      <div className={styles.body}>
        <dl className={styles.facts}>
          <dt>Status</dt>
          <dd>{cust.status}</dd>
          <dt>Tier</dt>
          <dd>{cust.tier || 'None'}</dd>
          <dt>Owner</dt>
          <dd>{cust.owner ? cust.owner.name : 'None'}</dd>
          <dt>Domains</dt>
          <dd>{cust.domains.length ? cust.domains.join(', ') : 'None'}</dd>
          <dt>Size</dt>
          <dd>{cust.size == null ? 'Not set' : formatNumber(cust.size)}</dd>
          <dt>Revenue</dt>
          <dd>{cust.revenue == null ? 'Not set' : formatNumber(cust.revenue)}</dd>
        </dl>
        {cust.notes && <div className={styles.notes}>{cust.notes}</div>}
        <div className={styles.blockHead}>
          <h2 className={styles.sectionTitle}>Requests ({cust.requestCount})</h2>
          <span className={styles.grow} />
          {isAdmin && (
            <a className={`${ui.btn} ${ui.ghost}`} href={customerRequestsExportPath(apiBase(), org)} download>
              Export all requests (CSV)
            </a>
          )}
          <button type="button" className={`${ui.btn} ${ui.primary}`} onClick={() => setOpen('request')}>
            Add request
          </button>
        </div>
        {reqs.isPending ? (
          <SkeletonRows n={2} />
        ) : reqs.isError ? (
          <ErrorState error={reqs.error} onRetry={() => void reqs.refetch()} />
        ) : reqs.data.length === 0 ? (
          <EmptyState title="No requests yet" />
        ) : (
          <>
            <RequestList items={reqs.data} showCustomer={false} />
            {reqs.hasNextPage && (
              <LoadMore busy={reqs.isFetchingNextPage} onMore={() => void reqs.fetchNextPage()} />
            )}
          </>
        )}
      </div>
      {open === 'edit' && <CustomerFormDialog customer={cust} onClose={() => setOpen(null)} />}
      {open === 'request' && <RequestFormDialog customerId={cust.id} onClose={() => setOpen(null)} />}
      {open === 'merge' && <MergeDialog id={cust.id} name={cust.name} onClose={() => setOpen(null)} />}
      {open === 'delete' && (
        <Dialog title={`Delete ${cust.name}`} width={440} onClose={() => setOpen(null)}>
          <p>
            This deletes the customer and every request of it, with the requester names and email addresses.
            This cannot be undone.
          </p>
          {del.error && (
            <p role="alert" className={styles.meta}>
              {errorMessage(del.error)}
            </p>
          )}
          <div className={styles.footer}>
            <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => setOpen(null)}>
              Cancel
            </button>
            <button
              type="button"
              className={`${ui.btn} ${ui.danger}`}
              disabled={del.isPending}
              onClick={() => del.mutate(cust.id, { onSuccess: () => nav(`/${org}/customers`) })}
            >
              Delete customer
            </button>
          </div>
        </Dialog>
      )}
    </div>
  );
}
