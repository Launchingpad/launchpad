import { safeHttpUrl } from './changeText';

/** Known link hosts (LAUN-319, decisions-T107): a label and a one-letter mark. No fetch, no favicon. */
const KNOWN: { hosts: string[]; label: string; mark: string }[] = [
  { hosts: ['figma.com'], label: 'Figma', mark: 'F' },
  { hosts: ['notion.so', 'notion.site'], label: 'Notion', mark: 'N' },
  { hosts: ['docs.google.com'], label: 'Google Docs', mark: 'D' },
  { hosts: ['drive.google.com'], label: 'Google Drive', mark: 'D' },
  { hosts: ['atlassian.net'], label: 'Atlassian', mark: 'A' },
  { hosts: ['github.com'], label: 'GitHub', mark: 'H' },
  { hosts: ['gitlab.com'], label: 'GitLab', mark: 'L' },
  { hosts: ['linear.app'], label: 'Linear', mark: 'R' },
  { hosts: ['slack.com'], label: 'Slack', mark: 'S' },
  { hosts: ['loom.com'], label: 'Loom', mark: 'O' },
  { hosts: ['miro.com'], label: 'Miro', mark: 'M' },
  { hosts: ['youtube.com', 'youtu.be'], label: 'YouTube', mark: 'Y' },
];

export interface LinkHost {
  /** The host without `www.`, lower case, no port. */
  host: string;
  /** The service name for a known host, else the host. */
  label: string;
  /** One uppercase letter or digit, or a link glyph when the host has none. */
  mark: string;
  known: boolean;
}

/** Host info of an http(s) URL; null for anything else or a URL that does not parse. */
export function linkHost(url: string | null | undefined): LinkHost | null {
  if (!safeHttpUrl(url)) return null;
  let u: URL;
  try {
    u = new URL(url!);
  } catch {
    return null;
  }
  const host = u.hostname.toLowerCase().replace(/^www\./, '');
  if (!host) return null;
  const hit = KNOWN.find((k) => k.hosts.some((h) => host === h || host.endsWith('.' + h)));
  if (hit) {
    let label = hit.label;
    // docs.google.com also serves Sheets and Slides: the path says which.
    if (host === 'docs.google.com') {
      const p = u.pathname;
      label = p.startsWith('/spreadsheets')
        ? 'Google Sheets'
        : p.startsWith('/presentation')
          ? 'Google Slides'
          : label;
    }
    return { host, label, mark: hit.mark, known: true };
  }
  const first = host[0]!.toUpperCase();
  return { host, label: host, mark: /^[A-Z0-9]$/.test(first) ? first : '\u2197', known: false };
}
