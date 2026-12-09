import { useRef, useState } from 'react';
import { ApiError } from '../../api/errors';
import { useOrgSlug } from '../../api/org';
import { useCalendarFeed, useMakeCalendarFeed, useRevokeCalendarFeed } from '../../api/queries';
import { apiBase } from '../../env';
import { Dialog } from '../../ui/Dialog';
import { EmptyState, Spinner } from '../../ui/States';
import { FixedError } from './FixedError';
import { SettingsCard, SettingsPage, SettingsSection } from './SettingsParts';
import org from './organisation.module.css';
import styles from './chatServices.module.css';
import ui from '../../styles/ui.module.css';

/** The download address of the one-off file (LAUN-269): a plain GET that the session cookie signs. */
export function cyclesIcsHref(slug: string): string {
  return `${apiBase()}/api/v1/orgs/${encodeURIComponent(slug)}/cycles.ics`;
}

/** The URL the server answers may be a path (no PUBLIC_BASE_URL): make it whole with this page's origin. */
export function absoluteFeedUrl(url: string): string {
  return new URL(url, window.location.origin).toString();
}

function when(iso: string): string {
  return new Date(iso).toLocaleDateString(undefined, { dateStyle: 'medium' });
}

type Ask = 'rotate' | 'revoke' | null;

/**
 * Settings, Calendar (LAUN-269, decisions-T77): a private link a calendar app can subscribe to, and a one-off
 * .ics download. The link is a secret. The server shows it once, in the answer that makes it, so this page
 * keeps it in memory only (never in the query cache, never in storage) and drops it when the page closes.
 */
export function CalendarPage() {
  const slug = useOrgSlug();
  const feed = useCalendarFeed();
  const make = useMakeCalendarFeed();
  const revoke = useRevokeCalendarFeed();
  const [url, setUrl] = useState<string | null>(null);
  const [ask, setAsk] = useState<Ask>(null);
  const [banner, setBanner] = useState<string | null>(null);
  const [copied, setCopied] = useState<'yes' | 'no' | null>(null);
  const flying = useRef(false);
  const inputRef = useRef<HTMLInputElement>(null);
  const forbidden = feed.error instanceof ApiError && feed.error.status === 403;

  async function doMake() {
    if (flying.current) return;
    flying.current = true;
    setBanner(null);
    setCopied(null);
    try {
      const r = await make.mutateAsync();
      setUrl(r.url ? absoluteFeedUrl(r.url) : null);
    } catch (err) {
      setBanner(err instanceof ApiError ? err.message : 'Could not make the link. Try again.');
    } finally {
      flying.current = false;
      setAsk(null);
    }
  }

  async function doRevoke() {
    if (flying.current) return;
    flying.current = true;
    setBanner(null);
    try {
      await revoke.mutateAsync();
      setUrl(null);
      setCopied(null);
    } catch (err) {
      setBanner(err instanceof ApiError ? err.message : 'Could not turn the calendar off. Try again.');
    } finally {
      flying.current = false;
      setAsk(null);
    }
  }

  async function copy() {
    if (!url) return;
    try {
      await navigator.clipboard.writeText(url);
      setCopied('yes');
    } catch {
      // No clipboard permission: select the text, so the person can copy it by hand.
      inputRef.current?.select();
      setCopied('no');
    }
  }

  const enabled = feed.data?.enabled === true;
  return (
    <SettingsPage
      title="Calendar"
      description="Subscribe Google Calendar, Apple Calendar or Outlook to the current and next cycles of your teams. The calendar shows each cycle as an all-day event. It holds no issue titles."
    >
      <div className={org.touch}>
        {feed.isPending ? (
          <Spinner label="Loading your calendar settings" />
        ) : forbidden ? (
          <EmptyState title="No calendar link for this account">
            <p>A calendar link belongs to a person. Agent tokens cannot have one.</p>
          </EmptyState>
        ) : feed.isError ? (
          <FixedError
            title="Could not load your calendar settings"
            error={feed.error}
            onRetry={() => void feed.refetch()}
          />
        ) : (
          <>
            {banner && (
              <p role="alert" className={`${ui.banner} ${ui.errorBanner}`}>
                {banner}
              </p>
            )}
            <SettingsSection
              title="Subscribe"
              description="The link is private. Anyone who has it can read your cycle names and dates, so do not share it. It never gives access to issues."
            >
              <SettingsCard padded>
                {url && (
                  <div className={ui.field}>
                    <label htmlFor="cal-url">Your calendar link</label>
                    <input
                      id="cal-url"
                      ref={inputRef}
                      className={ui.input}
                      readOnly
                      value={url}
                      onFocus={(e) => e.currentTarget.select()}
                      aria-describedby="cal-url-help"
                    />
                    <p id="cal-url-help" className={ui.hint}>
                      Copy it now. It is shown only once. If you lose it, make a new link.
                    </p>
                    <div>
                      <button type="button" className={`${ui.btn} ${ui.primary}`} onClick={() => void copy()}>
                        Copy link
                      </button>
                    </div>
                    <p role="status" className={ui.hint}>
                      {copied === 'yes' && 'Link copied.'}
                      {copied === 'no' && 'Could not copy. The link is selected: press Ctrl+C or Cmd+C.'}
                    </p>
                  </div>
                )}
                {!enabled ? (
                  <>
                    <p>The calendar is off. Make a link to turn it on.</p>
                    <button
                      type="button"
                      className={`${ui.btn} ${ui.primary}`}
                      aria-disabled={make.isPending || undefined}
                      onClick={() => !make.isPending && void doMake()}
                    >
                      {make.isPending ? 'Making…' : 'Make a calendar link'}
                    </button>
                  </>
                ) : (
                  <>
                    <p>
                      The calendar is on.
                      {feed.data?.createdAt ? ` The link was made on ${when(feed.data.createdAt)}.` : ''} It
                      shows only the teams you can see now.
                    </p>
                    <div className={styles.dlgActions}>
                      <button
                        type="button"
                        className={`${ui.btn} ${ui.ghost}`}
                        onClick={() => setAsk('rotate')}
                      >
                        Make a new link
                      </button>
                      <button
                        type="button"
                        className={`${ui.btn} ${ui.danger}`}
                        onClick={() => setAsk('revoke')}
                      >
                        Turn off
                      </button>
                    </div>
                  </>
                )}
              </SettingsCard>
            </SettingsSection>
            <SettingsSection title="How to subscribe">
              <SettingsCard padded>
                <ul>
                  <li>Google Calendar: Other calendars, Add by URL, paste the link.</li>
                  <li>Apple Calendar: File, New Calendar Subscription, paste the link.</li>
                  <li>Outlook: Add calendar, Subscribe from web, paste the link.</li>
                </ul>
                <p className={ui.hint}>
                  Calendar apps look for changes about once an hour, and Google Calendar can take longer.
                </p>
              </SettingsCard>
            </SettingsSection>
            <SettingsSection
              title="Download once"
              description="A .ics file of the current and next cycles of your teams, to open in a calendar app. It does not update."
            >
              <SettingsCard padded>
                <a
                  className={`${ui.btn} ${ui.ghost}`}
                  href={cyclesIcsHref(slug)}
                  download="launchpad-cycles.ics"
                >
                  Download .ics file
                </a>
              </SettingsCard>
            </SettingsSection>
          </>
        )}
      </div>
      {ask && (
        <Dialog
          title={ask === 'rotate' ? 'Make a new link?' : 'Turn off the calendar?'}
          width={460}
          onClose={() => setAsk(null)}
        >
          <p>
            {ask === 'rotate'
              ? 'The old link stops working at once. Every calendar that uses it must subscribe again with the new link.'
              : 'The link stops working at once. Calendars that use it show no new changes. You can make a new link later.'}
          </p>
          <div className={styles.dlgActions}>
            <button
              type="button"
              className={`${ui.btn} ${ui.ghost}`}
              onClick={() => setAsk(null)}
              data-autofocus
            >
              Cancel
            </button>
            <button
              type="button"
              className={`${ui.btn} ${ask === 'rotate' ? ui.primary : ui.danger}`}
              aria-disabled={make.isPending || revoke.isPending || undefined}
              onClick={() => void (ask === 'rotate' ? doMake() : doRevoke())}
            >
              {ask === 'rotate' ? 'Make a new link' : 'Turn off'}
            </button>
          </div>
        </Dialog>
      )}
    </SettingsPage>
  );
}
