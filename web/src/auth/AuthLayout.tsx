import type { ReactNode } from 'react';

import { BrandMark } from '../ui/BrandMark';
import styles from './AuthLayout.module.css';

interface Props {
  title: string;
  description?: ReactNode;
  children: ReactNode;
}

/** The panel that setup and sign-in are shown in, before the desktop exists. */
export function AuthLayout({ title, description, children }: Props) {
  return (
    <main className={styles.screen}>
      <section className={styles.panel} aria-labelledby="auth-title">
        <BrandMark variant="full" size={40} />
        <h1 id="auth-title" className={styles.title}>
          {title}
        </h1>
        {description && <p className={styles.description}>{description}</p>}
        {children}
      </section>
    </main>
  );
}
