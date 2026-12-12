import { describe, expect, it } from 'vitest';

import { kindOf } from './kind';

describe('kindOf', () => {
  it.each([
    ['/srv/logo.SVG', 'image'],
    ['/srv/clip.webm', 'video'],
    ['/srv/song.flac', 'audio'],
    ['/srv/manual.pdf', 'pdf'],
    ['/srv/README.md', 'markdown'],
    ['/srv/notes.txt', 'none'],
  ])('%s is %s', (path, kind) => {
    expect(kindOf(path)).toBe(kind);
  });
});
