import { describe, expect, it } from 'vitest';

import { formatRelative } from './time';

const now = new Date('2026-12-11T12:00:00Z');

describe('formatRelative', () => {
  it.each([
    [10, 'just now'],
    [59, 'just now'],
    [60, '1 minute ago'],
    [45 * 60, '45 minutes ago'],
    [3 * 3600, '3 hours ago'],
    [30 * 3600, 'yesterday'],
    [5 * 86400, '5 days ago'],
  ])('%i seconds ago is "%s"', (secondsAgo, want) => {
    expect(formatRelative(new Date(now.getTime() - secondsAgo * 1000), now)).toBe(want);
  });

  it('formats the future too', () => {
    const now = new Date('2026-12-13T10:00:00Z');
    expect(formatRelative(new Date('2026-12-14T09:00:00Z'), now)).toBe('in 23 hours');
    expect(formatRelative(new Date('2026-12-13T10:30:00Z'), now)).toBe('in 30 minutes');
    expect(formatRelative(new Date('2026-12-13T10:00:30Z'), now)).toBe('just now');
  });
});
