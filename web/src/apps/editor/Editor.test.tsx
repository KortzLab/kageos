import { cleanup, fireEvent, screen } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../../test/render';
import { Editor } from './Editor';

const fake = vi.hoisted(() => {
  let value = '';
  let onChange: () => void = () => undefined;
  let version = 1;
  const model = {
    getValue: () => value,
    getAlternativeVersionId: () => version,
    dispose: () => undefined,
  };
  return {
    type(text: string) {
      value = text;
      version++;
      onChange();
    },
    monaco: {
      editor: {
        create: (_: unknown, options: { value: string }) => {
          value = options.value;
          version = 1;
          return {
            getModel: () => model,
            onDidChangeModelContent: (cb: () => void) => {
              onChange = cb;
            },
            onDidChangeCursorPosition: () => undefined,
            addCommand: () => undefined,
            focus: () => undefined,
            dispose: () => undefined,
          };
        },
        setTheme: () => undefined,
      },
      KeyMod: { CtrlCmd: 0 },
      KeyCode: { KeyS: 0 },
    },
  };
});

vi.mock('./monaco', () => ({ monaco: fake.monaco, languageFor: () => 'ini' }));

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

const waitOptions = { timeout: 5000 };
const stat = { name: 'app.ini', path: '/etc/app.ini', type: 'file', size: 4, mode: 0o644, owner: 'root', group: 'root', modified: '2026-12-12T10:00:00Z' };

describe('Editor', () => {
  it('loads the file, tracks unsaved changes and saves them', async () => {
    let saves = 0;
    const requests = fakeServer({
      'GET /api/files/stat?path=%2Fetc%2Fapp.ini': () => ({ status: 200, body: stat }),
      'GET /api/files/raw?path=%2Fetc%2Fapp.ini': () => ({ status: 200, body: 'a=1' }),
      'PUT /api/files/content?path=%2Fetc%2Fapp.ini&modified=2026-12-12T10%3A00%3A00Z': () => {
        saves++;
        return { status: 200, body: { ...stat, modified: '2026-12-12T10:05:00Z' } };
      },
    });
    const setUnsaved = vi.fn();
    renderWithQuery(<Editor state={{ path: '/etc/app.ini' }} onStateChange={vi.fn()} openWindow={vi.fn()} setUnsaved={setUnsaved} />);

    expect(await screen.findByText('Saved')).toBeDefined();
    fake.type('a=2');
    expect(await screen.findByText('Unsaved changes')).toBeDefined();
    // Reported from an effect, which may run just after the text renders.
    await vi.waitFor(() => {
      expect(setUnsaved).toHaveBeenLastCalledWith('Close app.ini without saving?');
    }, waitOptions);

    fireEvent.click(screen.getByRole('button', { name: 'Save' }));
    await vi.waitFor(() => {
      expect(saves).toBe(1);
    }, waitOptions);
    expect(await screen.findByText('Saved')).toBeDefined();
    await vi.waitFor(() => {
      expect(setUnsaved).toHaveBeenLastCalledWith(null);
    }, waitOptions);
    expect(requests.map((r) => r.route)).toContain('PUT /api/files/content?path=%2Fetc%2Fapp.ini&modified=2026-12-12T10%3A00%3A00Z');
  });

  it('asks before overwriting a file changed on disk', async () => {
    fakeServer({
      'GET /api/files/stat?path=%2Fetc%2Fapp.ini': () => ({ status: 200, body: stat }),
      'GET /api/files/raw?path=%2Fetc%2Fapp.ini': () => ({ status: 200, body: 'a=1' }),
      'PUT /api/files/content?path=%2Fetc%2Fapp.ini&modified=2026-12-12T10%3A00%3A00Z': () => ({
        status: 409,
        body: { error: { code: 'conflict', message: 'The file changed on disk after it was opened.' } },
      }),
    });
    renderWithQuery(<Editor state={{ path: '/etc/app.ini' }} onStateChange={vi.fn()} openWindow={vi.fn()} setUnsaved={vi.fn()} />);
    await screen.findByText('Saved');
    fake.type('a=3');
    fireEvent.click(await screen.findByRole('button', { name: 'Save' }));
    expect(await screen.findByRole('alertdialog', { name: 'The file changed on disk' })).toBeDefined();
  });
});
