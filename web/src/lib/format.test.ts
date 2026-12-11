import { describe, expect, it } from 'vitest';

import { formatBytes, formatDuration, formatPercent, formatRate } from './format';

describe('format', () => {
  it.each([
    [0, '0 B'],
    [512, '512 B'],
    [1536, '1.5 KB'],
    [2.4 * 1024 ** 3, '2.4 GB'],
    [150 * 1024 ** 2, '150 MB'],
    [5 * 1024 ** 6, '5120 PB'],
  ])('formatBytes(%d) is %s', (bytes, want) => {
    expect(formatBytes(bytes)).toBe(want);
  });

  it('formats rates and percentages with units', () => {
    expect(formatRate(1.2 * 1024 ** 2)).toBe('1.2 MB/s');
    expect(formatPercent(38.4)).toBe('38%');
    expect(formatPercent(4.46)).toBe('4.5%');
    expect(formatPercent(0)).toBe('0%');
  });

  it.each([
    [42, '42 s'],
    [12 * 60 + 5, '12 min'],
    [3 * 3600 + 120, '3 h 2 min'],
    [3 * 86_400 + 4 * 3600 + 59, '3 d 4 h'],
    [86_400 + 30 * 60, '1 d'],
  ])('formatDuration(%d) is %s', (seconds, want) => {
    expect(formatDuration(seconds)).toBe(want);
  });
});
