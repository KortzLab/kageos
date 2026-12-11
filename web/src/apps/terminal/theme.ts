import type { ITheme } from '@xterm/xterm';

/** The terminal colours from the design system. Used in both UI themes. */
export const terminalTheme: ITheme = {
  background: '#101018',
  foreground: '#ECEAF5',
  cursor: '#7C5CFF',
  cursorAccent: '#101018',
  selectionBackground: '#2E2654',
  black: '#16161F',
  red: '#E5534B',
  green: '#3FB68B',
  yellow: '#E0A23A',
  blue: '#6E8BFF',
  magenta: '#9F86FF',
  cyan: '#4FB8C9',
  white: '#C9C6D6',
  brightBlack: '#4A4860',
  brightRed: '#F2736C',
  brightGreen: '#5FCFA3',
  brightYellow: '#F0BC5E',
  brightBlue: '#8FA5FF',
  brightMagenta: '#B9A6FF',
  brightCyan: '#73D0DE',
  brightWhite: '#ECEAF5',
};

const fontSizeKey = 'kageos.terminal.fontSize';
export const minFontSize = 9;
export const maxFontSize = 24;
const defaultFontSize = 13;

/** The font size chosen in this browser. */
export function storedFontSize(): number {
  try {
    const size = Number(localStorage.getItem(fontSizeKey));
    return Number.isInteger(size) && size >= minFontSize && size <= maxFontSize ? size : defaultFontSize;
  } catch {
    return defaultFontSize;
  }
}

export function storeFontSize(size: number): void {
  try {
    localStorage.setItem(fontSizeKey, String(size));
  } catch {
    // Without storage the size lasts until the page is reloaded.
  }
}
