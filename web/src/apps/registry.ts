import { GearIcon, TerminalWindowIcon, type Icon } from '@phosphor-icons/react';
import type { ComponentType } from 'react';

import { Settings } from './settings/Settings';
import { TerminalApp } from './terminal/TerminalApp';

/** What every app component receives from the window it runs in. */
export interface AppProps {
  /** State the app saved earlier, as untrusted data: validate before use. */
  state: unknown;
  /** Saves state to be restored with the window after a reload. */
  onStateChange: (state: unknown) => void;
}

export interface AppDefinition {
  id: string;
  title: string;
  icon: Icon;
  /** Size of a new window, before it is fitted to the desktop. */
  size: { width: number; height: number };
  Component: ComponentType<AppProps>;
}

export const apps: readonly AppDefinition[] = [
  { id: 'terminal', title: 'Terminal', icon: TerminalWindowIcon, size: { width: 900, height: 560 }, Component: TerminalApp },
  { id: 'settings', title: 'Settings', icon: GearIcon, size: { width: 720, height: 560 }, Component: Settings },
];

export const appsById: ReadonlyMap<string, AppDefinition> = new Map(apps.map((app) => [app.id, app]));
