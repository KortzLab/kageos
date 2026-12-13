import { CaretRightIcon, PaperPlaneRightIcon } from '@phosphor-icons/react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useRef, useState, type SubmitEvent } from 'react';

import { can, usePermissions } from '../../auth/permissions';
import { ApiError } from '../../lib/api';
import { Button } from '../../ui/Button';
import { SelectField, TextField } from '../../ui/Field';
import { FormError } from '../../ui/FormError';
import {
  endConversation,
  fetchModels,
  fetchSettings,
  providerNames,
  resolveCall,
  saveSettings,
  sendMessage,
  startConversation,
  turnOff,
  type AssistantEvent,
  type ProviderKind,
  type Settings,
} from './api';
import styles from './Assistant.module.css';

function errorText(error: unknown): string {
  return error instanceof ApiError ? error.message : 'Something went wrong. Try again.';
}

type Entry = { kind: 'user'; text: string } | (AssistantEvent & { decided?: 'approved' | 'declined' });

/** Asks a language model about the server, with tools that act as the signed-in account. */
export function Assistant() {
  const permissions = usePermissions();
  const isAdmin = can(permissions, 'accounts', 'write');
  const settings = useQuery({ queryKey: ['assistant', 'settings'], queryFn: fetchSettings });
  const [configuring, setConfiguring] = useState(false);

  if (settings.isError) {
    return <FormError message={errorText(settings.error)} />;
  }
  if (settings.data === undefined) {
    return null;
  }
  if (configuring || settings.data === null) {
    if (!isAdmin) {
      return (
        <div className={styles.empty}>
          <p className={styles.note}>The assistant is not set up yet. An administrator chooses its provider here.</p>
        </div>
      );
    }
    return (
      <SettingsForm
        current={settings.data}
        onDone={() => {
          setConfiguring(false);
        }}
      />
    );
  }
  return (
    <Chat
      settings={settings.data}
      isAdmin={isAdmin}
      onConfigure={() => {
        setConfiguring(true);
      }}
    />
  );
}

function Chat({ settings, isAdmin, onConfigure }: { settings: Settings; isAdmin: boolean; onConfigure: () => void }) {
  const [conversation, setConversation] = useState<string | null>(null);
  const [entries, setEntries] = useState<Entry[]>([]);
  const [draft, setDraft] = useState('');
  const [error, setError] = useState<string>();
  const [busy, setBusy] = useState(false);
  const end = useRef<HTMLDivElement>(null);
  const waiting = entries.some((e) => e.kind === 'approval' && !e.decided);

  useEffect(() => {
    end.current?.scrollIntoView({ block: 'end' });
  }, [entries, busy]);

  async function run(work: () => Promise<AssistantEvent[]>) {
    setBusy(true);
    setError(undefined);
    try {
      const events = await work();
      setEntries((list) => [...list, ...events]);
    } catch (err) {
      setError(errorText(err));
    } finally {
      setBusy(false);
    }
  }

  function send(event?: SubmitEvent<HTMLFormElement>) {
    event?.preventDefault();
    const text = draft.trim();
    if (!text || busy || waiting) {
      return;
    }
    setDraft('');
    setEntries((list) => [...list, { kind: 'user', text }]);
    void run(async () => {
      let id = conversation;
      if (!id) {
        id = await startConversation();
        setConversation(id);
      }
      return sendMessage(id, text);
    });
  }

  function decide(callID: string, approve: boolean) {
    if (!conversation) {
      return;
    }
    setEntries((list) =>
      list.map((e) => (e.kind === 'approval' && e.callID === callID ? { ...e, decided: approve ? 'approved' : 'declined' } : e)),
    );
    const id = conversation;
    void run(() => resolveCall(id, callID, approve));
  }

  function restart() {
    if (conversation) {
      void endConversation(conversation).catch(() => undefined);
    }
    setConversation(null);
    setEntries([]);
    setError(undefined);
  }

  return (
    <div className={styles.assistant}>
      <header className={styles.bar}>
        <span className={styles.note}>
          Messages, and what the tools find, are sent to {providerNames[settings.provider]} ({settings.model}).
        </span>
        <Button onClick={restart} disabled={entries.length === 0}>
          New conversation
        </Button>
        {isAdmin && <Button onClick={onConfigure}>Provider</Button>}
      </header>
      <div className={styles.log} role="log" aria-label="Conversation">
        {entries.length === 0 && (
          <p className={styles.note}>
            Ask about this server: why a service failed, what uses the disk, whether backups ran. The assistant looks things up
            with your permissions and asks before it changes anything.
          </p>
        )}
        {entries.map((e, i) => {
          if (e.kind === 'user') {
            return (
              <p key={i} className={styles.user}>
                {e.text}
              </p>
            );
          }
          if (e.kind === 'text') {
            return (
              <p key={i} className={styles.reply}>
                {e.text}
              </p>
            );
          }
          if (e.kind === 'tool') {
            return <ToolEntry key={i} event={e} />;
          }
          return (
            <div key={i} className={styles.approval} role="group" aria-label="Approval">
              <p className={styles.approvalText}>{e.summary || e.tool}</p>
              {e.decided ? (
                <span className={styles.note}>{e.decided === 'approved' ? 'Approved' : 'Declined'}</span>
              ) : (
                <div className={styles.actions}>
                  <Button
                    variant="primary"
                    disabled={busy}
                    onClick={() => {
                      decide(e.callID, true);
                    }}
                  >
                    Approve
                  </Button>
                  <Button
                    disabled={busy}
                    onClick={() => {
                      decide(e.callID, false);
                    }}
                  >
                    Decline
                  </Button>
                </div>
              )}
            </div>
          );
        })}
        {busy && <p className={styles.note}>Working…</p>}
        <FormError message={error} />
        <div ref={end} />
      </div>
      <form className={styles.compose} onSubmit={send}>
        <textarea
          className={styles.input}
          aria-label="Message"
          rows={2}
          value={draft}
          placeholder={waiting ? 'Approve or decline the action first.' : 'Ask about this server'}
          disabled={waiting}
          onChange={(event) => {
            setDraft(event.target.value);
          }}
          onKeyDown={(event) => {
            if (event.key === 'Enter' && !event.shiftKey) {
              event.preventDefault();
              send();
            }
          }}
        />
        <Button type="submit" variant="primary" disabled={busy || waiting || draft.trim() === ''} aria-label="Send">
          <PaperPlaneRightIcon size={16} />
        </Button>
      </form>
    </div>
  );
}

function ToolEntry({ event }: { event: AssistantEvent }) {
  const [open, setOpen] = useState(false);
  const label = event.summary || event.tool.replaceAll('_', ' ');
  return (
    <div className={styles.tool}>
      <button
        type="button"
        className={styles.toolButton}
        aria-expanded={open}
        onClick={() => {
          setOpen(!open);
        }}
      >
        <CaretRightIcon size={12} className={styles.caret} />
        <span data-error={event.error}>
          {event.error ? 'Could not use' : 'Used'} {label}
        </span>
      </button>
      {open && <pre className={styles.result}>{event.result}</pre>}
    </div>
  );
}

function SettingsForm({ current, onDone }: { current: Settings | null; onDone: () => void }) {
  const queryClient = useQueryClient();
  const [provider, setProvider] = useState<ProviderKind>(current?.provider ?? 'anthropic');
  const [baseURL, setBaseURL] = useState(current?.baseURL ?? 'https://api.openai.com/v1');
  const [apiKey, setApiKey] = useState('');
  const [model, setModel] = useState(current?.model ?? '');
  const input = { provider, base_url: provider === 'openai' ? baseURL : '', model, api_key: apiKey };
  const models = useMutation({ mutationFn: () => fetchModels(input) });
  const save = useMutation({
    mutationFn: () => saveSettings(input),
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['assistant'] });
      onDone();
    },
  });
  const off = useMutation({
    mutationFn: turnOff,
    onSuccess: async () => {
      await queryClient.invalidateQueries({ queryKey: ['assistant'] });
    },
  });
  const fieldError = (f: string) => (save.error instanceof ApiError && save.error.field === f ? save.error.message : undefined);
  const keptKey = current?.hasKey === true && current.provider === provider;

  return (
    <form
      className={styles.settings}
      aria-label="Assistant provider"
      onSubmit={(event) => {
        event.preventDefault();
        save.mutate();
      }}
    >
      <h2 className={styles.title}>Assistant provider</h2>
      <p className={styles.note}>
        The assistant sends the questions people ask, and what its tools find on this server, to the provider chosen here. Choose
        one whose terms suit that data, or one running on this server.
      </p>
      <FormError
        message={save.error && !(save.error instanceof ApiError && save.error.field) ? errorText(save.error) : undefined}
      />
      <SelectField
        label="Provider"
        value={provider}
        onChange={(event) => {
          setProvider(event.target.value as ProviderKind);
          setModel('');
          models.reset();
        }}
      >
        <option value="anthropic">Anthropic</option>
        <option value="gemini">Google Gemini</option>
        <option value="openai">OpenAI-compatible (OpenAI, OpenRouter, Ollama and others)</option>
      </SelectField>
      {provider === 'openai' && (
        <TextField
          label="API address"
          value={baseURL}
          hint="Such as https://api.openai.com/v1, or http://localhost:11434/v1 for Ollama on this server."
          error={fieldError('base_url')}
          onChange={(event) => {
            setBaseURL(event.target.value);
          }}
        />
      )}
      <TextField
        label="API key"
        type="password"
        autoComplete="off"
        value={apiKey}
        hint={
          keptKey ? 'Stored; leave empty to keep it.' : provider === 'openai' ? 'Not needed for some local providers.' : undefined
        }
        error={fieldError('api_key')}
        onChange={(event) => {
          setApiKey(event.target.value);
        }}
      />
      <div className={styles.row}>
        <TextField
          label="Model"
          value={model}
          list="assistant-models"
          required
          error={fieldError('model')}
          onChange={(event) => {
            setModel(event.target.value);
          }}
        />
        <Button
          onClick={() => {
            models.mutate();
          }}
          disabled={models.isPending}
        >
          List models
        </Button>
      </div>
      <datalist id="assistant-models">
        {models.data?.map((m) => (
          <option key={m} value={m} />
        ))}
      </datalist>
      {models.isError && <FormError message={errorText(models.error)} />}
      {models.data && <p className={styles.note}>{models.data.length} models available; choose one in the Model field.</p>}
      <div className={styles.actions}>
        {current && (
          <Button
            variant="danger"
            onClick={() => {
              off.mutate();
            }}
          >
            Turn off
          </Button>
        )}
        {current && <Button onClick={onDone}>Cancel</Button>}
        <Button type="submit" variant="primary" disabled={save.isPending}>
          Save
        </Button>
      </div>
    </form>
  );
}
