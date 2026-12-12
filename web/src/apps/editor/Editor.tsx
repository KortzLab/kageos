import { FloppyDiskIcon } from '@phosphor-icons/react';
import { useEffect, useEffectEvent, useRef, useState } from 'react';
import type * as Monaco from 'monaco-editor';

import { ApiError } from '../../lib/api';
import { useTheme } from '../../lib/theme';
import { Button } from '../../ui/Button';
import { ConfirmDialog } from '../../ui/ConfirmDialog';
import { FormError } from '../../ui/FormError';
import { readText, saveText, statPath } from '../files/api';
import { pathFromState } from '../files/paths';
import type { AppProps } from '../registry';
import styles from './Editor.module.css';

type Load = { status: 'loading' } | { status: 'failed'; error: string } | { status: 'ready' };

/** Edits one text file with Monaco, loaded on first use. */
export function Editor({ state, setUnsaved }: AppProps) {
  const path = pathFromState(state);
  const container = useRef<HTMLDivElement>(null);
  const editor = useRef<Monaco.editor.IStandaloneCodeEditor | null>(null);
  const modified = useRef<string | null>(null);
  const saved = useRef(0);
  const [load, setLoad] = useState<Load>({ status: 'loading' });
  const [dirty, setDirty] = useState(false);
  const [saving, setSaving] = useState(false);
  const [error, setError] = useState<string>();
  const [conflict, setConflict] = useState(false);
  const [cursor, setCursor] = useState('1:1');
  const [language, setLanguage] = useState('plaintext');
  const { theme } = useTheme();

  const markUnsaved = useEffectEvent(setUnsaved);
  useEffect(() => {
    const name = path?.slice(path.lastIndexOf('/') + 1) ?? 'the file';
    markUnsaved(dirty ? `Close ${name} without saving?` : null);
    if (!dirty) {
      return;
    }
    // Reloading or closing the tab asks too, through the browser.
    const warn = (event: BeforeUnloadEvent) => {
      event.preventDefault();
    };
    window.addEventListener('beforeunload', warn);
    return () => {
      window.removeEventListener('beforeunload', warn);
    };
  }, [dirty, path]);

  async function save(overwrite: boolean) {
    const model = editor.current?.getModel();
    if (!path || !model || saving) {
      return;
    }
    setSaving(true);
    setError(undefined);
    try {
      if (overwrite) {
        modified.current = (await statPath(path)).modified;
      }
      const version = model.getAlternativeVersionId();
      const entry = await saveText(path, model.getValue(), modified.current);
      modified.current = entry.modified;
      saved.current = version;
      setDirty(model.getAlternativeVersionId() !== version);
      setConflict(false);
    } catch (e) {
      if (e instanceof ApiError && e.code === 'conflict') {
        setConflict(true);
      } else {
        setError(e instanceof ApiError ? e.message : 'The file could not be saved.');
      }
    } finally {
      setSaving(false);
    }
  }
  // Monaco's Ctrl+S binding is made once; it calls the latest save.
  const saveRef = useRef(save);
  useEffect(() => {
    saveRef.current = save;
  });

  const initialTheme = useEffectEvent(() => theme);
  useEffect(() => {
    const element = container.current;
    if (!path || !element) {
      return;
    }
    // A function, so the check is not narrowed away across the awaits.
    const unmounted = new AbortController();
    const gone = () => unmounted.signal.aborted;
    void (async () => {
      try {
        const [{ monaco, languageFor }, entry, text] = await Promise.all([import('./monaco'), statPath(path), readText(path)]);
        if (gone()) {
          return;
        }
        modified.current = entry.modified;
        const lang = languageFor(path);
        setLanguage(lang);
        const instance = monaco.editor.create(element, {
          value: text,
          language: lang,
          theme: initialTheme() === 'light' ? 'kageos-light' : 'kageos-dark',
          automaticLayout: true,
          fontFamily: '"JetBrains Mono", monospace',
          fontSize: 13,
          minimap: { enabled: false },
          scrollBeyondLastLine: false,
        });
        editor.current = instance;
        saved.current = instance.getModel()?.getAlternativeVersionId() ?? 0;
        instance.onDidChangeModelContent(() => {
          setDirty(instance.getModel()?.getAlternativeVersionId() !== saved.current);
        });
        instance.onDidChangeCursorPosition(({ position }) => {
          setCursor(`${String(position.lineNumber)}:${String(position.column)}`);
        });
        instance.addCommand(monaco.KeyMod.CtrlCmd | monaco.KeyCode.KeyS, () => {
          void saveRef.current(false);
        });
        instance.focus();
        setLoad({ status: 'ready' });
      } catch (e) {
        setLoad({ status: 'failed', error: e instanceof ApiError ? e.message : 'The file could not be opened.' });
      }
    })();
    return () => {
      unmounted.abort();
      editor.current?.getModel()?.dispose();
      editor.current?.dispose();
      editor.current = null;
    };
  }, [path]);

  useEffect(() => {
    if (load.status === 'ready') {
      void import('./monaco').then(({ monaco }) => {
        monaco.editor.setTheme(theme === 'light' ? 'kageos-light' : 'kageos-dark');
      });
    }
  }, [theme, load.status]);

  if (!path) {
    return <p className={styles.note}>No file to open.</p>;
  }
  return (
    <div className={styles.editor}>
      <div className={styles.toolbar}>
        <span className={styles.path} title={path}>
          {path}
        </span>
        <Button
          variant="ghost"
          disabled={!dirty || saving || load.status !== 'ready'}
          onClick={() => {
            void save(false);
          }}
        >
          <FloppyDiskIcon size={16} aria-hidden />
          Save
        </Button>
      </div>
      <FormError message={load.status === 'failed' ? load.error : error} />
      {load.status === 'loading' && <p className={styles.note}>Opening the file.</p>}
      <div ref={container} className={styles.surface} hidden={load.status === 'failed'} />
      <div className={styles.status} role="status">
        <span>{saving ? 'Saving' : dirty ? 'Unsaved changes' : 'Saved'}</span>
        <span>{language}</span>
        <span>Ln {cursor.replace(':', ', Col ')}</span>
      </div>
      {conflict && (
        <ConfirmDialog
          title="The file changed on disk"
          confirmLabel="Overwrite"
          danger
          onConfirm={() => {
            void save(true);
          }}
          onCancel={() => {
            setConflict(false);
          }}
        >
          <p>Someone or something changed {path} after you opened it. Overwrite their changes with yours, or cancel and copy your work elsewhere first.</p>
        </ConfirmDialog>
      )}
    </div>
  );
}
