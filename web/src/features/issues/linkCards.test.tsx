import { render, screen } from '@testing-library/react';
import { describe, expect, it } from 'vitest';
import type { Attachment } from '../../api/types';
import { AttachmentsArea } from './AttachmentPreview';
import { linkHost } from './linkHost';

const link = (over: Partial<Attachment>): Attachment => ({
  id: 'l1',
  issueId: 'i1',
  kind: 'link',
  title: 'Checkout flow',
  subtitle: '',
  url: 'https://www.figma.com/file/abc/Checkout',
  filename: null,
  contentType: null,
  sizeBytes: null,
  downloadUrl: null,
  creator: null,
  createdAt: '2026-11-20T00:00:00Z',
  ...over,
});

describe('link cards (LAUN-319)', () => {
  it('linkHost names known hosts and falls back to the host', () => {
    expect(linkHost('https://www.figma.com/file/x')).toMatchObject({
      label: 'Figma',
      host: 'figma.com',
      known: true,
    });
    expect(linkHost('https://team.notion.so/p')?.label).toBe('Notion');
    expect(linkHost('https://docs.google.com/spreadsheets/d/1')?.label).toBe('Google Sheets');
    expect(linkHost('https://acme.atlassian.net/browse/X-1')?.label).toBe('Atlassian');
    expect(linkHost('https://notfigma.com/x')).toMatchObject({
      label: 'notfigma.com',
      known: false,
      mark: 'N',
    });
    expect(linkHost('javascript:alert(1)')).toBeNull();
    expect(linkHost('not a url')).toBeNull();
    expect(linkHost(null)).toBeNull();
  });

  it('a link attachment is a card: title, host label, safe new-tab link', () => {
    render(<AttachmentsArea items={[link({})]} />);
    const a = screen.getByRole('link', { name: /Checkout flow/ });
    expect(a).toHaveAttribute('href', 'https://www.figma.com/file/abc/Checkout');
    expect(a).toHaveAttribute('target', '_blank');
    expect(a).toHaveAttribute('rel', 'noreferrer noopener');
    expect(screen.getByText(/Figma/)).toBeInTheDocument();
    expect(document.querySelector('img')).toBeNull();
  });

  it('a non-http link shows no card', () => {
    const { container } = render(<AttachmentsArea items={[link({ url: 'javascript:alert(1)' })]} />);
    expect(container).toBeEmptyDOMElement();
  });

  it('change-request URLs given by the page hide their link rows; a user link titled like one still shows', () => {
    const mr = 'https://gitlab.example.com/mr/98';
    render(
      <AttachmentsArea
        items={[link({ id: 'm', title: 'MR !98: T', url: mr }), link({ id: 'u', title: 'PR #12 design' })]}
        hiddenUrls={[mr]}
      />,
    );
    expect(screen.queryByText(/MR !98/)).not.toBeInTheDocument();
    expect(screen.getByRole('link', { name: /PR #12 design/ })).toBeInTheDocument();
  });

  it('spoofed hosts get no vendor label', () => {
    for (const u of [
      'https://figma.com.evil.com/x',
      'https://evil.com/figma.com',
      'https://figma.com@evil.example/x',
      'https://evilfigma.com/x',
    ]) {
      const h = linkHost(u)!;
      expect(h.known).toBe(false);
      expect(h.label).toMatch(/evil/);
    }
  });

  it('port, case, scheme and odd hosts', () => {
    expect(linkHost('HTTPS://WWW.FIGMA.COM:8443/x')).toMatchObject({ host: 'figma.com', label: 'Figma' });
    expect(linkHost('http://figma.com/x')?.label).toBe('Figma');
    expect(linkHost('data:text/html,hi')).toBeNull();
    expect(linkHost('ftp://figma.com/x')).toBeNull();
    expect(linkHost('https://[::1]/x')?.mark).toBe('\u2197');
    expect(linkHost('https://xn--bcher-kva.example/x')).toMatchObject({
      host: 'xn--bcher-kva.example',
      known: false,
    });
  });

  it('marks are distinct for the known vendors', () => {
    const marks = [
      'figma.com',
      'notion.so',
      'docs.google.com',
      'atlassian.net',
      'github.com',
      'gitlab.com',
      'slack.com',
    ].map((h) => linkHost(`https://${h}/`)!.mark);
    expect(new Set(marks).size).toBe(marks.length);
  });

  it('the card says it opens in a new tab, and the actions slot renders beside it', () => {
    render(<AttachmentsArea items={[link({})]} actions={() => <button type="button">Delete it</button>} />);
    expect(screen.getByRole('link', { name: /opens in a new tab/ })).toBeInTheDocument();
    expect(screen.getByRole('button', { name: 'Delete it' })).toBeInTheDocument();
  });
});
