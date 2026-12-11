import {
  ClipboardTextIcon,
  MagnifyingGlassIcon,
  PlusIcon,
  SquareSplitHorizontalIcon,
  SquareSplitVerticalIcon,
  StackIcon,
  XIcon,
} from '@phosphor-icons/react';
import {
  useEffect,
  useEffectEvent,
  useReducer,
  useRef,
  useState,
  type KeyboardEvent,
  type MouseEvent,
  type ReactNode,
} from 'react';

import { ApiError } from '../../lib/api';
import { Button } from '../../ui/Button';
import { Menu } from '../../ui/Menu';
import type { AppProps } from '../registry';
import { closeSession, listSessions, type SessionSummary } from './api';
import { leaves, newLayout, paneBoxes, panesReducer, parseLayout, type Pane, type PaneBox } from './panes';
import { SnippetsPanel } from './SnippetsPanel';
import styles from './Terminal.module.css';
import { TerminalPane, type PaneControls } from './TerminalPane';
import { maxFontSize, minFontSize, storedFontSize, storeFontSize } from './theme';

const newId = () => crypto.randomUUID();

type Popup = { kind: 'sessions'; at: { x: number; y: number }; sessions: SessionSummary[] } | { kind: 'snippets' } | null;

export function TerminalApp({ state, onStateChange }: AppProps) {
  const [layout, dispatch] = useReducer(panesReducer, state, (saved) => parseLayout(saved) ?? newLayout(newId(), newId()));
  const [fontSize, setFontSize] = useState(storedFontSize);
  const [findOpen, setFindOpen] = useState(false);
  const [popup, setPopup] = useState<Popup>(null);
  const [notice, setNotice] = useState<string>();
  const controls = useRef(new Map<string, PaneControls>());

  const saveState = useEffectEvent(onStateChange);
  useEffect(() => {
    saveState(layout);
  }, [layout]);

  const activeTab = layout.tabs.find((tab) => tab.id === layout.activeTabId);
  const activeControls = () => (activeTab ? controls.current.get(activeTab.activePaneId) : undefined);

  function newTab(sessionId?: string) {
    dispatch({ type: 'newTab', tabId: newId(), paneId: newId(), ...(sessionId ? { sessionId } : {}) });
  }

  function split(direction: 'row' | 'column') {
    if (activeTab) {
      dispatch({ type: 'split', paneId: activeTab.activePaneId, direction, splitId: newId(), newPaneId: newId() });
    }
  }

  function toggleFind() {
    setFindOpen((open) => !open);
  }

  function toggleSnippets() {
    setPopup((current) => (current?.kind === 'snippets' ? null : { kind: 'snippets' }));
  }

  function changeFontSize(step: number) {
    const size = Math.min(maxFontSize, Math.max(minFontSize, fontSize + step));
    setFontSize(size);
    storeFontSize(size);
  }

  /** Closing a pane or tab ends its shells; closing the window does not. */
  function endSessions(panes: Pane[]) {
    for (const pane of panes.flatMap(leaves)) {
      if (pane.sessionId) {
        closeSession(pane.sessionId).catch((error: unknown) => {
          if (!(error instanceof ApiError && error.status === 404)) {
            setNotice(error instanceof ApiError ? error.message : 'A shell could not be ended.');
          }
        });
      }
    }
  }

  async function showSessions(event: MouseEvent<HTMLButtonElement>) {
    const { left, bottom } = event.currentTarget.getBoundingClientRect();
    try {
      const shown = new Set(layout.tabs.flatMap((tab) => leaves(tab.root).map((p) => p.sessionId)));
      const sessions = (await listSessions()).filter((s) => !shown.has(s.id));
      setPopup({ kind: 'sessions', at: { x: left, y: bottom + 4 }, sessions });
    } catch (error) {
      setNotice(error instanceof ApiError ? error.message : 'The session list could not be loaded.');
    }
  }

  function renderPane(box: PaneBox, tabActivePane: string, tabVisible: boolean): ReactNode {
    const { pane } = box;
    return (
      <div
        key={pane.id}
        className={styles.paneBox}
        data-right-edge={box.left + box.width >= 100}
        data-bottom-edge={box.top + box.height >= 100}
        style={{ left: `${String(box.left)}%`, top: `${String(box.top)}%`, width: `${String(box.width)}%`, height: `${String(box.height)}%` }}
      >
        <TerminalPane
          paneId={pane.id}
          sessionId={pane.sessionId}
          active={tabVisible && pane.id === tabActivePane}
          split={box.width < 100 || box.height < 100}
          fontSize={fontSize}
          onFocus={() => {
            dispatch({ type: 'focusPane', paneId: pane.id });
          }}
          onSession={(sessionId) => {
            dispatch({ type: 'setSession', paneId: pane.id, sessionId });
          }}
          onClose={() => {
            endSessions([pane]);
            dispatch({ type: 'closePane', paneId: pane.id });
          }}
          onToggleFind={toggleFind}
          onControls={(id, c) => {
            if (c) {
              controls.current.set(id, c);
            } else {
              controls.current.delete(id);
            }
          }}
        />
      </div>
    );
  }

  return (
    <div className={styles.app}>
      <div className={styles.toolbar}>
        <div className={styles.tabs} role="tablist" aria-label="Terminal tabs">
          {layout.tabs.map((tab, i) => (
            <div key={tab.id} className={styles.tab} data-active={tab.id === layout.activeTabId}>
              <button
                type="button"
                role="tab"
                aria-selected={tab.id === layout.activeTabId}
                className={styles.tabLabel}
                onClick={() => {
                  dispatch({ type: 'selectTab', tabId: tab.id });
                }}
              >
                Shell {i + 1}
              </button>
              <button
                type="button"
                className={styles.tabClose}
                aria-label={`Close shell ${String(i + 1)}`}
                onClick={() => {
                  endSessions([tab.root]);
                  dispatch({ type: 'closeTab', tabId: tab.id });
                }}
              >
                <XIcon size={12} aria-hidden />
              </button>
            </div>
          ))}
        </div>
        <div className={styles.tools}>
          <ToolButton label="New tab" icon={<PlusIcon size={16} aria-hidden />} onClick={() => { newTab(); }} />
          <ToolButton label="Split right" icon={<SquareSplitHorizontalIcon size={16} aria-hidden />} onClick={() => { split('row'); }} />
          <ToolButton label="Split down" icon={<SquareSplitVerticalIcon size={16} aria-hidden />} onClick={() => { split('column'); }} />
          <ToolButton label="Find (Ctrl+Shift+F)" icon={<MagnifyingGlassIcon size={16} aria-hidden />} onClick={toggleFind} />
          <ToolButton label="Snippets" icon={<ClipboardTextIcon size={16} aria-hidden />} onClick={toggleSnippets} />
          <ToolButton label="Other sessions" icon={<StackIcon size={16} aria-hidden />} onClick={(event) => void showSessions(event)} />
          <ToolButton label="Smaller text" icon="A−" onClick={() => { changeFontSize(-1); }} />
          <ToolButton label="Larger text" icon="A+" onClick={() => { changeFontSize(1); }} />
        </div>
      </div>

      {notice && (
        <p className={styles.banner} role="alert">
          {notice}
          <ToolButton label="Dismiss" icon={<XIcon size={12} aria-hidden />} onClick={() => { setNotice(undefined); }} />
        </p>
      )}
      {findOpen && (
        <FindBar
          controls={activeControls}
          onClose={() => {
            setFindOpen(false);
          }}
        />
      )}
      {popup?.kind === 'snippets' && (
        <SnippetsPanel
          onInsert={(command) => {
            activeControls()?.paste(command);
          }}
          onClose={() => {
            setPopup(null);
          }}
        />
      )}
      {popup?.kind === 'sessions' && (
        <Menu
          label="Other sessions"
          at={popup.at}
          header={
            <p className={styles.menuNote}>
              {popup.sessions.length > 0 ? 'Shells running in no tab of this window' : 'Every running shell is open in this window.'}
            </p>
          }
          entries={popup.sessions.map((s) => ({
            kind: 'item',
            id: s.id,
            label: `Shell started ${s.createdAt.toLocaleString([], { dateStyle: 'short', timeStyle: 'short' })}${s.attached ? ', open elsewhere' : ''}`,
            onSelect: () => {
              newTab(s.id);
            },
          }))}
          onClose={() => {
            setPopup(null);
          }}
        />
      )}

      <div className={styles.body}>
        {layout.tabs.length === 0 ? (
          <div className={styles.empty}>
            <p>No shells are open in this window.</p>
            <Button variant="primary" onClick={() => { newTab(); }}>
              New shell
            </Button>
          </div>
        ) : (
          layout.tabs.map((tab) => {
            const visible = tab.id === layout.activeTabId;
            return (
              <div key={tab.id} className={styles.tabBody} hidden={!visible}>
                {paneBoxes(tab.root).map((box) => renderPane(box, tab.activePaneId, visible))}
              </div>
            );
          })
        )}
      </div>
    </div>
  );
}

interface ToolButtonProps {
  label: string;
  icon: ReactNode;
  onClick: (event: MouseEvent<HTMLButtonElement>) => void;
}

function ToolButton({ label, icon, onClick }: ToolButtonProps) {
  return (
    <button type="button" className={styles.tool} aria-label={label} title={label} onClick={onClick}>
      {icon}
    </button>
  );
}

function FindBar({ controls, onClose }: { controls: () => PaneControls | undefined; onClose: () => void }) {
  const [query, setQuery] = useState('');
  const [missing, setMissing] = useState(false);

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === 'Enter' && query) {
      event.preventDefault();
      setMissing(!(controls()?.find(query, event.shiftKey) ?? false));
    } else if (event.key === 'Escape') {
      event.preventDefault();
      controls()?.clearFind();
      controls()?.focus();
      onClose();
    }
  }

  return (
    <div className={styles.find}>
      <MagnifyingGlassIcon size={16} aria-hidden />
      <input
        className={styles.findInput}
        aria-label="Find in output"
        placeholder="Find in output. Enter for next, Shift+Enter for previous."
        value={query}
        autoFocus
        onChange={(event) => {
          setQuery(event.target.value);
          setMissing(false);
        }}
        onKeyDown={onKeyDown}
      />
      {missing && <span className={styles.findMissing}>No matches</span>}
    </div>
  );
}
