import type { ReactNode } from 'react';

import { BrandMark } from '../ui/BrandMark';
import styles from './AuthLayout.module.css';

interface Props {
  title: string;
  description?: ReactNode;
  /** Where a multi-step flow is, shown above the title. */
  step?: { number: number; of: number; label: string };
  children: ReactNode;
}

/** The panel that setup and sign-in are shown in, before the desktop exists. */
export function AuthLayout({ title, description, step, children }: Props) {
  return (
    <main className={styles.screen}>
      <section className={styles.panel} aria-labelledby="auth-title">
        <BrandMark variant="full" size={40} />
        {step && (
          <div className={styles.step}>
            <p className={styles.stepLabel}>
              Step {step.number} of {step.of} <span aria-hidden>·</span> {step.label}
            </p>
            <div
              className={styles.progress}
              role="progressbar"
              aria-label="Setup progress"
              aria-valuemin={1}
              aria-valuemax={step.of}
              aria-valuenow={step.number}
            >
              {Array.from({ length: step.of }, (_, i) => (
                <span key={i} data-done={i < step.number} />
              ))}
            </div>
          </div>
        )}
        <h1 id="auth-title" className={styles.title}>
          {title}
        </h1>
        {description && <p className={styles.description}>{description}</p>}
        {children}
      </section>
    </main>
  );
}
