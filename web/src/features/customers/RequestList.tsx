import { useState } from 'react';
import { Link } from 'react-router-dom';
import { errorMessage } from '../../api/errors';
import { useOrgSlug } from '../../api/org';
import { useDeleteCustomerRequest, useUpdateCustomerRequest } from '../../api/customers';
import type { CustomerRequest } from '../../api/types';
import { relativeTime } from '../../lib/time';
import ui from '../../styles/ui.module.css';
import { Dialog } from '../../ui/Dialog';
import styles from './customers.module.css';

/**
 * The requests of one list (LAUN-287). `showCustomer`: name the customer (the issue and project blocks); the customer
 * page already knows it. Every text shows as plain text: a request is what a customer wrote.
 */
export function RequestList({ items, showCustomer }: { items: CustomerRequest[]; showCustomer: boolean }) {
  const org = useOrgSlug();
  const del = useDeleteCustomerRequest();
  const upd = useUpdateCustomerRequest();
  const [confirming, setConfirming] = useState<CustomerRequest | null>(null);
  const failure = upd.error ?? del.error;
  return (
    <>
      {failure && (
        <p role="alert" className={styles.meta}>
          {errorMessage(failure)}
        </p>
      )}
      <ul className={styles.requests} aria-label="Customer requests">
        {items.map((r) => (
          <li key={r.id} className={styles.request}>
            <div className={styles.requestBody}>{r.body}</div>
            <div className={styles.requestMeta}>
              {showCustomer && (
                <Link to={`/${org}/customers/${r.customerId}`} className={styles.name}>
                  {r.customerName}
                </Link>
              )}
              {r.important && <span className={styles.important}>Important</span>}
              {r.requesterName && <span>{r.requesterName}</span>}
              <span title={r.requestedAt}>{relativeTime(r.requestedAt)}</span>
              {r.sourceUrl && (
                <a href={r.sourceUrl} target="_blank" rel="noopener noreferrer nofollow">
                  Source
                </a>
              )}
              {r.issue && (
                <Link to={`/${org}/issue/${r.issue.identifier}`}>
                  {r.issue.identifier} {r.issue.title}
                  {r.issue.stateName ? ` (${r.issue.stateName})` : ''}
                </Link>
              )}
              {r.project && <Link to={`/${org}/projects/${r.project.id}`}>{r.project.name}</Link>}
              <span className={styles.grow} />
              <button
                type="button"
                className={`${ui.btn} ${ui.ghost}`}
                onClick={() => {
                  del.reset();
                  upd.mutate({ id: r.id, body: { important: !r.important } });
                }}
                aria-label={`${r.important ? 'Clear important on' : 'Mark important'} request from ${who(r)}`}
              >
                {r.important ? 'Clear important' : 'Mark important'}
              </button>
              <button
                type="button"
                className={`${ui.btn} ${ui.danger}`}
                onClick={() => {
                  upd.reset();
                  del.reset();
                  setConfirming(r);
                }}
                aria-label={`Delete request from ${who(r)}`}
              >
                Delete
              </button>
            </div>
          </li>
        ))}
      </ul>
      {confirming && (
        <Dialog title="Delete this request?" width={440} onClose={() => setConfirming(null)}>
          <p>
            This deletes the request from {who(confirming)}, with the requester name and email address. This
            cannot be undone.
          </p>
          {del.error && (
            <p role="alert" className={styles.meta}>
              {errorMessage(del.error)}
            </p>
          )}
          <div className={styles.footer}>
            <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => setConfirming(null)}>
              Cancel
            </button>
            <button
              type="button"
              className={`${ui.btn} ${ui.danger}`}
              disabled={del.isPending}
              onClick={() => del.mutate(confirming.id, { onSuccess: () => setConfirming(null) })}
            >
              Delete request
            </button>
          </div>
        </Dialog>
      )}
    </>
  );
}

/** Who a request is from, for an accessible name: the requester, else the customer. */
function who(r: CustomerRequest): string {
  return r.requesterName || r.customerName;
}
