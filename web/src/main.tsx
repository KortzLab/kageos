import { StrictMode } from 'react';
import { createRoot } from 'react-dom/client';

import { Desktop } from './desktop/Desktop';
import './styles/tokens.css';
import './styles/base.css';

const root = document.getElementById('root');
if (!root) {
  throw new Error('missing #root element in index.html');
}

createRoot(root).render(
  <StrictMode>
    <Desktop />
  </StrictMode>,
);
