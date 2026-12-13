import { isRecord } from '../../lib/api';

/**
 * Tabs and split panes of a terminal window, as a pure reducer. Each leaf
 * pane shows one server session.
 */

export type Pane =
  | { kind: 'leaf'; id: string; sessionId: string | null }
  | { kind: 'split'; id: string; direction: 'row' | 'column'; first: Pane; second: Pane };

export interface Tab {
  id: string;
  root: Pane;
  activePaneId: string;
}

export interface TerminalLayout {
  tabs: Tab[];
  activeTabId: string;
}

/** IDs come from the caller, so the reducer stays pure and testable. */
export type PaneAction =
  | { type: 'newTab'; tabId: string; paneId: string; sessionId?: string }
  | { type: 'selectTab'; tabId: string }
  | { type: 'closeTab'; tabId: string }
  | { type: 'split'; paneId: string; direction: 'row' | 'column'; splitId: string; newPaneId: string }
  | { type: 'closePane'; paneId: string }
  | { type: 'focusPane'; paneId: string }
  | { type: 'setSession'; paneId: string; sessionId: string };

export function newLayout(tabId: string, paneId: string, sessionId: string | null = null): TerminalLayout {
  return { tabs: [{ id: tabId, root: { kind: 'leaf', id: paneId, sessionId }, activePaneId: paneId }], activeTabId: tabId };
}

/** Every leaf of a pane tree, left to right. */
export function leaves(pane: Pane): Extract<Pane, { kind: 'leaf' }>[] {
  return pane.kind === 'leaf' ? [pane] : [...leaves(pane.first), ...leaves(pane.second)];
}

/** Where a pane sits within its tab, in percent of the tab's size. */
export interface PaneBox {
  pane: Extract<Pane, { kind: 'leaf' }>;
  left: number;
  top: number;
  width: number;
  height: number;
}

/**
 * Lays a pane tree out as boxes, splitting each area in half. Rendering
 * leaves from a flat list, rather than nesting them in split elements,
 * keeps a terminal mounted when the tree around it changes.
 */
export function paneBoxes(pane: Pane, box = { left: 0, top: 0, width: 100, height: 100 }): PaneBox[] {
  if (pane.kind === 'leaf') {
    return [{ pane, ...box }];
  }
  const first =
    pane.direction === 'row' ? { ...box, width: box.width / 2 } : { ...box, height: box.height / 2 };
  const second =
    pane.direction === 'row'
      ? { ...box, left: box.left + box.width / 2, width: box.width / 2 }
      : { ...box, top: box.top + box.height / 2, height: box.height / 2 };
  return [...paneBoxes(pane.first, first), ...paneBoxes(pane.second, second)];
}

function mapPane(pane: Pane, id: string, change: (p: Pane) => Pane | null): Pane | null {
  if (pane.id === id) {
    return change(pane);
  }
  if (pane.kind === 'leaf') {
    return pane;
  }
  const first = mapPane(pane.first, id, change);
  const second = mapPane(pane.second, id, change);
  // A split that lost one side is replaced by the side that is left.
  if (!first) {
    return second;
  }
  if (!second) {
    return first;
  }
  return { ...pane, first, second };
}

function tabOf(layout: TerminalLayout, paneId: string): Tab | undefined {
  return layout.tabs.find((tab) => leaves(tab.root).some((leaf) => leaf.id === paneId));
}

function updateTab(layout: TerminalLayout, tabId: string, change: (tab: Tab) => Tab): TerminalLayout {
  return { ...layout, tabs: layout.tabs.map((tab) => (tab.id === tabId ? change(tab) : tab)) };
}

function removeTab(layout: TerminalLayout, tabId: string): TerminalLayout {
  const index = layout.tabs.findIndex((tab) => tab.id === tabId);
  const tabs = layout.tabs.filter((tab) => tab.id !== tabId);
  const neighbour = tabs[Math.min(index, tabs.length - 1)];
  return { tabs, activeTabId: layout.activeTabId === tabId ? (neighbour?.id ?? '') : layout.activeTabId };
}

export function panesReducer(layout: TerminalLayout, action: PaneAction): TerminalLayout {
  switch (action.type) {
    case 'newTab':
      return {
        tabs: [
          ...layout.tabs,
          { id: action.tabId, root: { kind: 'leaf', id: action.paneId, sessionId: action.sessionId ?? null }, activePaneId: action.paneId },
        ],
        activeTabId: action.tabId,
      };

    case 'selectTab':
      return layout.tabs.some((tab) => tab.id === action.tabId) ? { ...layout, activeTabId: action.tabId } : layout;

    case 'closeTab':
      return removeTab(layout, action.tabId);

    case 'split': {
      const tab = tabOf(layout, action.paneId);
      if (!tab) {
        return layout;
      }
      const root = mapPane(tab.root, action.paneId, (pane) => ({
        kind: 'split',
        id: action.splitId,
        direction: action.direction,
        first: pane,
        second: { kind: 'leaf', id: action.newPaneId, sessionId: null },
      }));
      return updateTab(layout, tab.id, (t) => ({ ...t, root: root ?? t.root, activePaneId: action.newPaneId }));
    }

    case 'closePane': {
      const tab = tabOf(layout, action.paneId);
      if (!tab) {
        return layout;
      }
      const root = mapPane(tab.root, action.paneId, () => null);
      if (!root) {
        return removeTab(layout, tab.id);
      }
      const remaining = leaves(root);
      const activePaneId = remaining.some((leaf) => leaf.id === tab.activePaneId) ? tab.activePaneId : (remaining[0]?.id ?? '');
      return updateTab(layout, tab.id, (t) => ({ ...t, root, activePaneId }));
    }

    case 'focusPane': {
      const tab = tabOf(layout, action.paneId);
      // Every click in a pane focuses it; returning the same object when
      // nothing changes avoids needless saves of the window state.
      if (!tab || (tab.activePaneId === action.paneId && layout.activeTabId === tab.id)) {
        return layout;
      }
      return { ...updateTab(layout, tab.id, (t) => ({ ...t, activePaneId: action.paneId })), activeTabId: tab.id };
    }

    case 'setSession': {
      const tab = tabOf(layout, action.paneId);
      if (!tab) {
        return layout;
      }
      const root = mapPane(tab.root, action.paneId, (pane) => ({ ...pane, sessionId: action.sessionId }));
      return updateTab(layout, tab.id, (t) => ({ ...t, root: root ?? t.root }));
    }
  }
}

function parsePane(value: unknown, depth: number): Pane | null {
  if (depth > 8 || !isRecord(value) || typeof value.id !== 'string') {
    return null;
  }
  const { id, kind, sessionId, direction } = value;
  if (kind === 'leaf' && (sessionId === null || typeof sessionId === 'string')) {
    return { kind: 'leaf', id, sessionId };
  }
  if (kind === 'split' && (direction === 'row' || direction === 'column')) {
    const first = parsePane(value.first, depth + 1);
    const second = parsePane(value.second, depth + 1);
    return first && second ? { kind: 'split', id, direction, first, second } : null;
  }
  return null;
}

function parseTab(value: unknown): Tab | null {
  if (!isRecord(value) || typeof value.id !== 'string') {
    return null;
  }
  const root = parsePane(value.root, 0);
  const first = root ? leaves(root)[0] : undefined;
  if (!root || !first) {
    return null;
  }
  const activePaneId = leaves(root).some((leaf) => leaf.id === value.activePaneId) ? String(value.activePaneId) : first.id;
  return { id: value.id, root, activePaneId };
}

/**
 * Reads a layout saved with the window. Anything that does not have the
 * expected shape gives null, and the terminal starts fresh.
 */
export function parseLayout(value: unknown): TerminalLayout | null {
  if (!isRecord(value) || !Array.isArray(value.tabs) || value.tabs.length > 32) {
    return null;
  }
  const tabs = value.tabs.map(parseTab);
  if (tabs.length === 0 || tabs.some((tab) => tab === null)) {
    return null;
  }
  const valid = tabs.filter((tab): tab is Tab => tab !== null);
  const activeTabId = valid.find((tab) => tab.id === value.activeTabId)?.id ?? valid[0]?.id ?? '';
  return { tabs: valid, activeTabId };
}
