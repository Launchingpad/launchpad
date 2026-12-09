import { useCallback, useEffect, useMemo, useRef } from 'react';
import { PersonAvatar, PersonName } from '../../ui/PersonName';
import { Link, NavLink, Outlet, useLocation, useMatch, useNavigate } from 'react-router-dom';
import { useQueryClient } from '@tanstack/react-query';
import { useOrgSlug } from '../../api/org';
import { useOrgEvents } from '../../api/events';
import { useInboxLive } from '../../api/notifications';
import { useProduct } from '../../api/products';
import { usePulseSettings } from '../../api/pulse';
import { useOrgDetail, useOrgList, useProducts, useTeams } from '../../api/queries';
import { keys } from '../../api/keys';
import { useAuthedSession, useLogout } from '../auth/session';
import { useCanOpenSettings, useIsOrgAdmin } from '../settings/access';
import { useUi } from './ui-context';
import { useHotkeys } from '../../lib/hotkeys';
import { useTheme } from '../../lib/theme';
import { ThemeSync } from '../settings/ThemeSync';
import { presets } from '../issues/filters';
import { useSavedViews } from '../views/queries';
import { sidebarViews } from '../views/sidebarViews';
import { CreateIssueDialog } from '../issues/CreateIssueDialog';
import { BulkCreateDialog } from '../issues/BulkCreateDialog';
import { CommandPalette } from '../palette/CommandPalette';
import { InboxBell } from '../inbox/InboxBell';
import { WhatsNewButton } from '../../whatsnew/WhatsNewButton';
import { UnreadBadge } from '../inbox/InboxControls';
import { DraftsNavLink } from '../drafts/DraftsNavLink';
import inboxStyles from '../inbox/inbox.module.css';
import { ShortcutHelp } from './ShortcutHelp';
import { FavoritesSection } from './FavoritesSection';
import { TeamNavItem } from './TeamNavItem';
import { TeamGroups } from './TeamGroups';
import { buildGroups } from './sidebarGroups';
import { AlertStack } from '../../ui/AlertStack';
import { OnboardingBanner } from '../settings/OnboardingBanner';
import { SettingsSidebar } from '../settings/SettingsSidebar';
import { Logo } from '../../ui/Logo';
import { Menu, type MenuItem } from '../../ui/Menu';
import {
  IconInbox,
  IconList,
  IconClock,
  IconMerge,
  IconChart,
  IconProject,
  IconTarget,
  IconMenu,
  IconMoon,
  IconPlus,
  IconPulse,
  IconSearch,
  IconStack,
  IconSun,
  IconUser,
} from '../../ui/Icons';
import ui from '../../styles/ui.module.css';
import styles from './shell.module.css';

export function Shell() {
  const org = useOrgSlug();
  const nav = useNavigate();
  const loc = useLocation();
  const qc = useQueryClient();
  const { user, orgs } = useAuthedSession();
  const logout = useLogout();
  const isAdmin = useIsOrgAdmin();
  const canOpenSettings = useCanOpenSettings();
  const teams = useTeams();
  // Pulse (LAUN-296): "always" shows the entry, "badge" only with unseen updates (and while the page is open),
  // "never" not at all. An error (an agent token, 403) hides it.
  const pulse = usePulseSettings();
  const pulseUnseen = pulse.data?.unseen ?? 0;
  const onPulse = useLocation().pathname.endsWith('/pulse');
  const pulseShown =
    !!pulse.data &&
    (pulse.data.sidebar === 'always' || (pulse.data.sidebar === 'badge' && (pulseUnseen > 0 || onPulse)));
  const savedViews = useSavedViews(); // LAUN-253
  const products = useProducts();
  // No product to show: the flat list, exactly as before products (T18 #7).
  const groups = useMemo(
    () => (teams.data && products.data ? buildGroups(teams.data, products.data) : null),
    [teams.data, products.data],
  );
  const { openCreate, setPaletteOpen, setHelpOpen, sidebarOpen, setSidebarOpen, paletteOpen } = useUi();
  const teamMatch = useMatch('/:org/team/:team/*');
  // The product page (LAUN-65): the dialog opens with that product's teams first (T18 #24).
  const productSlug = useMatch('/:org/product/:slug/*')?.params.slug?.toLowerCase();
  const productOnPage = useProduct(productSlug);
  const createHere = useCallback(
    (pickTemplate?: boolean) => {
      const here = teamMatch
        ? { team: teamMatch.params.team }
        : productSlug && productOnPage.data?.teams.length
          ? { firstTeams: productOnPage.data.teams.map((t) => t.key) }
          : {};
      openCreate(pickTemplate ? { ...here, pickTemplate: true } : here);
    },
    [openCreate, teamMatch, productSlug, productOnPage.data],
  );
  // Settings replace the app sidebar with their own (LAUN-26).
  const inSettings = useMatch('/:org/settings/*') !== null;
  const { pref, cycle } = useTheme();

  const onUnauthorized = useCallback(() => qc.setQueryData(keys.session, null), [qc]);
  const conn = useOrgEvents(org, onUnauthorized);
  useInboxLive(org, onUnauthorized);

  // LAUN-294: G then I (within a second, any case, nothing between) opens the inbox. A capture listener keeps
  // the last two keys, so another key between G and I disarms the chord.
  const keysSeen = useRef<{ key: string; at: number }[]>([]);
  useEffect(() => {
    const onKey = (e: KeyboardEvent) => {
      if (['Shift', 'Control', 'Alt', 'Meta', 'CapsLock'].includes(e.key)) return;
      keysSeen.current = [...keysSeen.current.slice(-1), { key: e.key.toLowerCase(), at: Date.now() }];
    };
    document.addEventListener('keydown', onKey, true);
    return () => document.removeEventListener('keydown', onKey, true);
  }, []);
  const goInbox = useCallback(() => {
    const [prev, cur] = keysSeen.current;
    if (prev?.key === 'g' && cur && cur.at - prev.at < 1000) nav(`/${org}/inbox`);
  }, [nav, org]);
  useHotkeys({
    i: goInbox,
    I: goInbox,
    c: () => createHere(),
    C: () => createHere(true), // LAUN-360: New issue from template
    '?': () => setHelpOpen(true),
    'mod+k': () => setPaletteOpen(!paletteOpen),
  });

  // Close the mobile drawer after any navigation.
  useEffect(() => setSidebarOpen(false), [loc.pathname, loc.search, setSidebarOpen]);
  // Remember the org for the next visit (a preference, not a credential).
  useEffect(() => {
    try {
      localStorage.setItem('devops-last-org', org);
    } catch {
      /* storage blocked */
    }
  }, [org]);

  const current = orgs.find((o) => o.slug === org);
  // LAUN-22: the logos. The current org's comes from its own record; the list is read only when there is
  // another org to show in the switcher.
  const detail = useOrgDetail();
  const orgList = useOrgList(orgs.length > 1);
  const logoOf = (slug: string) =>
    slug === org ? detail.data?.avatarUrl : orgList.data?.find((o) => o.slug === slug)?.avatarUrl;
  const orgName = current?.name ?? org;
  const orgItems: MenuItem[] = [
    { label: 'Organisations', heading: true, onSelect: () => {} },
    ...orgs.map((o) => ({
      label: o.name,
      icon: <Logo name={o.name} src={logoOf(o.slug)} size={18} decorative />,
      current: o.slug === org,
      onSelect: () => nav(`/${o.slug}/issues`),
    })),
    ...(canOpenSettings ? [{ label: 'Settings', onSelect: () => nav(`/${org}/settings`) }] : []),
  ];
  const userItems: MenuItem[] = [
    { label: `Mode: ${pref}`, icon: pref === 'dark' ? <IconMoon /> : <IconSun />, onSelect: cycle },
    { label: 'Settings', onSelect: () => nav(`/${org}/settings`) },
    { label: 'Keyboard shortcuts', onSelect: () => setHelpOpen(true) },
    { label: 'Sign out', danger: true, onSelect: () => void logout() },
  ];
  const link = ({ isActive }: { isActive: boolean }) => `${styles.link} ${isActive ? styles.active : ''}`;

  return (
    <div className={styles.app}>
      <ThemeSync />
      <a className="skip-link" href="#main">
        Skip to content
      </a>
      {sidebarOpen && (
        <div className={styles.backdrop} onClick={() => setSidebarOpen(false)} aria-hidden="true" />
      )}
      <aside className={`${styles.sidebar} ${sidebarOpen ? styles.open : ''}`} aria-label="Sidebar">
        {inSettings ? (
          <div className={styles.settingsSide}>
            <SettingsSidebar />
          </div>
        ) : (
          <>
            <Menu
              label="Switch organisation"
              items={orgItems}
              triggerClassName={styles.orgBtn}
              trigger={
                <>
                  <Logo name={orgName} src={logoOf(org)} decorative />
                  <span className={`${styles.grow} ${styles.orgName}`}>{orgName}</span>
                </>
              }
            />
            <div className={styles.actions}>
              <button
                type="button"
                className={`${ui.btn} ${styles.grow}`}
                onClick={() => setPaletteOpen(true)}
              >
                <IconSearch /> Search <kbd style={{ marginLeft: 'auto' }}>⌘K</kbd>
              </button>
              <InboxBell />
              <WhatsNewButton />
              <button
                type="button"
                className={`${ui.btn} ${ui.primary} ${ui.icon}`}
                aria-label="Create issue"
                title="Create issue (c)"
                onClick={() => createHere()}
              >
                <IconPlus />
              </button>
            </div>
            <nav aria-label="Primary" className={styles.nav}>
              <NavLink to={`/${org}/inbox`} className={link}>
                <IconInbox /> Inbox
                <UnreadBadge className={inboxStyles.navBadge} />
              </NavLink>
              {pulseShown && (
                <NavLink to={`/${org}/pulse`} className={link}>
                  <IconPulse /> Pulse
                  {pulseUnseen > 0 && (
                    <span className={inboxStyles.navBadge} data-testid="pulse-badge">
                      <span aria-hidden="true">{pulseUnseen > 99 ? '99+' : pulseUnseen}</span>
                      <span className="sr-only">{pulseUnseen} new</span>
                    </span>
                  )}
                </NavLink>
              )}
              <NavLink to={`/${org}/reviews`} className={link}>
                <IconMerge /> Reviews
              </NavLink>
              <DraftsNavLink org={org} link={link} />
              <NavLink to={`/${org}/reminders`} className={link}>
                <IconClock /> Reminders
              </NavLink>
              <NavLink to={`/${org}/my-issues`} className={link}>
                <IconUser /> My issues
              </NavLink>
              <NavLink to={`/${org}/issues`} end className={link}>
                <IconStack /> All issues
              </NavLink>
              <NavLink to={`/${org}/projects`} className={link}>
                <IconProject /> Projects
              </NavLink>
              <NavLink to={`/${org}/insights`} className={link}>
                <IconChart /> Insights
              </NavLink>
              <NavLink to={`/${org}/dashboards`} className={link}>
                <IconStack /> Dashboards
              </NavLink>
              <NavLink to={`/${org}/documents`} end className={link}>
                <IconList /> Documents
              </NavLink>
              <NavLink to={`/${org}/customers`} className={link}>
                <IconUser /> Customers
              </NavLink>
              <FavoritesSection link={link} />
              {detail.data?.initiativesEnabled && (
                <NavLink to={`/${org}/initiatives`} className={link}>
                  <IconTarget /> Initiatives
                </NavLink>
              )}
              <div className={styles.section}>Teams</div>
              {groups ? (
                <TeamGroups groups={groups} link={link} />
              ) : (
                teams.data?.map((t) => <TeamNavItem key={t.id} team={t} link={link} />)
              )}
              <div className={styles.section}>Views</div>
              <NavLink to={`/${org}/views`} end className={link}>
                <IconStack /> All views
              </NavLink>
              {sidebarViews(savedViews.data, user.id).map((v) => (
                <NavLink key={v.id} to={`/${org}/views/${v.id}`} className={link}>
                  {v.name}
                </NavLink>
              ))}
              {presets.map((p) => (
                <Link
                  key={p.id}
                  to={`/${org}/issues?${new URLSearchParams(p.search).toString()}`}
                  className={styles.link}
                >
                  {p.label}
                </Link>
              ))}
            </nav>
          </>
        )}
        <div className={styles.userRow}>
          <Menu
            label="User menu"
            up
            items={userItems}
            triggerClassName={styles.orgBtn}
            trigger={
              <>
                <PersonAvatar person={user} />
                <span className={styles.grow}>
                  <PersonName person={user} />
                </span>
                {isAdmin && <span className={styles.badge}>Admin</span>}
              </>
            }
          />
        </div>
      </aside>
      <div className={styles.main}>
        <header className={styles.topbar}>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost} ${ui.icon}`}
            aria-label="Open menu"
            onClick={() => setSidebarOpen(true)}
          >
            <IconMenu />
          </button>
          <Logo name={orgName} src={logoOf(org)} size={20} decorative />
          <strong className={styles.grow}>{orgName}</strong>
          <button
            type="button"
            className={`${ui.btn} ${ui.ghost} ${ui.icon}`}
            aria-label="Search"
            onClick={() => setPaletteOpen(true)}
          >
            <IconSearch />
          </button>
          <InboxBell />
          <WhatsNewButton />
          <button
            type="button"
            className={`${ui.btn} ${ui.primary} ${ui.icon}`}
            aria-label="Create issue"
            onClick={() => createHere()}
          >
            <IconPlus />
          </button>
        </header>
        <AlertStack>
          {conn === 'reconnecting' && (
            <div className={styles.conn} role="status">
              Reconnecting…
            </div>
          )}
          {!inSettings && <OnboardingBanner />}
        </AlertStack>
        <main id="main" className={styles.content} tabIndex={-1}>
          <Outlet />
        </main>
      </div>
      <CreateIssueDialog />
      <BulkCreateDialog />
      <CommandPalette />
      <ShortcutHelp />
    </div>
  );
}
