import { useState, type FormEvent } from 'react';
import { ApiError } from '../../api/errors';
import { useCreateCustomerRequest, useCustomers } from '../../api/customers';
import ui from '../../styles/ui.module.css';
import { Dialog } from '../../ui/Dialog';
import styles from './customers.module.css';

/**
 * Record a customer request (LAUN-287). `customerId` fixed: the customer page. `target` fixed: the Customers block of an
 * issue (its key) or a project (its id), which also lets the person pick the customer.
 */
export function RequestFormDialog({
  customerId,
  target,
  onClose,
}: {
  customerId?: string;
  target?: { kind: 'issue'; identifier: string } | { kind: 'project'; id: string };
  onClose: () => void;
}) {
  const customers = useCustomers();
  const create = useCreateCustomerRequest();
  const [customer, setCustomer] = useState(customerId ?? '');
  const [body, setBody] = useState('');
  const [requester, setRequester] = useState('');
  const [email, setEmail] = useState('');
  const [source, setSource] = useState('');
  const [important, setImportant] = useState(false);
  const [error, setError] = useState<string | null>(null);

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    if (!customer) return setError('Pick a customer.');
    if (!body.trim()) return setError('Write the request.');
    try {
      await create.mutateAsync({
        customerId: customer,
        body: {
          body: body.trim(),
          important,
          ...(requester.trim() ? { requesterName: requester.trim() } : {}),
          ...(email.trim() ? { requesterEmail: email.trim() } : {}),
          ...(source.trim() ? { sourceUrl: source.trim() } : {}),
          ...(target?.kind === 'issue' ? { issue: target.identifier } : {}),
          ...(target?.kind === 'project' ? { project: target.id } : {}),
        },
      });
      onClose();
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Could not save the request.');
    }
  }

  return (
    <Dialog title="Add a customer request" width={480} onClose={onClose}>
      <form onSubmit={(e) => void submit(e)} noValidate>
        {!customerId && (
          <div className={ui.field}>
            <label htmlFor="req-customer">Customer</label>
            <select
              id="req-customer"
              className={ui.select}
              value={customer}
              onChange={(e) => setCustomer(e.target.value)}
            >
              <option value="">Choose a customer</option>
              {(customers.data ?? []).map((c) => (
                <option key={c.id} value={c.id}>
                  {c.name}
                </option>
              ))}
            </select>
          </div>
        )}
        <div className={ui.field}>
          <label htmlFor="req-body">Request</label>
          <textarea
            id="req-body"
            className={ui.textarea}
            rows={4}
            value={body}
            onChange={(e) => setBody(e.target.value)}
            data-autofocus
          />
        </div>
        <div className={ui.field}>
          <label htmlFor="req-requester">Requester name</label>
          <input
            id="req-requester"
            className={ui.input}
            value={requester}
            onChange={(e) => setRequester(e.target.value)}
            autoComplete="off"
          />
        </div>
        <div className={ui.field}>
          <label htmlFor="req-email">Requester email</label>
          <input
            id="req-email"
            className={ui.input}
            type="email"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
            autoComplete="off"
          />
        </div>
        <div className={ui.field}>
          <label htmlFor="req-source">Source link</label>
          <input
            id="req-source"
            className={ui.input}
            value={source}
            onChange={(e) => setSource(e.target.value)}
            placeholder="https://"
            autoComplete="off"
          />
        </div>
        <div className={ui.field}>
          <label>
            <input type="checkbox" checked={important} onChange={(e) => setImportant(e.target.checked)} />{' '}
            Important
          </label>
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
          <button type="submit" className={`${ui.btn} ${ui.primary}`} disabled={create.isPending}>
            Add request
          </button>
        </div>
      </form>
    </Dialog>
  );
}
