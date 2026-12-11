import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { Menu, type MenuEntry } from './Menu';

afterEach(cleanup);

function setup() {
  const selected = vi.fn();
  const onClose = vi.fn();
  const entries: MenuEntry[] = [
    { kind: 'item', id: 'a', label: 'Open settings', onSelect: () => { selected('a'); } },
    { kind: 'separator', id: 's' },
    { kind: 'item', id: 'b', label: 'Sign out', onSelect: () => { selected('b'); } },
  ];
  render(
    <div>
      <p>Outside</p>
      <Menu label="Desktop" entries={entries} at={{ x: 10, y: 10 }} onClose={onClose} />
    </div>,
  );
  return { selected, onClose };
}

describe('Menu', () => {
  it('focuses the first item and moves with the arrow keys', () => {
    setup();
    const [first, second] = screen.getAllByRole('menuitem');
    expect(document.activeElement).toBe(first);

    fireEvent.keyDown(screen.getByRole('menu'), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(second);
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'ArrowDown' });
    expect(document.activeElement).toBe(first);
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'End' });
    expect(document.activeElement).toBe(second);
  });

  it('runs the chosen item and closes', () => {
    const { selected, onClose } = setup();
    fireEvent.click(screen.getByRole('menuitem', { name: 'Sign out' }));
    expect(selected).toHaveBeenCalledWith('b');
    expect(onClose).toHaveBeenCalled();
  });

  it('closes on Escape and on a click outside', () => {
    const { onClose } = setup();
    fireEvent.keyDown(screen.getByRole('menu'), { key: 'Escape' });
    expect(onClose).toHaveBeenCalledTimes(1);
    fireEvent.pointerDown(screen.getByText('Outside'));
    expect(onClose).toHaveBeenCalledTimes(2);
  });
});
