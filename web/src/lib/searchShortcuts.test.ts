import { describe, expect, it } from 'vitest';
import { parseSearchShortcuts } from './searchShortcuts';

describe('parseSearchShortcuts', () => {
  it('cuts the shortcuts out of the text', () => {
    expect(parseSearchShortcuts('login bug @team:orb @user:ann')).toEqual({
      text: 'login bug',
      team: 'ORB',
      assignee: 'ann',
    });
  });
  it('reads a quoted state', () => {
    expect(parseSearchShortcuts('@state:"In Progress" deploy')).toEqual({
      text: 'deploy',
      state: 'In Progress',
    });
  });
  it('leaves other @ text alone', () => {
    expect(parseSearchShortcuts('mail me@example.com @foo:bar')).toEqual({
      text: 'mail me@example.com @foo:bar',
    });
  });
  it('a shortcut alone leaves no text', () => {
    expect(parseSearchShortcuts('@state:started').text).toBe('');
  });
});

describe('parseSearchShortcuts edge cases', () => {
  it('reads adjacent shortcuts separated by one space', () => {
    expect(parseSearchShortcuts('@team:orb @state:started @user:ann x')).toEqual({
      text: 'x',
      team: 'ORB',
      state: 'started',
      assignee: 'ann',
    });
  });
  it('leaves an unterminated quote in the text', () => {
    expect(parseSearchShortcuts('@state:"in progress deploy')).toEqual({
      text: '@state:"in progress deploy',
    });
  });
  it('leaves an over-long value in the text', () => {
    const long = 'a'.repeat(65);
    expect(parseSearchShortcuts(`@user:${long} x`)).toEqual({ text: `@user:${long} x` });
  });
  it('reads @user:me', () => {
    expect(parseSearchShortcuts('@user:me bug')).toEqual({ text: 'bug', assignee: 'me' });
    expect(parseSearchShortcuts('@me bug')).toEqual({ text: '@me bug' });
  });
  it('lets the last of a repeated shortcut win', () => {
    expect(parseSearchShortcuts('@state:a @state:b x')).toEqual({ text: 'x', state: 'b' });
  });
});
