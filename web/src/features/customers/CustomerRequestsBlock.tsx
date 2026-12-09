import { useState } from 'react';
import { LIST_PAGE, useCustomerRequests, type RequestScope } from '../../api/customers';
import { SkeletonRows } from '../../ui/States';
import ui from '../../styles/ui.module.css';
import { RequestFormDialog } from './RequestForm';
import { RequestList } from './RequestList';
import { LoadMore } from './LoadMore';
import styles from './customers.module.css';

/** The Customers block of an issue or a project (LAUN-287): its requests with a count, and "Add request". */
export function CustomerRequestsBlock({
  scope,
  canAdd = true,
}: {
  scope: Exclude<RequestScope, { kind: 'customer' }>;
  canAdd?: boolean;
}) {
  const q = useCustomerRequests(scope, LIST_PAGE);
  const [adding, setAdding] = useState(false);
  const count = q.data?.length ?? 0;
  return (
    <section aria-labelledby="customers-h" className={styles.block}>
      <div className={styles.blockHead}>
        <h2 id="customers-h" className={styles.sectionTitle}>
          Customers{q.data ? ` (${count}${q.hasNextPage ? '+' : ''})` : ''}
        </h2>
        <span className={styles.grow} />
        {canAdd && (
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => setAdding(true)}>
            Add request
          </button>
        )}
      </div>
      {q.isPending ? (
        <SkeletonRows n={1} />
      ) : q.isError ? (
        // A quiet line, not an alert: this block is secondary to the issue or project around it.
        <span className={styles.meta} role="status">
          Could not load customer requests.{' '}
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => void q.refetch()}>
            Try again
          </button>
        </span>
      ) : count === 0 ? (
        <span className={styles.meta}>No customer requests.</span>
      ) : (
        <>
          <RequestList items={q.data} showCustomer />
          {q.hasNextPage && <LoadMore busy={q.isFetchingNextPage} onMore={() => void q.fetchNextPage()} />}
        </>
      )}
      {adding && <RequestFormDialog target={scope} onClose={() => setAdding(false)} />}
    </section>
  );
}
