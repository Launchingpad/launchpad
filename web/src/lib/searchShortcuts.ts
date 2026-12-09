/**
 * LAUN-372 (decisions-T91 #20): the palette shortcuts `@team:KEY`, `@state:name` and `@user:name` (`@user:me` for the
 * caller). They are cut out of the typed text and sent to GET /search as parameters; the text left is the search.
 * A value with spaces is quoted: `@state:"in progress"`. Anything else that starts with `@` stays in the text.
 */
export interface SearchShortcuts {
  text: string;
  team?: string;
  state?: string;
  assignee?: string;
}

const SHORTCUT = /(^|\s)@(team|state|user):(?:"([^"]{1,64})"|([^\s"]\S{0,63}))(?=\s|$)/gi;

export function parseSearchShortcuts(input: string): SearchShortcuts {
  const out: SearchShortcuts = { text: '' };
  const rest = input.replace(SHORTCUT, (_m, lead: string, kind: string, quoted?: string, bare?: string) => {
    const v = (quoted ?? bare ?? '').trim();
    if (!v) return _m;
    switch (kind.toLowerCase()) {
      case 'team':
        out.team = v.toUpperCase();
        break;
      case 'state':
        out.state = v;
        break;
      default:
        out.assignee = v.toLowerCase();
    }
    return lead;
  });
  out.text = rest.replace(/\s+/g, ' ').trim();
  return out;
}
