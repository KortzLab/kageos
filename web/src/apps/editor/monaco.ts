// Loaded only when the first editor opens: Monaco is several megabytes.
import * as monaco from 'monaco-editor';
import EditorWorker from 'monaco-editor/editor/editor.worker?worker';
import CssWorker from 'monaco-editor/language/css/css.worker?worker';
import HtmlWorker from 'monaco-editor/language/html/html.worker?worker';
import JsonWorker from 'monaco-editor/language/json/json.worker?worker';
import TsWorker from 'monaco-editor/language/typescript/ts.worker?worker';

// Workers are bundled files served by kaged itself, which the content
// security policy allows; nothing is loaded from elsewhere.
self.MonacoEnvironment = {
  getWorker(_id: string, label: string) {
    switch (label) {
      case 'json':
        return new JsonWorker();
      case 'css':
      case 'scss':
      case 'less':
        return new CssWorker();
      case 'html':
      case 'handlebars':
      case 'razor':
        return new HtmlWorker();
      case 'typescript':
      case 'javascript':
        return new TsWorker();
      default:
        return new EditorWorker();
    }
  },
};

// The design system's colours. Monaco needs literal values, not CSS
// variables; these match tokens.css and the terminal theme.
monaco.editor.defineTheme('kageos-dark', {
  base: 'vs-dark',
  inherit: true,
  rules: [],
  colors: {
    'editor.background': '#101018',
    'editor.foreground': '#ECEAF5',
    'editorCursor.foreground': '#7C5CFF',
    'editor.selectionBackground': '#2E2654',
    'editor.lineHighlightBackground': '#16161F',
    'editorLineNumber.foreground': '#6A6780',
    'editorLineNumber.activeForeground': '#9A97AD',
    'editorWidget.background': '#16161F',
    'editorWidget.border': '#363648',
  },
});
monaco.editor.defineTheme('kageos-light', {
  base: 'vs',
  inherit: true,
  rules: [],
  colors: {
    'editor.background': '#EFEEF4',
    'editor.foreground': '#0B0B12',
    'editorCursor.foreground': '#5B3FE0',
    'editor.selectionBackground': '#ECE8FF',
    'editor.lineHighlightBackground': '#F8F7FB',
    'editorLineNumber.foreground': '#8B889C',
    'editorWidget.background': '#FFFFFF',
    'editorWidget.border': '#CFCCD9',
  },
});

/** The Monaco language for a file, from its name; plain text if unknown. */
export function languageFor(path: string): string {
  const name = path.slice(path.lastIndexOf('/') + 1).toLowerCase();
  const found = monaco.languages
    .getLanguages()
    .find(
      (l) =>
        (l.filenames?.some((f) => f.toLowerCase() === name) ?? false) ||
        (l.extensions?.some((ext) => name.endsWith(ext.toLowerCase())) ?? false),
    );
  return found?.id ?? 'plaintext';
}

export { monaco };
