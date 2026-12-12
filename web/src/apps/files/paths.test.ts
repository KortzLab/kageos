import { describe, expect, it } from 'vitest';

import { baseName, crumbs, isArchive, joinPath, modeString, openerFor, parentOf, validName } from './paths';

describe('paths', () => {
  it('walks up and down folders', () => {
    expect(parentOf('/home/alice/site')).toBe('/home/alice');
    expect(parentOf('/home')).toBe('/');
    expect(parentOf('/')).toBe('/');
    expect(joinPath('/', 'etc')).toBe('/etc');
    expect(joinPath('/etc', 'nginx')).toBe('/etc/nginx');
    expect(baseName('/etc/nginx/nginx.conf')).toBe('nginx.conf');
  });

  it('builds breadcrumbs from the root', () => {
    expect(crumbs('/var/www')).toEqual([
      { name: '/', path: '/' },
      { name: 'var', path: '/var' },
      { name: 'www', path: '/var/www' },
    ]);
    expect(crumbs('/')).toEqual([{ name: '/', path: '/' }]);
  });

  it.each([
    ['notes.txt', undefined],
    ['', 'Enter a name.'],
    ['..', 'Enter a name.'],
    ['a/b', 'Names cannot contain "/".'],
  ])('validName(%j)', (name, want) => {
    expect(validName(name)).toBe(want);
  });

  it.each([
    ['photo.JPG', 1, 'viewer'],
    ['README.md', 1, 'viewer'],
    ['nginx.conf', 1, 'editor'],
    ['Makefile', 1, 'editor'],
    ['backup.tar.gz', 1, 'download'],
    ['huge.log', 50 << 20, 'download'],
  ] as const)('openerFor(%s)', (name, size, want) => {
    expect(openerFor(name, size, 10 << 20)).toBe(want);
  });

  it('recognises archives and formats modes', () => {
    expect(isArchive('site.tar.xz')).toBe(true);
    expect(isArchive('notes.txt')).toBe(false);
    expect(modeString(0o754)).toBe('rwxr-xr--');
    expect(modeString(0o600)).toBe('rw-------');
  });
});
