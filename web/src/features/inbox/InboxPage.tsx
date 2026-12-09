import { useEffect, useMemo, useRef, useState } from 'react';
import { useSearchParams } from 'react-router-dom';
import { flatRows, useInbox } from '../../api/notifications';
import { usePageTitle } from '../../lib/documentTitle';
import { useHotkeys } from '../../lib/hotkeys';
import { DeleteRead, DisplayOptions, FilterTabs, InboxSearch, MarkAllRead, ScopeTabs } from './InboxControls';
import { InboxList } from './InboxList';
import { arrange, isFiltered, parseFilter, serverQuery, type ViewOptions } from './inboxModel';
import { useInboxPrefs } from './prefs';
import styles from './inbox.module.css';

/** `/:org/inbox`. The filter is in the address (`?filter=all`), so Back and a reload keep it. */
export function InboxPage() {
  const [params, setParams] = useSearchParams();
  const filter = parseFilter(params.get('filter'));
  // A place for the unread prefix of the tab title is `useDocumentTitle(parts, prefix)` (LAUN-30). Not built here.
  usePageTitle('Inbox');
  // LAUN-294 (decisions-T82): scope, display options and quick search.
  const [prefs, setPrefs] = useInboxPrefs();
  const [q, setQ] = useState('');
  // LAUN-362 (decisions-T133): the server applies the Priority kinds and the search to every page. The words go
  // out a moment after the last key; the page narrows the loaded rows at once.
  const [sent, setSent] = useState('');
  useEffect(() => {
    const t = setTimeout(() => setSent(serverQuery(q)), 250);
    return () => clearTimeout(t);
  }, [q]);
  const kinds =
    prefs.scope === 'priority' && prefs.priorityKinds.length > 0 ? prefs.priorityKinds : undefined;
  const query = useInbox(filter, { kinds, q: sent });
  const searchRef = useRef<HTMLInputElement>(null);
  useHotkeys({ '/': () => searchRef.current?.focus() });
  const view = useMemo<ViewOptions>(
    () => ({
      scope: prefs.scope,
      priorityKinds: prefs.priorityKinds,
      unreadFirst: prefs.unreadFirst,
      groupBy: prefs.groupBy,
      query: q,
    }),
    [prefs, q],
  );
  const loaded = useMemo(() => flatRows(query.data), [query.data]);
  const shownRows = useMemo(() => arrange(loaded, view).rows, [loaded, view]);
  return (
    <section className={styles.page} aria-labelledby="inbox-h">
      <header className={styles.head}>
        <h1 id="inbox-h" className={styles.h1}>
          Inbox
        </h1>
        <ScopeTabs value={prefs.scope} onChange={(scope) => setPrefs({ scope })} />
        <FilterTabs
          value={filter}
          onChange={(f) => setParams(f === 'unread' ? {} : { filter: f }, { replace: true })}
        />
        <InboxSearch value={q} onChange={setQ} inputRef={searchRef} />
        <span className={styles.grow} />
        <DisplayOptions />
        {filter !== 'archived' && filter !== 'snoozed' && (
          <MarkAllRead rows={loaded} shown={shownRows} filtered={isFiltered(view)} />
        )}
        {filter === 'all' && <DeleteRead rows={loaded} />}
      </header>
      <InboxList query={query} filter={filter} keys="global" className={styles.pageList} view={view} />
      <p className={styles.hint}>
        <kbd>J</kbd> <kbd>K</kbd> move, <kbd>Enter</kbd> open, <kbd>E</kbd> archive, <kbd>U</kbd> read or
        unread, <kbd>Shift+R</kbd> mark all read, <kbd>Shift+S</kbd> unsubscribe, <kbd>/</kbd> search.
      </p>
    </section>
  );
}
