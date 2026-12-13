import { cleanup, fireEvent, screen, waitFor, within } from '@testing-library/react';
import { afterEach, describe, expect, it, vi } from 'vitest';

import { fakeServer, renderWithQuery } from '../../test/render';
import { Assistant } from './Assistant';

afterEach(() => {
  cleanup();
  vi.unstubAllGlobals();
});

// jsdom does not scroll.
Element.prototype.scrollIntoView = vi.fn();

const configured = {
  configured: true,
  settings: { provider: 'anthropic', base_url: '', model: 'model-a', has_key: true },
};

describe('Assistant', () => {
  it('chats, shows tool use and asks before acting', async () => {
    const requests = fakeServer({
      'GET /api/assistant/settings': () => ({ status: 200, body: configured }),
      'POST /api/assistant/conversations': () => ({ status: 200, body: { id: 'conv1' } }),
      'POST /api/assistant/conversations/conv1/messages': () => ({
        status: 200,
        body: {
          events: [
            { kind: 'tool', call_id: 'c1', tool: 'list_services', result: 'nginx.service failed/failed' },
            { kind: 'text', text: 'nginx has failed.' },
            { kind: 'approval', call_id: 'c2', tool: 'service_action', summary: 'Restart nginx.service' },
          ],
        },
      }),
      'POST /api/assistant/conversations/conv1/calls/c2': () => ({
        status: 200,
        body: {
          events: [
            { kind: 'tool', call_id: 'c2', tool: 'service_action', summary: 'Restart nginx.service', result: 'Done.' },
            { kind: 'text', text: 'nginx runs again.' },
          ],
        },
      }),
    });
    renderWithQuery(<Assistant />);

    expect(await screen.findByText(/are sent to Anthropic \(model-a\)/)).toBeDefined();
    const input = screen.getByLabelText('Message');
    fireEvent.change(input, { target: { value: 'Why is the site down?' } });
    fireEvent.keyDown(input, { key: 'Enter' });

    expect(await screen.findByText('nginx has failed.')).toBeDefined();
    expect(screen.getByText('Why is the site down?')).toBeDefined();
    // Tool results are folded away until opened.
    const used = screen.getByRole('button', { name: /Used list services/ });
    expect(screen.queryByText('nginx.service failed/failed')).toBeNull();
    fireEvent.click(used);
    expect(screen.getByText('nginx.service failed/failed')).toBeDefined();

    // While an action waits, nothing else can be sent.
    const approval = screen.getByRole('group', { name: 'Approval' });
    expect(within(approval).getByText('Restart nginx.service')).toBeDefined();
    expect(screen.getByLabelText<HTMLTextAreaElement>('Message').disabled).toBe(true);
    fireEvent.click(within(approval).getByRole('button', { name: 'Approve' }));
    expect(await screen.findByText('nginx runs again.')).toBeDefined();
    expect(within(approval).getByText('Approved')).toBeDefined();
    expect(requests.find((r) => r.route === 'POST /api/assistant/conversations/conv1/calls/c2')?.body).toEqual({ approve: true });
  });

  it('lets an administrator choose the provider', async () => {
    const requests = fakeServer({
      'GET /api/assistant/settings': () => ({ status: 200, body: { configured: false } }),
      'POST /api/assistant/models': () => ({ status: 200, body: { models: ['llama-a', 'llama-b'] } }),
      'PUT /api/assistant/settings': () => ({ status: 204 }),
    });
    renderWithQuery(<Assistant />);

    const form = await screen.findByRole('form', { name: 'Assistant provider' });
    fireEvent.change(within(form).getByLabelText('Provider'), { target: { value: 'openai' } });
    fireEvent.change(within(form).getByLabelText('API address'), { target: { value: 'http://localhost:11434/v1' } });
    fireEvent.click(within(form).getByRole('button', { name: 'List models' }));
    expect(await within(form).findByText(/2 models available/)).toBeDefined();
    fireEvent.change(within(form).getByLabelText('Model'), { target: { value: 'llama-b' } });
    fireEvent.click(within(form).getByRole('button', { name: 'Save' }));
    await waitFor(() => {
      expect(requests.find((r) => r.route === 'PUT /api/assistant/settings')?.body).toEqual({
        provider: 'openai',
        base_url: 'http://localhost:11434/v1',
        model: 'llama-b',
        api_key: '',
      });
    });
  });

  it('tells others when it is not set up', async () => {
    fakeServer({ 'GET /api/assistant/settings': () => ({ status: 200, body: { configured: false } }) });
    renderWithQuery(<Assistant />, { assistant: 'write' });
    expect(await screen.findByText(/An administrator chooses its provider/)).toBeDefined();
    expect(screen.queryByRole('form')).toBeNull();
  });
});
