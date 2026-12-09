import { useState } from 'react';
import type {
  NotificationDelivery,
  NotificationQuietHours,
  NotificationSettings,
  NotificationSettingsInput,
} from '../../api/types';
import ui from '../../styles/ui.module.css';
import { SettingsCard, SettingsRow, SettingsSection, SettingsToggle } from './SettingsParts';
import styles from './notifications.module.css';

// LAUN-295 (decisions-T97). Email delivery (immediate, hourly or daily digest) and quiet hours. Every text here is
// fixed; the server's reply replaces the view, as on the rest of the page. A digest holds no excerpt.

const DAYS = ['Sunday', 'Monday', 'Tuesday', 'Wednesday', 'Thursday', 'Friday', 'Saturday'] as const;
const ALL_DAYS = [0, 1, 2, 3, 4, 5, 6];
const DEFAULT_WINDOW: NotificationQuietHours = { start: '22:00', end: '07:00', days: ALL_DAYS };
// LAUN-379: the second window starts as the weekend night.
const DEFAULT_WINDOW2: NotificationQuietHours = { start: '23:00', end: '09:00', days: [5, 6] };

/** The zone of this device, or '' when the browser cannot say. */
export function deviceZone(): string {
  try {
    return Intl.DateTimeFormat().resolvedOptions().timeZone || '';
  } catch {
    return '';
  }
}

/** Every IANA zone the browser knows, with the stored one first if the list lacks it. */
export function zoneNames(current: string | null): string[] {
  let all: string[] = [];
  try {
    all =
      (Intl as unknown as { supportedValuesOf?: (k: string) => string[] }).supportedValuesOf?.('timeZone') ??
      [];
  } catch {
    all = [];
  }
  const out = all.length > 0 ? all : ['UTC'];
  return current && !out.includes(current) ? [current, ...out] : out;
}

const EVENT_NAMES: Record<string, string> = {
  assigned: 'Assigned to me',
  mention: 'Mentions',
  comment: 'Comments',
  state_change: 'Status changes',
  new_issue: 'New issues',
  change_request: 'Change requests',
  project_follow: 'Followed project activity',
  pulse_summary: 'Pulse summary',
  project_update_due: 'Project updates due',
};

const hourLabel = (h: number) => `${String(h).padStart(2, '0')}:00`;

export function DeliverySection({
  s,
  save,
}: {
  s: NotificationSettings;
  save: (input: NotificationSettingsInput) => void;
}) {
  const zone = s.timeZone ?? '';
  const [notice, setNotice] = useState<string | null>(null);
  // A digest and a quiet window need a zone: the first save that needs one also sends this device's zone. When
  // the stored zone is empty and the device gives none, nothing is sent: the person must choose a zone first.
  const needsZone = zone === '' && deviceZone() === '';
  const withZone = (input: NotificationSettingsInput): NotificationSettingsInput =>
    zone === '' && deviceZone() !== '' ? { ...input, timeZone: deviceZone() } : input;
  const saveNeedingZone = (input: NotificationSettingsInput) => {
    if (needsZone) {
      setNotice('Choose a time zone first.');
      return;
    }
    setNotice(null);
    save(withZone(input));
  };
  const q = s.quietHours;
  const q2 = s.quietHours2 ?? null;
  const saveWindow = (next: NotificationQuietHours) => saveNeedingZone({ quietHours: next });
  const saveWindow2 = (next: NotificationQuietHours) => saveNeedingZone({ quietHours2: next });
  const emailOff = s.emailEnabled
    ? s.events.filter((e) => e.resolved.email.value === 'off').map((e) => EVENT_NAMES[e.event] ?? e.event)
    : [];

  return (
    <>
      <SettingsSection
        title="Email delivery"
        description="Choose how email reaches you. A digest is one mail for many updates. It lists the issue, the change and a link, and never a comment excerpt. It skips updates you already read in the inbox."
      >
        {emailOff.length > 0 && (
          <p className={styles.note}>
            Email is off for: {emailOff.join(', ')}. A digest never includes these. Change them under What you
            hear about.
          </p>
        )}
        {notice && (
          <p role="alert" className={styles.error}>
            {notice}
          </p>
        )}
        <SettingsCard>
          <SettingsRow
            label="Send email"
            labelFor="delivery-mode"
            description="Push, webhooks and chat are not batched."
          >
            <select
              id="delivery-mode"
              className={ui.select}
              value={s.delivery}
              onChange={(e) => {
                const mode = e.target.value as NotificationDelivery;
                const input: NotificationSettingsInput = {
                  delivery: mode,
                  ...(mode === 'daily' && s.digestHour === null ? { digestHour: 8 } : {}),
                };
                if (mode === 'immediate') save(input);
                else saveNeedingZone(input);
              }}
            >
              <option value="immediate">Right away</option>
              <option value="hourly">As an hourly digest</option>
              <option value="daily">As a daily digest</option>
            </select>
          </SettingsRow>
          {s.delivery === 'daily' && (
            <SettingsRow
              label="Digest time"
              labelFor="digest-hour"
              description="The hour the digest goes out, in your time zone."
            >
              <select
                id="digest-hour"
                className={ui.select}
                value={s.digestHour ?? 8}
                onChange={(e) => save({ digestHour: Number(e.target.value) })}
              >
                {Array.from({ length: 24 }, (_, h) => (
                  <option key={h} value={h}>
                    {hourLabel(h)}
                  </option>
                ))}
              </select>
            </SettingsRow>
          )}
          <SettingsRow
            label="Time zone"
            labelFor="time-zone"
            description="Used for the digest time and for quiet hours."
          >
            <select
              id="time-zone"
              className={ui.select}
              value={zone}
              onChange={(e) => {
                setNotice(null);
                save({ timeZone: e.target.value });
              }}
            >
              {zone === '' && <option value="">Not set</option>}
              {zoneNames(s.timeZone).map((z) => (
                <option key={z} value={z}>
                  {z}
                </option>
              ))}
            </select>
          </SettingsRow>
        </SettingsCard>
      </SettingsSection>

      <SettingsSection
        title="Quiet hours"
        description="No email, push or personal webhook inside the window. The inbox still gets every update. Email held in the window goes out after it as one digest."
      >
        <SettingsCard>
          <SettingsRow label="Turn on quiet hours" description="The window starts on the days you choose.">
            <SettingsToggle
              checked={q !== null}
              onChange={(on) => (on ? saveWindow(DEFAULT_WINDOW) : save({ quietHours: null }))}
              label="Turn on quiet hours"
            />
          </SettingsRow>
          {q && (
            <>
              <QuietWindowRows id="quiet" suffix="" q={q} save={saveWindow} />
              <SettingsRow
                label="Add a second window"
                description="A second window has its own days and times, for example for the weekend."
              >
                <SettingsToggle
                  checked={q2 !== null}
                  onChange={(on) =>
                    on ? saveNeedingZone({ quietHours2: DEFAULT_WINDOW2 }) : save({ quietHours2: null })
                  }
                  label="Add a second window"
                />
              </SettingsRow>
              {q2 && <QuietWindowRows id="quiet2" suffix=" (second window)" q={q2} save={saveWindow2} />}
            </>
          )}
        </SettingsCard>
      </SettingsSection>
    </>
  );
}

/** The times and days of one quiet window. The second window's controls say so in their names. */
function QuietWindowRows({
  id,
  suffix,
  q,
  save,
}: {
  id: string;
  suffix: string;
  q: NotificationQuietHours;
  save: (next: NotificationQuietHours) => void;
}) {
  return (
    <>
      <SettingsRow label={`From${suffix}`} labelFor={`${id}-start`}>
        <input
          id={`${id}-start`}
          type="time"
          className={ui.input}
          value={q.start}
          onChange={(e) =>
            e.target.value && e.target.value !== q.end && save({ ...q, start: e.target.value })
          }
        />
      </SettingsRow>
      <SettingsRow
        label={`Until${suffix}`}
        labelFor={`${id}-end`}
        description="An end that is not after the start is on the next day."
      >
        <input
          id={`${id}-end`}
          type="time"
          className={ui.input}
          value={q.end}
          onChange={(e) =>
            e.target.value && e.target.value !== q.start && save({ ...q, end: e.target.value })
          }
        />
      </SettingsRow>
      <div className={styles.days} role="group" aria-label={`Days the window starts on${suffix}`}>
        {DAYS.map((name, d) => {
          const on = q.days.includes(d);
          return (
            <label key={name} className={styles.radio}>
              <input
                type="checkbox"
                aria-label={`${name}${suffix}`}
                checked={on}
                disabled={on && q.days.length === 1}
                onChange={() =>
                  save({ ...q, days: on ? q.days.filter((x) => x !== d) : [...q.days, d].sort() })
                }
              />
              <span>{name}</span>
            </label>
          );
        })}
      </div>
    </>
  );
}
