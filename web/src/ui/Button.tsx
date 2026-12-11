import type { ButtonHTMLAttributes, Ref } from 'react';

import styles from './Button.module.css';

type Props = ButtonHTMLAttributes<HTMLButtonElement> & {
  /** 'danger' fills red, which the design system keeps for confirmation dialogs. */
  variant?: 'primary' | 'secondary' | 'ghost' | 'danger';
  ref?: Ref<HTMLButtonElement>;
};

export function Button({ variant = 'secondary', type = 'button', className, ...props }: Props) {
  const classes = [styles.button, styles[variant], className].filter(Boolean).join(' ');
  return <button type={type} className={classes} {...props} />;
}
