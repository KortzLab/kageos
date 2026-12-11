import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { CommandPalette } from './CommandPalette';
import { matches, type Command } from './commands';

afterEach(cleanup);

describe('matches', () => {
  it.each([
    ['Open Settings', '', true],
    ['Open Settings', 'set', true],
    ['Open Settings', 'op se', true],
    ['Open Settings', 'SETT', true],
    ['Open Settings', 'tings', false],
    ['Switch to light theme', 'light th', true],
    ['Sign out', 'sign in', false],
  ])('"%s" with "%s" is %s', (label, query, want) => {
    expect(matches(label, query)).toBe(want);
  });
});

describe('CommandPalette', () => {
  function setup() {
    const ran = vi.fn();
    const onClose = vi.fn();
    const commands: Command[] = ['Open Settings', 'Switch to light theme', 'Sign out'].map((label) => ({
      id: label,
      label,
      run: () => { ran(label); },
    }));
    render(<CommandPalette commands={commands} onClose={onClose} />);
    return { ran, onClose, input: screen.getByRole('combobox') };
  }

  it('filters as you type and runs the first match on Enter', () => {
    const { ran, onClose, input } = setup();
    fireEvent.change(input, { target: { value: 'sig' } });
    expect(screen.getAllByRole('option').map((o) => o.textContent)).toEqual(['Sign out']);

    fireEvent.keyDown(input, { key: 'Enter' });
    expect(ran).toHaveBeenCalledWith('Sign out');
    expect(onClose).toHaveBeenCalled();
  });

  it('moves the selection with the arrow keys, wrapping around', () => {
    const { ran, input } = setup();
    fireEvent.keyDown(input, { key: 'ArrowDown' });
    expect(screen.getAllByRole('option')[1]?.getAttribute('aria-selected')).toBe('true');
    fireEvent.keyDown(input, { key: 'ArrowUp' });
    fireEvent.keyDown(input, { key: 'ArrowUp' });
    fireEvent.keyDown(input, { key: 'Enter' });
    expect(ran).toHaveBeenCalledWith('Sign out');
  });

  it('says when nothing matches, and closes on Escape', () => {
    const { onClose, input } = setup();
    fireEvent.change(input, { target: { value: 'reboot' } });
    expect(screen.getByText('No command matches "reboot".')).toBeDefined();
    fireEvent.keyDown(input, { key: 'Escape' });
    expect(onClose).toHaveBeenCalled();
  });
});
