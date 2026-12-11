import { MagnifyingGlassIcon } from '@phosphor-icons/react';
import { useId, useState, type KeyboardEvent } from 'react';

import styles from './CommandPalette.module.css';
import { matches, type Command } from './commands';

export function CommandPalette({ commands, onClose }: { commands: Command[]; onClose: () => void }) {
  const id = useId();
  const [query, setQuery] = useState('');
  const [active, setActive] = useState(0);
  const shown = commands.filter((c) => matches(c.label, query));
  const selected = Math.min(active, Math.max(shown.length - 1, 0));

  function run(command: Command | undefined) {
    if (command) {
      onClose();
      command.run();
    }
  }

  function onKeyDown(event: KeyboardEvent<HTMLInputElement>) {
    if (event.key === 'ArrowDown' || event.key === 'ArrowUp') {
      event.preventDefault();
      const step = event.key === 'ArrowDown' ? 1 : -1;
      setActive((selected + step + shown.length) % Math.max(shown.length, 1));
    } else if (event.key === 'Enter') {
      event.preventDefault();
      run(shown[selected]);
    } else if (event.key === 'Escape') {
      event.preventDefault();
      onClose();
    }
  }

  return (
    <div
      className={styles.backdrop}
      onPointerDown={(event) => {
        if (event.target === event.currentTarget) {
          onClose();
        }
      }}
    >
      <div role="dialog" aria-modal="true" aria-label="Command palette" className={styles.palette}>
        <div className={styles.search}>
          <MagnifyingGlassIcon size={16} aria-hidden />
          <input
            className={styles.input}
            role="combobox"
            aria-expanded="true"
            aria-controls={`${id}-list`}
            aria-activedescendant={shown.length > 0 ? `${id}-${String(selected)}` : undefined}
            aria-label="Search commands"
            placeholder="Type a command or app name"
            value={query}
            autoFocus
            onChange={(event) => {
              setQuery(event.target.value);
              setActive(0);
            }}
            onKeyDown={onKeyDown}
          />
        </div>
        <ul id={`${id}-list`} role="listbox" aria-label="Commands" className={styles.list}>
          {shown.map((command, i) => (
            <li
              key={command.id}
              id={`${id}-${String(i)}`}
              role="option"
              aria-selected={i === selected}
              className={styles.option}
              onPointerMove={() => {
                setActive(i);
              }}
              onClick={() => {
                run(command);
              }}
            >
              <span>{command.label}</span>
              {command.shortcut && <kbd className={styles.shortcut}>{command.shortcut}</kbd>}
            </li>
          ))}
        </ul>
        {shown.length === 0 && <p className={styles.empty}>No command matches "{query}".</p>}
      </div>
    </div>
  );
}
