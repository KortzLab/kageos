const relative = new Intl.RelativeTimeFormat('en', { numeric: 'auto' });

/** Formats a past moment as "just now", "5 minutes ago", "yesterday" and so on. */
export function formatRelative(date: Date, now: Date): string {
  const seconds = Math.round((date.getTime() - now.getTime()) / 1000);
  if (seconds > -60) {
    return 'just now';
  }
  const minutes = Math.round(seconds / 60);
  if (minutes > -60) {
    return relative.format(minutes, 'minute');
  }
  const hours = Math.round(minutes / 60);
  if (hours > -24) {
    return relative.format(hours, 'hour');
  }
  return relative.format(Math.round(hours / 24), 'day');
}
