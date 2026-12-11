import { GearIcon, type Icon } from '@phosphor-icons/react';
import type { ComponentType } from 'react';

import { Settings } from './settings/Settings';

export interface AppDefinition {
  id: string;
  title: string;
  icon: Icon;
  /** Size of a new window, before it is fitted to the desktop. */
  size: { width: number; height: number };
  Component: ComponentType;
}

export const apps: readonly AppDefinition[] = [
  { id: 'settings', title: 'Settings', icon: GearIcon, size: { width: 720, height: 560 }, Component: Settings },
];

export const appsById: ReadonlyMap<string, AppDefinition> = new Map(apps.map((app) => [app.id, app]));
