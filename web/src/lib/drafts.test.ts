import { describe, expect, it } from 'vitest';
import {
  DRAFT_MAX_AGE_MS,
  clearAllDrafts,
  commentDraftKey,
  issueDraftKey,
  readDraft,
  removeDraft,
  writeDraft,
} from './drafts';

describe('drafts', () => {
  it('writes and reads a draft, and keeps people and orgs apart', () => {
    writeDraft(issueDraftKey('u1', 'orbit'), { title: 'a', description: '' });
    expect(readDraft(issueDraftKey('u1', 'orbit'))).toEqual({ title: 'a', description: '' });
    expect(readDraft(issueDraftKey('u2', 'orbit'))).toBeUndefined();
    expect(readDraft(issueDraftKey('u1', 'other'))).toBeUndefined();
  });

  it('drops a draft older than the limit and a damaged one', () => {
    const k = commentDraftKey('u1', 'orbit', 'ORB-1');
    writeDraft(k, 'old', Date.now() - DRAFT_MAX_AGE_MS - 1000);
    expect(readDraft(k)).toBeUndefined();
    expect(localStorage.getItem(k)).toBeNull();
    localStorage.setItem(k, '{not json');
    expect(readDraft(k)).toBeUndefined();
  });

  it('clearAllDrafts removes drafts only', () => {
    writeDraft(issueDraftKey('u1', 'orbit'), { title: 'a', description: '' });
    writeDraft(commentDraftKey('u1', 'orbit', 'ORB-1'), 'text');
    localStorage.setItem('other', 'x');
    clearAllDrafts();
    expect(localStorage.length).toBe(1);
    expect(localStorage.getItem('other')).toBe('x');
    removeDraft(undefined);
  });
});
