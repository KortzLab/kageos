import { ArchiveIcon, ChartLineIcon, ChatsCircleIcon, ClipboardTextIcon, CubeIcon, DatabaseIcon, EyeIcon, FileTextIcon, FolderIcon, GearIcon, GitBranchIcon, GlobeIcon, HourglassMediumIcon, ListBulletsIcon, TerminalWindowIcon, UsersIcon, type Icon } from '@phosphor-icons/react';
import type { ComponentType } from 'react';

import { can, jobModules, type Permissions } from '../auth/permissions';
import { Accounts } from './accounts/Accounts';
import { AuditLog } from './audit/AuditLog';
import { Assistant } from './assistant/Assistant';
import { Backups } from './backups/Backups';
import { Databases } from './databases/Databases';
import { Deploys } from './deploys/Deploys';
import { Docker } from './docker/Docker';
import { Editor } from './editor/Editor';
import { Jobs } from './jobs/Jobs';
import { FileManager } from './files/FileManager';
import { baseName, pathFromState } from './files/paths';
import { Monitor } from './monitor/Monitor';
import { Settings } from './settings/Settings';
import { Sites } from './sites/Sites';
import { TaskManager } from './tasks/TaskManager';
import { TerminalApp } from './terminal/TerminalApp';
import { Viewer } from './viewer/Viewer';

/** What every app component receives from the window it runs in. */
export interface AppProps {
  /** State the app saved earlier, as untrusted data: validate before use. */
  state: unknown;
  /** Saves state to be restored with the window after a reload. */
  onStateChange: (state: unknown) => void;
  /** Opens another app's window with the given state. */
  openWindow: (appId: string, state?: unknown) => void;
  /**
   * Marks the window as holding unsaved work, with the question to ask
   * before closing it; null when everything is saved.
   */
  setUnsaved: (question: string | null) => void;
}

export interface AppDefinition {
  id: string;
  title: string;
  icon: Icon;
  /** Size of a new window, before it is fitted to the desktop. */
  size: { width: number; height: number };
  Component: ComponentType<AppProps>;
  /** Apps opened only by other apps, such as the editor, are not listed. */
  hidden?: boolean;
  /** A window title taken from the window's state, such as a file name. */
  windowTitle?: (state: unknown) => string | undefined;
  /** Whether an account may use the app; omitted means everyone. */
  allowed?: (p: Permissions) => boolean;
}

/** The apps an account may use. */
export function allowedApps(p: Permissions): AppDefinition[] {
  return apps.filter((app) => app.allowed?.(p) ?? true);
}

/** The title for one of an app's windows. */
export function titleOf(app: AppDefinition, state: unknown): string {
  return app.windowTitle?.(state) ?? app.title;
}

function readsFiles(p: Permissions): boolean {
  return can(p, 'files', 'read');
}

function fileTitle(state: unknown): string | undefined {
  const path = pathFromState(state);
  return path ? baseName(path) : undefined;
}

export const apps: readonly AppDefinition[] = [
  {
    id: 'terminal',
    title: 'Terminal',
    icon: TerminalWindowIcon,
    size: { width: 900, height: 560 },
    Component: TerminalApp,
    allowed: (p) => can(p, 'terminal', 'write'),
  },
  { id: 'files', title: 'Files', icon: FolderIcon, size: { width: 920, height: 600 }, Component: FileManager, allowed: readsFiles },
  {
    id: 'editor',
    title: 'Editor',
    icon: FileTextIcon,
    size: { width: 860, height: 620 },
    Component: Editor,
    hidden: true,
    allowed: readsFiles,
    windowTitle: fileTitle,
  },
  {
    id: 'viewer',
    title: 'Viewer',
    icon: EyeIcon,
    size: { width: 760, height: 560 },
    Component: Viewer,
    hidden: true,
    allowed: readsFiles,
    windowTitle: fileTitle,
  },
  { id: 'monitor', title: 'System monitor', icon: ChartLineIcon, size: { width: 860, height: 620 }, Component: Monitor },
  {
    id: 'tasks',
    title: 'Task manager',
    icon: ListBulletsIcon,
    size: { width: 920, height: 600 },
    Component: TaskManager,
    allowed: (p) => can(p, 'processes', 'read'),
  },
  {
    id: 'docker',
    title: 'Docker',
    icon: CubeIcon,
    size: { width: 1000, height: 640 },
    Component: Docker,
    allowed: (p) => can(p, 'docker', 'read'),
  },
  {
    id: 'sites',
    title: 'Sites',
    icon: GlobeIcon,
    size: { width: 960, height: 560 },
    Component: Sites,
    allowed: (p) => can(p, 'sites', 'read'),
  },
  {
    id: 'assistant',
    title: 'Assistant',
    icon: ChatsCircleIcon,
    size: { width: 760, height: 640 },
    Component: Assistant,
    allowed: (p) => can(p, 'assistant', 'write'),
  },
  {
    id: 'backups',
    title: 'Backups',
    icon: ArchiveIcon,
    size: { width: 1000, height: 640 },
    Component: Backups,
    allowed: (p) => can(p, 'backups', 'read'),
  },
  {
    id: 'databases',
    title: 'Databases',
    icon: DatabaseIcon,
    size: { width: 1000, height: 640 },
    Component: Databases,
    allowed: (p) => can(p, 'databases', 'read'),
  },
  {
    id: 'deploys',
    title: 'Deploys',
    icon: GitBranchIcon,
    size: { width: 1000, height: 620 },
    Component: Deploys,
    allowed: (p) => can(p, 'sites', 'read'),
  },
  {
    id: 'jobs',
    title: 'Jobs',
    icon: HourglassMediumIcon,
    size: { width: 900, height: 560 },
    Component: Jobs,
    allowed: (p) => jobModules.some((m) => can(p, m, 'read')),
  },
  {
    id: 'audit',
    title: 'Audit log',
    icon: ClipboardTextIcon,
    size: { width: 960, height: 600 },
    Component: AuditLog,
    allowed: (p) => can(p, 'audit', 'read'),
  },
  {
    id: 'accounts',
    title: 'Accounts',
    icon: UsersIcon,
    size: { width: 980, height: 620 },
    Component: Accounts,
    allowed: (p) => can(p, 'accounts', 'read'),
  },
  { id: 'settings', title: 'Settings', icon: GearIcon, size: { width: 720, height: 560 }, Component: Settings },
];

export const appsById: ReadonlyMap<string, AppDefinition> = new Map(apps.map((app) => [app.id, app]));
