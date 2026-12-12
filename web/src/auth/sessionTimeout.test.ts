import { describe, expect, it } from 'vitest';

import { formatMinutes, timeoutOptions } from './sessionTimeout';

describe('session timeouts', () => {
  it('formats minutes and hours', () => {
    expect(formatMinutes(5)).toBe('5 minutes');
    expect(formatMinutes(60)).toBe('1 hour');
    expect(formatMinutes(90)).toBe('90 minutes');
    expect(formatMinutes(1440)).toBe('24 hours');
  });

  it('keeps a configured value that is not one of the choices', () => {
    expect(timeoutOptions(15)).toHaveLength(10);
    expect(timeoutOptions(45)).toContain(45);
  });
});
