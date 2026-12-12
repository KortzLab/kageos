import {
  ArrowUpIcon,
  DownloadSimpleIcon,
  EyeIcon,
  EyeSlashIcon,
  FileIcon,
  FolderIcon,
  FolderPlusIcon,
  HouseIcon,
  RowsIcon,
  SquaresFourIcon,
  TrashIcon,
  UploadSimpleIcon,
} from '@phosphor-icons/react';
import { useMutation, useQuery, useQueryClient } from '@tanstack/react-query';
import { useEffect, useEffectEvent, useRef, useState, type DragEvent, type KeyboardEvent, type MouseEvent } from 'react';

import { fetchSession } from '../../auth/api';
import { ApiError, isRecord } from '../../lib/api';
import { formatBytes } from '../../lib/format';
import { Button } from '../../ui/Button';
import { ConfirmDialog } from '../../ui/ConfirmDialog';
import { FormError } from '../../ui/FormError';
import { Menu, type MenuEntry } from '../../ui/Menu';
import type { AppProps } from '../registry';
import * as api from './api';
import type { Entry } from './api';
import type { ArchiveFormat } from './archive';
import { FormatField, NameDialog, PermissionsDialog } from './dialogs';
import styles from './FileManager.module.css';
import { baseName, crumbs, isArchive, joinPath, modeString, openerFor, parentOf } from './paths';
import { Upload, type UploadItem, type UploadState } from './uploads';

/** Matches files.MaxEditSize on the server. */
const MAX_EDIT = 10 << 20;

interface View {
  path: string;
  layout: 'list' | 'grid';
  hidden: boolean;
}

function parseView(state: unknown, home: string): View {
  const v = isRecord(state) ? state : {};
  return {
    path: typeof v.path === 'string' && v.path.startsWith('/') ? v.path : home || '/',
    layout: v.layout === 'grid' ? 'grid' : 'list',
    hidden: v.hidden === true,
  };
}

type Dialog =
  | { kind: 'mkdir' }
  | { kind: 'rename'; entry: Entry }
  | { kind: 'compress'; entries: Entry[] }
  | { kind: 'permissions'; entry: Entry }
  | { kind: 'empty-trash' }
  | null;

function errorText(error: unknown): string | undefined {
  if (!error) {
    return undefined;
  }
  return error instanceof ApiError ? error.message : 'The operation failed.';
}

function download(url: string) {
  const a = document.createElement('a');
  a.href = url;
  a.download = '';
  a.click();
}

export function FileManager({ state, onStateChange, openWindow }: AppProps) {
  const queryClient = useQueryClient();
  const session = useQuery({ queryKey: ['session'], queryFn: fetchSession });
  const home = session.data?.home ?? '';
  const [view, setView] = useState(() => parseView(state, home));
  const [selected, setSelected] = useState<Set<string>>(new Set());
  const [clipboard, setClipboard] = useState<{ mode: 'copy' | 'cut'; paths: string[] } | null>(null);
  const [menu, setMenu] = useState<{ at: { x: number; y: number }; entries: MenuEntry[] } | null>(null);
  const [dialog, setDialog] = useState<Dialog>(null);
  const [search, setSearch] = useState<{ query: string; content: boolean } | null>(null);
  const [uploads, setUploads] = useState<UploadItem[]>([]);
  const uploadRuns = useRef(new Map<string, Upload>());
  const fileInput = useRef<HTMLInputElement>(null);

  const trashPath = home ? `${home}/.local/share/Trash/files` : '';
  const inTrash = view.path === trashPath;

  const saveState = useEffectEvent(onStateChange);
  useEffect(() => {
    saveState(view);
  }, [view]);

  // Before the session is known the view may start at "/"; move home once
  // it is, unless the window was restored somewhere else.
  const startedAtRoot = useRef(!(isRecord(state) && typeof state.path === 'string'));
  useEffect(() => {
    if (home && startedAtRoot.current) {
      startedAtRoot.current = false;
      setView((v) => ({ ...v, path: home }));
    }
  }, [home]);

  const listing = useQuery({
    queryKey: ['files', view.path, view.hidden],
    queryFn: () => api.listDir(view.path, view.hidden),
    enabled: search === null,
  });
  const results = useQuery({
    queryKey: ['file-search', view.path, search],
    queryFn: () => (search ? api.search(view.path, search.query, search.content) : null),
    enabled: search !== null,
  });
  const shown = search ? results : listing;
  const entries = shown.data?.entries ?? [];
  const selectedEntries = entries.filter((e) => selected.has(e.path));

  const refresh = () => queryClient.invalidateQueries({ queryKey: ['files'] });
  const action = useMutation({
    mutationFn: async (run: () => Promise<unknown>) => run(),
    onSuccess: () => {
      setDialog(null);
      void refresh();
    },
    onSettled: () => {
      setSelected(new Set());
    },
  });

  function go(path: string) {
    setSearch(null);
    setSelected(new Set());
    action.reset();
    setView((v) => ({ ...v, path }));
  }

  function open(entry: Entry) {
    const isDir = entry.type === 'dir' || (entry.type === 'symlink' && entry.targetType === 'dir');
    if (isDir) {
      go(entry.path);
      return;
    }
    switch (openerFor(entry.name, entry.size, MAX_EDIT)) {
      case 'viewer':
        openWindow('viewer', { path: entry.path });
        break;
      case 'editor':
        openWindow('editor', { path: entry.path });
        break;
      case 'download':
        download(api.rawUrl(entry.path, true));
    }
  }

  function startUploads(files: FileList | File[]) {
    for (const file of Array.from(files)) {
      const key = crypto.randomUUID();
      const dest = joinPath(view.path, file.name);
      const report = (s: UploadState) => {
        setUploads((list) => list.map((u) => (u.key === key ? { ...u, state: s } : u)));
        if (s.status === 'done') {
          void refresh();
        }
      };
      const upload = new Upload(file, dest, report);
      uploadRuns.current.set(key, upload);
      setUploads((list) => [...list, { key, name: file.name, dest, size: file.size, state: { status: 'uploading', sent: 0 } }]);
      void upload.run();
    }
  }

  function paste() {
    if (!clipboard) {
      return;
    }
    const { mode, paths } = clipboard;
    action.mutate(() => (mode === 'copy' ? api.copy(paths, view.path) : api.move(paths, view.path)));
    if (mode === 'cut') {
      setClipboard(null);
    }
  }

  function downloadEntries(list: Entry[]) {
    const only = list[0];
    if (list.length === 1 && only?.type === 'file') {
      download(api.rawUrl(only.path, true));
    } else if (list.length > 0) {
      download(api.downloadUrl(list.map((e) => e.path), 'zip'));
    }
  }

  function itemMenu(entry: Entry, event: MouseEvent) {
    event.preventDefault();
    const list = selected.has(entry.path) ? selectedEntries : [entry];
    if (!selected.has(entry.path)) {
      setSelected(new Set([entry.path]));
    }
    const paths = list.map((e) => e.path);
    const one = list.length === 1;
    const items: MenuEntry[] = [
      { kind: 'item', id: 'open', label: 'Open', onSelect: () => { open(entry); } },
    ];
    if (one && entry.type === 'file' && openerFor(entry.name, entry.size, MAX_EDIT) !== 'editor' && entry.size <= MAX_EDIT) {
      items.push({ kind: 'item', id: 'edit', label: 'Open as text', onSelect: () => { openWindow('editor', { path: entry.path }); } });
    }
    items.push(
      { kind: 'item', id: 'download', label: 'Download', onSelect: () => { downloadEntries(list); } },
      { kind: 'separator', id: 's1' },
      { kind: 'item', id: 'copy', label: 'Copy', shortcut: 'Ctrl+C', onSelect: () => { setClipboard({ mode: 'copy', paths }); } },
      { kind: 'item', id: 'cut', label: 'Cut', shortcut: 'Ctrl+X', onSelect: () => { setClipboard({ mode: 'cut', paths }); } },
    );
    if (one) {
      items.push({ kind: 'item', id: 'rename', label: 'Rename', shortcut: 'F2', onSelect: () => { setDialog({ kind: 'rename', entry }); } });
    }
    items.push({ kind: 'item', id: 'compress', label: 'Compress', onSelect: () => { setDialog({ kind: 'compress', entries: list }); } });
    if (one && entry.type === 'file' && isArchive(entry.name)) {
      items.push({
        kind: 'item',
        id: 'extract',
        label: 'Extract here',
        onSelect: () => {
          const dir = joinPath(view.path, entry.name.replace(/\.(zip|tar|tar\.gz|tgz|tar\.xz|txz|7z)$/i, ''));
          action.mutate(async () => {
            await api.mkdir(dir);
            await api.extract(entry.path, dir);
          });
        },
      });
    }
    if (one) {
      items.push({ kind: 'item', id: 'permissions', label: 'Permissions', onSelect: () => { setDialog({ kind: 'permissions', entry }); } });
    }
    if (!inTrash) {
      items.push(
        { kind: 'separator', id: 's2' },
        { kind: 'item', id: 'trash', label: 'Move to trash', shortcut: 'Delete', onSelect: () => { action.mutate(() => api.trash(paths)); } },
      );
    }
    setMenu({ at: { x: event.clientX, y: event.clientY }, entries: items });
  }

  function backgroundMenu(event: MouseEvent) {
    if (event.target !== event.currentTarget) {
      return;
    }
    event.preventDefault();
    const items: MenuEntry[] = [
      { kind: 'item', id: 'mkdir', label: 'New folder', onSelect: () => { setDialog({ kind: 'mkdir' }); } },
      { kind: 'item', id: 'upload', label: 'Upload files', onSelect: () => fileInput.current?.click() },
    ];
    if (clipboard) {
      items.push({ kind: 'item', id: 'paste', label: 'Paste', shortcut: 'Ctrl+V', onSelect: paste });
    }
    setMenu({ at: { x: event.clientX, y: event.clientY }, entries: items });
  }

  function onKeyDown(event: KeyboardEvent<HTMLDivElement>) {
    if (event.target instanceof HTMLInputElement) {
      return;
    }
    const paths = selectedEntries.map((e) => e.path);
    const mod = event.ctrlKey || event.metaKey;
    const only = selectedEntries.length === 1 ? selectedEntries[0] : undefined;
    if (event.key === 'Delete' && paths.length > 0 && !inTrash) {
      action.mutate(() => api.trash(paths));
    } else if (event.key === 'F2' && only) {
      setDialog({ kind: 'rename', entry: only });
    } else if (event.key === 'Enter' && only) {
      open(only);
    } else if (event.key === 'Backspace') {
      go(parentOf(view.path));
    } else if (mod && event.key === 'c' && paths.length > 0) {
      setClipboard({ mode: 'copy', paths });
    } else if (mod && event.key === 'x' && paths.length > 0) {
      setClipboard({ mode: 'cut', paths });
    } else if (mod && event.key === 'v') {
      paste();
    } else if (mod && event.key === 'a') {
      setSelected(new Set(entries.map((e) => e.path)));
    } else {
      return;
    }
    event.preventDefault();
  }

  function select(entry: Entry, event: MouseEvent) {
    if (event.ctrlKey || event.metaKey) {
      setSelected((current) => {
        const next = new Set(current);
        if (!next.delete(entry.path)) {
          next.add(entry.path);
        }
        return next;
      });
    } else {
      setSelected(new Set([entry.path]));
    }
  }

  function onDrop(event: DragEvent<HTMLDivElement>) {
    event.preventDefault();
    if (event.dataTransfer.files.length > 0) {
      startUploads(event.dataTransfer.files);
    }
  }

  const failure = errorText(shown.error);

  return (
    <div className={styles.manager} onKeyDown={onKeyDown}>
      <div className={styles.toolbar}>
        <ToolButton label="Parent folder" onClick={() => { go(parentOf(view.path)); }} disabled={view.path === '/'}>
          <ArrowUpIcon size={16} aria-hidden />
        </ToolButton>
        <nav className={styles.crumbs} aria-label="Path">
          {crumbs(view.path).map((c) => (
            <button key={c.path} type="button" onClick={() => { go(c.path); }} aria-current={c.path === view.path ? 'page' : undefined}>
              {c.name}
            </button>
          ))}
        </nav>
        <input
          className={styles.search}
          type="search"
          aria-label="Search in this folder"
          placeholder="Search"
          onKeyDown={(event) => {
            if (event.key === 'Enter') {
              const query = event.currentTarget.value.trim();
              setSearch(query ? { query, content: event.shiftKey } : null);
            } else if (event.key === 'Escape') {
              event.currentTarget.value = '';
              setSearch(null);
            }
          }}
          title="Enter searches names; Shift+Enter searches inside files"
        />
        <ToolButton label="New folder" onClick={() => { setDialog({ kind: 'mkdir' }); }}>
          <FolderPlusIcon size={16} aria-hidden />
        </ToolButton>
        <ToolButton label="Upload files" onClick={() => fileInput.current?.click()}>
          <UploadSimpleIcon size={16} aria-hidden />
        </ToolButton>
        <ToolButton label="Download" onClick={() => { downloadEntries(selectedEntries); }} disabled={selectedEntries.length === 0}>
          <DownloadSimpleIcon size={16} aria-hidden />
        </ToolButton>
        <ToolButton label={view.hidden ? 'Hide hidden files' : 'Show hidden files'} pressed={view.hidden} onClick={() => { setView((v) => ({ ...v, hidden: !v.hidden })); }}>
          {view.hidden ? <EyeIcon size={16} aria-hidden /> : <EyeSlashIcon size={16} aria-hidden />}
        </ToolButton>
        <ToolButton
          label={view.layout === 'list' ? 'Show as grid' : 'Show as list'}
          onClick={() => { setView((v) => ({ ...v, layout: v.layout === 'list' ? 'grid' : 'list' })); }}
        >
          {view.layout === 'list' ? <SquaresFourIcon size={16} aria-hidden /> : <RowsIcon size={16} aria-hidden />}
        </ToolButton>
        <input
          ref={fileInput}
          type="file"
          multiple
          hidden
          aria-label="Files to upload"
          onChange={(event) => {
            if (event.target.files) {
              startUploads(event.target.files);
            }
            event.target.value = '';
          }}
        />
      </div>

      <div className={styles.body}>
        <aside className={styles.sidebar} aria-label="Places">
          {home && (
            <button type="button" className={styles.place} aria-current={view.path === home ? 'page' : undefined} onClick={() => { go(home); }}>
              <HouseIcon size={16} aria-hidden /> Home
            </button>
          )}
          <button type="button" className={styles.place} aria-current={view.path === '/' ? 'page' : undefined} onClick={() => { go('/'); }}>
            <FolderIcon size={16} aria-hidden /> Root
          </button>
          {trashPath && (
            <button type="button" className={styles.place} aria-current={inTrash ? 'page' : undefined} onClick={() => { go(trashPath); }}>
              <TrashIcon size={16} aria-hidden /> Trash
            </button>
          )}
          <FolderTree root="/" current={view.path} hidden={view.hidden} onOpen={go} />
        </aside>

        <div
          className={styles.main}
          tabIndex={0}
          onContextMenu={backgroundMenu}
          onClick={(event) => {
            if (event.target === event.currentTarget) {
              setSelected(new Set());
            }
          }}
          onDragOver={(event) => {
            event.preventDefault();
          }}
          onDrop={onDrop}
        >
          {inTrash && (
            <div className={styles.banner}>
              <span>Files here can be restored by moving them back.</span>
              <Button variant="ghost" onClick={() => { setDialog({ kind: 'empty-trash' }); }}>
                Empty trash
              </Button>
            </div>
          )}
          {search && <p className={styles.note}>Results for "{search.query}"{search.content ? ' inside files' : ''}. Press Esc in the search box to go back.</p>}
          <FormError message={failure ?? (dialog === null ? errorText(action.error) : undefined)} />
          {shown.isPending && !failure && <p className={styles.note}>Reading the folder.</p>}
          {shown.data && entries.length === 0 && <p className={styles.note}>{search ? 'Nothing found.' : 'This folder is empty. Drop files here to upload them.'}</p>}
          {entries.length > 0 &&
            (view.layout === 'list' ? (
              <table className={styles.list} aria-label="Files">
                <thead>
                  <tr>
                    <th scope="col">Name</th>
                    <th scope="col" data-numeric>
                      Size
                    </th>
                    <th scope="col">Modified</th>
                    <th scope="col">Permissions</th>
                    <th scope="col">Owner</th>
                  </tr>
                </thead>
                <tbody>
                  {entries.map((e) => (
                    <tr
                      key={e.path}
                      aria-selected={selected.has(e.path)}
                      onClick={(event) => { select(e, event); }}
                      onDoubleClick={() => { open(e); }}
                      onContextMenu={(event) => { itemMenu(e, event); }}
                      data-cut={clipboard?.mode === 'cut' && clipboard.paths.includes(e.path)}
                    >
                      <td className={styles.name}>
                        <EntryIcon entry={e} />
                        <span title={search ? e.path : e.name}>{search ? e.path : e.name}</span>
                        {e.type === 'symlink' && <span className={styles.link}>→ {e.target}</span>}
                      </td>
                      <td data-numeric>{e.type === 'dir' ? '' : formatBytes(e.size)}</td>
                      <td className={styles.mono}>{new Date(e.modified).toLocaleString([], { dateStyle: 'short', timeStyle: 'short' })}</td>
                      <td className={styles.mono}>{modeString(e.mode)}</td>
                      <td>
                        {e.owner}:{e.group}
                      </td>
                    </tr>
                  ))}
                </tbody>
              </table>
            ) : (
              <ul className={styles.grid} aria-label="Files">
                {entries.map((e) => (
                  <li key={e.path}>
                    <button
                      type="button"
                      className={styles.tile}
                      aria-pressed={selected.has(e.path)}
                      onClick={(event) => { select(e, event); }}
                      onDoubleClick={() => { open(e); }}
                      onContextMenu={(event) => { itemMenu(e, event); }}
                      title={e.name}
                    >
                      <EntryIcon entry={e} size={32} />
                      <span>{e.name}</span>
                    </button>
                  </li>
                ))}
              </ul>
            ))}
          {shown.data?.truncated && <p className={styles.note}>Only the first {entries.length} entries are shown.</p>}
        </div>
      </div>

      {uploads.length > 0 && (
        <UploadPanel
          uploads={uploads}
          onCancel={(key) => {
            void uploadRuns.current.get(key)?.cancel();
            setUploads((list) => list.filter((u) => u.key !== key));
          }}
          onResume={(key) => {
            void uploadRuns.current.get(key)?.run();
          }}
          onClear={() => {
            setUploads((list) => list.filter((u) => u.state.status !== 'done'));
          }}
        />
      )}

      {menu && (
        <Menu
          label="File actions"
          at={menu.at}
          entries={menu.entries}
          onClose={() => {
            setMenu(null);
          }}
        />
      )}
      {dialog?.kind === 'mkdir' && (
        <NameDialog
          title="New folder"
          label="Name"
          initial=""
          confirmLabel="Create"
          busy={action.isPending}
          error={errorText(action.error)}
          onSave={(name) => { action.mutate(() => api.mkdir(joinPath(view.path, name))); }}
          onCancel={() => { setDialog(null); action.reset(); }}
        />
      )}
      {dialog?.kind === 'rename' && (
        <NameDialog
          title={`Rename ${dialog.entry.name}`}
          label="New name"
          initial={dialog.entry.name}
          confirmLabel="Rename"
          busy={action.isPending}
          error={errorText(action.error)}
          onSave={(name) => { action.mutate(() => api.rename(dialog.entry.path, joinPath(parentOf(dialog.entry.path), name))); }}
          onCancel={() => { setDialog(null); action.reset(); }}
        />
      )}
      {dialog?.kind === 'compress' && (
        <CompressDialog
          entries={dialog.entries}
          busy={action.isPending}
          error={errorText(action.error)}
          onSave={(name, format) => {
            action.mutate(() => api.compress(dialog.entries.map((e) => e.path), joinPath(view.path, name), format));
          }}
          onCancel={() => { setDialog(null); action.reset(); }}
        />
      )}
      {dialog?.kind === 'permissions' && (
        <PermissionsDialog
          entry={dialog.entry}
          busy={action.isPending}
          error={errorText(action.error)}
          onSave={({ mode, owner, group, recursive }) => {
            action.mutate(async () => {
              await api.chmod(dialog.entry.path, mode, recursive);
              if (owner || group) {
                await api.chown(dialog.entry.path, owner, group, recursive);
              }
            });
          }}
          onCancel={() => { setDialog(null); action.reset(); }}
        />
      )}
      {dialog?.kind === 'empty-trash' && (
        <ConfirmDialog
          title={`Delete everything in the trash for good?`}
          confirmLabel="Empty trash"
          danger
          busy={action.isPending}
          onConfirm={() => { action.mutate(() => api.emptyTrash()); }}
          onCancel={() => { setDialog(null); action.reset(); }}
        >
          <p>{entries.length} item{entries.length === 1 ? '' : 's'} will be deleted. This cannot be undone.</p>
          <FormError message={errorText(action.error)} />
        </ConfirmDialog>
      )}
    </div>
  );
}

function ToolButton({
  label,
  onClick,
  disabled = false,
  pressed,
  children,
}: {
  label: string;
  onClick: () => void;
  disabled?: boolean;
  pressed?: boolean;
  children: React.ReactNode;
}) {
  return (
    <button type="button" className={styles.tool} aria-label={label} title={label} aria-pressed={pressed} disabled={disabled} onClick={onClick}>
      {children}
    </button>
  );
}

function EntryIcon({ entry, size = 16 }: { entry: Entry; size?: number }) {
  const isDir = entry.type === 'dir' || entry.targetType === 'dir';
  return isDir ? (
    <FolderIcon size={size} className={styles.folderIcon} aria-label="Folder" />
  ) : (
    <FileIcon size={size} className={styles.fileIcon} aria-label="File" />
  );
}

function CompressDialog({
  entries,
  busy,
  error,
  onSave,
  onCancel,
}: {
  entries: Entry[];
  busy: boolean;
  error: string | undefined;
  onSave: (name: string, format: ArchiveFormat) => void;
  onCancel: () => void;
}) {
  const [format, setFormat] = useState<ArchiveFormat>('zip');
  const only = entries.length === 1 ? entries[0] : undefined;
  const base = only ? only.name : 'archive';
  return (
    <NameDialog
      key={format}
      title={only ? `Compress ${only.name}` : `Compress ${String(entries.length)} items`}
      label="Archive name"
      initial={`${base}.${format}`}
      confirmLabel="Compress"
      busy={busy}
      error={error}
      onSave={(name) => { onSave(name, format); }}
      onCancel={onCancel}
    >
      <FormatField value={format} onChange={setFormat} />
    </NameDialog>
  );
}

function UploadPanel({
  uploads,
  onCancel,
  onResume,
  onClear,
}: {
  uploads: UploadItem[];
  onCancel: (key: string) => void;
  onResume: (key: string) => void;
  onClear: () => void;
}) {
  return (
    <section className={styles.uploads} aria-label="Uploads">
      <header>
        <span>Uploads</span>
        <Button variant="ghost" onClick={onClear}>
          Clear finished
        </Button>
      </header>
      <ul>
        {uploads.map((u) => {
          const s = u.state;
          const sent = s.status === 'uploading' || s.status === 'paused' ? s.sent : s.status === 'done' ? u.size : 0;
          return (
            <li key={u.key}>
              <span className={styles.uploadName} title={u.dest}>
                {baseName(u.dest)}
              </span>
              <progress max={Math.max(u.size, 1)} value={sent} aria-label={`Upload of ${u.name}`} />
              <span className={styles.uploadStatus}>
                {s.status === 'done'
                  ? 'Done'
                  : s.status === 'failed'
                    ? s.error
                    : s.status === 'paused'
                      ? `Paused: ${s.error}`
                      : `${formatBytes(sent)} of ${formatBytes(u.size)}`}
              </span>
              {s.status === 'paused' && (
                <Button variant="ghost" onClick={() => { onResume(u.key); }}>
                  Resume
                </Button>
              )}
              {s.status !== 'done' && (
                <Button variant="ghost" onClick={() => { onCancel(u.key); }}>
                  {s.status === 'failed' ? 'Dismiss' : 'Cancel'}
                </Button>
              )}
            </li>
          );
        })}
      </ul>
    </section>
  );
}

/** Folders below root, opened on demand. */
function FolderTree({ root, current, hidden, onOpen }: { root: string; current: string; hidden: boolean; onOpen: (path: string) => void }) {
  return (
    <ul className={styles.tree} aria-label="Folders">
      <TreeChildren path={root} current={current} hidden={hidden} onOpen={onOpen} depth={0} />
    </ul>
  );
}

function TreeChildren({ path, current, hidden, onOpen, depth }: { path: string; current: string; hidden: boolean; onOpen: (path: string) => void; depth: number }) {
  const listing = useQuery({ queryKey: ['files', path, hidden], queryFn: () => api.listDir(path, hidden) });
  const dirs = (listing.data?.entries ?? []).filter((e) => e.type === 'dir');
  return (
    <>
      {dirs.map((d) => (
        <TreeNode key={d.path} entry={d} current={current} hidden={hidden} onOpen={onOpen} depth={depth} />
      ))}
    </>
  );
}

function TreeNode({ entry, current, hidden, onOpen, depth }: { entry: Entry; current: string; hidden: boolean; onOpen: (path: string) => void; depth: number }) {
  // Folders on the way to the open one start expanded.
  const [expanded, setExpanded] = useState(() => current === entry.path || current.startsWith(`${entry.path}/`));
  return (
    <li>
      <div className={styles.treeRow} style={{ paddingLeft: 4 + depth * 12 }} aria-current={current === entry.path ? 'page' : undefined}>
        <button type="button" className={styles.twisty} aria-label={expanded ? `Collapse ${entry.name}` : `Expand ${entry.name}`} aria-expanded={expanded} onClick={() => { setExpanded((e) => !e); }}>
          {expanded ? '▾' : '▸'}
        </button>
        <button type="button" className={styles.treeName} onClick={() => { onOpen(entry.path); }}>
          {entry.name}
        </button>
      </div>
      {expanded && (
        <ul>
          <TreeChildren path={entry.path} current={current} hidden={hidden} onOpen={onOpen} depth={depth + 1} />
        </ul>
      )}
    </li>
  );
}
