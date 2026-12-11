import styles from './BrandMark.module.css';

const files = {
  full: { dark: '/kageos-mark-dark-bg.svg', light: '/kageos-mark-light-bg.svg' },
  mono: { dark: '/kageos-mark-mono-white.svg', light: '/kageos-mark-mono-black.svg' },
};

/**
 * The KageOS mark in the variant made for the current theme. Logo files are
 * used as they are, never recoloured, so both are present and CSS shows one.
 */
export function BrandMark({ variant, size }: { variant: 'full' | 'mono'; size: number }) {
  return (
    <>
      <img className={styles.onDark} src={files[variant].dark} alt="" width={size} height={size} />
      <img className={styles.onLight} src={files[variant].light} alt="" width={size} height={size} />
    </>
  );
}
