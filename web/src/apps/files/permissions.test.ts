import { describe, expect, it } from 'vitest';

import { bit, octal, parseOctal, toggle } from './permissions';

describe('permissions', () => {
  it('maps classes and rights to mode bits', () => {
    expect(bit('owner', 'read')).toBe(0o400);
    expect(bit('group', 'write')).toBe(0o020);
    expect(bit('others', 'execute')).toBe(0o001);
    expect(toggle(0o644, 'group', 'write')).toBe(0o664);
    expect(toggle(0o664, 'group', 'write')).toBe(0o644);
  });

  it('formats and reads octal modes', () => {
    expect(octal(0o755)).toBe('0755');
    expect(octal(0o4755)).toBe('4755');
    expect(parseOctal('644')).toBe(0o644);
    expect(parseOctal(' 0750 ')).toBe(0o750);
    expect(parseOctal('9')).toBeNull();
    expect(parseOctal('rwx')).toBeNull();
  });
});
