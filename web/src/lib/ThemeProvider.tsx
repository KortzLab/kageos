import { useEffect, useState, type ReactNode } from 'react';

import { applyTheme, storedTheme, ThemeContext, themeStorageKey } from './theme';

export function ThemeProvider({ children }: { children: ReactNode }) {
  const [theme, setTheme] = useState(storedTheme);
  useEffect(() => {
    applyTheme(theme);
    try {
      localStorage.setItem(themeStorageKey, theme);
    } catch {
      // Without storage the choice lasts until the page is reloaded.
    }
  }, [theme]);
  return <ThemeContext value={{ theme, setTheme }}>{children}</ThemeContext>;
}
