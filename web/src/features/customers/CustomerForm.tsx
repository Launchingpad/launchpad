import { useState, type FormEvent } from 'react';
import { ApiError } from '../../api/errors';
import { useCreateCustomer, useUpdateCustomer } from '../../api/customers';
import type { Customer, CustomerStatus } from '../../api/types';
import ui from '../../styles/ui.module.css';
import { Dialog } from '../../ui/Dialog';
import styles from './customers.module.css';

const STATUSES: CustomerStatus[] = ['prospect', 'active', 'churned'];

/** Whole non-negative number, or null for an empty field; undefined when the text is not a number. */
function wholeNumber(text: string): number | null | undefined {
  const t = text.trim();
  if (t === '') return null;
  return /^\d{1,15}$/.test(t) ? Number(t) : undefined;
}

/** Create (`customer` absent) or edit a customer (LAUN-287). Revenue is in free units: the install picks the currency. */
export function CustomerFormDialog({
  customer,
  onClose,
}: {
  customer?: Customer;
  onClose: (saved?: Customer) => void;
}) {
  const create = useCreateCustomer();
  const update = useUpdateCustomer();
  const [name, setName] = useState(customer?.name ?? '');
  const [domains, setDomains] = useState(customer?.domains.join(', ') ?? '');
  const [status, setStatus] = useState<CustomerStatus>(customer?.status ?? 'active');
  const [tier, setTier] = useState(customer?.tier ?? '');
  const [size, setSize] = useState(customer?.size?.toString() ?? '');
  const [revenue, setRevenue] = useState(customer?.revenue?.toString() ?? '');
  const [notes, setNotes] = useState(customer?.notes ?? '');
  const [error, setError] = useState<string | null>(null);
  const pending = create.isPending || update.isPending;

  async function submit(e: FormEvent) {
    e.preventDefault();
    setError(null);
    const n = name.trim();
    if (!n || [...n].length > 120) return setError('Name must be 1 to 120 characters.');
    const sz = wholeNumber(size);
    const rv = wholeNumber(revenue);
    if (sz === undefined) return setError('Size must be a whole number.');
    if (rv === undefined) return setError('Revenue must be a whole number.');
    const list = domains
      .split(/[\s,]+/)
      .map((d) => d.trim())
      .filter(Boolean);
    try {
      let saved: Customer;
      if (!customer) {
        saved = await create.mutateAsync({
          name: n,
          domains: list,
          status,
          tier: tier.trim(),
          notes,
          ...(sz !== null ? { size: sz } : {}),
          ...(rv !== null ? { revenue: rv } : {}),
        });
      } else {
        saved = await update.mutateAsync({
          id: customer.id,
          body: { name: n, domains: list, status, tier: tier.trim(), notes, size: sz, revenue: rv },
        });
      }
      onClose(saved);
    } catch (err) {
      setError(err instanceof ApiError ? err.message : 'Could not save the customer.');
    }
  }

  return (
    <Dialog
      title={customer ? `Edit ${customer.name}` : 'Add a customer'}
      width={480}
      onClose={() => onClose()}
    >
      <form onSubmit={(e) => void submit(e)} noValidate>
        <div className={ui.field}>
          <label htmlFor="cust-name">Name</label>
          <input
            id="cust-name"
            className={ui.input}
            value={name}
            onChange={(e) => setName(e.target.value)}
            autoComplete="off"
            data-autofocus
          />
        </div>
        <div className={ui.field}>
          <label htmlFor="cust-domains">Domains</label>
          <input
            id="cust-domains"
            className={ui.input}
            value={domains}
            onChange={(e) => setDomains(e.target.value)}
            placeholder="example.com, example.io"
            autoComplete="off"
          />
          <span className={ui.hint}>Up to 10, separated by commas.</span>
        </div>
        <div className={ui.field}>
          <label htmlFor="cust-status">Status</label>
          <select
            id="cust-status"
            className={ui.select}
            value={status}
            onChange={(e) => setStatus(e.target.value as CustomerStatus)}
          >
            {STATUSES.map((s) => (
              <option key={s} value={s}>
                {s[0]!.toUpperCase() + s.slice(1)}
              </option>
            ))}
          </select>
        </div>
        <div className={ui.field}>
          <label htmlFor="cust-tier">Tier</label>
          <input
            id="cust-tier"
            className={ui.input}
            value={tier}
            onChange={(e) => setTier(e.target.value)}
            autoComplete="off"
          />
        </div>
        <div className={ui.field}>
          <label htmlFor="cust-size">Size (people)</label>
          <input
            id="cust-size"
            className={ui.input}
            inputMode="numeric"
            value={size}
            onChange={(e) => setSize(e.target.value)}
            autoComplete="off"
          />
        </div>
        <div className={ui.field}>
          <label htmlFor="cust-revenue">Revenue</label>
          <input
            id="cust-revenue"
            className={ui.input}
            inputMode="numeric"
            value={revenue}
            onChange={(e) => setRevenue(e.target.value)}
            autoComplete="off"
          />
          <span className={ui.hint}>Free units: use one currency and one period for every customer.</span>
        </div>
        <div className={ui.field}>
          <label htmlFor="cust-notes">Notes</label>
          <textarea
            id="cust-notes"
            className={ui.textarea}
            rows={3}
            value={notes}
            onChange={(e) => setNotes(e.target.value)}
          />
        </div>
        {error && (
          <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
            {error}
          </p>
        )}
        <div className={styles.footer}>
          <button type="button" className={`${ui.btn} ${ui.ghost}`} onClick={() => onClose()}>
            Cancel
          </button>
          <button type="submit" className={`${ui.btn} ${ui.primary}`} disabled={pending}>
            {customer ? 'Save' : 'Add customer'}
          </button>
        </div>
      </form>
    </Dialog>
  );
}
