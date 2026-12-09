import { productTeamsTitle, teamKeysShort } from '../../ui/teamKeys';
import { useEffect, useId, useMemo, useRef, useState, type ReactNode } from 'react';
import { useQueryClient } from '@tanstack/react-query';
import { useMatch, useNavigate } from 'react-router-dom';
import { keys } from '../../api/keys';
import { ApiError } from '../../api/errors';
import type { Issue } from '../../api/types';
import { prefillPath } from '../../lib/prefill';
import { useToast } from '../../ui/Toast';
import { useOrgSlug } from '../../api/org';
import { useFavorites } from '../../api/favorites';
import { favoritePath } from '../shell/FavoritesSection';
import { useProducts, useTeams } from '../../api/queries';
import { useClearRecents, useRecents, useRecordRecent, useSearch } from '../../api/search';
import type { SearchSegment, StateType } from '../../api/types';
import { useAuthedSession, useLogout } from '../auth/session';
import { openBulkCreate } from '../issues/bulkCreateStore';
import { useUi } from '../shell/ui-context';
import { LOOKS, useTheme } from '../../lib/theme';
import { useChooseTheme } from '../settings/useChooseTheme';
import { THEME_NAME } from '../settings/appearanceText';
import { Dialog } from '../../ui/Dialog';
import { StatusIcon } from '../../ui/Icons';
import ui from '../../styles/ui.module.css';
import styles from './palette.module.css';

interface Item {
  id: string;
  label: string;
  hint?: string;
  title?: string;
  group: string;
  icon?: React.ReactNode;
  /** A second line (a search snippet): plain text nodes, the matched runs in <mark>. */
  detail?: ReactNode;
  run: () => void;
}

/** LAUN-371: a snippet is a list of plain-text segments (decisions-T91 #14): text nodes, never markup. */
function Snippet({ segments }: { segments: SearchSegment[] }) {
  return (
    <>
      {segments.map((s, i) =>
        s.match ? (
          <mark key={i} className={styles.mark}>
            {s.text}
          </mark>
        ) : (
          <span key={i}>{s.text}</span>
        ),
      )}
    </>
  );
}

/** How many recent issues and recent searches show above the commands. */
const RECENT_SHOWN = 5;

const IDENT = /^[a-z][a-z0-9]*-\d+$/i;
/** A bare ticket number (`113`) or an identifier (`ORB-113`). */
const TICKET = /^(?:[a-z][a-z0-9]*-)?\d+$/i;

/**
 * LAUN-114: the team the palette was opened from: a team page (`/team/ORB/...`), or the team of the
 * issue page (the identifier's prefix). Undefined on All issues, My issues and the rest.
 */
function useTeamContext(teamKeys: string[] | undefined): string | undefined {
  const onTeam = useMatch('/:org/team/:team/*');
  const onIssue = useMatch('/:org/issue/:issue');
  const keys = teamKeys ?? [];
  const raw = onTeam?.params.team ?? onIssue?.params.issue?.slice(0, onIssue.params.issue.lastIndexOf('-'));
  return raw ? keys.find((k) => k.toLowerCase() === raw.toLowerCase()) : undefined;
}

export function CommandPalette() {
  const { paletteOpen } = useUi();
  return paletteOpen ? <Palette /> : null;
}

function Palette() {
  const org = useOrgSlug();
  const nav = useNavigate();
  const { orgs } = useAuthedSession();
  const logout = useLogout();
  const teams = useTeams();
  const products = useProducts();
  const favorites = useFavorites();
  const { setPaletteOpen, openCreate, setHelpOpen } = useUi();
  const toast = useToast();
  const qc = useQueryClient();
  // LAUN-264: on an issue page, "Copy pre-filled link" makes a /new link for a similar issue (title, team, state,
  // priority, assignee, labels, project, cycle; ids where the issue holds ids). Read from the cache: no new request.
  const onIssue = useMatch('/:org/issue/:issue');
  const pageIssue = onIssue ? qc.getQueryData<Issue>(keys.issue(org, onIssue.params.issue ?? '')) : undefined;
  const { setPref } = useTheme();
  const chooseTheme = useChooseTheme();
  const [q, setQ] = useState('');
  const [debounced, setDebounced] = useState('');
  const [active, setActive] = useState(0);
  const listId = useId();
  useEffect(() => {
    const t = setTimeout(() => setDebounced(q), 180);
    return () => clearTimeout(t);
  }, [q]);
  const teamKey = useTeamContext(teams.data?.map((t) => t.key));
  // Per palette opening only: closing the palette forgets the choice.
  const [allTeams, setAllTeams] = useState(false);
  const inputRef = useRef<HTMLInputElement>(null);
  // A ticket number finds the ticket in ANY team, so the scope does not apply to it.
  const ticketQuery = TICKET.test(debounced.trim());
  const scoped = teamKey !== undefined && !allTeams && !ticketQuery;
  const found = useSearch(debounced, scoped ? teamKey : '');
  // LAUN-371: the caller's own recent searches and issues. Choosing a result remembers it (fire and forget).
  const recents = useRecents();
  const record = useRecordRecent().mutate;
  const clearRecents = useClearRecents().mutate;
  const close = () => setPaletteOpen(false);
  const go = (path: string) => () => {
    close();
    nav(path);
  };

  const items = useMemo<Item[]>(() => {
    const text = q.trim().toLowerCase();
    const actions: Item[] = [
      {
        id: 'create',
        group: 'Actions',
        label: 'Create issue',
        hint: 'C',
        run: () => {
          close();
          openCreate();
        },
      },
      {
        id: 'create-template',
        group: 'Actions',
        label: 'New issue from template',
        hint: 'Shift C',
        run: () => {
          close();
          openCreate({ pickTemplate: true });
        },
      },
      {
        id: 'create-several',
        group: 'Actions',
        label: 'Create several issues',
        run: () => {
          close();
          openBulkCreate({ team: teamKey });
        },
      },
      ...(pageIssue
        ? [
            {
              id: 'copy-prefill',
              group: 'Actions',
              label: 'Copy pre-filled link',
              run: () => {
                close();
                const path = prefillPath(org, {
                  title: pageIssue.title,
                  team: pageIssue.team.key,
                  status: pageIssue.state.name,
                  priority: pageIssue.priority,
                  assignee: pageIssue.assignee?.username,
                  labels: pageIssue.labels.map((l) => l.name),
                  project: pageIssue.projectId ?? undefined,
                  cycle: pageIssue.cycleId ?? undefined,
                });
                const link = new URL(path, window.location.origin).toString();
                navigator.clipboard.writeText(link).then(
                  () => toast.show('Link copied'),
                  () => toast.show('Could not copy the link', { kind: 'error' }),
                );
              },
            },
          ]
        : []),
      { id: 'mine', group: 'Go to', label: 'My issues', run: go(`/${org}/my-issues`) },
      { id: 'all', group: 'Go to', label: 'All issues', run: go(`/${org}/issues`) },
      { id: 'projects', group: 'Go to', label: 'Projects', run: go(`/${org}/projects`) },
      // LAUN-252: open a favorite.
      ...(favorites.data ?? []).map((f) => ({
        id: `favorite-${f.id}`,
        group: 'Open favorite',
        label: f.kind === 'team' ? `${f.name} (${f.key})` : f.name,
        run: go(favoritePath(org, f)),
      })),
      ...(teams.data ?? []).map((t) => ({
        id: `team-${t.id}`,
        group: 'Switch team',
        label: `${t.name} (${t.key})`,
        run: go(`/${org}/team/${t.key}`),
      })),
      ...(products.data ?? []).map((p) => ({
        id: `product-${p.id}`,
        group: 'Go to product',
        label: `${p.name} (${teamKeysShort(p.teamKeys)})`,
        title: productTeamsTitle(p.name, p.teamKeys),
        run: go(`/${org}/product/${p.slug}`),
      })),
      ...orgs
        .filter((o) => o.slug !== org)
        .map((o) => ({
          id: `org-${o.id}`,
          group: 'Switch organisation',
          label: o.name,
          run: go(`/${o.slug}/issues`),
        })),
      // LAUN-235: the theme (Linear, Paper, Terminal), saved for the person like the Appearance page does.
      ...LOOKS.map((l) => ({
        id: `look-${l}`,
        group: 'Theme',
        label: `Theme: ${THEME_NAME[l]}`,
        run: () => {
          chooseTheme(l);
          close();
        },
      })),
      {
        id: 'theme-light',
        group: 'Light or dark',
        label: 'Light mode',
        run: () => {
          setPref('light');
          close();
        },
      },
      {
        id: 'theme-dark',
        group: 'Light or dark',
        label: 'Dark mode',
        run: () => {
          setPref('dark');
          close();
        },
      },
      {
        id: 'theme-system',
        group: 'Light or dark',
        label: 'Match system mode',
        run: () => {
          setPref('system');
          close();
        },
      },
      {
        id: 'help',
        group: 'Help',
        label: 'Keyboard shortcuts',
        hint: '?',
        run: () => {
          close();
          setHelpOpen(true);
        },
      },
      {
        id: 'logout',
        group: 'Account',
        label: 'Sign out',
        run: () => {
          close();
          void logout();
        },
      },
    ];
    const filtered = text
      ? actions.filter((a) => `${a.label} ${a.group}`.toLowerCase().includes(text))
      : actions;
    const out: Item[] = [];
    if (IDENT.test(q.trim())) {
      const id = q.trim().toUpperCase();
      out.push({ id: `open-${id}`, group: 'Issues', label: `Open ${id}`, run: go(`/${org}/issue/${id}`) });
    }
    // The text of a search is remembered only when a result of it is chosen (LAUN-371).
    const remember = () => {
      if (debounced.trim().length >= 2) record({ kind: 'query', query: debounced.trim() });
    };
    // The answer of an older text must not show under a newer one.
    const hits = text ? (found.data ?? []) : [];
    for (const h of hits) {
      if (h.type === 'issue' && h.identifier) {
        const ident = h.identifier;
        if (out.some((o) => o.id === `open-${ident}`)) continue;
        out.push({
          id: `issue-${h.id}`,
          group: 'Issues',
          label: `${ident}  ${h.title}`,
          icon: h.stateType ? (
            <StatusIcon type={h.stateType as StateType} color="currentColor" name={h.state ?? ''} />
          ) : undefined,
          detail: h.snippet.length ? <Snippet segments={h.snippet} /> : undefined,
          run: () => {
            remember();
            record({ kind: 'issue', issueId: h.id });
            go(`/${org}/issue/${ident}`)();
          },
        });
      } else if (h.type === 'project') {
        out.push({
          id: `project-${h.id}`,
          group: 'Projects',
          label: h.title,
          hint: h.archived ? 'Archived' : undefined,
          detail: h.snippet.length ? <Snippet segments={h.snippet} /> : undefined,
          run: () => {
            remember();
            go(`/${org}/projects/${h.id}`)();
          },
        });
      }
    }
    // Nothing typed: the person's recent issues and searches come first.
    const recent: Item[] = [];
    if (!text && recents.data) {
      for (const i of recents.data.issues.slice(0, RECENT_SHOWN)) {
        recent.push({
          id: `recent-issue-${i.id}`,
          group: 'Recent issues',
          label: `${i.identifier}  ${i.title}`,
          icon: <StatusIcon type={i.stateType as StateType} color={i.stateColor} name={i.state} />,
          run: () => {
            record({ kind: 'issue', issueId: i.id });
            go(`/${org}/issue/${i.identifier}`)();
          },
        });
      }
      for (const r of recents.data.queries.slice(0, RECENT_SHOWN)) {
        recent.push({
          id: `recent-query-${r.query}`,
          group: 'Recent searches',
          label: r.query,
          run: () => {
            setQ(r.query);
            setActive(0);
            inputRef.current?.focus();
          },
        });
      }
      if (recent.length)
        recent.push({
          id: 'recent-clear',
          group: 'Clear recents',
          label: 'Clear recent searches and issues',
          run: () => clearRecents(),
        });
    }
    return [...recent, ...out, ...filtered];
    // eslint-disable-next-line react-hooks/exhaustive-deps
  }, [
    q,
    debounced,
    found.data,
    recents.data,
    teams.data,
    products.data,
    favorites.data,
    orgs,
    org,
    pageIssue,
  ]);

  const idx = Math.min(active, Math.max(0, items.length - 1));
  useEffect(() => {
    document.getElementById(`${listId}-${idx}`)?.scrollIntoView?.({ block: 'nearest' });
  }, [idx, listId]);

  let lastGroup = '';
  return (
    <Dialog title="Command palette" onClose={close} hideHead width={560}>
      <div className={styles.wrap}>
        <input
          ref={inputRef}
          data-autofocus
          className={styles.input}
          role="combobox"
          aria-expanded="true"
          aria-controls={listId}
          aria-activedescendant={items.length ? `${listId}-${idx}` : undefined}
          aria-label="Search issues and commands"
          placeholder="Search issues and projects, or type a command…"
          autoComplete="off"
          value={q}
          onChange={(e) => {
            setQ(e.target.value);
            setActive(0);
          }}
          onKeyDown={(e) => {
            if (e.key === 'ArrowDown') {
              e.preventDefault();
              setActive((idx + 1) % Math.max(items.length, 1));
            } else if (e.key === 'ArrowUp') {
              e.preventDefault();
              setActive((idx - 1 + Math.max(items.length, 1)) % Math.max(items.length, 1));
            } else if (e.key === 'Enter') {
              e.preventDefault();
              items[idx]?.run();
            }
          }}
        />
        {teamKey && (
          <div className={styles.scope}>
            <span role="status" aria-live="polite">
              {allTeams ? 'Searching all teams' : `Searching ${teamKey} only`}
              {!allTeams && ' (ticket numbers search all teams)'}
            </span>
            <button
              type="button"
              className={styles.scopeButton}
              aria-pressed={allTeams}
              onClick={() => {
                setAllTeams(!allTeams);
                setActive(0);
                inputRef.current?.focus();
              }}
            >
              All teams
            </button>
          </div>
        )}
        {q.trim() && (
          <div role="status" className="sr-only">
            {!found.isFetching && q.trim() === debounced.trim() && !found.isError
              ? `${items.length} results`
              : ''}
          </div>
        )}
        <ul id={listId} role="listbox" aria-label="Results" className={styles.list}>
          {items.map((it, i) => {
            const head = it.group !== lastGroup;
            lastGroup = it.group;
            return (
              <li key={it.id} role="presentation">
                {head && <div className={styles.group}>{it.group}</div>}
                <div
                  id={`${listId}-${i}`}
                  role="option"
                  aria-selected={i === idx}
                  className={`${ui.option} ${i === idx ? ui.optionActive : ''}`}
                  onMouseMove={() => setActive(i)}
                  onClick={it.run}
                  title={it.title}
                  aria-label={it.title}
                >
                  {it.icon}
                  <span className={ui.optionText}>
                    {it.label}
                    {it.detail && <span className={styles.detail}>{it.detail}</span>}
                  </span>
                  {it.hint && <kbd>{it.hint}</kbd>}
                </div>
              </li>
            );
          })}
          {items.length === 0 && (
            <li role="presentation" className={ui.hint} style={{ padding: 12 }}>
              {found.isFetching || q.trim() !== debounced.trim()
                ? 'Searching…'
                : found.isError
                  ? found.error instanceof ApiError && found.error.status === 429
                    ? `Too many searches at once. Wait ${found.error.retryAfter ?? 2} seconds and try again.`
                    : 'Search failed. Try again.'
                  : 'No results'}
              {!found.isFetching && scoped && debounced.trim() && (
                <>
                  {' '}
                  in {teamKey}.{' '}
                  <button
                    type="button"
                    className={styles.scopeButton}
                    onClick={() => {
                      setAllTeams(true);
                      inputRef.current?.focus();
                    }}
                  >
                    Search all teams
                  </button>
                </>
              )}
            </li>
          )}
        </ul>
      </div>
    </Dialog>
  );
}
