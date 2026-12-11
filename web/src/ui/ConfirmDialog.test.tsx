import { cleanup, fireEvent, render, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { ConfirmDialog } from './ConfirmDialog';

afterEach(cleanup);

describe('ConfirmDialog', () => {
  function setup() {
    const onConfirm = vi.fn();
    const onCancel = vi.fn();
    render(<ConfirmDialog title="Kill nginx (PID 812)?" confirmLabel="Kill" danger onConfirm={onConfirm} onCancel={onCancel} />);
    return { onConfirm, onCancel };
  }

  it('names the target and focuses the safe choice', () => {
    setup();
    expect(screen.getByRole('alertdialog', { name: 'Kill nginx (PID 812)?' })).toBeDefined();
    expect(document.activeElement).toBe(screen.getByRole('button', { name: 'Cancel' }));
  });

  it('puts the action on the right and runs it', () => {
    const { onConfirm } = setup();
    const buttons = screen.getAllByRole('button').map((b) => b.textContent);
    expect(buttons).toEqual(['Cancel', 'Kill']);
    fireEvent.click(screen.getByRole('button', { name: 'Kill' }));
    expect(onConfirm).toHaveBeenCalledOnce();
  });

  it('cancels on Escape', () => {
    const { onCancel } = setup();
    fireEvent.keyDown(screen.getByRole('alertdialog'), { key: 'Escape' });
    expect(onCancel).toHaveBeenCalledOnce();
  });
});
