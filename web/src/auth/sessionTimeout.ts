/** The idle timeouts offered at setup and in Settings, in minutes. */
export const sessionTimeoutChoices = [5, 10, 15, 30, 60, 120, 240, 480, 720, 1440] as const;

/** Formats minutes as "15 minutes", "1 hour" or "24 hours". */
export function formatMinutes(minutes: number): string {
  if (minutes < 60 || minutes % 60 !== 0) {
    return `${String(minutes)} ${minutes === 1 ? 'minute' : 'minutes'}`;
  }
  const hours = minutes / 60;
  return `${String(hours)} ${hours === 1 ? 'hour' : 'hours'}`;
}

/** The choices, with a value outside them (set in the config file) kept. */
export function timeoutOptions(current: number): number[] {
  const all: number[] = [...sessionTimeoutChoices];
  return all.includes(current) ? all : [...all, current].sort((a, b) => a - b);
}
