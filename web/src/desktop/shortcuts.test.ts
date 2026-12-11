import { describe, expect, it } from 'vitest';

import { shortcutFor } from './shortcuts';

const none = { altKey: false, shiftKey: false, ctrlKey: false, metaKey: false };

describe('shortcutFor', () => {
  it.each([
    [{ ...none, code: 'KeyK', ctrlKey: true }, 'palette'],
    [{ ...none, code: 'KeyK', metaKey: true }, 'palette'],
    [{ ...none, code: 'KeyW', altKey: true, shiftKey: true }, 'close'],
    [{ ...none, code: 'KeyM', altKey: true, shiftKey: true }, 'minimize'],
    [{ ...none, code: 'ArrowUp', altKey: true, shiftKey: true }, 'maximize'],
    [{ ...none, code: 'ArrowLeft', altKey: true, shiftKey: true }, 'snapLeft'],
    [{ ...none, code: 'ArrowRight', altKey: true, shiftKey: true }, 'snapRight'],
    [{ ...none, code: 'KeyN', altKey: true, shiftKey: true }, 'next'],
  ])('%o is %s', (event, want) => {
    expect(shortcutFor(event)).toBe(want);
  });

  it.each([
    [{ ...none, code: 'KeyW', ctrlKey: true }],
    [{ ...none, code: 'KeyW', altKey: true }],
    [{ ...none, code: 'KeyK' }],
    [{ ...none, code: 'KeyK', ctrlKey: true, shiftKey: true }],
    [{ ...none, code: 'KeyW', altKey: true, shiftKey: true, ctrlKey: true }],
  ])('leaves %o to the browser', (event) => {
    expect(shortcutFor(event)).toBeNull();
  });
});
