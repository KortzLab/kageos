import { DownloadSimpleIcon } from '@phosphor-icons/react';
import { useQuery } from '@tanstack/react-query';
import Markdown from 'react-markdown';

import { ApiError } from '../../lib/api';
import { FormError } from '../../ui/FormError';
import { rawUrl, readText } from '../files/api';
import { pathFromState } from '../files/paths';
import type { AppProps } from '../registry';
import { kindOf } from './kind';
import styles from './Viewer.module.css';

/** Previews images, video, audio, PDFs and Markdown. */
export function Viewer({ state }: AppProps) {
  const path = pathFromState(state);
  if (!path) {
    return <p className={styles.note}>No file to show.</p>;
  }
  const kind = kindOf(path);
  const url = rawUrl(path);
  return (
    <div className={styles.viewer}>
      <div className={styles.toolbar}>
        <span className={styles.path} title={path}>
          {path}
        </span>
        <a className={styles.download} href={rawUrl(path, true)} download>
          <DownloadSimpleIcon size={16} aria-hidden />
          Download
        </a>
      </div>
      <div className={styles.content}>
        {kind === 'image' && <img className={styles.image} src={url} alt={path} />}
        {kind === 'video' && (
          <video className={styles.media} src={url} controls>
            <track kind="captions" />
          </video>
        )}
        {kind === 'audio' && <audio src={url} controls aria-label={path} />}
        {kind === 'pdf' && <iframe className={styles.pdf} src={url} title={path} />}
        {kind === 'markdown' && <MarkdownPreview path={path} />}
        {kind === 'none' && <p className={styles.note}>This file type cannot be previewed.</p>}
      </div>
    </div>
  );
}

function MarkdownPreview({ path }: { path: string }) {
  const text = useQuery({ queryKey: ['file-text', path], queryFn: () => readText(path) });
  if (text.error) {
    return <FormError message={text.error instanceof ApiError ? text.error.message : 'The file could not be read.'} />;
  }
  return (
    <article className={styles.markdown}>
      {/* react-markdown builds React elements and ignores raw HTML in the
          source, so a document cannot inject markup or scripts. */}
      <Markdown
        components={{
          a: ({ href, children }) => (
            <a href={href} target="_blank" rel="noopener noreferrer">
              {children}
            </a>
          ),
        }}
      >
        {text.data ?? ''}
      </Markdown>
    </article>
  );
}

