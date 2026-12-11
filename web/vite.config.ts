import react from '@vitejs/plugin-react';
import { defineConfig } from 'vitest/config';

export default defineConfig({
  plugins: [react()],
  server: {
    // API and WebSocket calls go to kaged in the dev container, which serves
    // a self-signed certificate.
    proxy: {
      '/api': { target: 'https://localhost:7443', secure: false, ws: true },
    },
  },
  test: {
    environment: 'jsdom',
    setupFiles: ['src/test/setup.ts'],
    include: ['src/**/*.test.{ts,tsx}'],
  },
});
