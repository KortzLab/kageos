import { ArrowLeftIcon } from '@phosphor-icons/react';
import { useState } from 'react';

import { apps, appsById, titleOf } from '../apps/registry';
import { ConfirmDialog } from '../ui/ConfirmDialog';
import { BrandMark } from '../ui/BrandMark';
import styles from './MobileLauncher.module.css';

/** On narrow screens: a grid of apps, and one app at a time filling the screen. */
export function MobileLauncher() {
  const [openId, setOpenId] = useState<string | null>(null);
  // Kept while the launcher is open, so returning to an app finds it as left.
  const [appStates, setAppStates] = useState<Record<string, unknown>>({});
  const [unsaved, setUnsaved] = useState<string | null>(null);
  const [confirmBack, setConfirmBack] = useState(false);

  function back() {
    setUnsaved(null);
    setConfirmBack(false);
    setOpenId(null);
  }
  const app = openId ? appsById.get(openId) : undefined;

  if (app) {
    return (
      <div className={styles.screen}>
        <header className={styles.bar}>
          <button
            type="button"
            className={styles.back}
            aria-label="Back to apps"
            onClick={() => {
              if (unsaved) {
                setConfirmBack(true);
              } else {
                back();
              }
            }}
          >
            <ArrowLeftIcon size={20} aria-hidden />
          </button>
          <h1 className={styles.title}>{titleOf(app, appStates[app.id])}</h1>
        </header>
        <main className={styles.content}>
          <app.Component
            state={appStates[app.id]}
            onStateChange={(state) => {
              setAppStates((current) => ({ ...current, [app.id]: state }));
            }}
            openWindow={(appId, state) => {
              setAppStates((current) => ({ ...current, [appId]: state }));
              setOpenId(appId);
            }}
            setUnsaved={setUnsaved}
          />
        </main>
        {confirmBack && unsaved && (
          <ConfirmDialog
            title={unsaved}
            confirmLabel="Leave without saving"
            danger
            onConfirm={back}
            onCancel={() => {
              setConfirmBack(false);
            }}
          >
            <p>The changes will be lost.</p>
          </ConfirmDialog>
        )}
      </div>
    );
  }

  return (
    <div className={styles.screen}>
      <header className={styles.bar}>
        <BrandMark variant="mono" size={20} />
        <h1 className={styles.title}>KageOS</h1>
      </header>
      <main className={styles.content}>
        <ul className={styles.grid} aria-label="Apps">
          {apps
            .filter((a) => !a.hidden)
            .map((a) => (
            <li key={a.id}>
              <button
                type="button"
                className={styles.app}
                onClick={() => {
                  setOpenId(a.id);
                }}
              >
                <span className={styles.tile}>
                  <a.icon size={32} aria-hidden />
                </span>
                {a.title}
              </button>
            </li>
          ))}
        </ul>
      </main>
    </div>
  );
}
