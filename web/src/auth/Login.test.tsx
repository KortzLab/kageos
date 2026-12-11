import { cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../test/render';
import { Login } from './Login';

/** As src/test/setup.ts does for Testing Library queries. */
const waitOptions = { timeout: 5000 };

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

function fillAndSubmit() {
  fireEvent.change(screen.getByLabelText('Username'), { target: { value: ' admin ' } });
  fireEvent.change(screen.getByLabelText('Password'), { target: { value: 'correct horse battery' } });
  fireEvent.change(screen.getByLabelText('Authentication code'), { target: { value: '123456' } });
  fireEvent.click(screen.getByRole('button', { name: 'Sign in' }));
}

describe('Login', () => {
  it('sends the credentials', async () => {
    const requests = fakeServer({ 'POST /api/auth/login': () => ({ status: 204 }) });
    renderWithQuery(<Login />);

    fillAndSubmit();

    await vi.waitFor(() => {
      expect(requests).toContainEqual({
        route: 'POST /api/auth/login',
        body: { username: 'admin', password: 'correct horse battery', code: '123456' },
      });
    }, waitOptions);
  });

  it('shows the message the server gives', async () => {
    fakeServer({
      'POST /api/auth/login': () => ({
        status: 401,
        body: { error: { code: 'invalid_credentials', message: 'The username, password or code is not correct.' } },
      }),
    });
    renderWithQuery(<Login />);

    fillAndSubmit();

    expect(await screen.findByRole('alert')).toHaveProperty('textContent', 'The username, password or code is not correct.');
  });
});
