import { spawn } from 'node:child_process';
import { once } from 'node:events';
import { mkdtempSync, rmSync } from 'node:fs';
import { tmpdir } from 'node:os';
import { join, resolve } from 'node:path';
import { createInterface } from 'node:readline';

/**
 * Starts the kaged binary built by `make check` with an empty data
 * directory, and passes the one-time setup token from its log to the tests,
 * the same way an administrator reads it from the journal.
 */
export default async function globalSetup() {
  const dataDir = mkdtempSync(join(tmpdir(), 'kageos-e2e-'));
  const kaged = spawn(resolve(import.meta.dirname, '../../bin/kaged'), ['-config', join(dataDir, 'kageos.toml')], {
    env: {
      PATH: process.env.PATH,
      KAGEOS_LISTEN: '127.0.0.1:7443',
      KAGEOS_DATA_DIR: dataDir,
      KAGEOS_LOG_FORMAT: 'json',
    },
    stdio: ['ignore', 'ignore', 'pipe'],
  });

  const token = await new Promise<string>((done, fail) => {
    const timer = setTimeout(() => {
      fail(new Error('kaged did not print a setup link within 30 seconds'));
    }, 30_000);
    kaged.on('exit', (code) => {
      fail(new Error(`kaged exited with code ${String(code)} before it was ready`));
    });
    createInterface({ input: kaged.stderr }).on('line', (line) => {
      process.stderr.write(`kaged: ${line}\n`);
      const entry: unknown = JSON.parse(line);
      if (typeof entry === 'object' && entry !== null && 'url' in entry && typeof entry.url === 'string') {
        clearTimeout(timer);
        done(new URL(entry.url).hash.slice(1));
      }
    });
  });
  process.env.KAGEOS_SETUP_TOKEN = token;

  return async () => {
    kaged.kill('SIGTERM');
    await once(kaged, 'exit');
    rmSync(dataDir, { recursive: true, force: true });
  };
}
