import { act, cleanup, fireEvent, screen, waitFor } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { ApiError, request } from '../lib/api';
import { fakeServer, renderWithQuery } from '../test/render';
import { ConfirmIdentity } from './ConfirmIdentity';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const needsConfirmation = {
  status: 403,
  body: { error: { code: 'confirmation_required', message: 'Confirm with your password and code to continue.' } },
};

describe('ConfirmIdentity', () => {
  it('asks for the password and code, then runs the action again', async () => {
    let confirmed = false;
    const requests = fakeServer({
      'POST /api/files/empty-trash': () => (confirmed ? { status: 204 } : needsConfirmation),
      'POST /api/auth/confirm': (body) => {
        const { password } = body as { password: string };
        if (password !== 'correct horse battery') {
          return { status: 401, body: { error: { code: 'invalid_credentials', message: 'Invalid username, password or code.' } } };
        }
        confirmed = true;
        return { status: 204 };
      },
    });
    renderWithQuery(<ConfirmIdentity />);

    let result: Promise<unknown> = Promise.resolve();
    act(() => {
      result = request('POST', '/api/files/empty-trash', {});
    });
    const dialog = await screen.findByRole('dialog', { name: 'Confirm it is you' });
    expect(dialog).toBeDefined();

    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'wrong' } });
    fireEvent.change(screen.getByLabelText('Authentication code'), { target: { value: '123456' } });
    fireEvent.click(screen.getByRole('button', { name: 'Confirm' }));
    expect(await screen.findByText('Invalid username, password or code.')).toBeDefined();

    fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'correct horse battery' } });
    fireEvent.click(screen.getByRole('button', { name: 'Confirm' }));

    await expect(result).resolves.toBeUndefined();
    await waitFor(() => {
      expect(screen.queryByRole('dialog')).toBeNull();
    });
    expect(requests.filter((r) => r.route === 'POST /api/files/empty-trash')).toHaveLength(2);
  });

  it('keeps the action refused when cancelled', async () => {
    fakeServer({ 'POST /api/files/empty-trash': () => needsConfirmation });
    renderWithQuery(<ConfirmIdentity />);

    let result: Promise<unknown> = Promise.resolve();
    act(() => {
      result = request('POST', '/api/files/empty-trash', {}).catch((error: unknown) => error);
    });
    fireEvent.click(await screen.findByRole('button', { name: 'Cancel' }));

    const error = await result;
    expect(error).toBeInstanceOf(ApiError);
    expect((error as ApiError).code).toBe('confirmation_required');
  });
});
