import styles from './FormError.module.css';

/** An error that belongs to the whole form rather than one field. */
export function FormError({ message }: { message: string | undefined }) {
  if (!message) {
    return null;
  }
  return (
    <p role="alert" className={styles.error}>
      {message}
    </p>
  );
}
