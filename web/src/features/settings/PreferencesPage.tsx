import { useId, useMemo } from 'react';
import { useMyPrefs, useSetMyPrefs, useTeams } from '../../api/queries';
import type { UserPreferencesPatch } from '../../api/types';
import ui from '../../styles/ui.module.css';
import { useToast } from '../../ui/Toast';
import { SettingsCard, SettingsPage, SettingsRow, SettingsSection, SettingsToggle } from './SettingsParts';
import { zoneNames } from '../../lib/prefs';
import { fullDate, useDisplayFormats } from '../../lib/time';
import {
  DATE_FORMAT_OPTIONS,
  EMOTICON_HINT,
  HOME_BASE,
  NAME_OPTIONS,
  PREFERENCES_LEAD,
  SAVE_FAILED,
  SUBMIT_HINT_PHONE,
  SUBMIT_OPTIONS,
  TIME_OPTIONS,
  WEEK_OPTIONS,
  ZONE_AUTO,
  ZONE_HINT,
} from './preferencesText';

// LAUN-297 (decisions-T65-account-preferences.md). Settings > Preferences, for every member: where the app opens,
// the first day of the week, how people are named, the key that sends, and the two auto-assign switches. A choice
// applies at once (the cached value changes first); a refused or failed save puts the old value back and says so.

export function PreferencesPage() {
  useDisplayFormats(); // LAUN-354: draw again when the date formats change
  const prefs = useMyPrefs();
  const teams = useTeams();
  const set = useSetMyPrefs();
  const toast = useToast();
  const id = useId();
  const save = (patch: UserPreferencesPatch) =>
    set.mutate(patch, { onError: () => toast.show(SAVE_FAILED, { kind: 'error' }) });

  const zones = useMemo(() => {
    const z = zoneNames();
    return prefs.timeZone !== ZONE_AUTO && !z.includes(prefs.timeZone) ? [prefs.timeZone, ...z] : z;
  }, [prefs.timeZone]);
  const sample = fullDate(new Date().toISOString());

  const home = HOME_BASE.map((o) => ({ ...o }));
  for (const t of teams.data ?? []) home.push({ value: `team:${t.key}`, label: `Team ${t.name} (${t.key})` });
  // A key this org does not have (the value follows the person to every org): keep the select controlled.
  if (!home.some((o) => o.value === prefs.homeView))
    home.push({ value: prefs.homeView, label: `Team ${prefs.homeView.slice(5)} (not in this organisation)` });

  return (
    <SettingsPage title="Preferences" description={PREFERENCES_LEAD}>
      <SettingsSection title="Opening and display">
        <SettingsCard>
          <SettingsRow
            label="Home view"
            labelFor={`${id}-home`}
            description="Where Launchpad opens when you open an organisation."
          >
            <select
              id={`${id}-home`}
              className={ui.select}
              value={prefs.homeView}
              onChange={(e) => save({ homeView: e.target.value })}
            >
              {home.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>
          </SettingsRow>
          <SettingsRow
            label="First day of the week"
            labelFor={`${id}-week`}
            description="The order of the weekdays in the choices that list them and in the calendar of a date field."
          >
            <select
              id={`${id}-week`}
              className={ui.select}
              value={prefs.firstDayOfWeek}
              onChange={(e) => save({ firstDayOfWeek: Number(e.target.value) as 0 | 1 | 6 })}
            >
              {WEEK_OPTIONS.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>
          </SettingsRow>
          <SettingsRow
            label="Date format"
            labelFor={`${id}-datefmt`}
            description="How a date reads in a date field and in a day label. You can always type YYYY-MM-DD."
          >
            <select
              id={`${id}-datefmt`}
              className={ui.select}
              value={prefs.dateFormat}
              onChange={(e) => save({ dateFormat: e.target.value as 'iso' | 'dmy' | 'mdy' })}
            >
              {DATE_FORMAT_OPTIONS.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>
          </SettingsRow>
          <SettingsRow
            label="Show people as"
            labelFor={`${id}-names`}
            description="Names of people in issues, comments, activity and pickers. Settings pages for admins keep full names."
          >
            <select
              id={`${id}-names`}
              className={ui.select}
              value={prefs.nameDisplay}
              onChange={(e) => save({ nameDisplay: e.target.value as 'full' | 'username' })}
            >
              {NAME_OPTIONS.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>
          </SettingsRow>
        </SettingsCard>
      </SettingsSection>
      <SettingsSection title="Time" description={`Your date and time now: ${sample}`}>
        <SettingsCard>
          <SettingsRow label="Time format" labelFor={`${id}-timefmt`}>
            <select
              id={`${id}-timefmt`}
              className={ui.select}
              value={prefs.timeFormat}
              onChange={(e) => save({ timeFormat: e.target.value as 'auto' | '12h' | '24h' })}
            >
              {TIME_OPTIONS.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>
          </SettingsRow>
          <SettingsRow label="Time zone" labelFor={`${id}-zone`} description={ZONE_HINT}>
            <select
              id={`${id}-zone`}
              className={ui.select}
              value={prefs.timeZone}
              onChange={(e) => save({ timeZone: e.target.value })}
            >
              <option value={ZONE_AUTO}>Follow my browser</option>
              {zones.map((z) => (
                <option key={z} value={z}>
                  {z}
                </option>
              ))}
            </select>
          </SettingsRow>
        </SettingsCard>
      </SettingsSection>
      <SettingsSection title="Writing">
        <SettingsCard>
          <SettingsRow
            label="Send with"
            labelFor={`${id}-submit`}
            description={`The key that sends a comment, an issue description or a new issue. ${SUBMIT_HINT_PHONE}`}
          >
            <select
              id={`${id}-submit`}
              className={ui.select}
              value={prefs.submitKey}
              onChange={(e) => save({ submitKey: e.target.value as 'enter' | 'mod-enter' })}
            >
              {SUBMIT_OPTIONS.map((o) => (
                <option key={o.value} value={o.value}>
                  {o.label}
                </option>
              ))}
            </select>
          </SettingsRow>
          <SettingsRow label="Turn emoticons into emoji" description={EMOTICON_HINT}>
            <SettingsToggle
              checked={prefs.convertEmoticons}
              onChange={(v) => save({ convertEmoticons: v })}
              label="Turn emoticons into emoji"
            />
          </SettingsRow>
        </SettingsCard>
      </SettingsSection>
      <SettingsSection
        title="Assigning"
        description="These apply in the web app. The API and agent tools never assign for you."
      >
        <SettingsCard>
          <SettingsRow
            label="Assign new issues to me"
            description="The new issue form starts with you as the assignee. You can clear it."
          >
            <SettingsToggle
              checked={prefs.autoAssignNew}
              onChange={(v) => save({ autoAssignNew: v })}
              label="Assign new issues to me"
            />
          </SettingsRow>
          <SettingsRow
            label="Assign me when I start an issue"
            description="Moving an unassigned issue to a started state assigns it to you."
          >
            <SettingsToggle
              checked={prefs.autoAssignStart}
              onChange={(v) => save({ autoAssignStart: v })}
              label="Assign me when I start an issue"
            />
          </SettingsRow>
        </SettingsCard>
      </SettingsSection>
    </SettingsPage>
  );
}
