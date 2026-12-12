export type Kind = 'image' | 'video' | 'audio' | 'pdf' | 'markdown' | 'none';

export function kindOf(path: string): Kind {
  const ext = path.slice(path.lastIndexOf('.') + 1).toLowerCase();
  if (['png', 'jpg', 'jpeg', 'gif', 'webp', 'avif', 'bmp', 'ico', 'svg'].includes(ext)) {
    return 'image';
  }
  if (['mp4', 'webm', 'ogv'].includes(ext)) {
    return 'video';
  }
  if (['mp3', 'ogg', 'oga', 'wav', 'flac', 'm4a'].includes(ext)) {
    return 'audio';
  }
  if (ext === 'pdf') {
    return 'pdf';
  }
  if (ext === 'md' || ext === 'markdown') {
    return 'markdown';
  }
  return 'none';
}
