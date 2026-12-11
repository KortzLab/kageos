import { describe, expect, it } from 'vitest';

import { areaPath, linePath, niceMax } from './chart';

describe('linePath', () => {
  it('places the newest value at the right edge', () => {
    expect(linePath([0, 50, 100], 5, 100)).toBe('M2 100.00L3 50.00L4 0.00');
  });

  it('clamps values outside the scale', () => {
    expect(linePath([-5, 250], 2, 100)).toBe('M0 100.00L1 0.00');
  });

  it('draws nothing without values', () => {
    expect(linePath([], 10, 100)).toBe('');
    expect(areaPath([], 10, 100)).toBe('');
  });

  it('closes the area down to the baseline', () => {
    expect(areaPath([50, 50], 4, 100)).toBe('M2 50.00L3 50.00L3 100L2 100Z');
  });
});

describe('niceMax', () => {
  it.each([
    [0, 1],
    [0.3, 0.5],
    [1, 1],
    [1.2, 2],
    [3, 5],
    [7, 10],
    [42_000, 50_000],
    [1_100_000, 2_000_000],
  ])('niceMax(%d) is %d', (value, want) => {
    expect(niceMax(value)).toBeCloseTo(want);
  });
});
