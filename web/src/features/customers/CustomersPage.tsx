import { useState } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import { LIST_PAGE, useCustomers } from '../../api/customers';
import { useOrgSlug } from '../../api/org';
import type { CustomerStatus } from '../../api/types';
import { usePageTitle } from '../../lib/documentTitle';
import ui from '../../styles/ui.module.css';
import { EmptyState, ErrorState, SkeletonRows } from '../../ui/States';
import { CustomerFormDialog } from './CustomerForm';
import { LoadMore } from './LoadMore';
import styles from './customers.module.css';

/** The Customers page (LAUN-287, decisions-T110): the org's customers with their visible request counts. */
export function CustomersPage() {
  usePageTitle('Customers');
  const org = useOrgSlug();
  const nav = useNavigate();
  const [q, setQ] = useState('');
  const [status, setStatus] = useState<CustomerStatus | ''>('');
  const [creating, setCreating] = useState(false);
  const list = useCustomers({
    limit: LIST_PAGE,
    ...(q.trim() ? { q: q.trim() } : {}),
    ...(status ? { status } : {}),
  });

  return (
    <div className={styles.page}>
      <div className={styles.head}>
        <h1 className={styles.title}>Customers</h1>
        <span className={styles.grow} />
        <button type="button" className={`${ui.btn} ${ui.primary}`} onClick={() => setCreating(true)}>
          Add customer
        </button>
      </div>
      <div className={styles.filters}>
        <input
          className={ui.input}
          aria-label="Search customers"
          placeholder="Search by name or domain"
          value={q}
          onChange={(e) => setQ(e.target.value)}
        />
        <select
          className={ui.select}
          aria-label="Status"
          value={status}
          onChange={(e) => setStatus(e.target.value as CustomerStatus | '')}
        >
          <option value="">Any status</option>
          <option value="prospect">Prospect</option>
          <option value="active">Active</option>
          <option value="churned">Churned</option>
        </select>
      </div>
      {list.isPending ? (
        <SkeletonRows />
      ) : list.isError ? (
        <ErrorState error={list.error} onRetry={() => void list.refetch()} />
      ) : list.data.length === 0 ? (
        <EmptyState title="No customers">
          <p>Add a customer, then record what they ask for.</p>
        </EmptyState>
      ) : (
        <ul className={styles.list} aria-label="Customers">
          {list.data.map((c) => (
            <li key={c.id}>
              <Link to={`/${org}/customers/${c.id}`} className={styles.row}>
                <span className={styles.name}>{c.name}</span>
                {c.tier && <span className={styles.tag}>{c.tier}</span>}
                <span className={styles.tag}>{c.status}</span>
                <span className={styles.grow} />
                {c.owner && <span className={styles.meta}>{c.owner.name}</span>}
                <span className={styles.meta}>
                  {c.requestCount === 1 ? '1 request' : `${c.requestCount} requests`}
                </span>
              </Link>
            </li>
          ))}
        </ul>
      )}
      {list.hasNextPage && (
        <LoadMore busy={list.isFetchingNextPage} onMore={() => void list.fetchNextPage()} />
      )}
      {creating && (
        <CustomerFormDialog
          onClose={(saved) => {
            setCreating(false);
            if (saved) nav(`/${org}/customers/${saved.id}`);
          }}
        />
      )}
    </div>
  );
}
