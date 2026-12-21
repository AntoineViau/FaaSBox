import type { HttpErrorResponse } from '@angular/common/http';

import type { FunctionFileEntry, FunctionFileRefusal } from '@/models/function-file.model';

/**
 * What the Files tab prints: sizes, dates, entry counts, and the server's
 * refusals turned into sentences — and where in the folder a file may go. Pure
 * functions, kept out of the components so they hold what they do rather than
 * how each value reads.
 */

/** The folder an active route serves to anyone, and the only one written below the root. */
export const PUBLIC_DIR = 'public';

/** Whether a level is `public/` or a folder under it. */
export function isPublicLevel(path: string): boolean {
  return path === PUBLIC_DIR || path.startsWith(`${PUBLIC_DIR}/`);
}

/** Whether the server accepts files at this level: the root, `public/` and below. */
export function acceptsFiles(path: string): boolean {
  return path === '' || isPublicLevel(path);
}

/**
 * Whether a level is the top of `public/` and holds the page that answers visits
 * to the function's public address, in place of its script.
 */
export function holdsIndexPage(path: string, entries: FunctionFileEntry[]): boolean {
  return path === PUBLIC_DIR && entries.some((e) => !e.dir && e.name === 'index.html');
}

/**
 * Why the script carries no Delete, and what removes it: the server writes
 * index.ts from what the Script tab saves. Empty for any other file, the one
 * named index.ts under `public/` included.
 */
export function managedFileHint(path: string): string {
  return path === 'index.ts'
    ? "This is the function's script. To remove it, check Disable script in the Script tab and save."
    : '';
}

/** A name joined onto a level, the root being empty. */
export function joinPath(path: string, name: string): string {
  return path ? `${path}/${name}` : name;
}

export function entryCount(entry: FunctionFileEntry): string {
  if (entry.entries === undefined) return '';
  return entry.entries === 1 ? '1 entry' : `${entry.entries} entries`;
}

export function formatSize(size?: number): string {
  if (size === undefined) return '';
  if (size < 1024) return `${size} B`;
  if (size < 1024 * 1024) return `${Math.round(size / 1024)} KB`;
  return `${(size / (1024 * 1024)).toFixed(1)} MB`;
}

export function formatDate(modified: string): string {
  const date = new Date(modified);
  if (isNaN(date.getTime())) return '';
  const pad = (n: number) => String(n).padStart(2, '0');
  return `${date.getFullYear()}-${pad(date.getMonth() + 1)}-${pad(date.getDate())} ${pad(date.getHours())}:${pad(date.getMinutes())}`;
}

/**
 * What the server refused to render, in its own words. The reason lives in the
 * response body — the status text only repeats the code.
 */
export function refusalMessage(e: unknown): string {
  const body = refusalOf(e);
  if (body?.error === 'binary') {
    return 'This file is binary. Download it to inspect it.';
  }
  if (body?.error === 'too large') {
    const size = body.size === undefined ? '' : ` (${body.size} bytes)`;
    return `This file is too large to display${size}. Download it instead.`;
  }
  return readServerMessage(e, 'Could not read this file.');
}

/**
 * Why an upload or a deletion was refused, as a sentence. The server answers
 * with a short code; the rule behind it is spelled out here, where the user
 * reads it.
 */
export function writeRefusalMessage(e: unknown, name: string, action: 'upload' | 'delete'): string {
  const response = e as HttpErrorResponse | null;
  // No answer at all: the connection dropped. For an upload, a body refused
  // before it was read arrives this way rather than as a 413.
  if (response?.status === 0) {
    return action === 'upload'
      ? `The upload of "${name}" was interrupted. It may be larger than this instance accepts.`
      : `The deletion of "${name}" did not reach the server. Check the connection and try again.`;
  }
  const fallback = action === 'upload' ? 'Upload failed.' : 'Deletion failed.';
  const body = refusalOf(e);
  switch (body?.error) {
    case 'invalid name':
      return `"${name}" cannot be used as a file name: it is too long, or not a name a file can carry.`;
    case 'reserved name':
      return `"${name}" is managed by FaaSBox: edit the script and package.json in their own tabs.`;
    case 'subdirectories are only supported under public/':
      return 'Files go to the root of the function folder, or under public/.';
    case 'directory':
      return `"${name}" is a folder.`;
    case 'too large':
      return body.limit === undefined
        ? `"${name}" is too large.`
        : `"${name}" is too large: this instance accepts up to ${formatSize(body.limit)}.`;
    case 'disk full':
      return 'The disk of this instance is full.';
    case 'function directory is not a plain directory':
      return 'The folder of this function has been replaced by a link. Nothing was written.';
    case 'parent folder is not a plain directory':
      return `A folder on the way to "${name}" is a file or a link. Nothing was changed.`;
  }
  return readServerMessage(e, fallback);
}

export function readServerMessage(e: unknown, fallback: string): string {
  const body = (e as HttpErrorResponse)?.error as { error?: string } | null;
  return typeof body?.error === 'string' ? body.error : fallback;
}

function refusalOf(e: unknown): FunctionFileRefusal | null {
  return ((e as HttpErrorResponse)?.error as FunctionFileRefusal | null) ?? null;
}
