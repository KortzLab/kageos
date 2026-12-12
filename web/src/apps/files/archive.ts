export const archiveFormats = ['zip', 'tar.gz', 'tar.xz', 'tar'] as const;
export type ArchiveFormat = (typeof archiveFormats)[number];
