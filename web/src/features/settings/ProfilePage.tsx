import { useState, type FormEvent, type ReactNode } from 'react';
import { Link, useNavigate } from 'react-router-dom';
import {
  useCancelEmailChange,
  useConfirmEmailChange,
  useLeaveOrg,
  useMyEmailChange,
  useRequestEmailChange,
  useResendEmailChangeLink,
} from '../../api/queries';
import { ApiError } from '../../api/errors';
import { useOrgSlug } from '../../api/org';
import { Dialog } from '../../ui/Dialog';
import { Spinner } from '../../ui/States';
import { useAuthedSession } from '../auth/session';
import { SettingsCard, SettingsPage, SettingsRow, SettingsSection } from './SettingsParts';
import { EMAIL_RE, confirmText, leaveText, loadText, requestText } from './profileText';
import ui from '../../styles/ui.module.css';
import styles from './settings.module.css';

// LAUN-298 (decisions-T88). Settings > Profile, for every member: change the login email (a code from the new
// address AND an approval link from the old address; both are needed) and leave this organization. The page
// never says whether an address is taken: the server answers the same for every address, and so does this text.

export function ProfilePage() {
  const { user } = useAuthedSession();
  return (
    <SettingsPage title="Profile" description="Your login email, and your membership of this organization.">
      <SettingsSection title="Login email">
        <EmailChange current={user.email ?? ''} />
      </SettingsSection>
      <SettingsSection title="Leave this organization">
        <LeaveOrg />
      </SettingsSection>
    </SettingsPage>
  );
}

function EmailChange({ current }: { current: string }) {
  const org = useOrgSlug();
  const change = useMyEmailChange();
  const request = useRequestEmailChange();
  const confirm = useConfirmEmailChange();
  const cancel = useCancelEmailChange();
  const resend = useResendEmailChangeLink();
  const [email, setEmail] = useState('');
  const [code, setCode] = useState('');
  const [error, setError] = useState<string | null>(null);
  const [note, setNote] = useState<ReactNode>(null);

  if (change.isPending) return <Spinner label="Loading your login email" />;
  if (change.isError) {
    return (
      <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
        {loadText(change.error)}
      </p>
    );
  }
  const st = change.data;

  function onRequest(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setNote(null);
    const value = email.trim();
    if (!EMAIL_RE.test(value)) {
      setError('Enter a valid email address.');
      return;
    }
    request.mutate(value, {
      onSuccess: () => {
        setEmail('');
        setCode('');
        setNote(null);
      },
      onError: (err) => setError(requestText(err)),
    });
  }

  function onConfirm(e: FormEvent) {
    e.preventDefault();
    setError(null);
    setNote(null);
    if (!/^[0-9]{6}$/.test(code.trim())) {
      setError('The code has six digits.');
      return;
    }
    confirm.mutate(code.trim(), {
      onSuccess: (r) => {
        setCode('');
        setNote(
          r.status === 'applied' ? (
            <>
              Your login email changed. Your other sessions were logged out. Personal access tokens are kept:
              review them in <Link to={`/${org}/settings/tokens`}>Settings, Tokens</Link>.
            </>
          ) : (
            'The code is right. The change finishes when you approve it from the link in the email sent to your old address.'
          ),
        );
      },
      onError: (err) => setError(confirmText(err)),
    });
  }

  return (
    <SettingsCard padded>
      <p>
        You log in with <strong>{current || 'no email'}</strong>.
      </p>
      {error && (
        <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
          {error}
        </p>
      )}
      {note && <p role="status">{note}</p>}
      {st.pending ? (
        <div>
          <p>
            A change to <strong>{st.newEmail}</strong> is waiting. It needs two steps, and it ends in one
            hour.
          </p>
          <ul>
            <li>
              New address: {st.newAddressConfirmed ? 'code entered.' : 'enter the code sent to that address.'}
            </li>
            <li>
              Old address:{' '}
              {st.oldAddressApproved ? 'approved.' : 'open the link in the email sent to it, and approve.'}
            </li>
          </ul>
          {!st.newAddressConfirmed && (
            <form onSubmit={onConfirm} aria-label="Confirm the new address">
              <label htmlFor="profile-code">Code from the new address</label>
              <input
                id="profile-code"
                className={ui.input}
                inputMode="numeric"
                autoComplete="one-time-code"
                maxLength={6}
                value={code}
                onChange={(e) => setCode(e.target.value)}
              />
              <div className={styles.actions}>
                <button type="submit" className={`${ui.btn} ${ui.primary}`} disabled={confirm.isPending}>
                  {confirm.isPending ? 'Checking…' : 'Confirm code'}
                </button>
              </div>
            </form>
          )}
          <div className={styles.actions}>
            {!st.oldAddressApproved && (
              <button
                type="button"
                className={`${ui.btn} ${ui.ghost}`}
                disabled={resend.isPending}
                onClick={() => {
                  setError(null);
                  setNote(null);
                  resend.mutate(undefined, {
                    onSuccess: () =>
                      setNote('A new link was sent to your old address. The earlier link no longer works.'),
                    onError: (err) =>
                      setError(
                        err instanceof ApiError && err.status === 429
                          ? 'Too many requests. Try again later.'
                          : 'Could not send the link. Try again.',
                      ),
                  });
                }}
              >
                Send the old-address link again
              </button>
            )}
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              disabled={cancel.isPending}
              onClick={() => {
                setError(null);
                setNote(null);
                cancel.mutate(undefined, {
                  onError: () => setError('Could not cancel the change. Try again.'),
                });
              }}
            >
              Cancel the change
            </button>
          </div>
        </div>
      ) : (
        <form onSubmit={onRequest} aria-label="Change the login email" noValidate>
          <label htmlFor="profile-email">New email address</label>
          <input
            id="profile-email"
            type="email"
            className={ui.input}
            autoComplete="email"
            value={email}
            onChange={(e) => setEmail(e.target.value)}
          />
          <p className={styles.hint}>
            We send a code to the new address, and a link to your old address. The change happens only after
            you use both.
          </p>
          <div className={styles.actions}>
            <button type="submit" className={`${ui.btn} ${ui.primary}`} disabled={request.isPending}>
              {request.isPending ? 'Sending…' : 'Send the codes'}
            </button>
          </div>
        </form>
      )}
    </SettingsCard>
  );
}

function LeaveOrg() {
  const org = useOrgSlug();
  const leave = useLeaveOrg();
  const nav = useNavigate();
  const [open, setOpen] = useState(false);
  const [error, setError] = useState<string | null>(null);
  return (
    <SettingsCard>
      <SettingsRow
        label="Leave this organization"
        description="You lose your access, follows, inbox and tokens here. Your work stays, with no author. An admin can invite you again."
      >
        <button
          type="button"
          className={`${ui.btn} ${ui.danger}`}
          onClick={() => {
            setError(null);
            setOpen(true);
          }}
        >
          Leave…
        </button>
      </SettingsRow>
      {open && (
        <Dialog title={`Leave ${org}?`} width={460} onClose={() => setOpen(false)}>
          <p>
            This ends your membership of this organization. Your team access, follows, notification settings,
            inbox and tokens for it are deleted. The issues, comments and documents you made stay, but they no
            longer name you as author. Your account and your other organizations stay. This cannot be undone.
          </p>
          {error && (
            <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
              {error}
            </p>
          )}
          <div className={styles.actions}>
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              onClick={() => setOpen(false)}
              data-autofocus
            >
              Cancel
            </button>
            <button
              type="button"
              className={`${ui.btn} ${ui.danger}`}
              disabled={leave.isPending}
              onClick={() =>
                leave.mutate(undefined, {
                  onSuccess: () => nav('/', { replace: true }),
                  onError: (e) => setError(leaveText(e)),
                })
              }
            >
              {leave.isPending ? 'Leaving…' : 'Leave organization'}
            </button>
          </div>
        </Dialog>
      )}
    </SettingsCard>
  );
}
