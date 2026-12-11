import { configure } from '@testing-library/react';

// The first run in a fresh container compiles every module from scratch, so
// waiting for the UI gets more than Testing Library's default second.
configure({ asyncUtilTimeout: 5000 });
