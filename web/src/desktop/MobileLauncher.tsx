import { ArrowLeftIcon } from '@phosphor-icons/react';
import { useState } from 'react';

import { apps, appsById } from '../apps/registry';
import { BrandMark } from '../ui/BrandMark';
import styles from './MobileLauncher.module.css';

/** On narrow screens: a grid of apps, and one app at a time filling the screen. */
export function MobileLauncher() {
  const [openId, setOpenId] = useState<string | null>(null);
  // Kept while the launcher is open, so returning to an app finds it as left.
  const [appStates, setAppStates] = useState<Record<string, unknown>>({});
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
              setOpenId(null);
            }}
          >
            <ArrowLeftIcon size={20} aria-hidden />
          </button>
          <h1 className={styles.title}>{app.title}</h1>
        </header>
        <main className={styles.content}>
          <app.Component
            state={appStates[app.id]}
            onStateChange={(state) => {
              setAppStates((current) => ({ ...current, [app.id]: state }));
            }}
          />
        </main>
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
          {apps.map((a) => (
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
