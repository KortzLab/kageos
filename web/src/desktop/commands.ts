export interface Command {
  id: string;
  label: string;
  shortcut?: string;
  run: () => void;
}

/** True when every word typed is the start of some word in the label. */
export function matches(label: string, query: string): boolean {
  const words = label.toLowerCase().split(/\s+/);
  return query
    .toLowerCase()
    .split(/\s+/)
    .filter(Boolean)
    .every((part) => words.some((word) => word.startsWith(part)));
}
