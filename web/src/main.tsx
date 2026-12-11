import { QueryClient, QueryClientProvider } from '@tanstack/react-query';
import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';

import { App } from './App';
import { applyTheme, storedTheme } from './lib/theme';
import { ThemeProvider } from './lib/ThemeProvider';
import './styles/fonts.css';
import './styles/tokens.css';
import './styles/base.css';

// Before the first render, so a light theme does not flash dark.
applyTheme(storedTheme());

const root = document.getElementById('root');
if (!root) {
  throw new Error('missing #root element in index.html');
}

createRoot(root).render(
  <StrictMode>
    <QueryClientProvider client={new QueryClient()}>
      <ThemeProvider>
        <App />
      </ThemeProvider>
    </QueryClientProvider>
  </StrictMode>,
);
