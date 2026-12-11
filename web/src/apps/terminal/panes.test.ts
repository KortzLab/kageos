import { describe, expect, it } from 'vitest';

import { leaves, newLayout, paneBoxes, panesReducer, parseLayout, type PaneAction, type TerminalLayout } from './panes';

function run(...actions: PaneAction[]): TerminalLayout {
  return actions.reduce(panesReducer, newLayout('t1', 'p1'));
}

function paneIds(layout: TerminalLayout, tabIndex = 0): string[] {
  const tab = layout.tabs[tabIndex];
  return tab ? leaves(tab.root).map((p) => p.id) : [];
}

describe('panesReducer', () => {
  it('opens and selects tabs', () => {
    const layout = run({ type: 'newTab', tabId: 't2', paneId: 'p2' }, { type: 'selectTab', tabId: 't1' });
    expect(layout.tabs.map((t) => t.id)).toEqual(['t1', 't2']);
    expect(layout.activeTabId).toBe('t1');
  });

  it('opens a tab on an existing session', () => {
    const layout = run({ type: 'newTab', tabId: 't2', paneId: 'p2', sessionId: 's9' });
    expect(layout.tabs[1]?.root).toEqual({ kind: 'leaf', id: 'p2', sessionId: 's9' });
  });

  it('closes a tab and selects its neighbour', () => {
    const layout = run(
      { type: 'newTab', tabId: 't2', paneId: 'p2' },
      { type: 'newTab', tabId: 't3', paneId: 'p3' },
      { type: 'selectTab', tabId: 't2' },
      { type: 'closeTab', tabId: 't2' },
    );
    expect(layout.tabs.map((t) => t.id)).toEqual(['t1', 't3']);
    expect(layout.activeTabId).toBe('t3');
  });

  it('splits panes and focuses the new one', () => {
    const layout = run(
      { type: 'split', paneId: 'p1', direction: 'row', splitId: 's1', newPaneId: 'p2' },
      { type: 'split', paneId: 'p2', direction: 'column', splitId: 's2', newPaneId: 'p3' },
    );
    expect(paneIds(layout)).toEqual(['p1', 'p2', 'p3']);
    expect(layout.tabs[0]?.activePaneId).toBe('p3');
    expect(layout.tabs[0]?.root).toMatchObject({ kind: 'split', direction: 'row', second: { kind: 'split', direction: 'column' } });
  });

  it('collapses a split when one side closes', () => {
    const layout = run(
      { type: 'split', paneId: 'p1', direction: 'row', splitId: 's1', newPaneId: 'p2' },
      { type: 'closePane', paneId: 'p2' },
    );
    expect(layout.tabs[0]?.root).toEqual({ kind: 'leaf', id: 'p1', sessionId: null });
    expect(layout.tabs[0]?.activePaneId).toBe('p1');
  });

  it('closes the tab with its last pane', () => {
    const layout = run({ type: 'newTab', tabId: 't2', paneId: 'p2' }, { type: 'closePane', paneId: 'p2' });
    expect(layout.tabs.map((t) => t.id)).toEqual(['t1']);
    expect(layout.activeTabId).toBe('t1');
  });

  it('records sessions and focus per pane', () => {
    const layout = run(
      { type: 'split', paneId: 'p1', direction: 'row', splitId: 's1', newPaneId: 'p2' },
      { type: 'setSession', paneId: 'p1', sessionId: 'abc' },
      { type: 'focusPane', paneId: 'p1' },
    );
    const root = layout.tabs[0]?.root;
    expect(root && leaves(root).map((p) => p.sessionId)).toEqual(['abc', null]);
    expect(layout.tabs[0]?.activePaneId).toBe('p1');
  });
});

it('leaves the layout as it is when the focused pane is focused again', () => {
  const layout = run();
  expect(panesReducer(layout, { type: 'focusPane', paneId: 'p1' })).toBe(layout);
});

describe('parseLayout', () => {
  it('reads back a layout', () => {
    const layout = run(
      { type: 'split', paneId: 'p1', direction: 'row', splitId: 's1', newPaneId: 'p2' },
      { type: 'setSession', paneId: 'p2', sessionId: 'abc' },
    );
    expect(parseLayout(JSON.parse(JSON.stringify(layout)))).toEqual(layout);
  });

  it.each([
    ['nothing', undefined],
    ['no tabs', { tabs: [], activeTabId: 't1' }],
    ['bad pane', { tabs: [{ id: 't1', activePaneId: 'p1', root: { kind: 'leaf', id: 'p1', sessionId: 7 } }], activeTabId: 't1' }],
    ['unknown kind', { tabs: [{ id: 't1', activePaneId: 'p1', root: { kind: 'grid', id: 'p1' } }], activeTabId: 't1' }],
  ])('rejects %s', (_, value) => {
    expect(parseLayout(value)).toBeNull();
  });

  it('repairs a dangling active tab or pane', () => {
    const parsed = parseLayout({
      tabs: [{ id: 't1', activePaneId: 'gone', root: { kind: 'leaf', id: 'p1', sessionId: null } }],
      activeTabId: 'gone',
    });
    expect(parsed?.activeTabId).toBe('t1');
    expect(parsed?.tabs[0]?.activePaneId).toBe('p1');
  });
});

describe('paneBoxes', () => {
  it('halves the area at each split', () => {
    const layout = run(
      { type: 'split', paneId: 'p1', direction: 'row', splitId: 's1', newPaneId: 'p2' },
      { type: 'split', paneId: 'p2', direction: 'column', splitId: 's2', newPaneId: 'p3' },
    );
    const root = layout.tabs[0]?.root;
    expect(root && paneBoxes(root).map(({ pane, ...box }) => ({ id: pane.id, ...box }))).toEqual([
      { id: 'p1', left: 0, top: 0, width: 50, height: 100 },
      { id: 'p2', left: 50, top: 0, width: 50, height: 50 },
      { id: 'p3', left: 50, top: 50, width: 50, height: 50 },
    ]);
  });
});
