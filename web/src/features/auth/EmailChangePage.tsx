import { useEffect, useRef, useState } from 'react';
import { Link } from 'react-router-dom';
import { decideEmailChange } from '../../api/queries';
import { useAppTitle } from '../../lib/documentTitle';
import { decideErrorText } from '../settings/profileText';
import styles from './setup.module.css';
import ui from '../../styles/ui.module.css';

// LAUN-298 (decisions-T88 #7). The public `/email-change#<token>` page: the link in the email to the OLD address
// of a login email change. Opening it NEVER acts (mail scanners open links): only a button sends the POST. The
// token is in the URL fragment, so no server or proxy log holds it; it is posted in the body and never shown.
// The fragment is removed from the address bar after it is read. No server text reaches the screen.

const TOKEN_RE = /^[A-Za-z0-9_-]{43}$/;

type Phase = 'loading' | 'ask' | 'busy' | 'approved' | 'applied' | 'cancelled' | 'bad' | 'retry' | 'limited';

function readToken(): string {
  const t = window.location.hash.replace(/^#/, '');
  return TOKEN_RE.test(t) ? t : '';
}

export function EmailChangePage() {
  useAppTitle('Login email change');
  const [token] = useState(readToken);
  const [phase, setPhase] = useState<Phase>(token ? 'loading' : 'bad');
  const [masked, setMasked] = useState('');
  const heading = useRef<HTMLHeadingElement>(null);
  useEffect(() => {
    if (window.location.hash)
      window.history.replaceState(null, '', window.location.pathname + window.location.search);
  }, []);
  useEffect(() => heading.current?.focus(), [phase]);
  // `show` changes nothing: it checks the token and returns the masked new address, so the person sees what
  // they approve. A dead link learns nothing and gets the dead-link page.
  useEffect(() => {
    if (!token) return;
    let live = true;
    decideEmailChange(token, 'show').then(
      (r) => {
        if (!live) return;
        setMasked(r.newEmailMasked ?? '');
        setPhase('ask');
      },
      (e) => live && setPhase(decideErrorText(e) === 'bad' ? 'bad' : 'retry'),
    );
    return () => {
      live = false;
    };
  }, [token]);

  async function go(action: 'approve' | 'cancel') {
    setPhase('busy');
    try {
      const r = await decideEmailChange(token, action);
      setPhase(r.status === 'pending' ? 'ask' : r.status);
    } catch (e) {
      setPhase(decideErrorText(e));
    }
  }

  const askish = phase === 'ask' || phase === 'busy' || phase === 'retry' || phase === 'limited';
  return (
    <main className={styles.page}>
      <div className={styles.card}>
        {phase === 'loading' && <p>Checking the link…</p>}
        {askish && (
          <>
            <h1 className={styles.title} tabIndex={-1} ref={heading}>
              Change your login email?
            </h1>
            <p>
              Someone asked to change the login email of your Launchpad account to <strong>{masked}</strong>.
              If it was you, approve. If it was not you, cancel: that also logs out every session of your
              account.
            </p>
            {phase === 'retry' && (
              <p role="alert">Could not reach the server. Check your connection and try again.</p>
            )}
            {phase === 'limited' && <p role="alert">Too many requests. Wait a while and try again.</p>}
            <div className={styles.actions}>
              <button
                type="button"
                className={`${ui.btn} ${ui.primary}`}
                disabled={phase === 'busy'}
                onClick={() => void go('approve')}
              >
                Approve
              </button>
              <button
                type="button"
                className={`${ui.btn} ${ui.danger}`}
                disabled={phase === 'busy'}
                onClick={() => void go('cancel')}
              >
                Cancel the change
              </button>
            </div>
          </>
        )}
        {phase === 'approved' && (
          <>
            <h1 className={styles.title} tabIndex={-1} ref={heading}>
              Approved
            </h1>
            <p>The change finishes when the code sent to the new address is entered in Launchpad.</p>
          </>
        )}
        {phase === 'applied' && (
          <>
            <h1 className={styles.title} tabIndex={-1} ref={heading}>
              Your login email changed
            </h1>
            <p>
              <Link to="/login">Log in</Link> with the new address.
            </p>
          </>
        )}
        {phase === 'cancelled' && (
          <>
            <h1 className={styles.title} tabIndex={-1} ref={heading}>
              Change cancelled
            </h1>
            <p>
              Your login email stays as it is. Every session of your account was logged out. Log in again with
              a code.
            </p>
          </>
        )}
        {phase === 'bad' && (
          <>
            <h1 className={styles.title} tabIndex={-1} ref={heading}>
              This link does not work
            </h1>
            <p>The link is wrong, expired, used or cancelled. Start the change again in Settings, Profile.</p>
          </>
        )}
      </div>
    </main>
  );
}
